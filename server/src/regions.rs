//! The built-in regions: every server is in one. Services pick servers, not regions.

pub struct Region {
    pub code: &'static str,
    pub name: &'static str,
    pub city: &'static str,
    /// The ISO code the web's flag takes.
    pub country: &'static str,
    pub latitude: f64,
    pub longitude: f64,
}

const fn region(
    code: &'static str,
    name: &'static str,
    city: &'static str,
    country: &'static str,
    latitude: f64,
    longitude: f64,
) -> Region {
    Region {
        code,
        name,
        city,
        country,
        latitude,
        longitude,
    }
}

pub const ALL: &[Region] = &[
    region("us-east", "US East", "Virginia", "US", 39.04, -77.49),
    region("us-west", "US West", "California", "US", 37.34, -121.89),
    region(
        "ca-central",
        "Canada Central",
        "Montreal",
        "CA",
        45.50,
        -73.57,
    ),
    region(
        "sa-east",
        "South America East",
        "São Paulo",
        "BR",
        -23.55,
        -46.63,
    ),
    region("eu-west", "EU West", "London", "GB", 51.51, -0.13),
    region("eu-central", "EU Central", "Frankfurt", "DE", 50.11, 8.68),
    region("eu-north", "EU North", "Stockholm", "SE", 59.33, 18.07),
    region(
        "me-central",
        "Middle East Central",
        "Dubai",
        "AE",
        25.20,
        55.27,
    ),
    region(
        "af-south",
        "Africa South",
        "Johannesburg",
        "ZA",
        -26.20,
        28.05,
    ),
    region("asia-south", "Asia South", "Bengaluru", "IN", 12.97, 77.59),
    region(
        "asia-southeast",
        "Asia Southeast",
        "Singapore",
        "SG",
        1.35,
        103.82,
    ),
    region("asia-east", "Asia East", "Tokyo", "JP", 35.68, 139.69),
    region(
        "au-southeast",
        "Australia Southeast",
        "Sydney",
        "AU",
        -33.87,
        151.21,
    ),
];

pub fn get(code: &str) -> Option<&'static Region> {
    ALL.iter().find(|r| r.code == code)
}

/// The region closest to a place, by great-circle distance.
pub fn nearest(latitude: f64, longitude: f64) -> &'static Region {
    let place = region("", "", "", "", latitude, longitude);
    ALL.iter()
        .min_by(|a, b| distance_km(a, &place).total_cmp(&distance_km(b, &place)))
        .expect("ALL has regions")
}

/// Great-circle distance in kilometres.
pub fn distance_km(a: &Region, b: &Region) -> f64 {
    const EARTH_RADIUS_KM: f64 = 6371.0;
    let (lat_a, lat_b) = (a.latitude.to_radians(), b.latitude.to_radians());
    let d_lat = lat_b - lat_a;
    let d_lon = (b.longitude - a.longitude).to_radians();
    let h = (d_lat / 2.0).sin().powi(2) + lat_a.cos() * lat_b.cos() * (d_lon / 2.0).sin().powi(2);
    2.0 * EARTH_RADIUS_KM * h.sqrt().asin()
}
