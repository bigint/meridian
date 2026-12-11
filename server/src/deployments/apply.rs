use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::queue::{Request, enqueue};
use super::row::{self, Deployment, New};
use super::variables::{pending_variables, sealed_as_now, snapshot};
use super::{DeployError, Kind, Status};
use crate::placement::{Targets, choose};
use crate::registry;
use crate::service::{self, Service, Settings, Source, SourceKind};
use crate::store::Store;
use crate::vault::Vault;

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Head {
    pub sha: String,
    pub message: Option<String>,
}

struct Staged {
    next: Settings,
    build: bool,
}

async fn stage(
    conn: &mut PgConnection,
    vault: &Vault,
    svc: &Service,
) -> Result<Staged, DeployError> {
    let pending = pending_variables(conn, vault, svc).await?;
    let old = &svc.settings.0;
    let next = match &svc.draft {
        Some(draft) => draft.0.clone(),
        None if pending || svc.draft_regions.is_some() => old.clone(),
        None => return Err(DeployError::NothingToApply),
    };
    let has_image = row::active(&mut *conn, svc.id)
        .await?
        .is_some_and(|d| d.image.is_some());
    let build = next.source.kind == SourceKind::Repo && (old.needs_build(&next) || !has_image);
    Ok(Staged { next, build })
}

pub async fn build_source(
    conn: &mut PgConnection,
    vault: &Vault,
    service_id: Uuid,
) -> Result<(Source, bool), DeployError> {
    let svc = service::get(&mut *conn, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let staged = stage(conn, vault, &svc).await?;
    Ok((staged.next.source, staged.build))
}

/// A variable change alone rebuilds, since a build sees the variables.
pub async fn apply(
    store: &Store,
    vault: &Vault,
    service_id: Uuid,
    actor: Uuid,
    head: Option<(&Source, &Head)>,
    image: Option<&str>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let mut svc = service::get(&mut *tx, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let staged = stage(&mut tx, vault, &svc).await?;
    let head = match head {
        Some((source, head)) if staged.build => {
            if !staged.next.source.same_branch(source) {
                return Err(DeployError::SourceChanged);
            }
            Some(head)
        }
        _ => None,
    };
    if let Some(draft) = svc.draft.take() {
        service::set_settings(&mut *tx, svc.id, &draft, now).await?;
        svc.settings = draft;
    }
    // Staged regions pick the servers it runs on now, keeping those it runs on that still fit.
    let regions = match svc.draft_regions.take() {
        Some(regions) => {
            sqlx::query("UPDATE services SET draft_regions = NULL WHERE id = $1")
                .bind(svc.id)
                .execute(&mut *tx)
                .await?;
            let mut targets = Targets::of_service(&mut tx, svc.id).await?;
            store.presence().overlay_all(&mut targets.fleet.nodes);
            targets.fleet.mark_stale(now);
            let with_volume = svc.settings.has_volume();
            let nodes = choose(&targets.fleet, &regions.0, targets.of(svc.id), with_volume);
            Some((regions, nodes))
        }
        None => None,
    };
    let mut deployment = redeploy_tx(
        &mut tx,
        vault,
        &svc,
        Redeploy {
            kind: Kind::Manual,
            actor,
            build: staged.build,
            head,
            image,
        },
        now,
    )
    .await?;
    if let Some((regions, nodes)) = regions {
        // With no server left in its regions it stays where it is.
        let nodes = Some(nodes).filter(|nodes| !nodes.is_empty());
        sqlx::query(
            "UPDATE deployments SET nodes = COALESCE($1, nodes), regions = $2 WHERE id = $3",
        )
        .bind(nodes.as_deref())
        .bind(&regions)
        .bind(deployment.id)
        .execute(&mut *tx)
        .await?;
        if nodes.is_some() {
            deployment.nodes = nodes;
        }
        deployment.regions = Some(regions);
    }
    tx.commit().await?;
    Ok(deployment)
}

pub async fn redeploy(
    store: &Store,
    vault: &Vault,
    service_id: Uuid,
    actor: Uuid,
    image: Option<&str>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let svc = service::get(&mut *tx, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let deployment = redeploy_tx(
        &mut tx,
        vault,
        &svc,
        Redeploy {
            kind: Kind::Redeploy,
            actor,
            build: false,
            head: None,
            image,
        },
        now,
    )
    .await?;
    tx.commit().await?;
    Ok(deployment)
}

pub async fn deploy_latest(
    store: &Store,
    vault: &Vault,
    service_id: Uuid,
    actor: Uuid,
    (source, head): (&Source, &Head),
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let mut tx = store.write().await?;
    let svc = service::get(&mut *tx, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    if svc.settings.source.kind != SourceKind::Repo {
        return Err(DeployError::NotRepository);
    }
    if !svc.settings.source.same_branch(source) {
        return Err(DeployError::SourceChanged);
    }
    let deployment = redeploy_tx(
        &mut tx,
        vault,
        &svc,
        Redeploy {
            kind: Kind::Manual,
            actor,
            build: true,
            head: Some(head),
            image: None,
        },
        now,
    )
    .await?;
    tx.commit().await?;
    Ok(deployment)
}

pub enum Pulled {
    New(Deployment),
    Running(Deployment),
}

pub async fn pull_latest(
    store: &Store,
    vault: &Vault,
    service_id: Uuid,
    actor: Uuid,
    pinned: &str,
    now: OffsetDateTime,
) -> Result<Pulled, DeployError> {
    let mut tx = store.write().await?;
    let svc = service::get(&mut *tx, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let Some(image) = svc.settings.source.image() else {
        return Err(DeployError::NotImage);
    };
    if !registry::pins(image, pinned) {
        return Err(DeployError::SourceChanged);
    }
    if let Some(current) = row::current(&mut *tx, service_id).await?
        && current.image.as_deref() == Some(pinned)
    {
        return Ok(Pulled::Running(current));
    }
    let deployment = redeploy_tx(
        &mut tx,
        vault,
        &svc,
        Redeploy {
            kind: Kind::Manual,
            actor,
            build: false,
            head: None,
            image: Some(pinned),
        },
        now,
    )
    .await?;
    tx.commit().await?;
    Ok(Pulled::New(deployment))
}

struct Redeploy<'a> {
    kind: Kind,
    actor: Uuid,
    build: bool,
    head: Option<&'a Head>,
    image: Option<&'a str>,
}

/// A deployment on its way is reused if made as set now, else cancelled, so two never both land.
async fn redeploy_tx(
    conn: &mut PgConnection,
    vault: &Vault,
    svc: &Service,
    how: Redeploy<'_>,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let Redeploy {
        kind,
        actor,
        build,
        head,
        image,
    } = how;
    let active = row::active(&mut *conn, svc.id).await?;
    let is_repo = svc.settings.source.kind == SourceKind::Repo;
    // An image service's last head is an image, not a commit.
    let last = svc.last_head.as_deref().filter(|_| is_repo);
    let coming = coming(conn, svc, active.as_ref()).await?;
    if let Some(d) = &coming {
        let sha = match head {
            Some(head) => Some(head.sha.as_str()),
            None if build => last,
            None => None,
        };
        if unbuilt_as_set(conn, vault, svc, d, sha, now).await? {
            return Ok(d.clone());
        }
    }
    let newest = if build {
        None
    } else {
        coming.or_else(|| active.clone().filter(|d| current(svc, d)))
    };
    let Some(running) = built_as_set(conn, vault, svc, newest.as_ref()).await? else {
        let (sha, message, branch_head) = match (head, &newest) {
            (Some(head), _) if is_repo => (Some(head.sha.as_str()), head.message.as_deref(), true),
            (_, Some(newest)) => (
                newest.commit_sha.as_deref(),
                newest.commit_message.as_deref(),
                false,
            ),
            _ => {
                let message = active
                    .as_ref()
                    .filter(|d| last.is_some() && d.commit_sha.as_deref() == last)
                    .and_then(|d| d.commit_message.as_deref());
                (last, message, true)
            }
        };
        let request = Request {
            service_id: svc.id,
            kind,
            sha,
            message,
            image,
            actor: Some(actor),
        };
        return enqueue(conn, vault, &request, branch_head, now).await;
    };
    deploy_built(conn, vault, svc, (kind, actor), running, now).await
}

async fn deploy_built(
    conn: &mut PgConnection,
    vault: &Vault,
    svc: &Service,
    (kind, actor): (Kind, Uuid),
    running: &Deployment,
    now: OffsetDateTime,
) -> Result<Deployment, DeployError> {
    let variables = snapshot(conn, vault, svc.id).await?;
    row::cancel_queued(&mut *conn, svc.id, None, now).await?;
    let deployment = row::create(
        conn,
        New {
            service_id: svc.id,
            actor_id: Some(actor),
            kind,
            commit_sha: running.commit_sha.as_deref(),
            commit_message: running.commit_message.as_deref(),
            image: running.image.as_deref(),
            settings: &svc.settings,
            variables: Some(&variables),
            status: Status::Deploying,
            created_at: now,
        },
    )
    .await?;
    row::cancel_older_deploying(&mut *conn, svc.id, deployment.id, now).await?;
    Ok(deployment)
}

/// Another branch's commit would deploy under this one's settings.
fn current(svc: &Service, d: &Deployment) -> bool {
    d.commit_sha.is_some() && d.settings.source.same_branch(&svc.settings.source)
}

async fn coming(
    conn: &mut PgConnection,
    svc: &Service,
    active: Option<&Deployment>,
) -> Result<Option<Deployment>, DeployError> {
    if svc.settings.source.kind != SourceKind::Repo {
        return Ok(None);
    }
    let d = row::coming(&mut *conn, svc.id, active.map(|d| d.id)).await?;
    Ok(d.filter(|d| current(svc, d)))
}

async fn built_as_set<'a>(
    conn: &mut PgConnection,
    vault: &Vault,
    svc: &Service,
    newest: Option<&'a Deployment>,
) -> Result<Option<&'a Deployment>, DeployError> {
    let Some(d) = newest else { return Ok(None) };
    if d.image.is_none() || d.settings.0.needs_build(&svc.settings.0) {
        return Ok(None);
    }
    let same = sealed_as_now(conn, vault, svc.id, d.variables.as_deref()).await?;
    Ok(same.then_some(d))
}

/// One not made as set now is cancelled, else it would land and go out before the new one.
async fn unbuilt_as_set(
    conn: &mut PgConnection,
    vault: &Vault,
    svc: &Service,
    d: &Deployment,
    sha: Option<&str>,
    now: OffsetDateTime,
) -> Result<bool, DeployError> {
    if !matches!(d.status, Status::Queued | Status::Building) {
        return Ok(false);
    }
    if sha.is_none_or(|sha| d.commit_sha.as_deref() == Some(sha))
        && d.settings.0 == svc.settings.0
        && sealed_as_now(conn, vault, svc.id, d.variables.as_deref()).await?
    {
        return Ok(true);
    }
    row::cancel(&mut *conn, d.id, now).await?;
    Ok(false)
}
