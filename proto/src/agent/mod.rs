//! The contract between Meridian and the agent on every server. The agent
//! reaches Meridian three ways, each with its agent token as a bearer token:
//!
//! - [`snapshot`]: `POST /agent/snapshots` on an interval, the server's
//!   Meridian containers; the answer says whether to collect telemetry.
//! - [`telemetry`]: `POST /agent/telemetry`, gzipped NDJSON rows for
//!   Meridian's history, while Meridian asks for them.
//! - [`line`]: `GET /agent/live`, a WebSocket that carries live stats and
//!   logs while someone watches them.
//!
//! Meridian parses what agents send leniently, so an agent in the field keeps
//! working; these types are what an agent honestly sends.

pub mod line;
pub mod snapshot;
pub mod telemetry;
