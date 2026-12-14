// Package regions holds the built-in regions: every server is in one. Services pick servers, not
// regions.
package regions

import "math"

// Region is one of the built-in regions.
type Region struct {
	Code string
	City string
	// The ISO code the web's flag takes.
	Country   string
	Latitude  float64
	Longitude float64
}

// All is every region.
var All = []Region{
	{"us-east", "Virginia", "US", 39.04, -77.49},
	{"us-west", "California", "US", 37.34, -121.89},
	{"ca-central", "Montreal", "CA", 45.50, -73.57},
	{"sa-east", "São Paulo", "BR", -23.55, -46.63},
	{"eu-west", "London", "GB", 51.51, -0.13},
	{"eu-central", "Frankfurt", "DE", 50.11, 8.68},
	{"eu-north", "Stockholm", "SE", 59.33, 18.07},
	{"me-central", "Dubai", "AE", 25.20, 55.27},
	{"af-south", "Johannesburg", "ZA", -26.20, 28.05},
	{"asia-south", "Bengaluru", "IN", 12.97, 77.59},
	{"asia-southeast", "Singapore", "SG", 1.35, 103.82},
	{"asia-east", "Tokyo", "JP", 35.68, 139.69},
	{"au-southeast", "Sydney", "AU", -33.87, 151.21},
}

// Get finds a region by its code.
func Get(code string) (Region, bool) {
	for _, region := range All {
		if region.Code == code {
			return region, true
		}
	}
	return Region{}, false
}

// Nearest is the region closest to a place, by great-circle distance; the first of equals.
func Nearest(latitude float64, longitude float64) Region {
	nearest := All[0]
	best := DistanceKm(nearest.Latitude, nearest.Longitude, latitude, longitude)
	for _, region := range All[1:] {
		distance := DistanceKm(region.Latitude, region.Longitude, latitude, longitude)
		if distance < best {
			nearest = region
			best = distance
		}
	}
	return nearest
}

// DistanceKm is the great-circle distance in kilometres.
func DistanceKm(lat1 float64, lng1 float64, lat2 float64, lng2 float64) float64 {
	const earthRadiusKm = 6371.0
	p1 := radians(lat1)
	p2 := radians(lat2)
	dlat := p2 - p1
	dlng := radians(lng2 - lng1)
	sinLat := math.Sin(dlat / 2.0)
	sinLng := math.Sin(dlng / 2.0)
	// The conversions keep Go from fusing a multiply and an add, so the sum rounds as it always has.
	h := float64(sinLat*sinLat) + float64(math.Cos(p1)*math.Cos(p2)*float64(sinLng*sinLng))
	return 2.0 * earthRadiusKm * math.Asin(math.Sqrt(min(max(h, 0.0), 1.0)))
}

func radians(degrees float64) float64 {
	return degrees * (math.Pi / 180.0)
}
