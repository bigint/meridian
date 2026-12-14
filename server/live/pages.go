package live

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// tones is how many colours a page tells its containers apart by.
const tones = 8

// failure is a failed read for a live page.
func failure(err error) error {
	return fmt.Errorf("live pages: %w", err)
}

// placementRow is a placement as live pages show it.
type placementRow struct {
	ID           uuid.UUID
	ServerID     uuid.UUID
	ContainerID  string
	Name         string
	Kind         proto.ContainerKind
	State        *string
	DeploymentID *uuid.UUID
	ServiceID    *uuid.UUID
	ServiceName  *string
	ServerName   string
	// Only one container's row reads these.
	Health    *string
	Image     *string
	StartedAt *time.Time
	// Only a service's rows count them.
	Total int64
}

// ServiceLogs is the service's log view; nil when there is no such service.
func (v *Viewers) ServiceLogs(ctx context.Context, user uuid.UUID, service uuid.UUID) (*model.LogView, error) {
	db := v.hub.Store().Read()
	found, err := found(ctx, db, "SELECT id FROM services WHERE id = $1", service)
	if err != nil || !found {
		return nil, err
	}
	rows, err := serviceRows(ctx, db, service)
	if err != nil {
		return nil, failure(err)
	}
	retention, err := clickhouse.SavedRetention(ctx, v.hub.Store())
	if err != nil {
		return nil, failure(err)
	}
	hidden := 0
	if len(rows) > 0 {
		hidden = max(int(rows[0].Total)-len(rows), 0)
	}
	return &model.LogView{
		Stream:  model.LogStreamLogs,
		Grant:   v.logsGrant(user, rows),
		Sources: sources(rows),
		Hidden:  hidden,
		LogDays: retention.EventDays,
	}, nil
}

// PlacementLogs is one container's log view; nil when there is no such placement.
func (v *Viewers) PlacementLogs(ctx context.Context, user uuid.UUID, placement uuid.UUID) (*model.PlacementLogView, error) {
	db := v.hub.Store().Read()
	var row placementRow
	var kind string
	err := db.QueryRow(ctx,
		`SELECT p.id, p.server_id, p.container_id, p.name, p.kind, p.state,
                 p.deployment_id, p.service_id, sv.name AS service_name, s.name AS server_name,
                 p.health, p.image, p.started_at
               FROM placements p JOIN servers s ON s.id = p.server_id
               LEFT JOIN services sv ON sv.id = p.service_id WHERE p.id = $1`, placement).Scan(
		&row.ID, &row.ServerID, &row.ContainerID, &row.Name, &kind, &row.State,
		&row.DeploymentID, &row.ServiceID, &row.ServiceName, &row.ServerName,
		&row.Health, &row.Image, &row.StartedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, failure(err)
	}
	if row.Kind, err = proto.ParseContainerKind(kind); err != nil {
		return nil, failure(err)
	}
	if row.StartedAt != nil {
		utc := row.StartedAt.UTC()
		row.StartedAt = &utc
	}
	var service *model.NamedRef
	if row.ServiceID != nil && row.ServiceName != nil {
		service = &model.NamedRef{ID: *row.ServiceID, Name: *row.ServiceName}
	}
	view := model.LogPlacement{
		ContainerID:  row.ContainerID,
		DeploymentID: row.DeploymentID,
		Name:         row.Name,
		Running:      row.State != nil && *row.State == "running",
		State:        row.State,
		Health:       row.Health,
		Image:        row.Image,
		StartedAt:    row.StartedAt,
		Server:       model.NamedRef{ID: row.ServerID, Name: row.ServerName},
		Service:      service,
	}
	rows := []placementRow{row}
	targets, err := targets(ctx, db, rows)
	if err != nil {
		return nil, failure(err)
	}
	return &model.PlacementLogView{
		Stream:    model.LogStreamLogs,
		Grant:     v.logsGrant(user, rows),
		Sources:   sources(rows),
		Targets:   targets,
		Placement: view,
	}, nil
}

// ServiceLogContainers is the containers of the service's log view, in its order; nil when there
// is no such service.
func (v *Viewers) ServiceLogContainers(ctx context.Context, service uuid.UUID) (*model.LogContainers, error) {
	db := v.hub.Store().Read()
	found, err := found(ctx, db, "SELECT id FROM services WHERE id = $1", service)
	if err != nil || !found {
		return nil, err
	}
	rows, err := serviceRows(ctx, db, service)
	if err != nil {
		return nil, failure(err)
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return &model.LogContainers{IDs: ids}, nil
}

func (v *Viewers) FleetTraffic(ctx context.Context, user uuid.UUID) (model.TrafficView, error) {
	db := v.hub.Store().Read()
	query, err := db.Query(ctx,
		`SELECT p.id, p.server_id, p.container_id, p.name, p.kind, p.state,
                 p.deployment_id, p.service_id, sv.name AS service_name, s.name AS server_name
               FROM placements p JOIN servers s ON s.id = p.server_id
               LEFT JOIN services sv ON sv.id = p.service_id
               WHERE p.kind = 'proxy' ORDER BY p.server_id, p.id LIMIT $1`, hub.MaxPlacements)
	if err != nil {
		return model.TrafficView{}, failure(err)
	}
	rows, err := scanRows(query, false)
	if err != nil {
		return model.TrafficView{}, failure(err)
	}
	var proxyServers int64
	err = db.QueryRow(ctx,
		"SELECT COUNT(DISTINCT server_id) FROM placements WHERE kind = 'proxy'").Scan(&proxyServers)
	if err != nil {
		return model.TrafficView{}, failure(err)
	}
	return model.TrafficView{
		Stream:       model.LogStreamTraffic,
		Grant:        v.auth.Grants().Grant(user, []string{"traffic"}, store.Now()),
		Sources:      sources(rows),
		ProxyServers: int(max(proxyServers, 0)),
	}, nil
}

func (v *Viewers) logsGrant(user uuid.UUID, rows []placementRow) string {
	subject := []string{"logs"}
	for _, row := range rows {
		subject = append(subject, row.ID.String())
	}
	return v.auth.Grants().Grant(user, subject, store.Now())
}

// found is whether the query finds a row.
func found(ctx context.Context, db store.DB, query string, id uuid.UUID) (bool, error) {
	var found uuid.UUID
	err := db.QueryRow(ctx, query, id).Scan(&found)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, failure(err)
	}
	return true, nil
}

// serviceRows: a container is current while it runs, or while it is its slot's newest and none
// there runs.
func serviceRows(ctx context.Context, db store.DB, service uuid.UUID) ([]placementRow, error) {
	rows, err := db.Query(ctx,
		`SELECT p.id, p.server_id, p.container_id, p.name, p.kind, p.state,
             p.deployment_id, p.service_id, sv.name AS service_name, s.name AS server_name,
             COUNT(*) OVER () AS total
           FROM placements p JOIN servers s ON s.id = p.server_id
               LEFT JOIN services sv ON sv.id = p.service_id
           WHERE p.service_id = $1 AND (p.state = 'running' OR NOT EXISTS (
             SELECT 1 FROM placements newer
             WHERE newer.server_id = p.server_id AND newer.kind = p.kind
               AND newer.service IS NOT DISTINCT FROM p.service AND newer.id != p.id
               AND (newer.state = 'running'
                 OR COALESCE(newer.started_at, '-infinity') > COALESCE(p.started_at, '-infinity')
                 OR (COALESCE(newer.started_at, '-infinity') = COALESCE(p.started_at, '-infinity')
                   AND newer.id > p.id))))
           ORDER BY CASE WHEN p.state = 'running' THEN 0 ELSE 1 END, p.id LIMIT $2`,
		service, hub.MaxPlacements)
	if err != nil {
		return nil, err
	}
	return scanRows(rows, true)
}

// scanRows reads the common columns, and the total when counted.
func scanRows(rows pgx.Rows, counted bool) ([]placementRow, error) {
	defer rows.Close()
	out := []placementRow{}
	for rows.Next() {
		var row placementRow
		var kind string
		dest := []any{
			&row.ID, &row.ServerID, &row.ContainerID, &row.Name, &kind, &row.State,
			&row.DeploymentID, &row.ServiceID, &row.ServiceName, &row.ServerName,
		}
		if counted {
			dest = append(dest, &row.Total)
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		parsed, err := proto.ParseContainerKind(kind)
		if err != nil {
			return nil, err
		}
		row.Kind = parsed
		out = append(out, row)
	}
	return out, rows.Err()
}

// sources gives each container a tone that stays the same while the set doesn't change.
func sources(rows []placementRow) []model.LogSource {
	perServer := map[uuid.UUID]int{}
	for _, row := range rows {
		perServer[row.ServerID]++
	}
	sorted := slices.Clone(rows)
	slices.SortStableFunc(sorted, func(a, b placementRow) int {
		if c := cmp.Compare(a.ServerName, b.ServerName); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})
	tone := map[uuid.UUID]int{}
	for i, row := range sorted {
		tone[row.ID] = i % tones
	}
	sources := make([]model.LogSource, 0, len(rows))
	for _, row := range rows {
		label := servers.ShortName(row.ServerName)
		if perServer[row.ServerID] > 1 {
			label += " · " + row.Kind.String()
		}
		sources = append(sources, model.LogSource{
			ID:          row.ID,
			ContainerID: row.ContainerID,
			Label:       label,
			Server:      row.ServerName,
			Name:        shownName(row),
			Tone:        tone[row.ID],
		})
	}
	return sources
}

// shownName is not the long Docker name, which embeds the service's and deployment's ids.
func shownName(row placementRow) string {
	if row.ServiceName == nil {
		return row.Name
	}
	if row.Kind == proto.ContainerKindApp {
		return *row.ServiceName
	}
	return fmt.Sprintf("%s %s", *row.ServiceName, row.Kind.String())
}

// targets is keyed by the 12-character id meridian-node deploys them with.
func targets(ctx context.Context, db store.DB, rows []placementRow) (model.StringMap, error) {
	servers := []uuid.UUID{}
	for _, row := range rows {
		if row.Kind == proto.ContainerKindProxy {
			servers = append(servers, row.ServerID)
		}
	}
	out := model.StringMap{}
	if len(servers) == 0 {
		return out, nil
	}
	apps, err := db.Query(ctx,
		`SELECT p.container_id, COALESCE(sv.name, p.name), p.version, p.deployment_id
           FROM placements p LEFT JOIN services sv ON sv.id = p.service_id
         WHERE p.kind = 'app' AND p.server_id = ANY($1) ORDER BY p.id`, servers)
	if err != nil {
		return nil, err
	}
	defer apps.Close()
	for apps.Next() {
		var containerID, service string
		var version *string
		var deployment *uuid.UUID
		if err := apps.Scan(&containerID, &service, &version, &deployment); err != nil {
			return nil, err
		}
		name := service
		switch {
		case deployment != nil:
			name = fmt.Sprintf("%s #%s", service, model.ShortID(*deployment))
		case version != nil && *version != "":
			runes := []rune(*version)
			if len(runes) > 12 {
				runes = runes[:12]
			}
			name = fmt.Sprintf("%s %s", service, string(runes))
		}
		id := containerID
		if len(id) >= 12 {
			id = id[:12]
		}
		out[id] = name
	}
	return out, apps.Err()
}
