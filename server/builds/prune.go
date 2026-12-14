package builds

// A handed-out image is given up at once, so no rollback to it can start before the delete.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/store"
)

// keep is how many of a service's newest live deployments keep their image, to roll back to.
const keep int64 = 5

// handlePrune hands the builder the images it may delete, and which of its repositories belong
// to no service.
func (s *Handler) handlePrune(w http.ResponseWriter, r *http.Request, builder builder) error {
	ctx := r.Context()
	request, err := readJSON[proto.PruneRequest](r, proto.MaxPruneBytes)
	if err != nil {
		return err
	}
	dead, err := deadRepositories(ctx, s.Store.Read(), request.Repositories)
	if err != nil {
		return err
	}
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	images, err := handOut(ctx, tx, builder.Server.ID, store.Now())
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, proto.PruneList{
		Images:           images,
		DeadRepositories: dead,
	})
}

// handlePruned: only images handed out to this builder count.
func (s *Handler) handlePruned(w http.ResponseWriter, r *http.Request, builder builder) error {
	ctx := r.Context()
	pruned, err := readJSON[proto.Pruned](r, proto.MaxPruneBytes)
	if err != nil {
		return err
	}
	if len(pruned.Deployments) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx,
		`UPDATE deployments SET image_pruned_at = $1
         WHERE builder_id = $2 AND id = ANY($3)
           AND image_removed_at IS NOT NULL AND image_pruned_at IS NULL`,
		store.Now(), builder.Server.ID, pruned.Deployments)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// built is a deployment, its image, and its service's project and id.
type built struct {
	ID      uuid.UUID
	Image   *string
	Project uuid.UUID
	Service uuid.UUID
}

func scanBuilt(rows pgx.Rows, err error) ([]built, error) {
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (built, error) {
		var b built
		err := row.Scan(&b.ID, &b.Image, &b.Project, &b.Service)
		return b, err
	})
}

// handOut is the next batch of the builder's images to delete: those handed out before and not
// yet pruned, then newly given up ones that nothing keeps.
func handOut(ctx context.Context, db store.DB, builderID uuid.UUID, now time.Time) ([]proto.PruneImage, error) {
	batch := int64(proto.MaxPruneBatch)
	rows, err := scanBuilt(db.Query(ctx,
		`SELECT d.id, d.image, s.project_id, s.id FROM deployments d
           JOIN services s ON s.id = d.service_id
         WHERE d.builder_id = $1 AND d.image_removed_at IS NOT NULL
           AND d.image_pruned_at IS NULL
         ORDER BY d.id LIMIT $2`,
		builderID, batch))
	if err != nil {
		return nil, err
	}
	room := batch - int64(len(rows))
	if room > 0 {
		fresh, err := unkept(ctx, db, builderID, room)
		if err != nil {
			return nil, err
		}
		ids := make([]uuid.UUID, 0, len(fresh))
		for _, row := range fresh {
			ids = append(ids, row.ID)
		}
		if len(ids) > 0 {
			_, err := db.Exec(ctx,
				`UPDATE deployments SET image_removed_at = $1
                 WHERE image_removed_at IS NULL
                   AND (id = ANY($2) OR image IN (
                     SELECT image FROM deployments WHERE id = ANY($2) AND image IS NOT NULL))`,
				now, ids)
			if err != nil {
				return nil, err
			}
		}
		rows = append(rows, fresh...)
	}
	images := make([]proto.PruneImage, 0, len(rows))
	for _, row := range rows {
		// Where it was pushed: the service may have moved to another project since.
		repo := ""
		if row.Image != nil {
			repo = pushedTo(*row.Image)
		}
		if repo == "" {
			repo = repository(row.Project, row.Service)
		}
		images = append(images, proto.PruneImage{
			Deployment: row.ID,
			Repository: repo,
			Tag:        tag(row.ID),
		})
	}
	return images, nil
}

// pushedTo is the repository in a built image's reference, as imageRef made it; empty for any
// other image.
func pushedTo(image string) string {
	_, rest, ok := strings.Cut(image, "/")
	if !ok {
		return ""
	}
	name, _, ok := strings.Cut(rest, ":")
	if !ok {
		return ""
	}
	if _, _, ok := parseRepository(name); !ok {
		return ""
	}
	return name
}

// unkept: images are named by their `d<deployment>` tag, whichever deployment runs them.
func unkept(ctx context.Context, db store.DB, builderID uuid.UUID, limit int64) ([]built, error) {
	return scanBuilt(db.Query(ctx,
		`WITH kept AS (
           SELECT image FROM deployments
            WHERE status IN ('deploying', 'active') AND image IS NOT NULL
           UNION ALL
           SELECT image FROM (
             SELECT image, row_number() OVER (PARTITION BY service_id ORDER BY id DESC) AS n
               FROM deployments WHERE status IN ('active', 'removed') AND image IS NOT NULL
           ) newest WHERE n <= $2
           UNION ALL
           SELECT d.image FROM placements p JOIN deployments d ON d.id = p.deployment_id
           UNION ALL
           SELECT image FROM placements WHERE image IS NOT NULL
         ), kept_ids AS (
           SELECT substring(image FROM ':d([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})(@|$)')::UUID AS id FROM kept
         )
         SELECT d.id, d.image, s.project_id, s.id FROM deployments d
           JOIN services s ON s.id = d.service_id
         WHERE d.builder_id = $1 AND d.image_removed_at IS NULL
           AND d.status NOT IN ('queued', 'building')
           AND NOT EXISTS (SELECT 1 FROM kept_ids k WHERE k.id = d.id)
         ORDER BY d.id LIMIT $3`,
		builderID, keep, limit))
}

// deadRepositories is those of the names whose service is gone.
func deadRepositories(ctx context.Context, db store.DB, names []string) ([]string, error) {
	seen := map[[2]uuid.UUID]bool{}
	var projects, services []uuid.UUID
	for _, name := range names {
		project, service, ok := parseRepository(name)
		if !ok || seen[[2]uuid.UUID{project, service}] {
			continue
		}
		seen[[2]uuid.UUID{project, service}] = true
		projects = append(projects, project)
		services = append(services, service)
	}
	if len(projects) == 0 {
		return []string{}, nil
	}
	// By the service alone: one moved to another project keeps the images it was built with.
	rows, err := db.Query(ctx,
		`SELECT r.project, r.service FROM UNNEST($1::UUID[], $2::UUID[]) AS r(project, service)
         WHERE NOT EXISTS (SELECT 1 FROM services s WHERE s.id = r.service)
         ORDER BY r.project, r.service`,
		projects, services)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	gone := []string{}
	for rows.Next() {
		var project, service uuid.UUID
		if err := rows.Scan(&project, &service); err != nil {
			return nil, err
		}
		gone = append(gone, repository(project, service))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return gone, nil
}

// parseRepository is the project and service a repository name, as repository makes it, holds.
func parseRepository(name string) (project, service uuid.UUID, ok bool) {
	if len(name) < 36 {
		return uuid.UUID{}, uuid.UUID{}, false
	}
	rest, ok := strings.CutPrefix(name[36:], "-")
	if !ok {
		return uuid.UUID{}, uuid.UUID{}, false
	}
	project, err := uuid.Parse(name[:36])
	if err != nil {
		return uuid.UUID{}, uuid.UUID{}, false
	}
	service, err = uuid.Parse(rest)
	if err != nil {
		return uuid.UUID{}, uuid.UUID{}, false
	}
	if repository(project, service) != name {
		return uuid.UUID{}, uuid.UUID{}, false
	}
	return project, service, true
}
