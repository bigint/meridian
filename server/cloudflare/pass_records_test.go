package cloudflare

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"testing"
)

// fakeZone is a zone with one record at the name asked for; puts is the ids of records changed.
type fakeZone struct {
	found record
	puts  []string
}

func (z *fakeZone) RoundTrip(r *http.Request) (*http.Response, error) {
	var result any = []record{z.found}
	if r.Method != http.MethodGet {
		z.puts = append(z.puts, r.Method+" "+r.URL.Path)
		result = z.found
	}
	body, err := json.Marshal(map[string]any{"success": true, "errors": []any{}, "result": result})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: r}, nil
}

func TestRecordsInTheWay(t *testing.T) {
	for name, c := range map[string]struct {
		found  record
		former string
		taken  bool
	}{
		"made by Meridian":     {record{Kind: "CNAME", Content: "old.cfargotunnel.com", Comment: recordComment}, "", true},
		"at the former edge":   {record{Kind: "CNAME", Content: "Edge.example.com"}, "edge.example.com", true},
		"below the former one": {record{Kind: "CNAME", Content: "a.edge.example.com"}, "edge.example.com", false},
		"someone else's":       {record{Kind: "CNAME", Content: "host.example.net"}, "edge.example.com", false},
		"no former edge":       {record{Kind: "CNAME"}, "", false},
		"an address":           {record{Kind: "A", Content: "192.0.2.1"}, "edge.example.com", false},
	} {
		t.Run(name, func(t *testing.T) {
			c.found.ID = "r1"
			zone := &fakeZone{found: c.found}
			p := newPass(nil, nil, nil, "account", newClient("token", &http.Client{Transport: zone}), unreported{})
			p.formerEdge = c.former
			made, err := p.create(context.Background(), "app.example.com", "z1", "new.cfargotunnel.com")
			if err != nil {
				t.Fatal(err)
			}
			if (made != nil) != c.taken || (len(p.domains) == 0) != c.taken {
				t.Fatalf("made %v, problems %v", made, p.domains)
			}
			if c.taken && (len(zone.puts) != 1 || zone.puts[0] != "PATCH /client/v4/zones/z1/dns_records/r1") {
				t.Fatalf("changed %v", zone.puts)
			}
			if !c.taken && len(zone.puts) != 0 {
				t.Fatalf("changed %v", zone.puts)
			}
		})
	}
}
