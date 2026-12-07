//! A container on another version than its deployment's isn't drift: the node redeploys it on its own.

/// A cell's drift state.
#[derive(
    Clone, Copy, Debug, PartialEq, Eq, Hash, PartialOrd, Ord, serde::Serialize, utoipa::ToSchema,
)]
#[serde(rename_all = "snake_case")]
#[schema(as = DriftState)]
pub enum State {
    /// Runs as Meridian placed it.
    InSync,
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
    // Most urgent first.
    pub const ATTENTION: [Self; 3] = [Self::Missing, Self::Stray, Self::Stale];

    pub fn attention_rank(self) -> usize {
        Self::ATTENTION
            .iter()
            .position(|s| *s == self)
            .unwrap_or(Self::ATTENTION.len())
    }

    // The first rule that holds wins.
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
        Some(Self::InSync)
    }
}
