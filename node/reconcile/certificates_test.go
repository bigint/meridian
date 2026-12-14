package reconcile

import (
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/bigint/meridian/proto"
)

type heldCerts struct {
	held map[string]proto.Certificate
	puts []string
}

func (h *heldCerts) Certificates() ([]proto.CertRef, error) {
	var out []proto.CertRef
	for _, name := range slices.Sorted(maps.Keys(h.held)) {
		out = append(out, proto.CertRef{Name: name, Serial: h.held[name].Serial})
	}
	return out, nil
}

func (h *heldCerts) PutCertificate(c proto.Certificate) error {
	h.held[c.Name] = c
	h.puts = append(h.puts, c.Name)
	return nil
}

func (h *heldCerts) DropCertificate(name string) error {
	delete(h.held, name)
	return nil
}

func serving(serials map[string]string) func(string) (proto.Certificate, error) {
	return func(name string) (proto.Certificate, error) {
		serial, ok := serials[name]
		if !ok {
			return proto.Certificate{}, errNoCertificate
		}
		return proto.Certificate{Name: name, Serial: serial, ChainPEM: "chain", KeyPEM: "key"}, nil
	}
}

func TestSyncFetchesMissing(t *testing.T) {
	store := &heldCerts{held: map[string]proto.Certificate{}}
	err := syncCertificates(store, []proto.CertRef{{Name: "a.example.com", Serial: "1"}}, serving(map[string]string{"a.example.com": "1"}))
	if err != nil || store.held["a.example.com"].Serial != "1" {
		t.Fatalf("err %v, held %v", err, store.held)
	}
}

func TestSyncSkipsSameSerial(t *testing.T) {
	store := &heldCerts{held: map[string]proto.Certificate{"a.example.com": {Name: "a.example.com", Serial: "1"}}}
	fetch := func(string) (proto.Certificate, error) {
		t.Fatal("fetched a certificate the proxy holds")
		return proto.Certificate{}, nil
	}
	if err := syncCertificates(store, []proto.CertRef{{Name: "a.example.com", Serial: "1"}}, fetch); err != nil {
		t.Fatal(err)
	}
}

func TestSyncReplacesNewSerial(t *testing.T) {
	store := &heldCerts{held: map[string]proto.Certificate{"a.example.com": {Name: "a.example.com", Serial: "1"}}}
	err := syncCertificates(store, []proto.CertRef{{Name: "a.example.com", Serial: "2"}}, serving(map[string]string{"a.example.com": "2"}))
	if err != nil || store.held["a.example.com"].Serial != "2" {
		t.Fatalf("err %v, held %v", err, store.held)
	}
}

func TestSyncDeletesUnwanted(t *testing.T) {
	store := &heldCerts{held: map[string]proto.Certificate{"old.example.com": {Name: "old.example.com", Serial: "1"}}}
	if err := syncCertificates(store, nil, serving(nil)); err != nil {
		t.Fatal(err)
	}
	if len(store.held) != 0 {
		t.Fatalf("still holds %v", store.held)
	}
}

func TestSyncOneFailureDoesNotBlockOthers(t *testing.T) {
	store := &heldCerts{held: map[string]proto.Certificate{}}
	want := []proto.CertRef{{Name: "gone.example.com", Serial: "1"}, {Name: "b.example.com", Serial: "1"}}
	err := syncCertificates(store, want, serving(map[string]string{"b.example.com": "1"}))
	if !errors.Is(err, errNoCertificate) {
		t.Fatalf("got %v, want the failure reported", err)
	}
	if _, ok := store.held["b.example.com"]; !ok {
		t.Fatal("one failure stopped the others")
	}
}
