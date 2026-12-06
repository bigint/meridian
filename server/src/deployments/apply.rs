//! Applying a service's staged changes, redeploying it as it is set, and
//! building its branch's newest commit or pulling its image's tag.

use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::queue::{Request, enqueue};
use super::row::{self, Deployment, New};
use super::variables::{pending_variables, sealed_as_now, snapshot};
use super::{DeployError, Kind, Status};
use crate::service::{self, Service, Settings, Source, SourceKind};
use crate::store::Store;
use crate::vault::Vault;
use crate::{registry, servers};

/// A branch's newest commit, as GitHub has it now.
#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Head {
    pub sha: String,
    /// Its message, when it was read with it.
    pub message: Option<String>,
}

/// What applying a service's staged changes would do.
struct Staged {
    next: Settings,
    /// Whether a repository service builds a branch head.
    build: bool,
}

/// Reads what applying `svc`'s staged changes would do:
/// [`DeployError::NothingToApply`] when nothing is staged.
async fn stage(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    svc: &Service,
) -> Result<Staged, DeployError> {
    let pending = pending_variables(conn, vault, svc).await?;
    let old = &svc.settings.0;
    let next = match &svc.draft {
        Some(draft) => draft.0.clone(),
        None if pending || svc.draft_nodes.is_some() => old.clone(),
        None => return Err(DeployError::NothingToApply),
    };
    let has_image = row::active(&mut *conn, svc.id)
        .await?
        .is_some_and(|d| d.image.is_some());
    let build = next.source.kind == SourceKind::Repo && (old.needs_build(&next) || !has_image);
    Ok(Staged { next, build })
}

/// Whether applying the service's staged changes builds a branch head, and
/// from which source, so the caller can read that head from GitHub, or pin
/// an image service's image, for [`apply`].
pub async fn build_source(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
    service_id: Uuid,
) -> Result<(Source, bool), DeployError> {
    let svc = service::get(&mut *conn, service_id)
        .await?
        .ok_or(DeployError::NotFound)?;
    let staged = stage(conn, vault, &svc).await?;
    Ok((staged.next.source, staged.build))
}

/// Promotes the service's staged settings, and deploys to its staged
/// nodes, the ones still live: the deployment carries them, and they become
/// the service's own once it goes live (see `desired`). Until then, and
/// should it fail, the service runs where it ran. When the settings need a
/// new image it
/// queues a build of `head`, read from `source` by [`build_source`], which
/// becomes the service's last head, or of the last head when `head` is
/// `None`. Otherwise it deploys as [`redeploy`] does, with the new settings
/// and variables: a variable change alone builds the newest commit again,
/// since a build sees the variables. When the staged repository or branch
/// is no longer `source`'s, [`DeployError::SourceChanged`]. An image
/// service deploys `image`, the staged image pinned (see [`Request::image`]).
pub async fn apply(
    store: &Store,
    vault: Option<&Vault>,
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
    let nodes = match svc.draft_nodes.take() {
        Some(mut nodes) => {
            sqlx::query("UPDATE services SET draft_nodes = NULL WHERE id = $1")
                .bind(svc.id)
                .execute(&mut *tx)
                .await?;
            let live = servers::live_nodes(&mut *tx).await?;
            nodes.retain(|id| live.iter().any(|n| n.id == *id));
            Some(nodes).filter(|nodes| !nodes.is_empty())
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
    // It runs on the staged nodes, whether it was made just now or is a
    // build already on its way as the service is set.
    if let Some(nodes) = nodes {
        sqlx::query("UPDATE deployments SET nodes = $1 WHERE id = $2")
            .bind(&nodes)
            .bind(deployment.id)
            .execute(&mut *tx)
            .await?;
        deployment.nodes = Some(nodes);
    }
    tx.commit().await?;
    Ok(deployment)
}

/// Deploys the service again as it is set now, with its current settings
/// and variables. A repository service takes its newest deployment from the
/// repository and branch it builds now, the newest one on its way or else
/// the active one, and runs its image again when it was built as the
/// service is set; otherwise it builds that deployment's commit again, so a
/// push still building, or changed variables, aren't left out. One still
/// queued or building as the service is set is returned as it is, not
/// built twice; one that isn't is cancelled for the new build. With no such
/// deployment it builds the last head. An image service deploys `image`,
/// its image pinned just now (see [`Request::image`]).
pub async fn redeploy(
    store: &Store,
    vault: Option<&Vault>,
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

/// Builds `head`, the newest commit of `source`'s branch, with the
/// service's settings and variables as they are, whether auto-deploy is on
/// or not. Only a repository service has commits to build
/// ([`DeployError::NotRepository`]); when its repository or branch is no
/// longer `source`'s, [`DeployError::SourceChanged`].
pub async fn deploy_latest(
    store: &Store,
    vault: Option<&Vault>,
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

/// What [`pull_latest`] did.
pub enum Pulled {
    /// The image was new: the deployment that runs it.
    New(Deployment),
    /// The service already runs, or is on its way to run, that image.
    Running(Deployment),
}

/// Deploys an image service's tag as `pinned`, the digest it names now,
/// unless the service already runs it or is deploying it: then that
/// deployment is the answer and nothing starts. Only an image service has
/// a tag to pull ([`DeployError::NotImage`]); when its image is no longer
/// the one `pinned` pins, [`DeployError::SourceChanged`].
pub async fn pull_latest(
    store: &Store,
    vault: Option<&Vault>,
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

/// How [`redeploy_tx`] deploys.
struct Redeploy<'a> {
    /// What the deployment is recorded as, whether it builds or not.
    kind: Kind,
    actor: Uuid,
    /// Whether a repository service builds a branch head, even with an
    /// image to run.
    build: bool,
    /// The commit to build; `None` is the service's last head.
    head: Option<&'a Head>,
    /// An image service's image, pinned (see [`Request::image`]).
    image: Option<&'a str>,
}

/// Deploys `svc`'s settings as stored. A repository service builds the
/// head, or its last head, when asked to or when it has no deployment to go
/// on. Otherwise it goes on from its newest deployment built from the
/// repository and branch it builds now: the newest one still on its way
/// past the active one, or the active one. Whether it builds or not, the
/// one on its way, still queued or building, is returned as it is when it
/// was made as the service is set now, of the commit a build asks for, and
/// else cancelled, so the two never both land. One with an image runs it
/// again when it was built as the service is set now; else its commit is
/// built again. An image service always takes its settings' image, pinned
/// to the digest its tag names now. A deployment that goes straight to
/// deploying replaces the older ones still deploying.
async fn redeploy_tx(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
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
        // The commit asked for: a build takes the head given or else the
        // last head; a redeploy takes whatever commit is on its way.
        let sha = match head {
            Some(head) => Some(head.sha.as_str()),
            None if build => last,
            None => None,
        };
        // Whether or not this builds, the one on its way is either the
        // deployment asked for already or cancelled for the new one.
        if unbuilt_as_set(conn, vault, svc, d, sha, now).await? {
            return Ok(d.clone());
        }
    }
    // A build takes the commit asked for; a redeploy goes on from the
    // newest deployment.
    let newest = if build {
        None
    } else {
        coming.or_else(|| active.clone().filter(|d| current(svc, d)))
    };
    let Some(running) = built_as_set(conn, vault, svc, newest.as_ref()).await? else {
        let (sha, message, branch_head) = match (head, &newest) {
            (Some(head), _) if is_repo => (Some(head.sha.as_str()), head.message.as_deref(), true),
            // A commit on its way or running is built again as the service
            // is set now, whatever the branch's head is by now.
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
            variables: variables.as_deref(),
            status: Status::Deploying,
            created_at: now,
        },
    )
    .await?;
    // It replaces older images not yet running, as a build's does when it
    // lands.
    row::cancel_older_deploying(&mut *conn, svc.id, deployment.id, now).await?;
    Ok(deployment)
}

/// Whether `d` was built from the repository and branch `svc` builds now.
/// Only such a deployment goes on: another branch's commit would deploy as
/// this one's, and another repository doesn't have it.
fn current(svc: &Service, d: &Deployment) -> bool {
    d.commit_sha.is_some() && d.settings.source.same_branch(&svc.settings.source)
}

/// A repository service's newest deployment on its way past `active`,
/// queued, building or deploying, when it is [`current`].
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

/// `newest` when its image runs `svc` as it is set now: it has one, built
/// with the same build settings and the same variables, which a build
/// sees. A queued or building deployment has no image yet.
async fn built_as_set<'a>(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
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

/// Whether `d`, still queued or building, was made as `svc` is set now, with
/// the same settings and variables, of `sha` when one is asked for: it is
/// then the deployment asked for already, and another would build and roll
/// out the same again. One that wasn't is cancelled, its builder hearing so
/// at its next log post, as the one made instead replaces it: it would
/// otherwise land first and go out before it.
async fn unbuilt_as_set(
    conn: &mut PgConnection,
    vault: Option<&Vault>,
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
