package deploy

// A build's log is one `build_log_chunks` row a post, so a post adds a row instead of rewriting the log.

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/store"
)

// Post is the builder's post. False when the deployment is no longer building.
func Post(ctx context.Context, db store.DB, id uuid.UUID, text string, now time.Time) (bool, error) {
	var total int64
	err := db.QueryRow(ctx,
		`WITH d AS (
           UPDATE deployments SET build_log_bytes = build_log_bytes + $2, heard_at = $3
           WHERE id = $1 AND status = 'building'
           RETURNING id, build_log_bytes
         ), added AS (
           INSERT INTO build_log_chunks (deployment_id, text) SELECT id, $4 FROM d
         )
         SELECT build_log_bytes FROM d`,
		id, len(text), now, text).Scan(&total)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if total > proto.MaxBuildLogBytes {
		if err := cut(ctx, db, id); err != nil {
			return false, err
		}
	}
	return true, nil
}

// cut drops the oldest posts until the rest fit.
func cut(ctx context.Context, db store.DB, id uuid.UUID) error {
	_, err := db.Exec(ctx,
		`WITH gone AS (
           DELETE FROM build_log_chunks WHERE id IN (
             SELECT id FROM (
               SELECT id, sum(octet_length(text)) OVER (ORDER BY id DESC) AS kept
                 FROM build_log_chunks WHERE deployment_id = $1
             ) c WHERE kept > $2
           )
           RETURNING octet_length(text) AS n
         )
         UPDATE deployments SET build_log_cut = true,
           build_log_bytes = build_log_bytes - (SELECT COALESCE(sum(n), 0) FROM gone)
         WHERE id = $1`,
		id, proto.MaxBuildLogBytes)
	return err
}

// Append adds a last line to each of these logs.
func Append(ctx context.Context, db store.DB, ids []uuid.UUID, line string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := db.Exec(ctx,
		"UPDATE deployments SET build_log_bytes = build_log_bytes + $2 WHERE id = ANY($1)",
		ids, len(line))
	if err != nil {
		return err
	}
	_, err = db.Exec(ctx,
		"INSERT INTO build_log_chunks (deployment_id, text) SELECT unnest($1::uuid[]), $2",
		ids, line)
	return err
}

// Clear is for a build that starts over.
func Clear(ctx context.Context, db store.DB, ids []uuid.UUID) error {
	if ids == nil {
		ids = []uuid.UUID{}
	}
	_, err := db.Exec(ctx, "DELETE FROM build_log_chunks WHERE deployment_id = ANY($1)", ids)
	return err
}

// text is a deployment's build log. A cut log starts at its first whole line.
func text(ctx context.Context, db store.DB, id uuid.UUID, cut bool) (string, error) {
	var text string
	err := db.QueryRow(ctx,
		`SELECT COALESCE(string_agg(text, '' ORDER BY id), '') FROM build_log_chunks
         WHERE deployment_id = $1`, id).Scan(&text)
	if err != nil {
		return "", err
	}
	if !cut {
		return text, nil
	}
	at := strings.IndexByte(text, '\n')
	if at >= 0 && at+1 < len(text) {
		return text[at+1:], nil
	}
	return text, nil
}
