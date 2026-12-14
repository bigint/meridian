package model

type Settings struct {
	Location HubLocation `json:"location"`
}

type HubLocation struct {
	LocationName *string  `json:"location_name" db:"location_name"`
	Latitude     *float64 `json:"latitude" db:"latitude"`
	Longitude    *float64 `json:"longitude" db:"longitude"`
}

// HubLocationRequest moves Meridian on the map: a blank location_name or null coordinates clear them.
type HubLocationRequest struct {
	LocationName *string  `json:"location_name"`
	Latitude     *float64 `json:"latitude"`
	Longitude    *float64 `json:"longitude"`
}
