package history

import (
	"context"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

// maxShown is how many running containers are listed after the unhealthy ones.
const maxShown = 10

// readCount: past what's shown, containers gone since can lead the range.
const readCount = 50

// A whole range needs no finer than the minute rollups.
const heaviestSQL = `SELECT replica, avgMerge(cpu_cores_avg) AS cpu,
  toInt64(avgMerge(mem_used_avg)) AS mem
FROM container_metrics_1m
WHERE server_id = {id:UUID} AND ts >= toDateTime({from:Int64}) AND ts < toDateTime({to:Int64})
GROUP BY replica ORDER BY $order DESC, replica LIMIT {limit:UInt32}`

const unhealthySQL = `SELECT id, service_id, container_id, name, kind, service, state, health
 FROM placements WHERE server_id = $1 AND health = 'unhealthy'
 ORDER BY service, name LIMIT 10`

const runningSQL = `SELECT id, service_id, container_id, name, kind, service, state, health
 FROM placements WHERE server_id = $1 AND state = 'running' AND left(container_id, 12) = ANY($2)`

type use struct {
	Replica string  `json:"replica"`
	CPU     float64 `json:"cpu"`
	Mem     int64   `json:"mem"`
}

type placement struct {
	ID          uuid.UUID
	ServiceID   *uuid.UUID
	ContainerID string
	Name        string
	Kind        string
	Service     *string
	State       *string
	Health      *string
}

// Heaviest is a server's containers: unhealthy ones lead, then the running ones that used the
// most over the range.
func Heaviest(ctx context.Context, ch *clickhouse.Client, st *store.Store, server uuid.UUID, r model.HistoryRange, by model.HeaviestBy) (model.ServerHeaviest, error) {
	now := time.Now().Unix()
	window := newWindow(r, now)
	order := "cpu"
	if by == model.HeaviestByMemory {
		order = "mem"
	}
	retention, err := clickhouse.SavedRetention(ctx, st)
	if err != nil {
		return model.ServerHeaviest{}, storeFailed(err)
	}
	from, warnings := Shorten([]string{clickhouse.TableContainerMetrics1m}, window.From, now, window.Step, retention)
	from, to := wholeMinutes(from, window.To)
	sql := fillIn(heaviestSQL, map[string]string{"order": order})
	params := clickhouse.Params{"id": server.String(), "from": from, "to": to, "limit": int64(readCount)}
	var used []use
	if err := ch.Query(ctx, sql, params, &used); err != nil {
		return model.ServerHeaviest{}, clickHouseFailed(err)
	}

	db := st.Read()
	unhealthy, err := placements(ctx, db, unhealthySQL, server)
	if err != nil {
		return model.ServerHeaviest{}, storeFailed(err)
	}
	replicas := make([]string, 0, len(used))
	for _, u := range used {
		replicas = append(replicas, u.Replica)
	}
	runningList, err := placements(ctx, db, runningSQL, server, replicas)
	if err != nil {
		return model.ServerHeaviest{}, storeFailed(err)
	}
	running := make(map[string]placement, len(runningList))
	for _, p := range runningList {
		running[replica(p.ContainerID)] = p
	}

	measured := make(map[string]use, len(used))
	for _, u := range used {
		if _, ok := measured[u.Replica]; !ok {
			measured[u.Replica] = u
		}
	}
	row := func(p placement) model.HeavyContainer {
		heavy := model.HeavyContainer{
			ID:        p.ID,
			ServiceID: p.ServiceID,
			Service:   p.Service,
			Kind:      p.Kind,
			Name:      p.Name,
			State:     p.State,
			Health:    p.Health,
		}
		if u, ok := measured[replica(p.ContainerID)]; ok {
			cpu, mem := u.CPU, u.Mem
			heavy.CPUCores = &cpu
			heavy.MemUsed = &mem
		}
		return heavy
	}
	rows := make([]model.HeavyContainer, 0, len(unhealthy)+maxShown)
	for _, p := range unhealthy {
		delete(running, replica(p.ContainerID))
		rows = append(rows, row(p))
	}
	shown := 0
	for _, u := range used {
		if shown == maxShown {
			break
		}
		p, ok := running[u.Replica]
		if !ok {
			continue
		}
		delete(running, u.Replica)
		rows = append(rows, row(p))
		shown++
	}
	return model.ServerHeaviest{Rows: rows, Warnings: warnings}, nil
}

func placements(ctx context.Context, db store.DB, sql string, args ...any) ([]placement, error) {
	rows, err := db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (placement, error) {
		var p placement
		err := row.Scan(&p.ID, &p.ServiceID, &p.ContainerID, &p.Name, &p.Kind, &p.Service, &p.State, &p.Health)
		return p, err
	})
}

// replica is a container as container_metrics names it.
func replica(containerID string) string {
	if len(containerID) < 12 || len(containerID) > 12 && !utf8.RuneStart(containerID[12]) {
		return containerID
	}
	return containerID[:12]
}
