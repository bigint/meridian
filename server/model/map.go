package model

import "github.com/google/uuid"

type MapSite struct {
	Key    uuid.UUID `json:"key"`
	Lat    float64   `json:"lat"`
	Lng    float64   `json:"lng"`
	Radius float64   `json:"radius"`
	Name   string    `json:"name"`
	// No server there is reporting fresh.
	Stale   bool   `json:"stale"`
	Regions string `json:"regions"`
	Href    string `json:"href"`
	// Its servers, by id.
	Servers []NamedRef `json:"servers"`
}

// MapPath is a line from a site to the hub.
type MapPath struct {
	// The site's key.
	Site uuid.UUID `json:"site"`
	Live bool      `json:"live"`
}

type MapHub struct {
	Lat  float64 `json:"lat"`
	Lng  float64 `json:"lng"`
	Name string  `json:"name"`
}

// WorldMap is the servers by site, for the map.
type WorldMap struct {
	Hub       *MapHub   `json:"hub"`
	Sites     []MapSite `json:"sites"`
	Flows     []MapPath `json:"flows"`
	Unlocated []string  `json:"unlocated"`
	// For the label filters, keys sorted.
	LabelValues map[string][]string `json:"label_values"`
}

// GetMapParams: a blank or missing filter is no filter.
type GetMapParams struct {
	Region   string `json:"region" ts:"nullable"`
	Provider string `json:"provider" ts:"nullable"`
	Role     string `json:"role" ts:"nullable"`
}
