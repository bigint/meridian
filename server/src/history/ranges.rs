use super::ParamError;
use super::metrics::Family;
use crate::api::model::{HistoryRange, HistoryScope};
use crate::clickhouse::{Params, set};
use uuid::Uuid;

/// Steps of a minute or more read the `_1m` rollups.
const ROLLUP_STEP: i64 = 60;

/// `to` is past now, so the current step is in it.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) struct Window {
    pub from: i64,
    pub to: i64,
    pub step: i64,
    pub rollup: bool,
}

impl Window {
    pub fn new(range: HistoryRange, now: i64) -> Self {
        // About 120 points each.
        let (span, step) = match range {
            HistoryRange::Hour => (3600, 30),
            HistoryRange::SixHours => (6 * 3600, 3 * 60),
            HistoryRange::Day => (24 * 3600, 12 * 60),
            HistoryRange::Week => (7 * 24 * 3600, 3600),
            HistoryRange::Month => (30 * 24 * 3600, 6 * 3600),
        };
        let to = super::truncate(now, step) + step;
        Self {
            from: to - span,
            to,
            step,
            rollup: step >= ROLLUP_STEP,
        }
    }
}

/// The `_1m` rollups hold whole minutes, so a range read from them starts and ends on one.
pub(super) fn whole_minutes(from: i64, to: i64) -> (i64, i64) {
    (super::truncate(from, 60), super::truncate(to + 59, 60))
}

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Scope {
    Fleet,
    Server(Uuid),
    Project(Uuid),
    Service(Uuid),
}

impl Scope {
    pub fn new(scope: HistoryScope, id: Option<Uuid>) -> Result<Self, ParamError> {
        let named = |scope: fn(Uuid) -> Self, name: &str| match id {
            Some(id) if !id.is_nil() => Ok(scope(id)),
            _ => Err(ParamError::new(format!("id is required for scope {name}"))),
        };
        match scope {
            HistoryScope::Fleet => Ok(Self::Fleet),
            HistoryScope::Server => named(Self::Server, "server"),
            HistoryScope::Project => named(Self::Project, "project"),
            HistoryScope::Service => named(Self::Service, "service"),
        }
    }

    pub fn name(self) -> &'static str {
        match self {
            Self::Fleet => "fleet",
            Self::Server(_) => "server",
            Self::Project(_) => "project",
            Self::Service(_) => "service",
        }
    }

    pub fn per_host(self) -> bool {
        matches!(self, Self::Fleet | Self::Server(_))
    }

    pub fn filter(self, family: Family) -> Option<&'static str> {
        match (self, family) {
            (Self::Fleet, _) => Some("1"),
            (Self::Server(_), _) => Some("server_id = {id:UUID}"),
            (_, Family::Host) => None,
            (Self::Project(_), _) => Some("project_id = {id:UUID}"),
            (Self::Service(_), _) => Some("service_id = {id:UUID}"),
        }
    }

    pub fn bind(self, params: &mut Params) {
        match self {
            Self::Fleet => {}
            Self::Server(id) | Self::Project(id) | Self::Service(id) => {
                set(params, "id", id.to_string());
            }
        }
    }
}
