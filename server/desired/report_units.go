package desired

import (
	"context"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

// units is what a report's units are checked against.
type units struct {
	placed map[uuid.UUID]bool
	// By unit key: as kept now.
	reported map[string]unitState
}

// unitState is how a reported unit is kept: its status, and whether it is placed.
type unitState struct {
	status proto.UnitStatus
	placed bool
}

func loadUnits(ctx context.Context, db store.DB, serverID uuid.UUID, targets *placement.Targets) (units, error) {
	// A node holding the active deployment while a newer one deploys elsewhere still runs it.
	placed := map[uuid.UUID]bool{}
	for _, service := range targets.On(serverID) {
		placed[service] = true
	}
	for _, service := range targets.HeldOn(serverID) {
		placed[service] = true
	}
	rows, err := db.Query(ctx,
		`SELECT unit_key, status, error IS DISTINCT FROM $2
           FROM unit_reports WHERE server_id = $1`,
		serverID, placement.NotPlaced,
	)
	if err != nil {
		return units{}, err
	}
	defer rows.Close()
	reported := map[string]unitState{}
	for rows.Next() {
		var key, status string
		var row unitState
		if err := rows.Scan(&key, &status, &row.placed); err != nil {
			return units{}, err
		}
		row.status = proto.UnitStatus(status)
		reported[key] = row
	}
	if err := rows.Err(); err != nil {
		return units{}, err
	}
	return units{placed: placed, reported: reported}, nil
}

// keep is how a reported unit is kept; nil to leave it out. Any other unit is kept as failed and
// not placed, so the node removes it and no route leads to it.
func (u units) keep(ctx context.Context, db store.DB, unit proto.UnitReport) (*unitState, error) {
	serviceID, ok := service.ServiceOf(unit.Key)
	if !ok || unit.Key != service.Key(serviceID) {
		return nil, nil
	}
	if u.placed[serviceID] {
		var ofService bool
		err := db.QueryRow(ctx,
			"SELECT EXISTS (SELECT 1 FROM deployments WHERE id = $1 AND service_id = $2)",
			unit.Deployment, serviceID,
		).Scan(&ofService)
		if err != nil || !ofService {
			return nil, err
		}
		return &unitState{status: unit.Status, placed: true}, nil
	}
	row, removing := u.reported[unit.Key]
	if removing && row.status == proto.UnitStatusRemoved {
		removing = false
	}
	switch {
	case (unit.Status == proto.UnitStatusRemoved || unit.Status == proto.UnitStatusFailed) && removing:
		return &unitState{status: unit.Status, placed: row.placed}, nil
	case unit.Status == proto.UnitStatusRemoved || removing:
		return nil, nil
	default:
		return &unitState{status: proto.UnitStatusFailed}, nil
	}
}
