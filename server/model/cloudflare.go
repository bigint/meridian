package model

import (
	"time"

	"github.com/google/uuid"
)

type Tone string

const (
	ToneOk   Tone = "ok"
	ToneWarn Tone = "warn"
	ToneBad  Tone = "bad"
)

type DnsState string

const (
	DnsStateOk      DnsState = "ok"
	DnsStatePending DnsState = "pending"
	DnsStateProblem DnsState = "problem"
	DnsStateOutside DnsState = "outside"
)

type Cloudflare struct {
	TokenSet bool `json:"token_set"`
	// How it is doing, in a few words; null while the token isn't set.
	Status   *string  `json:"status"`
	Tone     *Tone    `json:"tone"`
	Problems []string `json:"problems"`
	// The fleet's one tunnel, whose connectors run on edges spread over regions; null until the first pass names it.
	Tunnel *CloudflareTunnel `json:"tunnel"`
	// By name, with their DNS records as Meridian last made them.
	Domains []CloudflareDomain `json:"domains"`
}

type CloudflareTunnel struct {
	// The name Meridian gave it at Cloudflare.
	Name string `json:"name"`
	// Such as inactive, healthy, degraded or down; null until checked.
	Status *string `json:"status"`
	// How many connections the edges' connectors hold open.
	Connections int `json:"connections"`
	// Why the last check or make failed.
	Error     *string    `json:"error"`
	CheckedAt *time.Time `json:"checked_at"`
}

type CloudflareDomain struct {
	Name        string    `json:"name"`
	ServiceID   uuid.UUID `json:"service_id"`
	ServiceName string    `json:"service_name"`
	ProjectID   uuid.UUID `json:"project_id"`
	ProjectName string    `json:"project_name"`
	// ok, pending, problem (see dns_error), outside (no zone the token sees), or null while Cloudflare isn't connected.
	DNS      *DnsState `json:"dns"`
	DNSError *string   `json:"dns_error"`
	// The <id>.cfargotunnel.com of the tunnel its record points at; null until the pass chose one.
	Target *string `json:"target"`
}

// CloudflareToken is an API token, a secret: never log it. A missing value is a blank one, so
// `{}` is refused as "can't be blank".
type CloudflareToken struct {
	Value string `json:"value"`
}

// CloudflareRemoved is what Cloudflare refused to delete when its token was forgotten.
type CloudflareRemoved struct {
	Left []string `json:"left"`
}
