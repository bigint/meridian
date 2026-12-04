//! What a history read is about and over when: the scope, the named ranges
//! and their steps, and the window a range covers ending now.

use super::ParamError;
use super::metrics::Family;
use crate::api::model::{HistoryRange, HistoryScope};
use crate::clickhouse::{Params, set};

/// The longest range read from the raw tables; longer ones read the `_1m`
/// rollups.
const ROLLUP_PAST: i64 = 6 * 3600;

/// A range ending now, in Unix seconds: `from` and `to` on step boundaries,
/// `to` past now so the current step is in it.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) struct Window {
    pub from: i64,
    pub to: i64,
    pub step: i64,
    /// Whether it reads the `_1m` tables.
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
            rollup: span > ROLLUP_PAST,
        }
    }
}

/// What a read is about: the fleet, or one row by id.
#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Scope {
    Fleet,
    Server(i64),
    Project(i64),
    Service(i64),
    Deployment(i64),
}

impl Scope {
    /// The scope a page asked for. Every scope but the fleet needs an id.
    pub fn new(scope: HistoryScope, id: Option<i64>) -> Result<Self, ParamError> {
        let id = id.unwrap_or(0);
        let named = |scope: fn(i64) -> Self, name: &str| {
            if id > 0 {
                Ok(scope(id))
            } else {
                Err(ParamError::new(format!("id is required for scope {name}")))
            }
        };
        match scope {
            HistoryScope::Fleet => Ok(Self::Fleet),
            HistoryScope::Server => named(Self::Server, "server"),
            HistoryScope::Project => named(Self::Project, "project"),
            HistoryScope::Service => named(Self::Service, "service"),
            HistoryScope::Deployment => named(Self::Deployment, "deployment"),
        }
    }

    pub fn name(self) -> &'static str {
        match self {
            Self::Fleet => "fleet",
            Self::Server(_) => "server",
            Self::Project(_) => "project",
            Self::Service(_) => "service",
            Self::Deployment(_) => "deployment",
        }
    }

    /// Whether host rows answer it: the fleet and a server.
    pub fn per_host(self) -> bool {
        matches!(self, Self::Fleet | Self::Server(_))
    }

    /// The `WHERE` term that keeps the scope's rows of a table of `family`,
    /// with `{id:UInt64}` the scope's id; `None` where the table has no such
    /// column.
    pub fn filter(self, family: Family) -> Option<&'static str> {
        match (self, family) {
            (Self::Fleet, _) => Some("1"),
            (Self::Server(_), _) => Some("server_id = {id:UInt64}"),
            (_, Family::Host) => None,
            (Self::Project(_), _) => Some("project_id = {id:UInt64}"),
            (Self::Service(_), _) => Some("service_id = {id:UInt64}"),
            (Self::Deployment(_), _) => Some("deployment_id = {id:UInt64}"),
        }
    }

    /// Sets `{id}` for a scope that names a row.
    pub fn bind(self, params: &mut Params) {
        match self {
            Self::Fleet => {}
            Self::Server(id) | Self::Project(id) | Self::Service(id) | Self::Deployment(id) => {
                set(params, "id", id);
            }
        }
    }
}
