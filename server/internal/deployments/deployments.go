// Package deployments makes deployments: a service's settings and variables
// as they were when someone pushed, deployed or rolled back.
package deployments

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// Kinds of deployment.
const (
	KindPush     = "push"
	KindManual   = "manual"
	KindRollback = "rollback"
	KindRedeploy = "redeploy"
)

// ErrNoVault is Queue's answer when the service has variables but Meridian
// has no MERIDIAN_SECRETS_KEY to open them.
var ErrNoVault = errors.New("deployments: variables need MERIDIAN_SECRETS_KEY")

// Request is what to deploy.
type Request struct {
	ServiceID int64
	Kind      string
	SHA       string // the commit, for a repo service
	Message   string
	ActorID   int64 // 0: Meridian itself, for a push
}

// Queue snapshots the service's settings and variables into a new queued
// deployment, cancels the service's other queued ones, and records SHA as the
// service's last head. It returns the deployment's id.
func Queue(ctx context.Context, st *store.Store, v *vault.Vault, req Request, now time.Time) (int64, error) {
	var id int64
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		id, err = queueTx(ctx, db.New(tx), v, req, now)
		return err
	})
	return id, err
}

func queueTx(ctx context.Context, q *db.Queries, v *vault.Vault, req Request, now time.Time) (int64, error) {
	svc, err := q.GetService(ctx, req.ServiceID)
	if err != nil {
		return 0, fmt.Errorf("service %d: %w", req.ServiceID, err)
	}
	var settings service.Settings
	if err := json.Unmarshal(svc.Settings, &settings); err != nil {
		return 0, fmt.Errorf("service %d: settings: %w", svc.ID, err)
	}
	rows, err := q.ListVariables(ctx, svc.ID)
	if err != nil {
		return 0, err
	}
	var nonce, ct []byte
	if len(rows) > 0 || v != nil {
		if v == nil {
			return 0, ErrNoVault
		}
		vars := map[string]string{}
		for _, r := range rows {
			if vars[r.Name], err = service.OpenVariable(v, svc.ID, r.Name, r.Nonce, r.Ciphertext); err != nil {
				return 0, fmt.Errorf("service %d: variable %s: %w", svc.ID, r.Name, err)
			}
		}
		if nonce, ct, err = service.Seal(v, svc.ID, vars); err != nil {
			return 0, err
		}
	}
	image := ""
	if settings.Source.Kind == service.KindImage {
		image = settings.Source.Image
	}
	ts := store.Time{Time: now}
	d, err := q.CreateDeployment(ctx, db.CreateDeploymentParams{
		ServiceID: svc.ID, ActorID: sql.NullInt64{Int64: req.ActorID, Valid: req.ActorID != 0},
		Kind: req.Kind, CommitSha: req.SHA, CommitMessage: firstLine(req.Message), Image: image,
		Settings: svc.Settings, VariablesNonce: nonce, VariablesCiphertext: ct, Status: "queued", CreatedAt: ts,
	})
	if err != nil {
		return 0, err
	}
	if _, err := q.CancelQueuedDeployments(ctx, db.CancelQueuedDeploymentsParams{
		Now: store.NullTime{Time: ts, Valid: true}, ServiceID: svc.ID, Keep: d.ID,
	}); err != nil {
		return 0, err
	}
	if req.SHA != "" {
		if err := q.SetServiceHead(ctx, db.SetServiceHeadParams{LastHead: sql.NullString{String: req.SHA, Valid: true}, UpdatedAt: ts, ID: svc.ID}); err != nil {
			return 0, err
		}
	}
	return d.ID, nil
}

// SkipCI says whether a commit message asks not to deploy.
func SkipCI(message string) bool {
	m := strings.ToLower(message)
	return strings.Contains(m, "[skip ci]") || strings.Contains(m, "[ci skip]") || strings.Contains(m, "[skip deploy]")
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return strings.TrimSpace(s)
}
