use std::collections::HashMap;
use std::net::Ipv4Addr;

use bollard::models::{
    ContainerCreateBody, EndpointIpamConfig, EndpointSettings, HealthConfig, HostConfig,
    HostConfigLogConfig, NetworkingConfig,
};
use bollard::query_parameters::CreateContainerOptions;

use super::Spec;
use crate::docker::{DockerError, Engine, api, status};

impl Engine {
    // Logs rotate at 10 MB, three files: Docker's default keeps them forever.
    pub async fn create(&self, name: &str, spec: Spec) -> Result<String, DockerError> {
        // Only a network of its own gives it an endpoint.
        let endpoint =
            (spec.network != "host" && !spec.network.starts_with("container:")).then(|| {
                HashMap::from([(
                    spec.network.clone(),
                    EndpointSettings {
                        aliases: (!spec.aliases.is_empty()).then_some(spec.aliases),
                        ipam_config: spec.address.map(ipam),
                        ..Default::default()
                    },
                )])
            });
        let body = ContainerCreateBody {
            image: Some(spec.image),
            entrypoint: (!spec.entrypoint.is_empty()).then_some(spec.entrypoint),
            cmd: (!spec.cmd.is_empty()).then_some(spec.cmd),
            env: Some(spec.env),
            labels: Some(spec.labels),
            healthcheck: (!spec.healthcheck).then(|| HealthConfig {
                test: Some(vec!["NONE".to_owned()]),
                ..Default::default()
            }),
            stop_timeout: spec
                .stop_timeout
                .map(|timeout| i64::try_from(timeout.as_secs()).unwrap_or(i64::MAX)),
            host_config: Some(HostConfig {
                binds: Some(spec.binds),
                cap_drop: (!spec.cap_drop.is_empty()).then_some(spec.cap_drop),
                sysctls: (!spec.sysctls.is_empty()).then_some(spec.sysctls),
                restart_policy: Some(spec.restart.policy()),
                log_config: Some(HostConfigLogConfig {
                    typ: Some("json-file".to_owned()),
                    config: Some(HashMap::from([
                        ("max-size".to_owned(), "10m".to_owned()),
                        ("max-file".to_owned(), "3".to_owned()),
                    ])),
                }),
                network_mode: Some(spec.network),
                dns: (!spec.dns.is_empty())
                    .then(|| spec.dns.iter().map(ToString::to_string).collect()),
                memory: spec.limits.memory,
                memory_swap: spec.limits.memory,
                nano_cpus: spec.limits.nano_cpus,
                pids_limit: spec.limits.pids,
                ..Default::default()
            }),
            networking_config: endpoint.map(|endpoints| NetworkingConfig {
                endpoints_config: Some(endpoints),
            }),
            ..Default::default()
        };
        let options = CreateContainerOptions {
            name: Some(name.to_owned()),
            ..Default::default()
        };
        match self.docker.create_container(Some(options), body).await {
            Ok(created) => Ok(created.id),
            Err(err) if status(&err) == Some(409) => Err(DockerError::NameTaken {
                name: name.to_owned(),
            }),
            Err(err) => Err(api(format!("create {name}"), err)),
        }
    }
}

fn ipam(address: Ipv4Addr) -> EndpointIpamConfig {
    EndpointIpamConfig {
        ipv4_address: Some(address.to_string()),
        ..Default::default()
    }
}
