//! A service's stored variables, opened and replaced, and whether they
//! changed since its newest deployment.

use std::collections::BTreeMap;
use uuid::Uuid;

use sqlx::PgConnection;
use time::OffsetDateTime;

use super::DeployError;
use super::row::newest_snapshot;
use crate::service::{self, Service};
use crate::vault::Vault;

/// A service's variables, opened. Without a vault, a service with none has
/// none, and one with any can't be read.
pub async fn variables(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    service_id: Uuid,
) -> Result<BTreeMap<String, String>, DeployError> {
    let rows = sqlx::query_as::<_, (String, Vec<u8>)>(
        "SELECT name, value FROM variables WHERE service_id = $1 ORDER BY name",
    )
    .bind(service_id)
    .fetch_all(&mut *conn)
    .await?;
    let mut vars = BTreeMap::new();
    if rows.is_empty() {
        return Ok(vars);
    }
    let vault = vault.ok_or(DeployError::NoVault)?;
    for (name, sealed) in rows {
        let value = service::open_variable(vault, service_id, &name, &sealed)?;
        vars.insert(name, value);
    }
    Ok(vars)
}

/// Replaces a service's variables, without marking them changed. Pass a
/// write transaction.
pub async fn set_variables(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    service_id: Uuid,
    vars: &BTreeMap<String, String>,
    now: OffsetDateTime,
) -> Result<(), DeployError> {
    let vault = match vault {
        Some(vault) => Some(vault),
        None if vars.is_empty() => None,
        None => return Err(DeployError::NoVault),
    };
    sqlx::query("DELETE FROM variables WHERE service_id = $1")
        .bind(service_id)
        .execute(&mut *conn)
        .await?;
    let Some(vault) = vault else { return Ok(()) };
    if vars.is_empty() {
        return Ok(());
    }
    let names: Vec<&str> = vars.keys().map(String::as_str).collect();
    let values = vars
        .iter()
        .map(|(name, value)| service::seal_variable(vault, service_id, name, value))
        .collect::<Result<Vec<_>, _>>()?;
    sqlx::query(
        "INSERT INTO variables (service_id, name, value, updated_at)
         SELECT $1, name, value, $4 FROM UNNEST($2::text[], $3::bytea[]) AS v(name, value)",
    )
    .bind(service_id)
    .bind(&names)
    .bind(&values)
    .bind(now)
    .execute(&mut *conn)
    .await?;
    Ok(())
}

/// Seals the service's variables, as they are now, for a deployment.
/// Without a vault, a service with no variables has none.
pub(super) async fn snapshot(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    service_id: Uuid,
) -> Result<Option<Vec<u8>>, DeployError> {
    let vars = variables(conn, vault, service_id).await?;
    let Some(vault) = vault else { return Ok(None) };
    Ok(Some(service::seal_deployment_variables(
        vault, service_id, &vars,
    )?))
}

/// Whether the service's variables changed since its newest deployment.
/// Times are whole seconds, so variables set in the second a deployment was
/// made are compared with what it sealed: by time alone, a quick edit right
/// after a deploy would be lost, or one just before it shown twice.
pub async fn pending_variables(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    svc: &Service,
) -> Result<bool, DeployError> {
    let Some(changed) = svc.variables_changed_at else {
        return Ok(false);
    };
    let Some((made, sealed)) = newest_snapshot(&mut *conn, svc.id).await? else {
        return Ok(true);
    };
    if changed != made {
        return Ok(changed > made);
    }
    Ok(!sealed_as_now(conn, vault, svc.id, sealed.as_deref()).await?)
}

/// Whether the service's variables are now what a deployment sealed. Without
/// a vault only a deployment that sealed none can be told to match, as a
/// service can then have none.
pub(super) async fn sealed_as_now(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    service_id: Uuid,
    sealed: Option<&[u8]>,
) -> Result<bool, DeployError> {
    let Some(vault) = vault else {
        return Ok(sealed.is_none());
    };
    let deployed = match sealed {
        Some(sealed) => service::open_deployment_variables(vault, service_id, sealed)?,
        None => BTreeMap::new(),
    };
    Ok(variables(conn, Some(vault), service_id).await? == deployed)
}
