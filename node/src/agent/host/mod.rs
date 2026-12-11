mod disk;
mod proc;

use std::io;
use std::path::{Path, PathBuf};

use meridian_proto::agent::line::HostStats;
use meridian_proto::agent::snapshot::HostMemory;

use crate::docker::round_to;
use proc::{CpuTimes, Malformed};

const HOST_PROC: &str = "/host/proc";
/// Bind-mounted from the host, so it sits on the root filesystem.
const HOST_DISK_PATH: &str = "/host/etc/hostname";
/// `/host/proc/net` is the agent's own namespace, so read init's; no fallback, as the bridge's would be silently wrong.
const NET_DEV: &str = "1/net/dev";

#[derive(Debug, thiserror::Error)]
pub enum HostError {
    #[error("read {}", path.display())]
    Read {
        path: PathBuf,
        #[source]
        source: io::Error,
    },
    #[error(transparent)]
    Malformed(#[from] Malformed),
}

/// CPU is a rate, so it keeps the previous reading; each user has its own.
#[derive(Debug)]
pub struct HostMetrics {
    prev: Option<CpuTimes>,
}

impl HostMetrics {
    pub fn new() -> Self {
        Self { prev: None }
    }

    pub async fn reset(&mut self) {
        self.prev = self.read_stat().await.ok().map(|(times, _)| times);
    }

    pub async fn sample(&mut self) -> Option<HostStats> {
        let Ok((cur, cores)) = self.read_stat().await else {
            self.prev = None;
            return None;
        };
        let prev = self.prev.replace(cur)?;
        let (memory_used, memory_total) =
            proc::parse_meminfo(&self.read("meminfo").await.ok()?).ok()?;
        let load1 = proc::parse_loadavg(&self.read("loadavg").await.ok()?).ok()?;

        let mut cpu_cores = 0.0;
        if cur.total > prev.total && cur.busy >= prev.busy {
            #[expect(
                clippy::cast_precision_loss,
                reason = "tick counts between two samples are small"
            )]
            let busy = (cur.busy - prev.busy) as f64 / (cur.total - prev.total) as f64;
            cpu_cores = round_to(busy * f64::from(cores), 3);
        }
        let disk = disk_usage().await;
        Some(HostStats {
            cpu_cores,
            cores,
            memory_used,
            memory_total,
            load1,
            disk_used: disk.map(|usage| usage.used),
            disk_total: disk.map(|usage| usage.total),
        })
    }

    pub async fn read_net(&self) -> Result<(u64, u64), HostError> {
        Ok(proc::parse_net_dev(&self.read(NET_DEV).await?)?)
    }

    async fn read_stat(&self) -> Result<(CpuTimes, u32), HostError> {
        Ok(proc::parse_stat(&self.read("stat").await?)?)
    }

    async fn read(&self, name: &str) -> Result<String, HostError> {
        read(name).await
    }
}

pub async fn memory() -> Option<HostMemory> {
    let meminfo = read("meminfo").await.ok()?;
    let (memory_used, memory_total) = proc::parse_meminfo(&meminfo).ok()?;
    Some(HostMemory {
        memory_used,
        memory_total,
    })
}

async fn disk_usage() -> Option<disk::Usage> {
    tokio::task::spawn_blocking(|| disk::usage(Path::new(HOST_DISK_PATH)).ok())
        .await
        .ok()
        .flatten()
}

async fn read(name: &str) -> Result<String, HostError> {
    let path = Path::new(HOST_PROC).join(name);
    tokio::fs::read_to_string(&path)
        .await
        .map_err(|source| HostError::Read { path, source })
}
