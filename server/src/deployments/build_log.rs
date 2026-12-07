//! A build's log is one `build_log_chunks` row a post, so a post adds a row instead of rewriting the log.

use meridian_proto::build::MAX_BUILD_LOG_BYTES;
use sqlx::{PgConnection, PgExecutor};
use time::OffsetDateTime;
use uuid::Uuid;

fn max_bytes() -> i64 {
    i64::try_from(MAX_BUILD_LOG_BYTES).unwrap_or(i64::MAX)
}

fn bytes(text: &str) -> i64 {
    i64::try_from(text.len()).unwrap_or(i64::MAX)
}

/// The builder's post. False when the deployment is no longer building.
pub async fn post(
    conn: &mut PgConnection,
    id: Uuid,
    text: &str,
    now: OffsetDateTime,
) -> Result<bool, sqlx::Error> {
    let total = sqlx::query_scalar::<_, i64>(
        "WITH d AS (
           UPDATE deployments SET build_log_bytes = build_log_bytes + $2, heard_at = $3
           WHERE id = $1 AND status = 'building'
           RETURNING id, build_log_bytes
         ), added AS (
           INSERT INTO build_log_chunks (deployment_id, text) SELECT id, $4 FROM d
         )
         SELECT build_log_bytes FROM d",
    )
    .bind(id)
    .bind(bytes(text))
    .bind(now)
    .bind(text)
    .fetch_optional(&mut *conn)
    .await?;
    let Some(total) = total else {
        return Ok(false);
    };
    if total > max_bytes() {
        cut(conn, id).await?;
    }
    Ok(true)
}

/// Drops the oldest posts until the rest fit.
async fn cut(conn: &mut PgConnection, id: Uuid) -> Result<(), sqlx::Error> {
    sqlx::query(
        "WITH gone AS (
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
         WHERE id = $1",
    )
    .bind(id)
    .bind(max_bytes())
    .execute(conn)
    .await
    .map(drop)
}

/// Adds a last line to each of these logs.
pub async fn append(conn: &mut PgConnection, ids: &[Uuid], line: &str) -> Result<(), sqlx::Error> {
    if ids.is_empty() {
        return Ok(());
    }
    sqlx::query("UPDATE deployments SET build_log_bytes = build_log_bytes + $2 WHERE id = ANY($1)")
        .bind(ids)
        .bind(bytes(line))
        .execute(&mut *conn)
        .await?;
    sqlx::query("INSERT INTO build_log_chunks (deployment_id, text) SELECT unnest($1::uuid[]), $2")
        .bind(ids)
        .bind(line)
        .execute(conn)
        .await
        .map(drop)
}

/// For a build that starts over.
pub async fn clear(conn: &mut PgConnection, ids: &[Uuid]) -> Result<(), sqlx::Error> {
    sqlx::query("DELETE FROM build_log_chunks WHERE deployment_id = ANY($1)")
        .bind(ids)
        .execute(conn)
        .await
        .map(drop)
}

/// A cut log starts at its first whole line.
pub async fn text(db: impl PgExecutor<'_>, id: Uuid, cut: bool) -> Result<String, sqlx::Error> {
    let text = sqlx::query_scalar::<_, String>(
        "SELECT COALESCE(string_agg(text, '' ORDER BY id), '') FROM build_log_chunks
         WHERE deployment_id = $1",
    )
    .bind(id)
    .fetch_one(db)
    .await?;
    if !cut {
        return Ok(text);
    }
    Ok(match text.find('\n') {
        Some(at) if at + 1 < text.len() => text[at + 1..].to_owned(),
        _ => text,
    })
}
