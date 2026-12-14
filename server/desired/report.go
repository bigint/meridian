package desired

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/world"
)

// SweepEvery is how often Sweep runs.
const SweepEvery = 15 * time.Second

// deployTimeout is counted from when the image was ready or this process started, whichever
// is later.
const deployTimeout = 30 * time.Minute

// startTimeout is how long a live server with nothing else to apply may take to say it
// started a deployment; a healthy one says so within seconds. Counted as deployTimeout is,
// and from no earlier than when the server came back from a silence.
const startTimeout = time.Minute

// noteVolumes: sizes only touch this node's own rows, and no change event; the node's lock,
// not the fleet's.
func noteVolumes(ctx context.Context, st *store.Store, serverID uuid.UUID, volumes []proto.VolumeSize, now time.Time) error {
	keys := make([]string, 0, len(volumes))
	bytes := make([]int64, 0, len(volumes))
	for _, v := range volumes {
		keys = append(keys, v.Key)
		bytes = append(bytes, v.Bytes)
	}
	tx, err := st.WriteIn(ctx, store.ScopeServer(serverID))
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	_, err = tx.Exec(ctx,
		`UPDATE unit_reports u SET volume_bytes = m.bytes, volume_measured_at = $4
           FROM unnest($2::text[], $3::bigint[]) AS m(key, bytes)
           WHERE u.server_id = $1 AND u.unit_key = m.key`,
		serverID, keys, bytes, now,
	)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// record keeps a node's report. Only units of services that target the node are kept as
// reported: a serving unit routes traffic there. A report that changes nothing, such as the node's
// connector heartbeat, writes nothing.
func record(ctx context.Context, st *store.Store, server servers.Server, report proto.Report, now time.Time, started presence.Started) (bool, error) {
	moved, err := recordIn(ctx, st, server, report, now, started)
	if err != nil {
		return false, wrap(err)
	}
	return moved, nil
}

func recordIn(ctx context.Context, st *store.Store, server servers.Server, report proto.Report, now time.Time, started presence.Started) (bool, error) {
	serverID := server.ID
	proxy := proxyAddress(server, report.Proxy)
	// Before the fleet loads, so settle counts this node as heard.
	presence.Default.HeardNode(serverID, now)
	if len(report.Volumes) > 0 {
		if err := noteVolumes(ctx, st, serverID, report.Volumes, now); err != nil {
			return false, err
		}
	}
	var reported []proto.Connector
	if report.Connectors != nil {
		reported = connectors(*report.Connectors)
	}
	if len(report.Units) == 0 && !notesChange(server, proxy) {
		if report.Connectors == nil {
			return false, nil
		}
		same, err := world.SameConnectors(ctx, st.Read(), serverID, reported)
		if err != nil {
			return false, err
		}
		if same {
			presence.Default.HeardConnectors(serverID, now)
			return false, nil
		}
	}
	tx, err := st.Write(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	targets, err := placement.LoadTargets(ctx, tx)
	if err != nil {
		return false, err
	}
	presence.Default.OverlayAll(targets.Fleet.Nodes)
	units, err := loadUnits(ctx, tx, serverID, targets)
	if err != nil {
		return false, err
	}
	moved, err := noteServer(ctx, tx, server, proxy)
	if err != nil {
		return false, err
	}
	if report.Connectors != nil {
		if err := world.PutConnectors(ctx, tx, serverID, reported, now); err != nil {
			return false, err
		}
	}
	settling := map[uuid.UUID]bool{}
	for _, unit := range report.Units {
		kept, err := units.keep(ctx, tx, unit)
		if err != nil {
			return false, err
		}
		if kept == nil {
			continue
		}
		var unitError, address *string
		if kept.placed {
			unitError = unit.Error
			address = unitAddress(server, unit.Address)
		} else {
			notPlaced := placement.NotPlaced
			unitError = &notPlaced
		}
		_, err = tx.Exec(ctx,
			`INSERT INTO unit_reports
               (server_id, unit_key, deployment_id, status, error, address, reported_at)
             VALUES ($1, $2, $3, $4, $5, $6, $7)
             ON CONFLICT (server_id, unit_key) DO UPDATE SET deployment_id = excluded.deployment_id,
               status = excluded.status, error = excluded.error, address = excluded.address,
               reported_at = excluded.reported_at,
               volume_bytes = CASE WHEN unit_reports.deployment_id = excluded.deployment_id
                 THEN unit_reports.volume_bytes END,
               volume_measured_at = CASE WHEN unit_reports.deployment_id = excluded.deployment_id
                 THEN unit_reports.volume_measured_at END`,
			serverID, unit.Key, unit.Deployment, kept.status.String(), unitError, address, now,
		)
		if err != nil {
			return false, err
		}
		if kept.placed && (kept.status == proto.UnitStatusSucceeded || kept.status == proto.UnitStatusFailed) {
			settling[unit.Deployment] = true
		}
	}
	for _, id := range sortedIDs(settling) {
		settled, err := settle(ctx, tx, targets, presence.Default, id, now, started, nil)
		if err != nil {
			return false, err
		}
		moved = moved || settled
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return moved, nil
}

func sortedIDs(set map[uuid.UUID]bool) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(set))
	for id := range set {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, placement.CompareUUID)
	return ids
}

// Sweep settles the deployments going out. Waits count from process start: nodes that
// finished while Meridian was down say so when they reach it again.
func Sweep(ctx context.Context, st *store.Store, now time.Time, started presence.Started) (bool, error) {
	repinned, err := placement.Repin(ctx, st, now, started)
	if err != nil {
		return false, wrap(err)
	}
	sweepVolumes(ctx, st)
	moved, err := sweepDeploying(ctx, st, now, started)
	if err != nil {
		return false, wrap(err)
	}
	return repinned > 0 || moved, nil
}

func sweepDeploying(ctx context.Context, st *store.Store, now time.Time, started presence.Started) (bool, error) {
	// A build's image is ready at its builder's last word; others' when made.
	rows, err := st.Read().Query(ctx,
		`SELECT id, GREATEST(COALESCE(heard_at, started_at, created_at), $1)
         FROM deployments WHERE status = 'deploying' ORDER BY id`,
		started.At,
	)
	if err != nil {
		return false, err
	}
	type deploying struct {
		id    uuid.UUID
		since time.Time
	}
	var going []deploying
	for rows.Next() {
		var d deploying
		if err := rows.Scan(&d.id, &d.since); err != nil {
			rows.Close()
			return false, err
		}
		going = append(going, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return false, err
	}
	if len(going) == 0 {
		return false, nil
	}
	tx, err := st.Write(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	targets, err := placement.LoadTargets(ctx, tx)
	if err != nil {
		return false, err
	}
	presence.Default.OverlayAll(targets.Fleet.Nodes)
	moved := false
	for _, d := range going {
		since := d.since
		settled, err := settle(ctx, tx, targets, presence.Default, d.id, now, started, &since)
		if err != nil {
			return false, err
		}
		moved = moved || settled
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return moved, nil
}
