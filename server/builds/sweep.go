package builds

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/store"
)

// SweepEvery is how often quiet builds are looked for.
const SweepEvery = time.Minute

// staleAfter is how long a claimed build may go with no log and no word before it is given back.
const staleAfter = 2 * time.Minute

const (
	quiet = "The builder stopped answering."
	left  = "The builder stopped running this build."
)

// FailQuiet fails the builds whose builder went quiet, and says how many. The clock starts no
// sooner than up, so a builder that kept building while Meridian was down gets as long again.
func FailQuiet(ctx context.Context, st *store.Store, up time.Time, now time.Time) (int64, error) {
	before := now.Add(-proto.BuilderQuietAfter)
	line := quiet + "\n"
	tx, err := st.Write(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	failed, err := deploy.IDs(tx.Query(ctx,
		`UPDATE deployments SET status = 'failed', error = $1, finished_at = $2
         WHERE status = 'building' AND GREATEST(COALESCE(heard_at, started_at), $3) < $4
         RETURNING id`,
		quiet, now, up, before))
	if err != nil {
		return 0, err
	}
	if err := deploy.Append(ctx, tx, failed, line); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return int64(len(failed)), nil
}

// RequeueStale gives back the builds claimed but never begun, and says how many. A builder
// still pulling or cloning keeps its build; it runs at start, before any quiet build can fail.
func RequeueStale(ctx context.Context, st *store.Store, now time.Time) (int64, error) {
	before := now.Add(-staleAfter)
	tx, err := st.Write(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	stale, err := deploy.IDs(tx.Query(ctx,
		`SELECT id FROM deployments
         WHERE status = 'building' AND started_at < $1 AND build_log_bytes = 0
           AND (heard_at IS NULL OR heard_at < $1)`,
		before))
	if err != nil {
		return 0, err
	}
	requeued, err := giveBack(ctx, tx, stale, now)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return requeued, nil
}

// letGo: any build it holds but no longer runs will never finish, one whose answer it
// never got, or one from before it restarted.
func letGo(ctx context.Context, db store.DB, builder uuid.UUID, running []uuid.UUID, now time.Time) (bool, error) {
	if running == nil {
		running = []uuid.UUID{}
	}
	line := left + "\n"
	failed, err := deploy.IDs(db.Query(ctx,
		`UPDATE deployments SET status = 'failed', error = $1, finished_at = $2
         WHERE status = 'building' AND builder_id = $3 AND build_log_bytes > 0
           AND NOT (id = ANY($4))
         RETURNING id`,
		left, now, builder, running))
	if err != nil {
		return false, err
	}
	if err := deploy.Append(ctx, db, failed, line); err != nil {
		return false, err
	}
	unstarted, err := deploy.IDs(db.Query(ctx,
		`SELECT id FROM deployments
         WHERE status = 'building' AND builder_id = $1 AND NOT (id = ANY($2))`,
		builder, running))
	if err != nil {
		return false, err
	}
	if _, err := giveBack(ctx, db, unstarted, now); err != nil {
		return false, err
	}
	return len(failed) > 0 || len(unstarted) > 0, nil
}

// giveBack: one with something newer on its way or live is cancelled instead, as the
// queue holds only a service's newest.
func giveBack(ctx context.Context, db store.DB, ids []uuid.UUID, now time.Time) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	_, err := db.Exec(ctx,
		`UPDATE deployments d SET status = 'cancelled', finished_at = $2
         WHERE d.id = ANY($1) AND d.status = 'building'
           AND EXISTS (
             SELECT 1 FROM deployments n
             WHERE n.service_id = d.service_id AND n.id > d.id
               AND n.status IN ('queued', 'building', 'deploying', 'active'))`,
		ids, now)
	if err != nil {
		return 0, err
	}
	requeued, err := deploy.IDs(db.Query(ctx,
		`UPDATE deployments SET status = 'queued', started_at = NULL, builder_id = NULL,
           build_log_bytes = 0, build_log_cut = false, heard_at = NULL
         WHERE id = ANY($1) AND status = 'building'
         RETURNING id`,
		ids))
	if err != nil {
		return 0, err
	}
	if err := deploy.Clear(ctx, db, requeued); err != nil {
		return 0, err
	}
	return int64(len(requeued)), nil
}
