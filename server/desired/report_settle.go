package desired

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

const notStarted = "the server is up but didn't start it within a minute"

type reported struct {
	ServerID uuid.UUID
	Status   proto.UnitStatus
	Error    *string
}

// settle ends a deployment its nodes finished, or that failed. since is when its nodes
// could start it, from the sweep; a report settles with none, and never fails a deployment for
// the time it took.
func settle(ctx context.Context, db store.DB, targets *placement.Targets, heard *presence.Presence, id uuid.UUID, now time.Time, started presence.Started, since *time.Time) (bool, error) {
	fleet := &targets.Fleet
	d, err := deploy.Get(ctx, db, id)
	if err != nil || d == nil {
		return false, err
	}
	if d.Status != deploy.StatusDeploying {
		return false, nil
	}
	svc, err := service.Get(ctx, db, d.ServiceID)
	if err != nil || svc == nil {
		return false, err
	}
	nodes := fleet.Targets(svc.ID, d.Nodes, d.Settings.HasVolume())
	reports, err := unitReports(ctx, db, svc.ID, d.ID)
	if err != nil {
		return false, err
	}
	for _, r := range reports {
		if r.Status != proto.UnitStatusFailed || !slices.Contains(nodes, r.ServerID) {
			continue
		}
		node := "a node"
		if n, ok := fleet.Node(r.ServerID); ok {
			node = n.Name
		}
		why := "its unit didn't deploy"
		if r.Error != nil {
			why = *r.Error
		}
		message := fmt.Sprintf("On %s: %s", node, why)
		err := deploy.SetStatus(ctx, db, d.ID, deploy.StatusFailed, &message, now)
		return err == nil, err
	}
	succeeded := map[uuid.UUID]bool{}
	for _, r := range reports {
		if r.Status == proto.UnitStatusSucceeded {
			succeeded[r.ServerID] = true
		}
	}
	busy, err := busyNodes(ctx, db, nodes, now, started)
	if err != nil {
		return false, err
	}
	var counted []uuid.UUID
	for _, id := range nodes {
		if n, ok := fleet.Node(id); ok && nodeCounts(n, busy[id], now, started) {
			counted = append(counted, id)
		}
	}
	allSucceeded := !slices.ContainsFunc(counted, func(id uuid.UUID) bool { return !succeeded[id] })
	if len(counted) == 0 || !allSucceeded {
		if since == nil {
			return false, nil
		}
		var waiting, idle []uuid.UUID
		for _, id := range counted {
			if succeeded[id] {
				continue
			}
			waiting = append(waiting, id)
			if !busy[id] {
				idle = append(idle, id)
			}
		}
		if node, ok := stalled(targets, heard, d.ID, idle, *since, now); ok {
			name := "a node"
			if n, ok := fleet.Node(node); ok {
				name = n.Name
			}
			message := fmt.Sprintf("On %s: %s", name, notStarted)
			err := deploy.SetStatus(ctx, db, d.ID, deploy.StatusFailed, &message, now)
			return err == nil, err
		}
		working := slices.ContainsFunc(waiting, func(id uuid.UUID) bool { return busy[id] })
		if !since.Before(now.Add(-deployTimeout)) || working {
			return false, nil
		}
		message := fmt.Sprintf("Not every node finished it in %d minutes.", int64(deployTimeout/time.Minute))
		err := deploy.SetStatus(ctx, db, d.ID, deploy.StatusFailed, &message, now)
		return err == nil, err
	}
	newer, err := newerActive(ctx, db, svc.ID, d.ID)
	if err != nil {
		return false, err
	}
	if newer > 0 {
		err := deploy.SetStatus(ctx, db, d.ID, deploy.StatusCancelled, nil, now)
		return err == nil, err
	}
	if err := goLive(ctx, db, *d, now); err != nil {
		return false, err
	}
	return true, nil
}

// stalled is the first of the live servers with nothing in flight that has had
// startTimeout to start the deployment and said nothing of it: it can't apply anything, and
// can't say so either. None while a volume moves: the deployment that moves one reaches its new
// server only once the data arrived, and the server sending one gets to its other units after.
func stalled(targets *placement.Targets, heard *presence.Presence, deployment uuid.UUID, idle []uuid.UUID, since time.Time, now time.Time) (uuid.UUID, bool) {
	if _, _, moving := targets.MoveOf(deployment); moving {
		return uuid.UUID{}, false
	}
	for _, id := range idle {
		from := since
		if back, ok := heard.Back(id); ok && back.After(since) {
			from = back
		}
		if len(targets.MovingFrom(id)) == 0 && !from.After(now.Add(-startTimeout)) {
			return id, true
		}
	}
	return uuid.UUID{}, false
}

func unitReports(ctx context.Context, db store.DB, serviceID uuid.UUID, deploymentID uuid.UUID) ([]reported, error) {
	rows, err := db.Query(ctx,
		`SELECT server_id, status, error FROM unit_reports
         WHERE unit_key = $1 AND deployment_id = $2 AND error IS DISTINCT FROM $3
         ORDER BY server_id`,
		service.Key(serviceID), deploymentID, placement.NotPlaced,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var reports []reported
	for rows.Next() {
		var r reported
		var status string
		if err := rows.Scan(&r.ServerID, &status, &r.Error); err != nil {
			return nil, err
		}
		r.Status, err = proto.ParseUnitStatus(status)
		if err != nil {
			return nil, err
		}
		reports = append(reports, r)
	}
	return reports, rows.Err()
}

// busyNodes: nodes apply units one at a time, so a busy one gets here later; a start older
// than UnitTimeout means it died.
func busyNodes(ctx context.Context, db store.DB, targets []uuid.UUID, now time.Time, started presence.Started) (map[uuid.UUID]bool, error) {
	if targets == nil {
		targets = []uuid.UUID{}
	}
	rows, err := db.Query(ctx,
		`SELECT DISTINCT server_id FROM unit_reports
         WHERE status = 'applying' AND server_id = ANY($1)
           AND CASE WHEN reported_at >= $4 THEN GREATEST(reported_at, $2) ELSE reported_at END > $3`,
		targets, started.At, now.Add(-proto.UnitTimeout), started.AliveFrom(proto.UnitTimeout),
	)
	if err != nil {
		return nil, err
	}
	ids, err := placement.ScanIDs(rows)
	if err != nil {
		return nil, err
	}
	busy := map[uuid.UUID]bool{}
	for _, id := range ids {
		busy[id] = true
	}
	return busy, nil
}

// newerActive: a newer active deployment wins; one service, one active.
func newerActive(ctx context.Context, db store.DB, serviceID uuid.UUID, deploymentID uuid.UUID) (int64, error) {
	var count int64
	err := db.QueryRow(ctx,
		"SELECT COUNT(*) FROM deployments WHERE service_id = $1 AND id > $2 AND status = 'active'",
		serviceID, deploymentID,
	).Scan(&count)
	return count, err
}

func goLive(ctx context.Context, db store.DB, d deploy.Deployment, now time.Time) error {
	_, err := db.Exec(ctx,
		"UPDATE deployments SET status = 'active', finished_at = $1 WHERE id = $2 AND status = 'deploying'",
		now, d.ID,
	)
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx,
		`UPDATE deployments
         SET status = CASE status WHEN 'active' THEN 'removed' ELSE 'cancelled' END,
           finished_at = $1
         WHERE service_id = $2 AND status IN ('active', 'deploying') AND id < $3`,
		now, d.ServiceID, d.ID,
	)
	if err != nil {
		return err
	}
	// Its nodes become the service's, so a later deployment that moves nothing runs there too.
	if d.Nodes != nil {
		return placement.SetNodes(ctx, db, d.ServiceID, d.Nodes)
	}
	return nil
}

// nodeCounts: servers.last_seen_at doesn't count; the snapshot agent sets it even while
// meridian-node is down.
func nodeCounts(node servers.Server, busy bool, now time.Time, started presence.Started) bool {
	// An 'applying' row outliving its node's silence was left by a node that died.
	working := false
	if busy {
		if seen := presence.HeardSince(node.NodeSeenAt, started, proto.UnitTimeout); seen != nil {
			working = now.Sub(*seen) < proto.UnitTimeout
		}
	}
	return working || presence.NodeHeard(node.NodeSeenAt, now, started)
}
