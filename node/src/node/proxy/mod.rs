// The proxy joins a holder container's network, so an upgrade runs old and new side by side at one address.

mod control;
mod lifecycle;
mod spec;

use std::net::Ipv4Addr;
use std::time::Duration;

use meridian_proto::container::PROXY_NAME;
use meridian_proto::duration::format_duration;
use meridian_proto::proxy::client::{ControlClient, ControlError};

use super::docker::{DockerError, Engine, Swap, last_host};
use super::state::Offline;

pub const NETWORK: &str = "meridian";
pub const HOLDER_NAME: &str = "meridian-proxy-net";
const HOLDER_LABEL: &str = "meridian.proxy.holder";
const HOLDER_STOP_TIMEOUT: Duration = Duration::from_secs(5);
const SWAP: Swap = Swap {
    name: PROXY_NAME,
    next: "meridian-proxy-next",
    old: "meridian-proxy-old",
};
pub const STOP_TIMEOUT: Duration = Duration::from_secs(30);
const READY_TIMEOUT: Duration = Duration::from_secs(15);
const READY_INTERVAL: Duration = Duration::from_millis(500);
// A control socket that accepts but never answers mustn't hold up the pass.
const CONTROL_TIMEOUT: Duration = Duration::from_secs(30);

#[derive(Debug, thiserror::Error)]
pub enum ProxyError {
    #[error(transparent)]
    Docker(#[from] DockerError),
    #[error("{PROXY_NAME} {call}")]
    Control {
        call: &'static str,
        #[source]
        source: ControlError,
    },
    #[error("{PROXY_NAME} {call}: no answer within {}", format_duration(*after))]
    TimedOut { call: &'static str, after: Duration },
    #[error("{PROXY_NAME} not ready after {}", format_duration(READY_TIMEOUT))]
    NotReady(#[source] Box<ProxyError>),
    #[error("the old proxy still holds the control socket")]
    NotYet,
    #[error("{0} is gone")]
    Gone(&'static str),
    #[error("interrupted")]
    Cancelled,
}

#[derive(Debug)]
pub struct Switch<'a> {
    pub service: &'a str,
    // `<container>:<port>`.
    pub target: &'a str,
    pub hosts: &'a [String],
    // None checks only that the target accepts connections.
    pub health_path: Option<&'a str>,
    pub health_timeout: Duration,
}

// It may still have switched: ask `Proxy::target`.
#[derive(Debug, thiserror::Error)]
pub enum SwitchError {
    #[error("{PROXY_NAME} deploy {service}")]
    Control {
        service: String,
        #[source]
        source: ControlError,
    },
    #[error("{PROXY_NAME} deploy {service}: no answer within {}", format_duration(*bound))]
    TimedOut { service: String, bound: Duration },
    #[error("{PROXY_NAME} deploy {service}: interrupted")]
    Cancelled { service: String },
}

#[derive(Debug)]
pub struct Upgrade {
    old: String,
    pub beside: bool,
}

#[derive(Debug)]
pub struct Proxy<'a> {
    pub engine: &'a Engine,
    pub image: &'a str,
    pub control: &'a ControlClient,
    pub offline: Option<&'a Offline>,
    pub address: Option<Ipv4Addr>,
}

// The subnet's last host: the same each time the holder is made, so other nodes keep routing to and trusting it.
pub fn address(subnet: &str) -> Option<Ipv4Addr> {
    last_host(subnet)
}
