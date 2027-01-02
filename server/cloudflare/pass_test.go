package cloudflare

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store/storetest"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

// fakeAccount is an account with the zone example.com, as Cloudflare's API serves it.
type fakeAccount struct {
	tunnel  *apiTunnel
	origin  string
	records map[string]fakeRecord
	made    int
}

type fakeRecord struct {
	record
	Name string `json:"name"`
}

func (a *fakeAccount) RoundTrip(r *http.Request) (*http.Response, error) {
	var body struct {
		fakeRecord
		Config struct {
			Ingress []struct {
				Service string `json:"service"`
			} `json:"ingress"`
		} `json:"config"`
	}
	if r.Body != nil {
		if err := json.UnmarshalRead(r.Body, &body); err != nil {
			return nil, err
		}
	}
	path := strings.TrimPrefix(r.URL.Path, "/client/v4/")
	status, result := http.StatusOK, any(nil)
	switch route := r.Method + " " + path; {
	case route == "GET zones":
		result = []zone{{ID: "z1", Name: "example.com", Account: zoneAccount{ID: "a1", Name: "Shop"}}}
	case strings.HasPrefix(path, "accounts/a1/cfd_tunnel"):
		result, status = a.serveTunnel(r.Method, strings.TrimPrefix(path, "accounts/a1/cfd_tunnel"))
		if len(body.Config.Ingress) > 0 {
			a.origin = body.Config.Ingress[0].Service
		}
	case route == "GET zones/z1/dns_records":
		listed := []fakeRecord{}
		for _, one := range a.records {
			name, comment := r.URL.Query().Get("name"), r.URL.Query().Get("comment.exact")
			if (name == "" || one.Name == name) && (comment == "" || one.Comment == comment) {
				listed = append(listed, one)
			}
		}
		result = listed
	case route == "POST zones/z1/dns_records":
		a.made++
		body.ID = "made" + strconv.Itoa(a.made)
		a.records[body.ID] = body.fakeRecord
		result = body.fakeRecord
	case strings.HasPrefix(path, "zones/z1/dns_records/"):
		id := strings.TrimPrefix(path, "zones/z1/dns_records/")
		if _, ok := a.records[id]; !ok {
			status = http.StatusNotFound
			break
		}
		body.ID = id
		if r.Method == http.MethodDelete {
			delete(a.records, id)
		} else {
			a.records[id] = body.fakeRecord
		}
		result = body.fakeRecord
	default:
		status = http.StatusNotFound
	}
	answer := map[string]any{"success": status == http.StatusOK, "errors": []any{}, "result": result}
	if status != http.StatusOK {
		answer["errors"] = []envelopeError{{Message: "not found"}}
	}
	raw, err := json.Marshal(answer)
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(raw)), Request: r}, nil
}

func (a *fakeAccount) serveTunnel(method string, rest string) (any, int) {
	switch {
	case method == http.MethodGet && rest == "":
		if a.tunnel == nil {
			return []apiTunnel{}, http.StatusOK
		}
		return []apiTunnel{*a.tunnel}, http.StatusOK
	case method == http.MethodPost && rest == "":
		a.tunnel = &apiTunnel{ID: "t1", Status: "inactive"}
		return a.tunnel, http.StatusOK
	case a.tunnel == nil:
		return nil, http.StatusNotFound
	case rest == "/t1/token":
		return "the-tunnel-token", http.StatusOK
	case method == http.MethodDelete && rest == "/t1":
		a.tunnel = nil
		return nil, http.StatusOK
	}
	return a.tunnel, http.StatusOK
}

// at is where the name's record points; "" for none.
func (a *fakeAccount) at(name string) string {
	for _, one := range a.records {
		if one.Name == name && one.Kind != "MX" {
			return one.Content
		}
	}
	return ""
}

func TestTunnelFromTokenToRemoval(t *testing.T) {
	ctx := context.Background()
	st := storetest.Open(t)
	storetest.Node(t, st, "node")
	id := storetest.Service(t, st, "shop", service.DefaultSettings(service.SourceKindRepo))
	for _, name := range []string{"new.example.com", "moved.example.com", "taken.example.com", "shop.example.net"} {
		storetest.Exec(t, st, "INSERT INTO service_domains (service_id, name, created_at) VALUES ($1, $2, now())", id, name)
	}
	storetest.Exec(t, st, "INSERT INTO former_edge (address) VALUES ('edge.example.com')")
	worlds, err := world.Load(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	account := &fakeAccount{records: map[string]fakeRecord{
		"r1": {record{ID: "r1", Kind: "CNAME", Content: "edge.example.com"}, "moved.example.com"},
		"r2": {record{ID: "r2", Kind: "A", Content: "192.0.2.1"}, "taken.example.com"},
		"r3": {record{ID: "r3", Kind: "MX", Content: "mail.example.com"}, "new.example.com"},
	}}
	r := NewReconciler(st, vault.New([32]byte{1}), &http.Client{Transport: account}, worlds, make(chan struct{}, 1), url.URL{})
	pass := func() Status {
		t.Helper()
		if _, err := r.pass(ctx); err != nil {
			t.Fatal(err)
		}
		status, err := r.Last(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return status
	}

	if pass(); account.tunnel != nil {
		t.Fatal("made a tunnel without a token")
	}
	if err := r.SaveToken(ctx, "token"); err != nil {
		t.Fatal(err)
	}
	status := pass()
	if account.tunnel == nil || account.origin != origin {
		t.Fatalf("tunnel %v to %q", account.tunnel, account.origin)
	}
	const target = "t1.cfargotunnel.com"
	for name, want := range map[string]string{
		"new.example.com":   target,
		"moved.example.com": target,
		"taken.example.com": "192.0.2.1",
		"shop.example.net":  "",
	} {
		if got := account.at(name); got != want {
			t.Errorf("%s is at %q, not %q", name, got, want)
		}
	}
	if len(status.Domains) != 1 || status.Domains["taken.example.com"] == "" {
		t.Errorf("problems of domains: %v", status.Domains)
	}
	if len(status.Outside) != 1 || status.Outside[0] != "shop.example.net" {
		t.Errorf("outside: %v", status.Outside)
	}

	// Changed or deleted by hand, a record is put back.
	moved := account.records["r1"]
	moved.Content = "elsewhere.example.com"
	account.records["r1"] = moved
	delete(account.records, "made1")
	pass()
	for _, name := range []string{"new.example.com", "moved.example.com"} {
		if got := account.at(name); got != target {
			t.Errorf("%s wasn't put back: %q", name, got)
		}
	}

	storetest.Exec(t, st, "DELETE FROM service_domains WHERE name = 'moved.example.com'")
	if pass(); account.at("moved.example.com") != "" {
		t.Error("a removed domain kept its record")
	}

	left, err := r.Disconnect(ctx)
	if err != nil || len(left) != 0 {
		t.Fatalf("left %v, %v", left, err)
	}
	if account.tunnel != nil || len(account.records) != 2 {
		t.Errorf("after disconnecting: tunnel %v, records %v", account.tunnel, account.records)
	}
	if pass(); account.tunnel != nil {
		t.Error("made a tunnel after disconnecting")
	}
}
