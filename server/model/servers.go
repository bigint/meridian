package model

import (
	"time"

	"github.com/google/uuid"
)

type ServerSummary struct {
	// Any of control, builder and node.
	Roles []string `json:"roles"`
	// How many containers run on it, as its agent last reported.
	Running int `json:"running"`
	// Services Meridian didn't place there (stray board cells); 0 while it isn't reporting.
	Stray        int        `json:"stray"`
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	ShortName    string     `json:"short_name"`
	Hostname     string     `json:"hostname"`
	Labels       StringMap  `json:"labels"`
	Latitude     *float64   `json:"latitude"`
	Longitude    *float64   `json:"longitude"`
	AgentVersion *string    `json:"agent_version"`
	LastSeenAt   *time.Time `json:"last_seen_at"`
	Reporting    bool       `json:"reporting"`
	Stale        bool       `json:"stale"`
	// A node, not deleted: services' copies are placed on these, by region.
	LiveNode bool `json:"live_node"`
	// A code from the region list; null until one is set.
	Region *string `json:"region"`
	// The root filesystem, as its agent last said: used bytes and bytes free to use; null until it
	// says.
	DiskUsed *int64 `json:"disk_used"`
	DiskFree *int64 `json:"disk_free"`
}

type ServerList struct {
	Servers []ServerSummary `json:"servers"`
}

type ServerDetail struct {
	Server ServerSummary `json:",embed"`
	// Takes public traffic: in the edge address's DNS answers while healthy, and gets the public routes.
	Edge bool `json:"edge"`
	// The addresses visitors reach it at; null for none.
	PublicIPv4 *string `json:"public_ipv4"`
	PublicIPv6 *string `json:"public_ipv6"`
	// Answers DNS for the edge address.
	Nameserver bool `json:"nameserver"`
	// How many builds it runs at once, when a builder.
	BuildConcurrency int32       `json:"build_concurrency"`
	Board            ServerBoard `json:"board"`
	// Null for a server that runs alone.
	PrivateAddress *string `json:"private_address"`
	// The host name the installer looked `private_address` up by, such as a MagicDNS name; null
	// when it was given the address.
	PrivateName *string `json:"private_name"`
	// Such as 10.0.8.0/22 on a node; null otherwise.
	Subnet *string `json:"subnet"`
	// Log shipping to history, as its agent last reported; null before.
	LogShipping *LogShipping `json:"log_shipping"`
}

type HeaviestBy string

const (
	heaviestByCPU    HeaviestBy = "cpu"
	HeaviestByMemory HeaviestBy = "memory"
)

func (b *HeaviestBy) UnmarshalText(text []byte) error {
	return setWord(b, text, "heaviest by", heaviestByCPU, HeaviestByMemory)
}

type ServerHeaviestParams struct {
	Range HistoryRange `json:"range" ts:"nullable"`
	By    HeaviestBy   `json:"by"`
}

type HeavyContainer struct {
	// The placement's id.
	ID        uuid.UUID  `json:"id"`
	ServiceID *uuid.UUID `json:"service_id"`
	// The service name its labels give.
	Service *string `json:"service"`
	// A service's container (app), or one of Meridian's own.
	Kind   string  `json:"kind"`
	Name   string  `json:"name"`
	State  *string `json:"state"`
	Health *string `json:"health"`
	// Cores busy, averaged over the range; null when it wasn't measured then.
	CPUCores *float64 `json:"cpu_cores"`
	// Bytes, averaged over the range; null when it wasn't measured then.
	MemUsed *int64 `json:"mem_used"`
}

// ServerHeaviest is a server's unhealthy containers, then its heaviest running ones.
type ServerHeaviest struct {
	Rows     []HeavyContainer `json:"rows"`
	Warnings []HistoryWarning `json:"warnings"`
}

// LogShipping: a blank error is null.
type LogShipping struct {
	LastBatchAt   *time.Time `json:"last_batch_at"`
	RowsDropped1h int64      `json:"rows_dropped_1h"`
	LastError     *string    `json:"last_error"`
}

type EdgeRequest struct {
	Edge bool `json:"edge"`
	// The addresses visitors reach the server at; null for none.
	PublicIPv4 *string `json:"public_ipv4"`
	PublicIPv6 *string `json:"public_ipv6"`
	// Answers DNS for the edge address: needs edge and a public IPv4 address.
	Nameserver bool `json:"nameserver"`
}

type RegionInfo struct {
	Code string `json:"code"`
	City string `json:"city"`
	// The ISO country code.
	Country string `json:"country"`
	// Servers in it that are alive: a server silent 5 minutes is not.
	LiveServers int `json:"live_servers"`
}

type RegionRequest struct {
	Region string `json:"region"`
}

type BuildsRequest struct {
	// 1 or more.
	BuildConcurrency int32 `json:"build_concurrency"`
}

// LocationRequest: null latitude and longitude take the server off the map.
type LocationRequest struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}
