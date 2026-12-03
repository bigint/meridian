// Package github connects Meridian to GitHub as an App it makes for itself:
// the manifest flow that creates the App, the push webhook, and a poll that
// catches what a webhook missed.
package github

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/deployments"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// PollInterval is how often Poll runs.
const PollInterval = 60 * time.Second

// maxWebhook is the largest webhook body read.
const maxWebhook = 5 << 20

// Deps is what the webhook and the poll use.
type Deps struct {
	Store  *store.Store
	Vault  *vault.Vault
	Git    githost.Host
	Now    func() time.Time
	Log    *slog.Logger
	Secret func(context.Context) (string, error) // the webhook secret; "" when there is no App
	// Changed is called after a deployment is queued; may be nil.
	Changed func()
}

func (d *Deps) log() *slog.Logger {
	if d.Log == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return d.Log
}

type pushEvent struct {
	Ref        string `json:"ref"`
	After      string `json:"after"`
	Deleted    bool   `json:"deleted"`
	Repository struct {
		FullName string `json:"full_name"`
	} `json:"repository"`
	HeadCommit *struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	} `json:"head_commit"`
}

// ServeWebhook is POST /github/webhook. It checks X-Hub-Signature-256 against
// the App's webhook secret, then records the new head of every service that
// follows the pushed branch, and deploys those with auto-deploy on.
func (d *Deps) ServeWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhook))
	if err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	secret, err := d.Secret(r.Context())
	if err != nil || secret == "" || !validSignature(secret, body, r.Header.Get("X-Hub-Signature-256")) {
		http.Error(w, "bad signature", http.StatusUnauthorized)
		return
	}
	if r.Header.Get("X-GitHub-Event") != "push" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var ev pushEvent
	if err := json.Unmarshal(body, &ev); err != nil {
		http.Error(w, "unreadable", http.StatusBadRequest)
		return
	}
	branch, ok := strings.CutPrefix(ev.Ref, "refs/heads/")
	if !ok || ev.Deleted || ev.After == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	message := ""
	if ev.HeadCommit != nil {
		message = ev.HeadCommit.Message
	}
	if err := d.pushed(r.Context(), ev.Repository.FullName, branch, ev.After, message); err != nil {
		d.log().Error("webhook push", "repo", ev.Repository.FullName, "branch", branch, "error", err)
		http.Error(w, "failed", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func validSignature(secret string, body []byte, header string) bool {
	got, ok := strings.CutPrefix(header, "sha256=")
	if !ok {
		return false
	}
	sig, err := hex.DecodeString(got)
	if err != nil {
		return false
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hmac.Equal(sig, m.Sum(nil))
}

// pushed records sha as the head of every service following repo's branch,
// and queues a deployment of it for those with auto-deploy on, unless the
// service is paused, already at sha, or the commit asks to skip.
func (d *Deps) pushed(ctx context.Context, repo, branch, sha, message string) error {
	services, err := db.New(d.Store.ReadDB()).ListServicesByRepoBranch(ctx, db.ListServicesByRepoBranchParams{Repo: repo, Branch: branch})
	if err != nil {
		return err
	}
	for _, svc := range services {
		if err := d.consider(ctx, svc, sha, message); err != nil {
			return err
		}
	}
	return nil
}

// consider is one service's answer to a new head. The head is always
// recorded; it deploys only with auto-deploy on and not paused, unless the
// commit asks to skip.
func (d *Deps) consider(ctx context.Context, svc db.Service, sha, message string) error {
	var s service.Settings
	if err := json.Unmarshal(svc.Settings, &s); err != nil {
		return err
	}
	if s.Source.Kind != service.KindRepo || svc.LastHead.String == sha {
		return nil
	}
	now := d.Now()
	if !s.AutoDeploy || svc.AutoDeployPausedAt.Valid || deployments.SkipCI(message) {
		return d.Store.WriteTx(ctx, func(tx *sql.Tx) error {
			return db.New(tx).SetServiceHead(ctx, db.SetServiceHeadParams{LastHead: sql.NullString{String: sha, Valid: true}, UpdatedAt: store.Time{Time: now}, ID: svc.ID})
		})
	}
	if _, err := deployments.Queue(ctx, d.Store, d.Vault, deployments.Request{
		ServiceID: svc.ID, Kind: deployments.KindPush, SHA: sha, Message: message,
	}, now); err != nil {
		return err
	}
	if d.Changed != nil {
		d.Changed()
	}
	return nil
}

// Poll reads the branch head of every service with auto-deploy on, and
// answers it as a push when it moved: the fallback for a webhook GitHub
// couldn't deliver, such as to a Meridian behind a firewall. A paused
// service only records the head, for when auto-deploy is turned back on.
func (d *Deps) Poll(ctx context.Context) error {
	services, err := db.New(d.Store.ReadDB()).ListAutoDeployServices(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, svc := range services {
		var s service.Settings
		if err := json.Unmarshal(svc.Settings, &s); err != nil {
			errs = append(errs, err)
			continue
		}
		repo := githost.Repo{FullName: s.Source.Repo, Branch: s.Source.Branch, InstallationID: s.Source.InstallationID}
		sha, err := d.Git.HeadSHA(ctx, repo)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if sha == "" || sha == svc.LastHead.String {
			continue
		}
		message := ""
		if cs, err := d.Git.Commits(ctx, repo, "", 1); err == nil && len(cs) > 0 && cs[0].SHA == sha {
			message = cs[0].Message
		}
		if err := d.consider(ctx, svc, sha, message); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
