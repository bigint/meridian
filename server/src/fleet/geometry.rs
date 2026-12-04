//! The world map's geometry: equirectangular, cropped to inhabited
//! latitudes, so a point is two lines of arithmetic. Coordinates are kept to
//! one decimal, which is finer than a pixel and keeps the JSON short.

/// The map's width in its own units.
pub const MAP_WIDTH: f64 = 1000.0;
/// The northernmost latitude shown.
const NORTH: f64 = 84.0;
/// The southernmost latitude shown.
const SOUTH: f64 = -58.0;
const EARTH_RADIUS_KM: f64 = 6371.0;

/// The map's height in its own units: the width's share of the latitudes
/// shown.
pub fn map_height() -> f64 {
    round1(MAP_WIDTH * (NORTH - SOUTH) / 360.0)
}

/// `v` to one decimal, halves away from zero.
pub fn round1(v: f64) -> f64 {
    (v * 10.0).round() / 10.0
}

/// Where a latitude and longitude fall on the map. Latitudes past the crop
/// sit on its edge.
pub fn map_point(lat: f64, lng: f64) -> (f64, f64) {
    let x = (lng + 180.0) / 360.0 * MAP_WIDTH;
    let y = (NORTH - lat.clamp(SOUTH, NORTH)) / (NORTH - SOUTH) * map_height();
    (round1(x), round1(y))
}

/// The great-circle distance between two points, in kilometres.
pub fn distance_km(lat1: f64, lng1: f64, lat2: f64, lng2: f64) -> f64 {
    let (p1, p2) = (lat1.to_radians(), lat2.to_radians());
    let (dlat, dlng) = (p2 - p1, (lng2 - lng1).to_radians());
    let h = (dlat / 2.0).sin().powi(2) + p1.cos() * p2.cos() * (dlng / 2.0).sin().powi(2);
    2.0 * EARTH_RADIUS_KM * h.clamp(0.0, 1.0).sqrt().asin()
}

/// A gentle arc between two points as an SVG path. A positive `bend` bows
/// it towards the pole and a negative one towards the equator, so links and
/// flows never sit on each other.
pub fn arc(x1: f64, y1: f64, x2: f64, y2: f64, bend: f64) -> String {
    let lift = (x2 - x1).hypot(y2 - y1) * bend;
    format!(
        "M{} {} Q{} {} {} {}",
        num(x1),
        num(y1),
        num(round1(f64::midpoint(x1, x2))),
        num(round1(f64::midpoint(y1, y2) - lift)),
        num(x2),
        num(y2),
    )
}

/// A coordinate for a path: "12.0" for a whole number, else up to four
/// decimals without trailing zeros.
fn num(v: f64) -> String {
    // Exactly whole is what's meant: anything else gets its decimals.
    #[allow(clippy::float_cmp)]
    if v == v.trunc() {
        format!("{v:.1}")
    } else {
        format!("{v:.4}").trim_end_matches('0').to_owned()
    }
}

/// An axis-aligned box: left, top, right, bottom.
#[derive(Clone, Copy, Debug, PartialEq)]
pub struct Rect {
    pub left: f64,
    pub top: f64,
    pub right: f64,
    pub bottom: f64,
}

impl Rect {
    /// The square around a circle.
    pub fn around(x: f64, y: f64, r: f64) -> Self {
        Self {
            left: x - r,
            top: y - r,
            right: x + r,
            bottom: y + r,
        }
    }

    /// Whether the two boxes share any area; touching edges don't count.
    pub fn overlaps(&self, other: &Self) -> bool {
        self.left < other.right
            && other.left < self.right
            && self.top < other.bottom
            && other.top < self.bottom
    }
}
