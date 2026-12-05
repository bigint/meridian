//! Applying a service's staged changes, redeploying it as it is set, and
//! building its branch's newest commit.

use serde_json::json;
use sqlx::PgConnection;
use time::OffsetDateTime;
use uuid::Uuid;

use super::queue::{Request, enqueue};
use super::row::{self, Deployment, New};
use super::variables::{pending_variables, sealed_as_now, snapshot};
use super::{DeployError, Kind, Status};
use crate::events::{self, Event, Subject, SubjectType};
use crate::service::{self, KIND_REPO, Service, Settings, Source};
use crate::store::Store;
use crate::vault::Vault;

/// A branch's newest commit, as GitHub has it now.
#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Head {
    pub sha: String,
    pub message: String,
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
        None if pending => old.clone(),
        None => return Err(DeployError::NothingToApply),
    };
    let has_image = row::active(&mut *conn, svc.id)
        .await?
        .is_some_and(|d| !d.image.is_empty());
    let build = next.source.kind == KIND_REPO && (old.needs_build(&next) || !has_image);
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

/// Promotes the service's staged settings. When they need a new image it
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
    image: &str,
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
    let deployment = redeploy_tx(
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
    image: &str,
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
    if svc.settings.source.kind != KIND_REPO {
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
            image: "",
        },
        now,
    )
    .await?;
    tx.commit().await?;
    Ok(deployment)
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
    image: &'a str,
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
    let is_repo = svc.settings.source.kind == KIND_REPO;
    // An image service's last head is an image, not a commit.
    let last = if is_repo {
        svc.last_head.as_deref().unwrap_or_default()
    } else {
        ""
    };
    let coming = coming(conn, svc, active.as_ref()).await?;
    if let Some(d) = &coming {
        // The commit asked for: a build takes the head given or else the
        // last head; a redeploy takes whatever commit is on its way.
        let sha = match head {
            Some(head) => Some(head.sha.as_str()),
            None if build => Some(last),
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
            (Some(head), _) if is_repo => (head.sha.as_str(), head.message.as_str(), true),
            // A commit on its way or running is built again as the service
            // is set now, whatever the branch's head is by now.
            (_, Some(newest)) => (
                newest.commit_sha.as_str(),
                newest.commit_message.as_str(),
                false,
            ),
            _ => {
                let message = active
                    .as_ref()
                    .filter(|d| d.commit_sha == last)
                    .map_or("", |d| d.commit_message.as_str());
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
    row::cancel_queued(&mut *conn, svc.id, Uuid::nil(), now).await?;
    let deployment = row::create(
        conn,
        New {
            service_id: svc.id,
            actor_id: Some(actor),
            kind,
            commit_sha: &running.commit_sha,
            commit_message: &running.commit_message,
            image: &running.image,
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
    let mut details = events::summary(format!("Redeployed {}", svc.name));
    details.insert("deployment_id".to_owned(), json!(deployment.id));
    details.insert("kind".to_owned(), json!(kind.as_str()));
    events::record(
        &mut *conn,
        Event {
            action: "deployment.queued",
            actor: Some(actor),
            subject: Some(Subject {
                kind: SubjectType::Service,
                id: svc.id,
            }),
            details,
            at: now,
        },
    )
    .await?;
    Ok(deployment)
}

/// Whether `d` was built from the repository and branch `svc` builds now.
/// Only such a deployment goes on: another branch's commit would deploy as
/// this one's, and another repository doesn't have it.
fn current(svc: &Service, d: &Deployment) -> bool {
    !d.commit_sha.is_empty() && d.settings.source.same_branch(&svc.settings.source)
}

/// A repository service's newest deployment on its way past `active`,
/// queued, building or deploying, when it is [`current`].
async fn coming(
    conn: &mut PgConnection,
    svc: &Service,
    active: Option<&Deployment>,
) -> Result<Option<Deployment>, DeployError> {
    if svc.settings.source.kind != KIND_REPO {
        return Ok(None);
    }
    let after = active.map_or(Uuid::nil(), |d| d.id);
    let d = row::coming(&mut *conn, svc.id, after).await?;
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
    if d.image.is_empty() || d.settings.0.needs_build(&svc.settings.0) {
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
    if sha.is_none_or(|sha| d.commit_sha == sha)
        && d.settings.0 == svc.settings.0
        && sealed_as_now(conn, vault, svc.id, d.variables.as_deref()).await?
    {
        return Ok(true);
    }
    row::cancel(&mut *conn, d.id, now).await?;
    Ok(false)
}
