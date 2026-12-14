package model

type Settings struct {
	Location HubLocation `json:"location"`
}

// HubLocation is where Meridian sits on the map. Saving a blank location_name or null
// coordinates clears them.
type HubLocation struct {
	LocationName *string  `json:"location_name"`
	Latitude     *float64 `json:"latitude"`
	Longitude    *float64 `json:"longitude"`
}
