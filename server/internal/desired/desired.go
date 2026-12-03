// Package desired is what a node should run: a unit for each service placed
// on it, from the service's current deployment, and the keys it should
// remove. It also takes the node's reports of how its units went.
package desired

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/cloudflare"
	"github.com/bigint/meridian/server/internal/deployments"
	"github.com/bigint/meridian/server/internal/join"
	"github.com/bigint/meridian/server/internal/service"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// MaxErrorBytes is the most of a unit's error Meridian keeps.
const MaxErrorBytes = 4 << 10

// maxReportBytes is the largest report read.
const maxReportBytes = 1 << 20

// Key is a service's unit key: replica 0 is the only one in this milestone.
func Key(serviceID int64) string { return fmt.Sprintf("svc-%d-0", serviceID) }

// For is server id's desired state: its mesh, its tunnel, a unit for each
// service placed on it with a deploying or active deployment, and the keys
// of units it reported that are no longer placed there. A deleted server has no mesh,
// but is still told what to remove.
func For(ctx context.Context, st *store.Store, v *vault.Vault, serverID int64) (nodeapi.Desired, error) {
	d := nodeapi.Desired{Units: []nodeapi.Unit{}, Remove: []string{}}
	m, err := join.Mesh(ctx, st, serverID)
	if err != nil && !errors.Is(err, join.ErrNotFound) {
		return d, err
	}
	d.Mesh = m
	q := db.New(st.ReadDB())
	if d.Tunnel, err = tunnel(ctx, q, v, serverID); err != nil {
		return d, err
	}
	services, err := q.ListServicesOnServer(ctx, sql.NullInt64{Int64: serverID, Valid: true})
	if err != nil {
		return d, err
	}
	placed := map[string]bool{}
	for _, s := range services {
		u, ok, err := unit(ctx, q, v, s.ID)
		if err != nil {
			return d, err
		}
		if ok {
			placed[u.Key] = true
			d.Units = append(d.Units, u)
		}
	}
	reports, err := q.ListUnitReportsForServer(ctx, serverID)
	if err != nil {
		return d, err
	}
	for _, r := range reports {
		if !placed[r.UnitKey] && r.Status != "removed" {
			d.Remove = append(d.Remove, r.UnitKey)
		}
	}
	return d, nil
}

// tunnel is the server's Cloudflare Tunnel, or nil while it has none made.
// A deleted server has none: its row goes with the next reconcile.
func tunnel(ctx context.Context, q *db.Queries, v *vault.Vault, serverID int64) (*nodeapi.Tunnel, error) {
	t, err := q.GetTunnelOfServer(ctx, serverID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (!t.TunnelID.Valid || t.TokenCiphertext == nil)) || v == nil {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	srv, err := q.GetServer(ctx, serverID)
	if err != nil || srv.DeletedAt.Valid {
		return nil, err
	}
	token, err := v.OpenFor(cloudflare.TokenPurpose(t.ID), t.TokenNonce, t.TokenCiphertext)
	if err != nil {
		return nil, fmt.Errorf("tunnel %d: token: %w", t.ID, err)
	}
	return &nodeapi.Tunnel{Token: token}, nil
}

// unit is a service's unit from its current deployment; ok is false while
// it has no image to run.
func unit(ctx context.Context, q *db.Queries, v *vault.Vault, serviceID int64) (nodeapi.Unit, bool, error) {
	svc, err := q.GetService(ctx, serviceID)
	if err != nil {
		return nodeapi.Unit{}, false, err
	}
	dep, err := q.CurrentDeployment(ctx, svc.ID)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && dep.Image == "") {
		return nodeapi.Unit{}, false, nil
	} else if err != nil {
		return nodeapi.Unit{}, false, err
	}
	var s service.Settings
	if err := json.Unmarshal(dep.Settings, &s); err != nil {
		return nodeapi.Unit{}, false, fmt.Errorf("deployment %d: settings: %w", dep.ID, err)
	}
	vars := map[string]string{}
	if dep.VariablesCiphertext != nil {
		if v == nil {
			return nodeapi.Unit{}, false, fmt.Errorf("deployment %d: its variables need MERIDIAN_SECRETS_KEY", dep.ID)
		}
		if vars, err = service.Open(v, svc.ID, dep.VariablesNonce, dep.VariablesCiphertext); err != nil {
			return nodeapi.Unit{}, false, fmt.Errorf("deployment %d: variables: %w", dep.ID, err)
		}
	}
	u := nodeapi.Unit{
		Key: Key(svc.ID), Service: svc.ID, Deployment: dep.ID, Image: dep.Image,
		Env:  service.Env(s, vars, service.Names{Service: svc.Name, Project: svc.ProjectName, PublicDomain: svc.Domain.String}),
		Port: s.Port, Domains: []string{}, HealthPath: s.HealthPath,
		Restart: nodeapi.Restart{Policy: s.Restart.Policy, MaxRetries: s.Restart.MaxRetries},
	}
	if s.StartCommand != "" {
		u.Command = []string{"sh", "-c", s.StartCommand}
	}
	if svc.Domain.Valid && svc.Domain.String != "" {
		u.Domains = append(u.Domains, svc.Domain.String)
	}
	u.Fingerprint = nodeapi.Fingerprint(u)
	return u, true, nil
}

// Record keeps what server id reported about its units, and moves their
// deployments on: succeeded makes a deploying deployment active and removes
// the service's earlier ones, or is itself removed under a newer active
// one; failed fails it, and the previous active
// deployment keeps serving. It says whether a deployment moved.
func Record(ctx context.Context, st *store.Store, serverID int64, rep nodeapi.Report, now time.Time) (bool, error) {
	moved := false
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		at := store.NullTime{Time: store.Time{Time: now}, Valid: true}
		for _, u := range rep.Units {
			if u.Key == "" {
				continue
			}
			errText := sql.NullString{String: truncate(u.Error, MaxErrorBytes), Valid: u.Error != ""}
			if err := q.UpsertUnitReport(ctx, db.UpsertUnitReportParams{
				ServerID: serverID, UnitKey: u.Key, DeploymentID: u.Deployment, Fingerprint: u.Fingerprint,
				Status: u.Status, Error: errText,
			}); err != nil {
				return err
			}
			if u.Status != "succeeded" && u.Status != "failed" {
				continue
			}
			dep, err := q.GetDeployment(ctx, u.Deployment)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			} else if err != nil {
				return err
			}
			// Only the node the service is placed on settles its deployment.
			svc, err := q.GetService(ctx, dep.ServiceID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			} else if err != nil {
				return err
			}
			if dep.Status != deployments.StatusDeploying || svc.ServerID.Int64 != serverID || u.Key != Key(svc.ID) {
				continue
			}
			newer := int64(0)
			if u.Status == "succeeded" {
				// A newer active deployment wins: one service, one active.
				if newer, err = q.CountNewerActive(ctx, db.CountNewerActiveParams{ServiceID: svc.ID, ID: dep.ID}); err != nil {
					return err
				}
			}
			if newer > 0 {
				if err := q.SetDeploymentStatus(ctx, db.SetDeploymentStatusParams{Status: deployments.StatusRemoved, FinishedAt: at, ID: dep.ID}); err != nil {
					return err
				}
			} else if u.Status == "succeeded" {
				if err := q.ActivateDeployment(ctx, db.ActivateDeploymentParams{FinishedAt: at, ID: dep.ID}); err != nil {
					return err
				}
				if err := q.RemoveOtherActive(ctx, db.RemoveOtherActiveParams{Now: at, ServiceID: svc.ID, Keep: dep.ID}); err != nil {
					return err
				}
			} else {
				if err := q.SetDeploymentStatus(ctx, db.SetDeploymentStatusParams{Status: deployments.StatusFailed, Error: errText, FinishedAt: at, ID: dep.ID}); err != nil {
					return err
				}
			}
			moved = true
		}
		return nil
	})
	return moved, err
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// Reports is POST /agent/reports, with the node's agent token.
type Reports struct {
	Store *store.Store
	Now   func() time.Time
	Log   *slog.Logger
	// Changed tells open pages something moved; may be nil.
	Changed func()
}

func (h *Reports) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	srv, ok, err := join.ServerFor(r, h.Store)
	if err != nil {
		h.fail(w, "reports: token check failed", err)
		return
	}
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var rep nodeapi.Report
	if err := json.NewDecoder(io.LimitReader(r.Body, maxReportBytes)).Decode(&rep); err != nil {
		http.Error(w, "The report couldn't be read.", http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	if h.Now != nil {
		now = h.Now().UTC()
	}
	moved, err := Record(r.Context(), h.Store, srv.ID, rep, now)
	if err != nil {
		h.fail(w, "reports: record", err)
		return
	}
	if moved && h.Changed != nil {
		h.Changed()
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Reports) fail(w http.ResponseWriter, what string, err error) {
	if h.Log != nil {
		h.Log.Error(what, "error", err)
	}
	http.Error(w, "Something went wrong.", http.StatusInternalServerError)
}
