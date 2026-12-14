package service

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/store"
)

// Service is a service row, with its project's name.
type Service struct {
	ID          uuid.UUID
	ProjectID   uuid.UUID
	ProjectName string
	Name        string
	Settings    Settings
	Draft       *Settings
	// Nil is no change.
	DraftNodes []uuid.UUID
	// For an image service, its image pinned to the digest last seen.
	LastHead *string
	// Set while a rollback holds pushes back.
	AutoDeployPausedAt *time.Time
	VariablesChangedAt *time.Time
}

const columns = `services.id, project_id, projects.name AS project_name, services.name, settings, draft,
         draft_nodes, last_head, auto_deploy_paused_at, variables_changed_at`

func scan(row pgx.Row) (Service, error) {
	var s Service
	err := row.Scan(&s.ID, &s.ProjectID, &s.ProjectName, &s.Name, &s.Settings, &s.Draft,
		&s.DraftNodes, &s.LastHead, &s.AutoDeployPausedAt, &s.VariablesChangedAt)
	return s, err
}

func collect(rows pgx.Rows, err error) ([]Service, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Service, error) {
		return scan(row)
	})
}

// Get is the service with this id, nil when there is none.
func Get(ctx context.Context, db store.DB, id uuid.UUID) (*Service, error) {
	s, err := scan(db.QueryRow(ctx, "SELECT "+columns+
		` FROM services JOIN projects ON projects.id = services.project_id
         WHERE services.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// OfProject is a project's services, by name.
func OfProject(ctx context.Context, db store.DB, projectID uuid.UUID) ([]Service, error) {
	return collect(db.Query(ctx, "SELECT "+columns+
		` FROM services JOIN projects ON projects.id = services.project_id
         WHERE project_id = $1 ORDER BY services.name, services.id`, projectID))
}

// AutoDeploying is every service with auto-deploy on.
func AutoDeploying(ctx context.Context, db store.DB) ([]Service, error) {
	return collect(db.Query(ctx, "SELECT "+columns+
		` FROM services JOIN projects ON projects.id = services.project_id
         WHERE settings @> '{"auto_deploy": true}'
         ORDER BY services.id`))
}

// Named is what a node's unit needs of its service.
type Named struct {
	ID        uuid.UUID
	ProjectID uuid.UUID
	Name      string
}

// WithIDs is these services, by id.
func WithIDs(ctx context.Context, db store.DB, ids []uuid.UUID) ([]Named, error) {
	rows, err := db.Query(ctx,
		"SELECT id, project_id, name FROM services WHERE id = ANY($1) ORDER BY id", ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Named, error) {
		var n Named
		err := row.Scan(&n.ID, &n.ProjectID, &n.Name)
		return n, err
	})
}

// Domains: the first is its public one.
func Domains(ctx context.Context, db store.DB, serviceID uuid.UUID) ([]string, error) {
	rows, err := db.Query(ctx,
		"SELECT name FROM service_domains WHERE service_id = $1 ORDER BY id", serviceID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// DomainsOf is by service, each list in Domains' order.
func DomainsOf(ctx context.Context, db store.DB, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	rows, err := db.Query(ctx,
		`SELECT service_id, name FROM service_domains WHERE service_id = ANY($1)
           ORDER BY service_id, id`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID][]string{}
	for rows.Next() {
		var service uuid.UUID
		var name string
		if err := rows.Scan(&service, &name); err != nil {
			return nil, err
		}
		out[service] = append(out[service], name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func SetHead(ctx context.Context, db store.DB, id uuid.UUID, sha string, now time.Time) error {
	_, err := db.Exec(ctx, "UPDATE services SET last_head = $1, updated_at = $2 WHERE id = $3",
		sha, now, id)
	return err
}

func SetSettings(ctx context.Context, db store.DB, id uuid.UUID, settings Settings, now time.Time) error {
	_, err := db.Exec(ctx,
		"UPDATE services SET settings = $1, draft = NULL, updated_at = $2 WHERE id = $3",
		settings, now, id)
	return err
}

func PauseAutoDeploy(ctx context.Context, db store.DB, id uuid.UUID, now time.Time) error {
	_, err := db.Exec(ctx,
		"UPDATE services SET auto_deploy_paused_at = $1, updated_at = $2 WHERE id = $3",
		now, now, id)
	return err
}

// DropVolumesFor is long enough for a node that was down at the delete to hear of it.
const DropVolumesFor = 30 * 24 * time.Hour

// RememberDeleted drops every volume the services' deployments ever mounted. Call it in the
// transaction that deletes them, before it does.
func RememberDeleted(ctx context.Context, db store.DB, ids []uuid.UUID, now time.Time) error {
	if err := forgetOldDrops(ctx, db, now); err != nil {
		return err
	}
	_, err := db.Exec(ctx,
		`INSERT INTO dropped_volumes (volume_id, service_id, dropped_at)
         SELECT DISTINCT (x.settings -> 'volume' ->> 'id')::uuid, x.id, $2 FROM (
             SELECT d.service_id AS id, d.settings FROM deployments d WHERE d.service_id = ANY($1)
             UNION ALL SELECT s.id, s.settings FROM services s WHERE s.id = ANY($1)
           ) x
           WHERE x.settings -> 'volume' ->> 'id' IS NOT NULL
         ON CONFLICT (volume_id) DO NOTHING`,
		ids, now)
	return err
}

// RememberDropped: a volume taken off its service; nodes delete it once nothing mounts it.
func RememberDropped(ctx context.Context, db store.DB, volume uuid.UUID, service uuid.UUID, now time.Time) error {
	if err := forgetOldDrops(ctx, db, now); err != nil {
		return err
	}
	_, err := db.Exec(ctx,
		`INSERT INTO dropped_volumes (volume_id, service_id, dropped_at) VALUES ($1, $2, $3)
         ON CONFLICT (volume_id) DO NOTHING`,
		volume, service, now)
	return err
}

func forgetOldDrops(ctx context.Context, db store.DB, now time.Time) error {
	_, err := db.Exec(ctx, "DELETE FROM dropped_volumes WHERE dropped_at < $1",
		now.Add(-DropVolumesFor))
	return err
}
