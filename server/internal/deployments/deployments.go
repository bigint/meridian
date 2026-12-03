// Package deployments makes deployments: a service's settings and variables
// as they were when someone pushed, deployed or rolled back.
package deployments

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/events"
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

// Statuses of a deployment.
const (
	StatusQueued    = "queued"
	StatusBuilding  = "building"
	StatusDeploying = "deploying"
	StatusActive    = "active"
	StatusFailed    = "failed"
	StatusCancelled = "cancelled"
	StatusRemoved   = "removed"
)

var (
	// ErrNoVault is the answer when the service has variables but Meridian
	// has no MERIDIAN_SECRETS_KEY to open them.
	ErrNoVault = errors.New("deployments: variables need MERIDIAN_SECRETS_KEY")
	// ErrNoImage is Rollback's answer for a deployment that never built.
	ErrNoImage = errors.New("deployments: no image to roll back to")
	// ErrNothingToApply is Apply's answer when nothing is staged.
	ErrNothingToApply = errors.New("deployments: nothing to apply")
	// ErrNotCancellable is Cancel's answer once a deployment is past building.
	ErrNotCancellable = errors.New("deployments: not cancellable")
	// ErrNotFound: no such deployment or service.
	ErrNotFound = errors.New("not found")
)

// Request is what to deploy.
type Request struct {
	ServiceID int64
	Kind      string
	SHA       string // the commit, for a repo service
	Message   string
	ActorID   int64 // 0: Meridian itself, for a push
}

// Queue snapshots the service's settings and variables into a new
// deployment and cancels the service's other queued ones. A repo service's
// deployment is queued for a builder, and SHA becomes the service's last
// head; an image service's goes straight to deploying, with the settings'
// image.
func Queue(ctx context.Context, st *store.Store, v *vault.Vault, req Request, now time.Time) (db.Deployment, error) {
	var d db.Deployment
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		var err error
		d, err = QueueTx(ctx, db.New(tx), v, req, now)
		return err
	})
	return d, err
}

// QueueTx is Queue inside the caller's write transaction.
func QueueTx(ctx context.Context, q *db.Queries, v *vault.Vault, req Request, now time.Time) (db.Deployment, error) {
	svc, err := q.GetService(ctx, req.ServiceID)
	if errors.Is(err, sql.ErrNoRows) {
		return db.Deployment{}, ErrNotFound
	} else if err != nil {
		return db.Deployment{}, fmt.Errorf("service %d: %w", req.ServiceID, err)
	}
	settings, err := parse(svc.Settings)
	if err != nil {
		return db.Deployment{}, fmt.Errorf("service %d: %w", svc.ID, err)
	}
	nonce, ct, err := snapshotVariables(ctx, q, v, svc.ID)
	if err != nil {
		return db.Deployment{}, err
	}
	image, status := "", StatusQueued
	if settings.Source.Kind == service.KindImage {
		image, status = settings.Source.Image, StatusDeploying
	}
	ts := store.Time{Time: now}
	d, err := q.CreateDeployment(ctx, db.CreateDeploymentParams{
		ServiceID: svc.ID, ActorID: actor(req.ActorID),
		Kind: req.Kind, CommitSha: req.SHA, CommitMessage: firstLine(req.Message), Image: image,
		Settings: svc.Settings, VariablesNonce: nonce, VariablesCiphertext: ct, Status: status, CreatedAt: ts,
	})
	if err != nil {
		return db.Deployment{}, err
	}
	if _, err := q.CancelQueuedDeployments(ctx, db.CancelQueuedDeploymentsParams{
		Now: store.NullTime{Time: ts, Valid: true}, ServiceID: svc.ID, Keep: d.ID,
	}); err != nil {
		return db.Deployment{}, err
	}
	if req.SHA != "" {
		if err := q.SetServiceHead(ctx, db.SetServiceHeadParams{LastHead: sql.NullString{String: req.SHA, Valid: true}, UpdatedAt: ts, ID: svc.ID}); err != nil {
			return db.Deployment{}, err
		}
	}
	summary := "Queued a deployment of " + svc.Name
	if req.SHA != "" {
		summary += " at " + short(req.SHA)
	}
	return d, events.Record(ctx, q, events.Event{
		Action: "deployment.queued", ActorID: req.ActorID, At: now,
		Subject: &events.Subject{Type: "Service", ID: svc.ID},
		Details: store.Details{"summary": summary, "deployment_id": d.ID, "kind": req.Kind},
	})
}

// snapshotVariables seals the service's variables, as they are now, for a
// deployment. Without a vault, a service with no variables has none.
func snapshotVariables(ctx context.Context, q *db.Queries, v *vault.Vault, serviceID int64) (nonce, ct []byte, err error) {
	vars, err := Variables(ctx, q, v, serviceID)
	if err != nil {
		return nil, nil, err
	}
	if v == nil {
		return nil, nil, nil
	}
	return service.Seal(v, serviceID, vars)
}

// Variables opens a service's stored variables.
func Variables(ctx context.Context, q *db.Queries, v *vault.Vault, serviceID int64) (map[string]string, error) {
	rows, err := q.ListVariables(ctx, serviceID)
	if err != nil {
		return nil, err
	}
	vars := map[string]string{}
	if len(rows) > 0 && v == nil {
		return nil, ErrNoVault
	}
	for _, r := range rows {
		if vars[r.Name], err = service.OpenVariable(v, serviceID, r.Name, r.Nonce, r.Ciphertext); err != nil {
			return nil, fmt.Errorf("service %d: variable %s: %w", serviceID, r.Name, err)
		}
	}
	return vars, nil
}

// SetVariables replaces a service's variables inside the caller's write
// transaction, without marking them changed.
func SetVariables(ctx context.Context, q *db.Queries, v *vault.Vault, serviceID int64, vars map[string]string, now time.Time) error {
	if len(vars) > 0 && v == nil {
		return ErrNoVault
	}
	if err := q.DeleteVariables(ctx, serviceID); err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		nonce, ct, err := service.SealVariable(v, serviceID, name, vars[name])
		if err != nil {
			return err
		}
		if err := q.InsertVariable(ctx, db.InsertVariableParams{ServiceID: serviceID, Name: name, Nonce: nonce, Ciphertext: ct, UpdatedAt: store.Time{Time: now}}); err != nil {
			return err
		}
	}
	return nil
}

// Rollback deploys an earlier deployment's image, settings and variables
// again. They become the service's own, its draft is dropped, its queued
// and building deployments are cancelled, and auto-deploy is paused so the
// next push doesn't undo it.
func Rollback(ctx context.Context, st *store.Store, v *vault.Vault, deploymentID, actorID int64, now time.Time) (db.Deployment, error) {
	var out db.Deployment
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		old, err := q.GetDeployment(ctx, deploymentID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if old.Image == "" {
			return ErrNoImage
		}
		svc, err := q.GetService(ctx, old.ServiceID)
		if err != nil {
			return err
		}
		vars := map[string]string{}
		if old.VariablesCiphertext != nil {
			if v == nil {
				return ErrNoVault
			}
			if vars, err = service.Open(v, svc.ID, old.VariablesNonce, old.VariablesCiphertext); err != nil {
				return err
			}
		}
		ts := store.Time{Time: now}
		if err := q.SetServiceSettings(ctx, db.SetServiceSettingsParams{Settings: old.Settings, UpdatedAt: ts, ID: svc.ID}); err != nil {
			return err
		}
		if err := SetVariables(ctx, q, v, svc.ID, vars, now); err != nil {
			return err
		}
		if err := q.PauseAutoDeploy(ctx, db.PauseAutoDeployParams{AutoDeployPausedAt: store.NullTime{Time: ts, Valid: true}, UpdatedAt: ts, ID: svc.ID}); err != nil {
			return err
		}
		// A build in progress is code being rolled back from: it stops.
		if _, err := q.CancelPendingDeployments(ctx, db.CancelPendingDeploymentsParams{Now: store.NullTime{Time: ts, Valid: true}, ServiceID: svc.ID}); err != nil {
			return err
		}
		out, err = q.CreateDeployment(ctx, db.CreateDeploymentParams{
			ServiceID: svc.ID, ActorID: actor(actorID), Kind: KindRollback,
			CommitSha: old.CommitSha, CommitMessage: old.CommitMessage, Image: old.Image,
			Settings: old.Settings, VariablesNonce: old.VariablesNonce, VariablesCiphertext: old.VariablesCiphertext,
			Status: StatusDeploying, CreatedAt: ts,
		})
		if err != nil {
			return err
		}
		return events.Record(ctx, q, events.Event{
			Action: "deployment.rolled_back", ActorID: actorID, At: now,
			Subject: &events.Subject{Type: "Service", ID: svc.ID},
			Details: store.Details{"summary": fmt.Sprintf("Rolled %s back to deployment %d; auto-deploy is paused", svc.Name, old.ID), "deployment_id": out.ID, "from": old.ID},
		})
	})
	return out, err
}

// Head is a branch's newest commit, as GitHub has it now.
type Head struct {
	SHA, Message string
}

// staged is what applying a service's staged changes would do.
type staged struct {
	old, next service.Settings
	build     bool // a repo service builds a branch head
}

// stage reads what applying svc's staged changes would do: ErrNothingToApply
// when nothing is staged.
func stage(ctx context.Context, q *db.Queries, svc db.GetServiceRow) (staged, error) {
	pending, err := PendingVariables(ctx, q, svc)
	if err != nil {
		return staged{}, err
	}
	if svc.Draft == nil && !pending {
		return staged{}, ErrNothingToApply
	}
	var out staged
	if out.old, err = parse(svc.Settings); err != nil {
		return staged{}, err
	}
	out.next = out.old
	if svc.Draft != nil {
		if out.next, err = parse(svc.Draft); err != nil {
			return staged{}, err
		}
	}
	active, err := q.ActiveDeployment(ctx, svc.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return staged{}, err
	}
	out.build = out.next.Source.Kind == service.KindRepo && (service.NeedsBuild(out.old, out.next) || active.Image == "")
	return out, nil
}

// BuildSource says whether applying the service's staged changes builds a
// branch head, and from which source, so the caller can read that head from
// GitHub for Apply.
func BuildSource(ctx context.Context, q *db.Queries, serviceID int64) (service.Source, bool, error) {
	svc, err := q.GetService(ctx, serviceID)
	if errors.Is(err, sql.ErrNoRows) {
		return service.Source{}, false, ErrNotFound
	} else if err != nil {
		return service.Source{}, false, err
	}
	st, err := stage(ctx, q, svc)
	if err != nil {
		return service.Source{}, false, err
	}
	return st.next.Source, st.build, nil
}

// Apply promotes the service's staged settings. When they need a new image
// it queues a build of head, which becomes the service's last head, or of
// the last head when head is nil. Otherwise, variables included, it deploys
// the active image again with the new settings, since a build never sees
// the variables.
func Apply(ctx context.Context, st *store.Store, v *vault.Vault, serviceID, actorID int64, head *Head, now time.Time) (db.Deployment, error) {
	var out db.Deployment
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		svc, err := q.GetService(ctx, serviceID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		plan, err := stage(ctx, q, svc)
		if err != nil {
			return err
		}
		if svc.Draft != nil {
			if err := q.SetServiceSettings(ctx, db.SetServiceSettingsParams{Settings: svc.Draft, UpdatedAt: store.Time{Time: now}, ID: svc.ID}); err != nil {
				return err
			}
			svc.Settings, svc.Draft = svc.Draft, nil
		}
		out, err = redeployTx(ctx, q, v, svc, actorID, plan.build, head, now)
		return err
	})
	return out, err
}

// Redeploy deploys the service again as it is set now: the active image
// with the current settings and variables, or a build of the last head when
// a repo service has no image yet.
func Redeploy(ctx context.Context, st *store.Store, v *vault.Vault, serviceID, actorID int64, now time.Time) (db.Deployment, error) {
	var out db.Deployment
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		svc, err := q.GetService(ctx, serviceID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		out, err = redeployTx(ctx, q, v, svc, actorID, false, nil, now)
		return err
	})
	return out, err
}

// redeployTx deploys svc's settings as stored. A repo service builds head,
// or its last head when head is nil, when build says so or it has no active
// image; an image service always takes its settings' image.
func redeployTx(ctx context.Context, q *db.Queries, v *vault.Vault, svc db.GetServiceRow, actorID int64, build bool, head *Head, now time.Time) (db.Deployment, error) {
	settings, err := parse(svc.Settings)
	if err != nil {
		return db.Deployment{}, err
	}
	active, err := q.ActiveDeployment(ctx, svc.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return db.Deployment{}, err
	}
	if settings.Source.Kind != service.KindRepo || build || active.Image == "" {
		sha, message := svc.LastHead.String, ""
		if active.CommitSha == sha {
			message = active.CommitMessage
		}
		if head != nil && settings.Source.Kind == service.KindRepo {
			sha, message = head.SHA, head.Message
		}
		return QueueTx(ctx, q, v, Request{ServiceID: svc.ID, Kind: KindManual, SHA: sha, Message: message, ActorID: actorID}, now)
	}
	nonce, ct, err := snapshotVariables(ctx, q, v, svc.ID)
	if err != nil {
		return db.Deployment{}, err
	}
	ts := store.Time{Time: now}
	if _, err := q.CancelQueuedDeployments(ctx, db.CancelQueuedDeploymentsParams{Now: store.NullTime{Time: ts, Valid: true}, ServiceID: svc.ID, Keep: 0}); err != nil {
		return db.Deployment{}, err
	}
	d, err := q.CreateDeployment(ctx, db.CreateDeploymentParams{
		ServiceID: svc.ID, ActorID: actor(actorID), Kind: KindRedeploy,
		CommitSha: active.CommitSha, CommitMessage: active.CommitMessage, Image: active.Image,
		Settings: svc.Settings, VariablesNonce: nonce, VariablesCiphertext: ct, Status: StatusDeploying, CreatedAt: ts,
	})
	if err != nil {
		return db.Deployment{}, err
	}
	return d, events.Record(ctx, q, events.Event{
		Action: "deployment.queued", ActorID: actorID, At: now,
		Subject: &events.Subject{Type: "Service", ID: svc.ID},
		Details: store.Details{"summary": "Redeployed " + svc.Name, "deployment_id": d.ID, "kind": KindRedeploy},
	})
}

// Cancel stops a queued or building deployment. A builder sees it at its
// next log write.
func Cancel(ctx context.Context, st *store.Store, deploymentID int64, now time.Time) (db.Deployment, error) {
	var out db.Deployment
	err := st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		d, err := q.GetDeployment(ctx, deploymentID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if d.Status != StatusQueued && d.Status != StatusBuilding {
			return ErrNotCancellable
		}
		if err := q.SetDeploymentStatus(ctx, db.SetDeploymentStatusParams{Status: StatusCancelled, FinishedAt: store.NullTime{Time: store.Time{Time: now}, Valid: true}, ID: d.ID}); err != nil {
			return err
		}
		d.Status = StatusCancelled
		out = d
		return nil
	})
	return out, err
}

// PendingVariables says whether the service's variables changed since its
// newest deployment.
func PendingVariables(ctx context.Context, q *db.Queries, svc db.GetServiceRow) (bool, error) {
	if !svc.VariablesChangedAt.Valid {
		return false, nil
	}
	newest, err := newestCreated(ctx, q, svc.ID)
	if err != nil {
		return false, err
	}
	return newest.IsZero() || svc.VariablesChangedAt.Time.After(newest), nil
}

func newestCreated(ctx context.Context, q *db.Queries, serviceID int64) (time.Time, error) {
	d, err := q.NewestDeployment(ctx, serviceID)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	} else if err != nil {
		return time.Time{}, err
	}
	return d.CreatedAt.Time, nil
}

func parse(raw []byte) (service.Settings, error) {
	var s service.Settings
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("settings: %w", err)
	}
	return s, nil
}

func actor(id int64) sql.NullInt64 { return sql.NullInt64{Int64: id, Valid: id != 0} }

// SkipCI says whether a commit message asks not to deploy.
func SkipCI(message string) bool {
	m := strings.ToLower(message)
	return strings.Contains(m, "[skip ci]") || strings.Contains(m, "[ci skip]") || strings.Contains(m, "[skip deploy]")
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return strings.TrimSpace(s)
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
