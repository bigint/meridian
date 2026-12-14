package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

func (s *AppState) projectsRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/projects", Handler: s.handleProjectsList},
		{Pattern: "POST /api/projects", Handler: s.handleProjectCreate},
		{Pattern: "GET /api/projects/{id}", Handler: s.handleProjectGet},
		{Pattern: "PATCH /api/projects/{id}", Handler: s.handleProjectUpdate},
		{Pattern: "DELETE /api/projects/{id}", Handler: s.handleProjectDelete},
		{Pattern: "GET /api/projects/{id}/links", Handler: s.handleProjectLinks},
		{Pattern: "PUT /api/projects/{id}/layout", Handler: s.handleProjectLayoutPut},
		{Pattern: "DELETE /api/projects/{id}/layout", Handler: s.handleProjectLayoutDelete},
	}
}

// handleProjectsList is every project, by name.
func (s *AppState) handleProjectsList(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	conn, err := s.Store.Read().Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	rows, err := conn.Query(ctx, "SELECT id, name FROM projects ORDER BY name, id")
	if err != nil {
		return err
	}
	projects, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Project, error) {
		var p model.Project
		err := row.Scan(&p.ID, &p.Name)
		return p, err
	})
	if err != nil {
		return err
	}
	rows, err = conn.Query(ctx,
		`SELECT services.project_id, services.id, services.name, services.settings,
             (SELECT d.status FROM deployments d WHERE d.service_id = services.id
               ORDER BY d.id DESC LIMIT 1) AS status
           FROM services ORDER BY services.name, services.id`)
	if err != nil {
		return err
	}
	type serviceRow struct {
		project  uuid.UUID
		service  model.ProjectService
		settings service.Settings
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (serviceRow, error) {
		var sr serviceRow
		err := row.Scan(&sr.project, &sr.service.ID, &sr.service.Name, &sr.settings,
			&sr.service.Status)
		return sr, err
	})
	if err != nil {
		return err
	}
	services := map[uuid.UUID][]model.ProjectService{}
	for _, row := range found {
		row.service.Source = row.settings.Source
		services[row.project] = append(services[row.project], row.service)
	}
	var projectID uuid.UUID
	// Deployment ids grow, so each project's largest is its newest: each service's newest, then
	// the project's.
	rows, err = conn.Query(ctx,
		`SELECT DISTINCT ON (s.project_id) d.id, d.status, d.created_at,
                 s.name AS service_name, s.project_id
               FROM services s CROSS JOIN LATERAL (
                 SELECT id, status, created_at FROM deployments
                 WHERE service_id = s.id ORDER BY id DESC LIMIT 1
               ) d
               ORDER BY s.project_id, d.id DESC`)
	if err != nil {
		return err
	}
	lasts := map[uuid.UUID]model.LastDeploy{}
	var last model.LastDeploy
	_, err = pgx.ForEachRow(rows,
		[]any{&last.ID, &last.Status, &last.CreatedAt, &last.ServiceName, &projectID},
		func() error {
			lasts[projectID] = last
			return nil
		})
	if err != nil {
		return err
	}
	for i := range projects {
		projects[i].Services = services[projects[i].ID]
		if projects[i].Services == nil {
			projects[i].Services = []model.ProjectService{}
		}
		if last, ok := lasts[projects[i].ID]; ok {
			projects[i].LastDeploy = &last
		}
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.ProjectList{Projects: projects})
}

// handleProjectCreate makes a project.
func (s *AppState) handleProjectCreate(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.ProjectInput](r)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(input.Name)
	if !service.ValidName(name) {
		return form.Invalid("name", msgBadName)
	}
	ctx := r.Context()
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	var id uuid.UUID
	err = tx.QueryRow(ctx,
		"INSERT INTO projects (name, created_at, updated_at) VALUES ($1, $2, $3) RETURNING id",
		name, now, now).Scan(&id)
	if err != nil {
		if isUnique(err) {
			return form.Invalid("name", "is taken")
		}
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "project.create",
		audit.Project(id), map[string]any{"name": name})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicProject(id), hub.TopicProjects})
	return httpapi.WriteJSON(w, http.StatusCreated, model.Created{ID: id})
}

// handleProjectGet is a project and its services.
func (s *AppState) handleProjectGet(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	conn, err := s.Store.Read().Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	var projectID uuid.UUID
	var projectName string
	var createdAt time.Time
	err = conn.QueryRow(ctx, "SELECT id, name, created_at FROM projects WHERE id = $1", id).
		Scan(&projectID, &projectName, &createdAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound("project")
	}
	if err != nil {
		return err
	}
	type serviceRow struct {
		id       uuid.UUID
		name     string
		settings service.Settings
		status   *deploy.Status
		domain   *string
		x, y     *int32
	}
	rows, err := conn.Query(ctx,
		`SELECT services.id, services.name, services.settings,
             (SELECT d.status FROM deployments d WHERE d.service_id = services.id
               ORDER BY d.id DESC LIMIT 1) AS status,
             (SELECT sd.name FROM service_domains sd WHERE sd.service_id = services.id
               ORDER BY sd.id LIMIT 1) AS domain,
             p.x, p.y
           FROM services LEFT JOIN service_positions p ON p.service_id = services.id
           WHERE project_id = $1 ORDER BY services.name, services.id`,
		projectID)
	if err != nil {
		return err
	}
	found, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (serviceRow, error) {
		var sr serviceRow
		err := row.Scan(&sr.id, &sr.name, &sr.settings, &sr.status, &sr.domain, &sr.x, &sr.y)
		return sr, err
	})
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(found))
	for _, row := range found {
		ids = append(ids, row.id)
	}
	measured, err := loadMeasured(ctx, conn, ids)
	if err != nil {
		return err
	}
	staged := map[uuid.UUID]int{}
	services, err := service.OfProject(ctx, conn, projectID)
	if err != nil {
		return err
	}
	for _, svc := range services {
		variables, err := deploy.PendingVariables(ctx, conn, s.Vault, &svc)
		if err != nil {
			return err
		}
		staged[svc.ID] = countStaged(svc, variables)
	}
	summaries := make([]model.ServiceSummary, 0, len(found))
	for _, row := range found {
		summary := model.ServiceSummary{
			ID:     row.id,
			Name:   row.name,
			Source: row.settings.Source,
			Status: row.status,
			Domain: row.domain,
			Staged: staged[row.id],
		}
		if row.settings.Volume != nil {
			volume := model.VolumeSummary{Path: row.settings.Volume.Path}
			if m, ok := measured[row.id]; ok {
				bytes := m.Bytes
				volume.UsedBytes = &bytes
			}
			summary.Volume = &volume
		}
		if row.x != nil && row.y != nil {
			summary.Position = &model.Position{X: *row.x, Y: *row.y}
		}
		summaries = append(summaries, summary)
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.ProjectDetail{
		ID:        projectID,
		Name:      projectName,
		CreatedAt: createdAt,
		Services:  summaries,
	})
}

// handleProjectLinks is which of a project's services reach which.
func (s *AppState) handleProjectLinks(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	conn, err := s.Store.Read().Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if err := projectExists(ctx, conn, id); err != nil {
		return err
	}
	rows, err := conn.Query(ctx,
		"SELECT id, name FROM services WHERE project_id = $1 ORDER BY name, id", id)
	if err != nil {
		return err
	}
	services, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.NamedRef, error) {
		var n model.NamedRef
		err := row.Scan(&n.ID, &n.Name)
		return n, err
	})
	if err != nil {
		return err
	}
	hosts := make([]model.NamedRef, 0, len(services))
	for _, svc := range services {
		hosts = append(hosts, model.NamedRef{ID: svc.ID, Name: proto.PrivateDomain(svc.Name)})
	}
	rows, err = conn.Query(ctx,
		`SELECT v.service_id, v.name, v.value FROM variables v
           JOIN services s ON s.id = v.service_id
         WHERE s.project_id = $1`,
		id)
	if err != nil {
		return err
	}
	type sealedRow struct {
		service uuid.UUID
		name    string
		value   []byte
	}
	sealed, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (sealedRow, error) {
		var v sealedRow
		err := row.Scan(&v.service, &v.name, &v.value)
		return v, err
	})
	if err != nil {
		return err
	}
	opened := map[uuid.UUID][]string{}
	for _, v := range sealed {
		value, err := service.OpenVariable(s.Vault, v.service, v.name, v.value)
		if err != nil {
			return err
		}
		opened[v.service] = append(opened[v.service], strings.ToLower(value))
	}
	links := []model.ServiceLink{}
	for _, from := range services {
		values := opened[from.ID]
		for _, to := range hosts {
			if to.ID == from.ID {
				continue
			}
			for _, value := range values {
				if namesHost(value, to.Name) {
					links = append(links, model.ServiceLink{From: from.ID, To: to.ID})
					break
				}
			}
		}
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.ProjectLinks{Links: links})
}

// namesHost says whether value names host as a whole name: `my-api.meridian.internal` doesn't
// name `api.meridian.internal`. Both are lower case.
func namesHost(value string, host string) bool {
	hostByte := func(c byte) bool {
		return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-'
	}
	for start := 0; start <= len(value)-len(host); {
		at := strings.Index(value[start:], host)
		if at < 0 {
			return false
		}
		at += start
		end := at + len(host)
		// A byte outside ASCII is never part of a host name.
		beforeOK := at == 0 || !(hostByte(value[at-1]) || value[at-1] == '.')
		afterOK := end == len(value) || !hostByte(value[end])
		if beforeOK && afterOK {
			return true
		}
		// Look on after this match: matches never overlap.
		start = end
	}
	return false
}

// handleProjectLayoutPut saves where cards sit on a project's canvas; services of other projects
// are skipped.
func (s *AppState) handleProjectLayoutPut(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.ProjectLayoutInput](r)
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, 0, len(input.Positions))
	xs := make([]int32, 0, len(input.Positions))
	ys := make([]int32, 0, len(input.Positions))
	for _, p := range input.Positions {
		ids = append(ids, p.ServiceID)
		xs = append(xs, p.X)
		ys = append(ys, p.Y)
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := projectExists(ctx, tx, id); err != nil {
		return err
	}
	// The last of a service named twice wins, as one statement can't write a row twice.
	_, err = tx.Exec(ctx,
		`INSERT INTO service_positions (service_id, x, y)
           SELECT DISTINCT ON (p.service_id) p.service_id, p.x, p.y
             FROM UNNEST($2::uuid[], $3::int[], $4::int[]) WITH ORDINALITY AS p (service_id, x, y, n)
             JOIN services s ON s.id = p.service_id AND s.project_id = $1
            ORDER BY p.service_id, p.n DESC
         ON CONFLICT (service_id) DO UPDATE SET x = EXCLUDED.x, y = EXCLUDED.y`,
		id, ids, xs, ys)
	if err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "project.layout",
		audit.Project(id), map[string]any{})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicProject(id)})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func projectExists(ctx context.Context, db store.DB, id uuid.UUID) error {
	var found uuid.UUID
	err := db.QueryRow(ctx, "SELECT id FROM projects WHERE id = $1", id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound("project")
	}
	return err
}

// handleProjectLayoutDelete forgets where cards sit on a project's canvas, so the page lays them
// all out again.
func (s *AppState) handleProjectLayoutDelete(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if err := projectExists(ctx, tx, id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx,
		`DELETE FROM service_positions
          WHERE service_id IN (SELECT id FROM services WHERE project_id = $1)`,
		id)
	if err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "project.layout",
		audit.Project(id), map[string]any{"reset": true})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicProject(id)})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleProjectUpdate renames a project.
func (s *AppState) handleProjectUpdate(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	input, err := httpapi.ReadJSON[model.ProjectInput](r)
	if err != nil {
		return err
	}
	name := strings.TrimSpace(input.Name)
	if !service.ValidName(name) {
		return form.Invalid("name", msgBadName)
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	done, err := tx.Exec(ctx, "UPDATE projects SET name = $1, updated_at = $2 WHERE id = $3",
		name, store.Now(), id)
	if err != nil {
		if isUnique(err) {
			return form.Invalid("name", "is taken")
		}
		return err
	}
	if done.RowsAffected() == 0 {
		return httpapi.ErrNotFound("project")
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "project.update",
		audit.Project(id), map[string]any{"name": name})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicProject(id), hub.TopicProjects})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleProjectDelete deletes a project and its services; their units are removed from the nodes.
func (s *AppState) handleProjectDelete(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	now := store.Now()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	// Nodes drop the units and volumes at their next poll, since nothing places them.
	rows, err := tx.Query(ctx, "SELECT id FROM services WHERE project_id = $1", id)
	if err != nil {
		return err
	}
	services, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return err
	}
	if err := service.RememberDeleted(ctx, tx, services, now); err != nil {
		return err
	}
	var name string
	err = tx.QueryRow(ctx, "DELETE FROM projects WHERE id = $1 RETURNING name", id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpapi.ErrNotFound("project")
	}
	if err != nil {
		return err
	}
	err = audit.Record(ctx, tx, me.User.Actor(), "project.delete",
		audit.Project(id), map[string]any{"name": name})
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.Live.Changed([]hub.Topic{hub.TopicProject(id), hub.TopicProjects})
	w.WriteHeader(http.StatusNoContent)
	return nil
}
