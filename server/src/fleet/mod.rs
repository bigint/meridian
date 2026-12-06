//! The fleet as the pages see it: what Meridian placed compared with what
//! agents report, computed on read and never stored.
//!
//! - [`Board`]: every app on every server it is placed on or runs on, each
//!   a cell whose state is the worst of its roles' ([`State`]), with the
//!   attention list (`layout`). Servers that report containers Meridian
//!   didn't place there show as stray.
//! - [`WorldMap`]: the located servers gathered into sites by metro area,
//!   for the page's globe. It reads servers only, never services.

mod board;
mod geometry;
mod layout;
mod state;
mod worldmap;

pub use board::{Board, Cell, Filters, Host, LABELS, hosts};
pub use state::State;
pub use worldmap::{Site, WorldMap};
