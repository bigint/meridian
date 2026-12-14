package model

import (
	"time"

	"github.com/bigint/meridian/server/fleet"
	"github.com/google/uuid"
)

type BoardService struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type BoardServer struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	ShortName  string     `json:"short_name"`
	Labels     StringMap  `json:"labels"`
	LastSeenAt *time.Time `json:"last_seen_at"`
}

type BoardCell struct {
	ServiceID uuid.UUID   `json:"service_id"`
	ServerID  uuid.UUID   `json:"server_id"`
	State     fleet.State `json:"state"`
	Versions  []string    `json:"versions"`
}

type AttentionItem struct {
	State     fleet.State `json:"state"`
	ServiceID *uuid.UUID  `json:"service_id"`
	ServerID  *uuid.UUID  `json:"server_id"`
	Count     int         `json:"count"`
}

// Board is only the services and servers the cells name.
type Board struct {
	Cells    []BoardCell    `json:"cells"`
	Services []BoardService `json:"services"`
	Servers  []BoardServer  `json:"servers"`
}

// ServerBoard is one server's cells; the server is the detail they sit in.
type ServerBoard struct {
	Cells    []BoardCell    `json:"cells"`
	Services []BoardService `json:"services"`
}

type BoardPage struct {
	Board Board `json:",embed"`
	// Only with no project.
	Attention *[]AttentionItem `json:"attention,omitzero" ts:"nullable"`
	// Only with no project.
	GettingStarted *GettingStarted `json:"getting_started,omitzero" ts:"nullable"`
}

type GettingStarted struct {
	Projects bool `json:"projects"`
	Reports  bool `json:"reports"`
	Deploys  bool `json:"deploys"`
}

// getBoardParams is the board's query; a missing project is the whole fleet.
type getBoardParams struct {
	Project *uuid.UUID `json:"project" ts:"nullable"`
}
