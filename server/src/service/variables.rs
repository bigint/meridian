use std::collections::BTreeMap;
use uuid::Uuid;

use super::Settings;
use crate::vault::{Binding, Vault, VaultError};

#[derive(Debug, thiserror::Error)]
pub enum VariablesError {
    #[error("service {service}: variables")]
    Vault {
        service: Uuid,
        #[source]
        source: VaultError,
    },
    #[error("service {service}: variables")]
    Json {
        service: Uuid,
        #[source]
        source: serde_json::Error,
    },
}

#[derive(Clone, Debug, Default)]
pub struct Names {
    pub service: String,
    pub public_domain: String,
    pub private_domain: String,
    pub node: String,
    pub region: String,
    pub replica: Uuid,
    pub commit: String,
}

/// Meridian's own names win over any the user set.
pub fn env(
    settings: &Settings,
    vars: &BTreeMap<String, String>,
    names: &Names,
) -> BTreeMap<String, String> {
    let mut env = vars.clone();
    env.insert("PORT".to_owned(), settings.port.to_string());
    env.insert("MERIDIAN_SERVICE_NAME".to_owned(), names.service.clone());
    env.insert(
        "MERIDIAN_PRIVATE_DOMAIN".to_owned(),
        names.private_domain.clone(),
    );
    env.insert("MERIDIAN_NODE_NAME".to_owned(), names.node.clone());
    env.insert("MERIDIAN_REPLICA_ID".to_owned(), names.replica.to_string());
    if !names.region.is_empty() {
        env.insert("MERIDIAN_REGION".to_owned(), names.region.clone());
    }
    if !names.commit.is_empty() {
        env.insert("MERIDIAN_GIT_COMMIT_SHA".to_owned(), names.commit.clone());
    }
    if !names.public_domain.is_empty() {
        env.insert(
            "MERIDIAN_PUBLIC_DOMAIN".to_owned(),
            names.public_domain.clone(),
        );
    }
    env
}

/// Bound to the service: they open for no other.
pub fn seal_deployment_variables(
    vault: &Vault,
    service: Uuid,
    vars: &BTreeMap<String, String>,
) -> Result<Vec<u8>, VariablesError> {
    let plain =
        serde_json::to_vec(vars).map_err(|source| VariablesError::Json { service, source })?;
    vault
        .seal(Binding::Deployment { service }, &plain)
        .map_err(|source| VariablesError::Vault { service, source })
}

pub fn open_deployment_variables(
    vault: &Vault,
    service: Uuid,
    sealed: &[u8],
) -> Result<BTreeMap<String, String>, VariablesError> {
    let plain = vault
        .open(Binding::Deployment { service }, sealed)
        .map_err(|source| VariablesError::Vault { service, source })?;
    serde_json::from_slice(&plain).map_err(|source| VariablesError::Json { service, source })
}

pub fn seal_variable(
    vault: &Vault,
    service: Uuid,
    name: &str,
    value: &str,
) -> Result<Vec<u8>, VariablesError> {
    vault
        .seal_str(Binding::Variable { service, name }, value)
        .map_err(|source| VariablesError::Vault { service, source })
}

pub fn open_variable(
    vault: &Vault,
    service: Uuid,
    name: &str,
    sealed: &[u8],
) -> Result<String, VariablesError> {
    vault
        .open_str(Binding::Variable { service, name }, sealed)
        .map_err(|source| VariablesError::Vault { service, source })
}
