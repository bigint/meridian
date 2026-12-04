//! Running a command in a container: how meridian-node drives the proxy's CLI.

use bollard::exec::StartExecResults;
use bollard::models::ExecConfig;
use futures_util::StreamExt as _;

use super::{DockerError, Engine, api};

/// The most of an exec's output kept; the rest is read and dropped, so the
/// process never blocks on a full pipe.
const MAX_EXEC_OUTPUT: usize = 1 << 20;

/// What an exec printed, stdout and stderr together, and how it exited.
#[derive(Debug)]
pub struct ExecOutput {
    pub code: i64,
    pub output: String,
}

impl Engine {
    /// Runs `cmd` in running container `container`, returning its exit code
    /// and its output (at most 1 MiB).
    pub async fn exec(&self, container: &str, cmd: &[&str]) -> Result<ExecOutput, DockerError> {
        let action = || format!("exec {} in {container}", cmd.join(" "));
        let options = ExecConfig {
            attach_stdout: Some(true),
            attach_stderr: Some(true),
            cmd: Some(cmd.iter().map(|&arg| arg.to_owned()).collect()),
            ..Default::default()
        };
        let exec = self
            .docker
            .create_exec(container, options)
            .await
            .map_err(|err| api(action(), err))?;
        let started = self
            .docker
            .start_exec(&exec.id, None)
            .await
            .map_err(|err| api(action(), err))?;
        let mut output = Vec::new();
        if let StartExecResults::Attached {
            output: mut stream, ..
        } = started
        {
            while let Some(chunk) = stream.next().await {
                let chunk = chunk.map_err(|err| api(action(), err))?.into_bytes();
                let room = MAX_EXEC_OUTPUT.saturating_sub(output.len());
                output.extend_from_slice(&chunk[..chunk.len().min(room)]);
            }
        }
        let inspected = self
            .docker
            .inspect_exec(&exec.id)
            .await
            .map_err(|err| api(action(), err))?;
        Ok(ExecOutput {
            code: inspected.exit_code.unwrap_or_default(),
            output: String::from_utf8_lossy(&output).into_owned(),
        })
    }
}
