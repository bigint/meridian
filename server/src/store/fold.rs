//! Meridian up to v0.14.0 made its schema in 14 migrations, since folded into `0001_init.sql`. A
//! database they made takes the last of them, then counts as having run the folded one, so
//! `sqlx::migrate!` finds it current. Drop this once every database has started on a later
//! release.

use sqlx::PgPool;
use sqlx::migrate::Migrator;

// Its own advisory lock: every replica may start at once.
const FOLD_LOCK: i64 = 0x6d65_7269_6469_0001;
// v0.14.0's last, and the one after it, which this release folded before it shipped.
const LAST: i64 = 13;
const AFTER_LAST: i64 = 14;
const FOLDED: &str = "DROP INDEX agent_tokens_listing;
ALTER TABLE agent_tokens DROP COLUMN label, DROP COLUMN last_used_at;";
// `tunnels` was `tunnel`, whose constraints kept its name.
const RENAMED: &str = r"DO $$
DECLARE c record;
BEGIN
  FOR c IN SELECT conname FROM pg_constraint
    WHERE conrelid = 'tunnels'::regclass AND conname LIKE 'tunnel\_%'
  LOOP
    EXECUTE format('ALTER TABLE tunnels RENAME CONSTRAINT %I TO %I',
      c.conname, 'tunnels' || substr(c.conname, 7));
  END LOOP;
END $$;";

#[derive(Debug, thiserror::Error)]
pub enum FoldError {
    #[error(
        "the database is at migration {0}, from before v0.14.0: install v0.14.0 first, then this release"
    )]
    TooOld(i64),
    #[error(transparent)]
    Sql(#[from] sqlx::Error),
}

pub async fn fold(pool: &PgPool, migrator: &Migrator) -> Result<(), FoldError> {
    let mut tx = pool.begin().await?;
    sqlx::query("SELECT pg_advisory_xact_lock($1)")
        .bind(FOLD_LOCK)
        .execute(&mut *tx)
        .await?;
    let made: bool = sqlx::query_scalar("SELECT to_regclass('_sqlx_migrations') IS NOT NULL")
        .fetch_one(&mut *tx)
        .await?;
    if !made {
        return Ok(());
    }
    let last: Option<i64> = sqlx::query_scalar("SELECT max(version) FROM _sqlx_migrations")
        .fetch_one(&mut *tx)
        .await?;
    match last {
        None | Some(1) => return Ok(()),
        Some(LAST) => {
            sqlx::raw_sql(FOLDED).execute(&mut *tx).await?;
        }
        Some(AFTER_LAST) => {}
        Some(last) => return Err(FoldError::TooOld(last)),
    }
    sqlx::raw_sql(RENAMED).execute(&mut *tx).await?;
    let init = migrator
        .iter()
        .next()
        .expect("the migrations start with 0001_init.sql");
    sqlx::query("DELETE FROM _sqlx_migrations")
        .execute(&mut *tx)
        .await?;
    sqlx::query(
        "INSERT INTO _sqlx_migrations (version, description, success, checksum, execution_time)
         VALUES ($1, $2, TRUE, $3, 0)",
    )
    .bind(init.version)
    .bind(&*init.description)
    .bind(&*init.checksum)
    .execute(&mut *tx)
    .await?;
    tx.commit().await?;
    tracing::info!("folded the database's migrations into {}", init.version);
    Ok(())
}
