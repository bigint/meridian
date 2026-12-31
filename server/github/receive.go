package github

// Outside `/api`, so any host may reach it: each delivery is checked against the webhook secret.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

// maxDelivery is far above any push or installation event GitHub sends.
const maxDelivery = 5 << 20

// noCommit is GitHub's head for a deleted branch.
const noCommit = "0000000000000000000000000000000000000000"

// Handler takes GitHub's webhooks and acts on pushes.
type Handler struct {
	Store *store.Store
	Live  *hub.Hub
	Vault *vault.Vault
	Git   Host
	World *world.Worlds
	// kept wakes answerPushes.
	kept chan struct{}
}

// Host is what Meridian asks of GitHub: a *githost.GitHub.
type Host interface {
	App() (githost.AppKey, bool)
	SetApp(app *githost.AppKey)
	ForgetInstallations()
	Head(ctx context.Context, repo string, branch string) (githost.Commit, error)
	ChangedFiles(ctx context.Context, repo string, base string, head string) ([]string, error)
	Deliveries(ctx context.Context, since time.Time) ([]githost.Delivery, error)
	Redeliver(ctx context.Context, deliveryID int64) error
}

func New(st *store.Store, live *hub.Hub, v *vault.Vault, git Host, worlds *world.Worlds) *Handler {
	return &Handler{Store: st, Live: live, Vault: v, Git: git, World: worlds, kept: make(chan struct{}, 1)}
}

func (s *Handler) Routes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "POST " + webhookPath, Handler: s.handleReceive},
	}
}

// pushEvent is the part of GitHub's push event Meridian reads.
type pushEvent struct {
	Ref        string      `json:"ref"`
	Before     string      `json:"before"`
	After      string      `json:"after"`
	Repository repository  `json:"repository"`
	HeadCommit *headCommit `json:"head_commit"`
}

type repository struct {
	FullName string `json:"full_name"`
}

type headCommit struct {
	Message string `json:"message"`
}

// handleReceive checks the App and the signature header before the body is read.
func (s *Handler) handleReceive(w http.ResponseWriter, r *http.Request) error {
	secret := webhookSecret(r.Context(), s.Store, s.Vault)
	if secret == "" {
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
	given, ok := signature(r.Header)
	if !ok {
		slog.Warn("a GitHub delivery wasn't signed")
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	body, err := httpapi.ReadBody(r, maxDelivery)
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return nil
	}
	if !signed(secret, given, body) {
		slog.Warn("a GitHub delivery wasn't signed with the App's webhook secret")
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	event := r.Header.Get("X-GitHub-Event")
	switch event {
	case "push":
		var parsed pushEvent
		err := json.Unmarshal(body, &parsed)
		if err != nil || parsed.Ref == "" || parsed.Repository.FullName == "" {
			w.WriteHeader(http.StatusBadRequest)
			return nil
		}
		branch, ok := strings.CutPrefix(parsed.Ref, "refs/heads/")
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		if parsed.After == "" || parsed.After == noCommit {
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		push := push{
			Repo:   parsed.Repository.FullName,
			Branch: branch,
			Before: parsed.Before,
			After:  parsed.After,
		}
		if parsed.HeadCommit != nil {
			push.Message = parsed.HeadCommit.Message
		}
		slog.Info("GitHub sent a push", "repo", push.Repo, "branch", push.Branch, "sha", push.After)
		// GitHub waits ten seconds, so the push is kept here and answered past this request. One
		// that can't be kept is refused, and GitHub is asked to send it again.
		if err := s.keep(r.Context(), push); err != nil {
			slog.Error("keep a push", "error", err.Error())
			w.WriteHeader(http.StatusInternalServerError)
			return nil
		}
		w.WriteHeader(http.StatusAccepted)
	case "installation", "installation_repositories":
		s.Git.ForgetInstallations()
		s.Live.Changed([]hub.Topic{hub.TopicSettings})
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
	return nil
}

// signature is the HMAC-SHA256 in the X-Hub-Signature-256 header, false when there is none.
func signature(headers http.Header) ([]byte, bool) {
	value, ok := strings.CutPrefix(headers.Get("X-Hub-Signature-256"), "sha256=")
	if !ok {
		return nil, false
	}
	given, err := hex.DecodeString(value)
	if err != nil {
		return nil, false
	}
	return given, true
}

// signed checks the HMAC-SHA256 of the body in constant time.
func signed(secret string, given []byte, body []byte) bool {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(mac.Sum(nil), given)
}
