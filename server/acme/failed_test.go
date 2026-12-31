package acme

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/store/storetest"
	"github.com/bigint/meridian/server/vault"
)

// failing is a domain that has failed for days, with a certificate until notAfter, or none.
func failing(t *testing.T, notAfter *time.Time) (*Issuer, *store.Store) {
	t.Helper()
	st := storetest.Open(t)
	id := storetest.Service(t, st, "shop", service.DefaultSettings(service.SourceKindImage))
	storetest.Exec(t, st,
		"INSERT INTO service_domains (service_id, name, created_at) VALUES ($1, 'shop.example.com', now())", id)
	storetest.Exec(t, st,
		"UPDATE certificates SET state = 'issuing', attempts = 14, first_failed_at = now() - interval '80 hours'")
	if notAfter != nil {
		storetest.Exec(t, st,
			`UPDATE certificates SET state = 'issued', chain_pem = 'x', key = decode(repeat('00', 40), 'hex'),
               not_after = $1`, *notAfter)
	}
	site, _ := url.Parse("https://meridian.example.com")
	return &Issuer{Store: st, Vault: vault.New([32]byte{1}), Site: site}, st
}

func TestRenewalNeverGivesUpBeforeExpiry(t *testing.T) {
	notAfter := time.Now().Add(20 * 24 * time.Hour)
	i, st := failing(t, &notAfter)
	i.failed(context.Background(), "shop.example.com", errors.New("the CA is down"))
	if state := storetest.One[string](t, st, "SELECT state FROM certificates"); state != "issued" {
		t.Fatalf("state is %s", state)
	}
	next := storetest.One[time.Time](t, st, "SELECT next_try_at FROM certificates")
	if wait := time.Until(next); wait > 6*time.Hour || wait < 5*time.Hour {
		t.Fatalf("tried again in %v", wait)
	}
}

func TestGivesUpWithoutCertificate(t *testing.T) {
	i, st := failing(t, nil)
	i.failed(context.Background(), "shop.example.com", errors.New("no address"))
	if state := storetest.One[string](t, st, "SELECT state FROM certificates"); state != "failed" {
		t.Fatalf("state is %s", state)
	}
}

func TestProblemIsCutOnACharacter(t *testing.T) {
	message := problem(errors.New(strings.Repeat("a", errorMax-1) + "é and more"))
	if !utf8.ValidString(message) || len(message) != errorMax-1 {
		t.Fatalf("%d bytes, valid %v", len(message), utf8.ValidString(message))
	}
}
