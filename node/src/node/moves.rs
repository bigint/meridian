use std::collections::{BTreeMap, HashMap};
use std::path::Path;
use uuid::Uuid;

use bytes::{Bytes, BytesMut};
use futures_util::{StreamExt as _, TryStreamExt as _, stream};
use meridian_proto::container::{APP_LABEL, PROJECT_ID_LABEL, SERVICE_ID_LABEL, app_name};
use meridian_proto::node::{Desired, Export, Unit, volume_name};
use meridian_proto::runtime::report;

use super::deploy::Target;
use super::docker::{DockerError, State};
use super::proxy::STOP_TIMEOUT;
use super::reconcile::{Node, PassError};
use crate::meridian::MeridianError;

const BLOCK: usize = 512;

#[derive(Debug, thiserror::Error)]
pub enum MoveError {
    #[error(transparent)]
    Docker(#[from] DockerError),
    #[error(transparent)]
    Meridian(#[from] MeridianError),
    #[error("no container of the service is on this server")]
    NoContainer,
    #[error("its container doesn't mount volume {0}")]
    NotMounted(String),
    #[error("a container of the service runs here: {0}")]
    Running(String),
    #[error("the unit has no volume")]
    NoVolume,
    #[error("read the volume's data from Meridian")]
    Read(#[source] reqwest::Error),
    #[error("write the volume's root")]
    Root(#[source] std::io::Error),
}

impl Node {
    // A failed move redeploys the service here: nothing else would start it.
    pub(super) async fn exports(&mut self, desired: &Desired) -> Result<(), PassError> {
        let listed: BTreeMap<Uuid, Uuid> = desired
            .exports
            .iter()
            .map(|export| (export.service, export.deployment))
            .collect();
        let over: Vec<Uuid> = self
            .state
            .exporting
            .iter()
            .filter(|(service, deployment)| listed.get(service) != Some(deployment))
            .map(|(service, _)| *service)
            .collect();
        for service in over {
            self.state.exporting.remove(&service);
            for record in self.state.units.values_mut() {
                if record.service == service {
                    record.fingerprint.clear();
                }
            }
            tracing::info!(%service, "no longer moving off this server");
        }
        for export in &desired.exports {
            if self
                .state
                .exporting
                .insert(export.service, export.deployment)
                != Some(export.deployment)
            {
                tracing::info!(
                    service = %export.service,
                    "moving off this server with deployment {}: stopping it",
                    export.deployment
                );
            }
        }
        self.store.save(&self.state).await?;
        for export in &desired.exports {
            self.check_cancelled()?;
            let sent = self.export(export).await;
            self.check_cancelled()?;
            let Err(err) = sent else {
                continue;
            };
            let error = report(&err);
            tracing::warn!(service = %export.service, "move: {error}");
            if export.upload
                && let Err(err) = self.api.volume_failed(export.deployment, &error).await
            {
                tracing::warn!(service = %export.service, "move: {}", report(&err));
            }
        }
        Ok(())
    }

    async fn export(&self, export: &Export) -> Result<(), MoveError> {
        let app = app_name(export.service);
        let containers = self.engine.list(&[(APP_LABEL, &app)]).await?;
        for container in &containers {
            if !matches!(
                container.state,
                State::Created | State::Exited | State::Dead
            ) {
                self.engine.retire(&container.id, STOP_TIMEOUT).await?;
                tracing::info!(service = %export.service, "stopped {}", container.name);
            }
        }
        if !export.upload {
            return Ok(());
        }
        let newest = containers
            .iter()
            .max_by_key(|container| container.created)
            .ok_or(MoveError::NoContainer)?;
        let volume = volume_name(export.volume);
        let path = self
            .engine
            .mount_of(&newest.id, &volume)
            .await?
            .ok_or(MoveError::NotMounted(volume))?;
        tracing::info!(service = %export.service, "sending its volume at {path} to Meridian");
        let archive = reqwest::Body::wrap_stream(self.engine.archive(&newest.id, &path));
        self.api.send_volume(export.deployment, archive).await?;
        tracing::info!(service = %export.service, "sent its volume");
        Ok(())
    }

    pub(super) fn restores_over(&mut self, desired: &Desired) {
        let moving: HashMap<Uuid, Uuid> = desired
            .units
            .iter()
            .filter_map(|unit| Some((unit.service, unit.volume_from?)))
            .collect();
        self.state
            .restored
            .retain(|service, deployment| moving.get(service) == Some(deployment));
    }

    pub(super) fn restore_due(&self, unit: &Unit) -> bool {
        unit.volume_from
            .is_some_and(|from| self.state.restored.get(&unit.service) != Some(&from))
    }

    pub(super) async fn restore(&mut self, unit: &Unit) -> Result<(), MoveError> {
        let Some(from) = unit.volume_from.filter(|_| self.restore_due(unit)) else {
            return Ok(());
        };
        let path = unit.volume.as_deref().ok_or(MoveError::NoVolume)?;
        let target = Target::new(unit);
        let app = app_name(unit.service);
        let volume = volume_name(unit.volume_id.ok_or(MoveError::NoVolume)?);
        tracing::info!(unit = %unit.key, "making its volume from the old node's data");
        self.engine
            .pull(
                &target.reference,
                unit.registry_auth.as_ref(),
                &self.shutdown,
            )
            .await?;
        let containers = self.engine.list(&[(APP_LABEL, &app)]).await?;
        if let Some(running) = containers
            .iter()
            .find(|c| !matches!(c.state, State::Created | State::Exited | State::Dead))
        {
            return Err(MoveError::Running(running.name.clone()));
        }
        for container in &containers {
            self.engine.remove(&container.id).await?;
        }
        let holder_name = format!("{app}-restore");
        self.engine.remove(&holder_name).await?;
        self.engine.remove_volume(&volume).await?;
        let labels = HashMap::from([
            (SERVICE_ID_LABEL.to_owned(), unit.service.to_string()),
            (PROJECT_ID_LABEL.to_owned(), unit.project.to_string()),
        ]);
        self.engine.ensure_volume(&volume, labels).await?;
        let holder = self
            .engine
            .create_holder(&holder_name, &target.reference, &volume, path)
            .await?;
        let unpacked = self.unpack(&holder, from, path).await;
        if let Err(err) = self.engine.remove(&holder).await {
            tracing::warn!(unit = %unit.key, "{}", report(&err));
        }
        unpacked?;
        self.state.restored.insert(unit.service, from);
        tracing::info!(unit = %unit.key, "made its volume from the old node's data");
        Ok(())
    }

    // Docker leaves `path` itself as made, so its owner and mode come from the archive's first entry.
    async fn unpack(&self, holder: &str, from: Uuid, path: &str) -> Result<(), MoveError> {
        let response = self.api.fetch_volume(from).await?;
        let mut body = response.bytes_stream();
        let mut head = BytesMut::new();
        while head.len() < BLOCK {
            match body.next().await {
                Some(chunk) => head.extend_from_slice(&chunk.map_err(MoveError::Read)?),
                None => break,
            }
        }
        let head = head.freeze();
        let root = (head.len() >= BLOCK)
            .then(|| tar::Header::from_byte_slice(&head[..BLOCK]).clone())
            .filter(|header| header.entry_type().is_dir());
        let rest = body.map_err(std::io::Error::other);
        let tar = stream::once(async move { Ok::<Bytes, std::io::Error>(head) }).chain(rest);
        self.engine.unpack(holder, path, tar).await?;
        let Some(root) = root else {
            return Ok(());
        };
        let (parent, name) = split(path);
        let entry = root_entry(&root, name)?;
        self.engine
            .unpack(
                holder,
                parent,
                stream::once(async move { Ok::<Bytes, std::io::Error>(entry) }),
            )
            .await?;
        Ok(())
    }
}

fn split(path: &str) -> (&str, &str) {
    let path = path.trim_end_matches('/');
    match path.rsplit_once('/') {
        Some(("", name)) => ("/", name),
        Some((parent, name)) => (parent, name),
        None => ("/", path),
    }
}

fn root_entry(root: &tar::Header, name: &str) -> Result<Bytes, MoveError> {
    let mut header = tar::Header::new_gnu();
    header.set_entry_type(tar::EntryType::Directory);
    header.set_size(0);
    header.set_mode(root.mode().map_err(MoveError::Root)?);
    header.set_uid(root.uid().map_err(MoveError::Root)?);
    header.set_gid(root.gid().map_err(MoveError::Root)?);
    header.set_mtime(root.mtime().map_err(MoveError::Root)?);
    let mut builder = tar::Builder::new(Vec::new());
    builder
        .append_data(&mut header, Path::new(name), std::io::empty())
        .map_err(MoveError::Root)?;
    builder
        .into_inner()
        .map(Bytes::from)
        .map_err(MoveError::Root)
}
