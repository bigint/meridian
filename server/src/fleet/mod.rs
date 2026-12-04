//! The fleet as the pages see it: what Meridian placed compared with what
//! agents report, computed on read and never stored.
//!
//! - [`Board`]: every app on every server it is placed on or runs on, each
//!   a cell whose state is the worst of its roles' ([`State`]), with the
//!   attention list, rows, pages and groups by label (`layout`). Servers
//!   that report containers Meridian didn't place there show as stray.
//! - [`WorldMap`]: the board's located servers gathered into sites by metro
//!   area, links between sites that share apps, and where each name goes
//!   (`labels`), on an equirectangular map (`geometry`).
//!
//! The endpoints are in `api::board`, `api::worldmap`, `api::servers`,
//! `api::agenttokens` and `api::jointokens`.

mod board;
mod geometry;
mod labels;
mod layout;
mod state;
mod worldmap;

pub use board::{
    App, Board, Cell, Filters, FleetError, Host, LABELS, Project, WEB_ROLE, image_tag,
};
pub use geometry::{MAP_WIDTH, arc, map_height, map_point};
pub use labels::{HUB_RADIUS, Hub, MapLabel};
pub use layout::{AUTO_GROUP_ABOVE, AttentionItem, Group, PER_PAGE, Page, View};
pub use state::State;
pub use worldmap::{Link, Site, WorldMap};
