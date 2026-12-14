package proto

import (
	"fmt"
	"math"
	"net/netip"

	"github.com/google/uuid"
)

// EdgeHealthPath is answered by every edge's proxy, on any host and port, with its server id: other
// edges probe it, and the control plane checks a domain reaches Meridian with it.
const EdgeHealthPath = "/.well-known/meridian/edge"

// Nameserver is what a nameserver edge answers DNS for: the edge address, the zone's nameservers,
// and the edges in its answers.
type Nameserver struct {
	// The edge address, lower case, with no trailing dot.
	Zone string `json:"zone"`
	// ns1, ns2, … in order.
	Names []NameserverName `json:"names"`
	// Only edges that answer: never empty while there is an edge.
	Edges []NameserverEdge `json:"edges"`
	// The SOA serial.
	Serial uint32 `json:"serial"`
}

type NameserverName struct {
	// Such as ns1.edge.example.com.
	Name string      `json:"name"`
	IPv4 netip.Addr  `json:"ipv4"`
	IPv6 *netip.Addr `json:"ipv6,omitzero"`
}

type NameserverEdge struct {
	IPv4      netip.Addr  `json:"ipv4"`
	IPv6      *netip.Addr `json:"ipv6,omitzero"`
	Latitude  float64     `json:"latitude"`
	Longitude float64     `json:"longitude"`
	// How many units it runs: the stand-in for capacity when a visitor's place is unknown.
	Units int `json:"units"`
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

// ProbeTarget is another edge to probe, at its public address.
type ProbeTarget struct {
	Server  uuid.UUID  `json:"server"`
	Address netip.Addr `json:"address"`
}

// ProbeResult is what one probe of another edge found.
type ProbeResult struct {
	Target uuid.UUID `json:"target"`
	OK     bool      `json:"ok"`
}

// CertRef names a certificate an edge serves, by its serial: the edge fetches the certificate
// when it has none of that serial.
type CertRef struct {
	Name   string `json:"name"`
	Serial string `json:"serial"`
}

// CertificatesPath is where an edge fetches a certificate: then its name.
const CertificatesPath = "/agent/certificates/"

// Certificate is a certificate chain and its private key, both PEM.
type Certificate struct {
	Name     string `json:"name"`
	Serial   string `json:"serial"`
	ChainPEM string `json:"chain_pem"`
	KeyPEM   string `json:"key_pem"`
}

// String hides the key.
func (c Certificate) String() string {
	return fmt.Sprintf("{Name:%s Serial:%s Key:%s}", c.Name, c.Serial, redacted)
}
