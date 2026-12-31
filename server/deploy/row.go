package deploy

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

type Deployment struct {
	ID             uuid.UUID
	ServiceID      uuid.UUID
	CommitSHA      *string
	CommitMessage  *string
	Image          *string
	Settings       service.Settings
	Variables      []byte
	Status         Status
	Error          *string
	BuildLogCut    bool
	BuilderID      *uuid.UUID
	HeardAt        *time.Time
	ImageRemovedAt *time.Time
	// The nodes it runs on, in id order; nil for none.
	Nodes []uuid.UUID
	// The user picked them for it, or for one it replaced: they aren't the service's own yet.
	Picked bool
}

const columns = `id, service_id, commit_sha, commit_message, image, settings, variables, status, error,
         build_log_cut, builder_id, heard_at, image_removed_at, nodes, picked`

func scan(row pgx.Row) (Deployment, error) {
	var d Deployment
	err := row.Scan(&d.ID, &d.ServiceID, &d.CommitSHA, &d.CommitMessage, &d.Image, &d.Settings,
		&d.Variables, &d.Status, &d.Error, &d.BuildLogCut, &d.BuilderID, &d.HeardAt,
		&d.ImageRemovedAt, &d.Nodes, &d.Picked)
	return d, err
}

// one reads one deployment, nil when there is none.
func one(row pgx.Row) (*Deployment, error) {
	d, err := scan(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &d, nil
}

// Get is the deployment with this id, nil when there is none.
func Get(ctx context.Context, db store.DB, id uuid.UUID) (*Deployment, error) {
	return one(db.QueryRow(ctx,
		"SELECT "+columns+" FROM deployments WHERE id = $1", id))
}

func WithIDs(ctx context.Context, db store.DB, ids []uuid.UUID) ([]Deployment, error) {
	rows, err := db.Query(ctx,
		"SELECT "+columns+" FROM deployments WHERE id = ANY($1)", ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Deployment, error) {
		return scan(row)
	})
}

// WithBuildLog is a deployment and its build log, nil when there is none.
func WithBuildLog(ctx context.Context, db store.DB, id uuid.UUID) (*Deployment, string, error) {
	d, err := Get(ctx, db, id)
	if err != nil || d == nil {
		return nil, "", err
	}
	log, err := text(ctx, db, id, d.BuildLogCut)
	if err != nil {
		return nil, "", err
	}
	return d, log, nil
}

// Active is the service's live deployment, nil when there is none.
func Active(ctx context.Context, db store.DB, serviceID uuid.UUID) (*Deployment, error) {
	return one(db.QueryRow(ctx,
		"SELECT "+columns+` FROM deployments WHERE service_id = $1 AND status = 'active'
              ORDER BY id DESC LIMIT 1`, serviceID))
}

// current is the deployment going out, else the live one; nil when there is neither.
func current(ctx context.Context, db store.DB, serviceID uuid.UUID) (*Deployment, error) {
	return one(db.QueryRow(ctx,
		"SELECT "+columns+` FROM deployments WHERE service_id = $1 AND status IN ('deploying', 'active')
              ORDER BY CASE status WHEN 'deploying' THEN 0 ELSE 1 END, id DESC LIMIT 1`, serviceID))
}

// coming is the newest deployment on its way made after after, nil when there is none.
func coming(ctx context.Context, db store.DB, serviceID uuid.UUID, after *uuid.UUID) (*Deployment, error) {
	return one(db.QueryRow(ctx,
		"SELECT "+columns+` FROM deployments WHERE service_id = $1 AND ($2::uuid IS NULL OR id > $2)
              AND status IN ('queued', 'building', 'deploying')
              ORDER BY id DESC LIMIT 1`, serviceID, after))
}

// OldestQueued is not one of running: a build put back in the queue while its builder
// still runs it isn't handed to it twice. Nil when none waits.
func OldestQueued(ctx context.Context, db store.DB, running []uuid.UUID) (*Deployment, error) {
	if running == nil {
		running = []uuid.UUID{}
	}
	return one(db.QueryRow(ctx,
		"SELECT "+columns+` FROM deployments WHERE status = 'queued' AND NOT (id = ANY($1))
           ORDER BY created_at, id LIMIT 1`, running))
}

// sealedAt is when a deployment was made, and the variables it sealed.
type sealedAt struct {
	Made   time.Time
	Sealed []byte
}

// newestSnapshot is the service's newest deployment's variables, nil when it has none.
func newestSnapshot(ctx context.Context, db store.DB, serviceID uuid.UUID) (*sealedAt, error) {
	var s sealedAt
	err := db.QueryRow(ctx,
		`SELECT created_at, variables
           FROM deployments WHERE service_id = $1 ORDER BY id DESC LIMIT 1`, serviceID).
		Scan(&s.Made, &s.Sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// newDeployment is a deployment row to insert.
type newDeployment struct {
	ServiceID     uuid.UUID
	ActorID       *uuid.UUID
	Kind          Kind
	CommitSHA     *string
	CommitMessage *string
	Image         *string
	Settings      service.Settings
	Variables     []byte
	Status        Status
	CreatedAt     time.Time
	// The pick it takes over from the one it replaces; nil runs it on the service's own nodes.
	Picked []uuid.UUID
}

func create(ctx context.Context, db store.DB, n newDeployment) (Deployment, error) {
	return scan(db.QueryRow(ctx,
		`INSERT INTO deployments (service_id, actor_id, kind, commit_sha, commit_message, image,
           settings, variables, status, created_at, nodes, picked)
         VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10,
           COALESCE($11::uuid[], CASE WHEN $9::text = 'deploying' THEN (SELECT array_agg(server_id ORDER BY server_id)
             FROM service_nodes WHERE service_id = $1) END), $11::uuid[] IS NOT NULL)
         RETURNING `+columns,
		n.ServiceID, n.ActorID, string(n.Kind), n.CommitSHA, n.CommitMessage, n.Image,
		n.Settings, n.Variables, string(n.Status), n.CreatedAt, n.Picked))
}

// setPicked runs the deployment on the nodes the user picked for it.
func setPicked(ctx context.Context, db store.DB, d *Deployment, nodes []uuid.UUID) error {
	_, err := db.Exec(ctx, "UPDATE deployments SET nodes = $1, picked = TRUE WHERE id = $2", nodes, d.ID)
	if err != nil {
		return err
	}
	d.Nodes, d.Picked = nodes, true
	return nil
}

// takenOver is the pick a new deployment takes over from the one it replaces. None once the user
// has staged another: that one waits for its own deploy.
func takenOver(ctx context.Context, db store.DB, svc *service.Service) ([]uuid.UUID, error) {
	if svc.DraftNodes != nil {
		return nil, nil
	}
	return pickLeft(ctx, db, svc)
}

// SetTo is the nodes the service is set to run on, in id order, whatever is staged: the pick of
// its newest deployment if that hasn't gone live, else the ones it runs on.
func SetTo(ctx context.Context, db store.DB, svc *service.Service) ([]uuid.UUID, error) {
	nodes, err := pickLeft(ctx, db, svc)
	if err != nil || nodes != nil {
		return nodes, err
	}
	return placement.Named(ctx, db, svc.ID)
}

// pickLeft is the nodes picked for the service's newest deployment, if that hasn't gone live: the
// move is still to come. Nil when there are none.
func pickLeft(ctx context.Context, db store.DB, svc *service.Service) ([]uuid.UUID, error) {
	var nodes []uuid.UUID
	err := db.QueryRow(ctx,
		`SELECT (SELECT array_agg(s.id ORDER BY s.id) FROM servers s
             WHERE s.id = ANY(d.nodes) AND s.deleted_at IS NULL AND s.node_index IS NOT NULL)
           FROM (SELECT nodes, picked, status FROM deployments
             WHERE service_id = $1 ORDER BY id DESC LIMIT 1) d
         WHERE d.picked AND d.status NOT IN ('active', 'removed')`, svc.ID).Scan(&nodes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	// Its volume was attached since: it runs on one node, its own.
	if svc.Settings.HasVolume() && len(nodes) > 1 {
		return nil, nil
	}
	return nodes, nil
}

func cancelQueued(ctx context.Context, db store.DB, serviceID uuid.UUID, keep *uuid.UUID, now time.Time) error {
	_, err := db.Exec(ctx,
		`UPDATE deployments SET status = 'cancelled', finished_at = $1
         WHERE service_id = $2 AND status = 'queued' AND id IS DISTINCT FROM $3`,
		now, serviceID, keep)
	return err
}

func CancelOlderDeploying(ctx context.Context, db store.DB, serviceID uuid.UUID, newer uuid.UUID, now time.Time) error {
	_, err := db.Exec(ctx,
		`UPDATE deployments SET status = 'cancelled', finished_at = $1
         WHERE service_id = $2 AND status = 'deploying' AND id < $3`,
		now, serviceID, newer)
	return err
}

// cancelUnbuilt cancels a deployment still queued or building; false when it is neither.
func cancelUnbuilt(ctx context.Context, db store.DB, id uuid.UUID, now time.Time) (bool, error) {
	done, err := db.Exec(ctx,
		`UPDATE deployments SET status = 'cancelled', error = NULL, finished_at = $1
         WHERE id = $2 AND status IN ('queued', 'building')`,
		now, id)
	if err != nil {
		return false, err
	}
	return done.RowsAffected() > 0, nil
}

// SetStatus sets a deployment's status and error, and marks it finished at now.
func SetStatus(ctx context.Context, db store.DB, id uuid.UUID, status Status, errText *string, now time.Time) error {
	_, err := db.Exec(ctx,
		"UPDATE deployments SET status = $1, error = $2, finished_at = $3 WHERE id = $4",
		string(status), errText, now, id)
	return err
}
