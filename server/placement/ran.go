package placement

import (
	"context"

	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/google/uuid"
)

// NotPlaced is the error a node reports for a unit Meridian didn't place on it.
const NotPlaced = "Meridian doesn't place this unit on this server"

// RanOn is which of the services the server ran. Container labels don't count: anything on
// the node can set them.
func RanOn(ctx context.Context, db store.DB, server uuid.UUID, services []uuid.UUID) (map[uuid.UUID]bool, error) {
	ran := map[uuid.UUID]bool{}
	if len(services) == 0 {
		return ran, nil
	}
	keys := make([]string, 0, len(services))
	for _, serviceID := range services {
		keys = append(keys, service.Key(serviceID))
	}
	rows, err := db.Query(ctx,
		`SELECT unit_key FROM unit_reports
         WHERE server_id = $1 AND unit_key = ANY($2) AND error IS DISTINCT FROM $3`,
		server, keys, NotPlaced,
	)
	if err != nil {
		return nil, err
	}
	reported := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			rows.Close()
			return nil, err
		}
		reported[key] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, serviceID := range services {
		if reported[service.Key(serviceID)] {
			ran[serviceID] = true
		}
	}
	if len(ran) < len(services) {
		targets, err := LoadServiceTargets(ctx, db, services)
		if err != nil {
			return nil, err
		}
		for _, service := range services {
			if targets.Runs(service, server) {
				ran[service] = true
			}
		}
	}
	return ran, nil
}
