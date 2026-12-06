//! The world map's geometry: distances on the globe, and coordinates kept to
//! one decimal for the JSON.

const EARTH_RADIUS_KM: f64 = 6371.0;

/// `v` to one decimal, halves away from zero.
pub fn round1(v: f64) -> f64 {
    (v * 10.0).round() / 10.0
}

/// The great-circle distance between two points, in kilometres.
pub fn distance_km(lat1: f64, lng1: f64, lat2: f64, lng2: f64) -> f64 {
    let (p1, p2) = (lat1.to_radians(), lat2.to_radians());
    let (dlat, dlng) = (p2 - p1, (lng2 - lng1).to_radians());
    let h = (dlat / 2.0).sin().powi(2) + p1.cos() * p2.cos() * (dlng / 2.0).sin().powi(2);
    2.0 * EARTH_RADIUS_KM * h.clamp(0.0, 1.0).sqrt().asin()
}
