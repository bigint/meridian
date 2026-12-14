package model

import "time"

// Edge is Settings → Edge: the edge address, its nameservers, and the records to add.
type Edge struct {
	// Such as edge.example.com; null until one is set.
	Address     *string          `json:"address"`
	Nameservers []EdgeNameserver `json:"nameservers"`
	// What to add at the parent zone's DNS so the edge address is delegated to the nameservers.
	Records []DNSRecordHint `json:"records"`
}

// EdgeNameserver is one server answering DNS for the edge address.
type EdgeNameserver struct {
	// Such as ns1.edge.example.com.
	Name       string  `json:"name"`
	ServerID   string  `json:"server_id"`
	ServerName string  `json:"server_name"`
	IPv4       string  `json:"ipv4"`
	IPv6       *string `json:"ipv6"`
}

// DNSRecordHint is one record to add at a DNS provider.
type DNSRecordHint struct {
	// Such as CNAME, ALIAS, A, AAAA or NS.
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
}

type EdgeAddressInput struct {
	Address string `json:"address"`
}

// ServiceDomain is one of a service's domains: its certificate, and the DNS records that send it
// to Meridian's edges.
type ServiceDomain struct {
	Name string `json:"name"`
	// Null until the edge address is set.
	Certificate *DomainCertificate `json:"certificate"`
	// What to set at the domain's DNS host; empty until the edge address is set.
	Records []DNSRecordHint `json:"records"`
	// For an apex domain: A records, where the DNS host offers no ALIAS.
	Anchors []DNSRecordHint `json:"anchors"`
}

type CertificateState string

const (
	CertificateWaiting CertificateState = "waiting_for_dns"
	CertificateIssuing CertificateState = "issuing"
	CertificateIssued  CertificateState = "issued"
	CertificateFailed  CertificateState = "failed"
)

type DomainCertificate struct {
	State    CertificateState `json:"state"`
	NotAfter *time.Time       `json:"not_after"`
	// Why the last order failed; null when it didn't.
	LastError *string `json:"last_error"`
	// When Meridian looks at it next; null once it gave up.
	NextTryAt *time.Time `json:"next_try_at"`
}
