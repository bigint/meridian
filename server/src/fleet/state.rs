//! Drift: how what a server runs compares with what Meridian placed there.
//! It is computed on read and never stored.

use std::fmt;

/// A cell's drift state.
#[derive(
    Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord, serde::Serialize, utoipa::ToSchema,
)]
#[serde(rename_all = "snake_case")]
#[schema(as = DriftState)]
pub enum State {
    /// Runs the release Meridian deployed.
    InSync,
    /// Runs something other than the release.
    Drifted,
    /// Placed here, but nothing runs.
    Missing,
    /// Runs here, but Meridian didn't place it here.
    Stray,
    /// The server's agent has gone quiet.
    Stale,
    /// Nothing to judge by: the agent never reported, or there is no release.
    Unknown,
}

impl State {
    /// Every state, in the order the strip shows them.
    pub const ALL: [Self; 6] = [
        Self::InSync,
        Self::Drifted,
        Self::Missing,
        Self::Stray,
        Self::Stale,
        Self::Unknown,
    ];

    /// The states that need a person, most urgent first.
    pub const ATTENTION: [Self; 4] = [Self::Missing, Self::Drifted, Self::Stray, Self::Stale];

    pub fn as_str(self) -> &'static str {
        match self {
            Self::InSync => "in_sync",
            Self::Drifted => "drifted",
            Self::Missing => "missing",
            Self::Stray => "stray",
            Self::Stale => "stale",
            Self::Unknown => "unknown",
        }
    }

    /// The state a word names, if any.
    pub fn parse(word: &str) -> Option<Self> {
        Self::ALL.into_iter().find(|s| s.as_str() == word)
    }

    /// Where it sorts in the attention list: the urgent ones in their order,
    /// then everything else together.
    pub fn attention_rank(self) -> usize {
        Self::ATTENTION
            .iter()
            .position(|s| *s == self)
            .unwrap_or(Self::ATTENTION.len())
    }

    /// How much it needs attention among several, most first: the
    /// [`State::ATTENTION`] states in their order, then unknown, then in
    /// sync.
    fn severity(self) -> usize {
        match self {
            Self::Unknown => Self::ATTENTION.len(),
            Self::InSync => Self::ATTENTION.len() + 1,
            other => other.attention_rank(),
        }
    }

    /// A service's state on one server, or `None` when there is nothing to
    /// show. `assigned`: the service targets this node (`placement`); `versions`: what
    /// runs there; `release`: the newest release's version, blank
    /// when there is none to compare with. The first rule that holds wins.
    pub fn decide(
        assigned: bool,
        versions: &[String],
        release: &str,
        reporting: bool,
        stale: bool,
    ) -> Option<Self> {
        if !reporting {
            return assigned.then_some(Self::Unknown);
        }
        if stale {
            return Some(Self::Stale);
        }
        if !assigned {
            return (!versions.is_empty()).then_some(Self::Stray);
        }
        if versions.is_empty() {
            return Some(Self::Missing);
        }
        if release.is_empty() {
            return Some(Self::Unknown);
        }
        Some(if versions.iter().all(|v| v == release) {
            Self::InSync
        } else {
            Self::Drifted
        })
    }
}

impl fmt::Display for State {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str(self.as_str())
    }
}

/// The state that needs attention first among several; `None` for none.
pub fn worst(states: impl IntoIterator<Item = State>) -> Option<State> {
    states.into_iter().min_by_key(|s| s.severity())
}

/// Container health, worst first: a cell shows the worst among its
/// containers, and one it doesn't know ranks after these.
const HEALTH: [&str; 3] = ["unhealthy", "starting", "healthy"];

/// Where a health sorts: lower is worse.
pub fn health_rank(health: &str) -> usize {
    HEALTH
        .iter()
        .position(|h| *h == health)
        .unwrap_or(HEALTH.len())
}
