package notify

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/githost"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/store/storetest"
	"github.com/bigint/meridian/server/vault"
)

func openAlerts(t *testing.T, st *store.Store) []string {
	t.Helper()
	return storetest.One[[]string](t, st, "SELECT COALESCE(array_agg(key ORDER BY key), '{}') FROM alerts")
}

func TestAlertStaysUntoldWhileEmailIsDown(t *testing.T) {
	st := storetest.Open(t)
	// Nothing listens where the email server should be.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(listener.Addr().(*net.TCPAddr).Port)
	listener.Close()
	storetest.Exec(t, st,
		"INSERT INTO notification_channels (kind, settings, updated_at) VALUES ('email', $1, now())",
		Settings{Host: "127.0.0.1", Port: port, FromAddress: "meridian@example.com"})
	storetest.Exec(t, st,
		`INSERT INTO users (email_address, password_hash, role, created_at, updated_at)
         VALUES ('owner@example.com', '$argon2id$v=19$x', 'owner', now(), now())`)
	server := storetest.Node(t, st, "full")
	storetest.Exec(t, st, "UPDATE servers SET disk_used = 95, disk_free = 5 WHERE id = $1", server)
	site, _ := url.Parse("https://meridian.example.com")
	n := &Notifier{Config: &config.Config{URL: *site}, Store: st, Vault: vault.New([32]byte{1}), Git: githost.New()}
	if err := n.AlertOwners(context.Background()); err != nil {
		t.Fatal(err)
	}
	if open := openAlerts(t, st); len(open) != 0 {
		t.Fatalf("an alert nobody got counts as told: %v", open)
	}
}

func TestAlertIsToldOnce(t *testing.T) {
	st := storetest.Open(t)
	ctx := context.Background()
	owners := []string{"one@example.com", "two@example.com"}
	sent := []string{}
	// One Owner's address is refused: the other was told, so nobody is told again.
	err := tellOwners(ctx, st, problem{Key: "edge"}, owners, func(to string) error {
		if to == "one@example.com" {
			return errors.New("refused")
		}
		sent = append(sent, to)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, owners[1:]) || !slices.Equal(openAlerts(t, st), []string{"edge"}) {
		t.Fatalf("sent to %v, open %v", sent, openAlerts(t, st))
	}
}

func TestExpiringCertificatesAreProblems(t *testing.T) {
	st := storetest.Open(t)
	id := storetest.Service(t, st, "shop", service.DefaultSettings(service.SourceKindImage))
	for name, days := range map[string]int{"soon.example.com": 6, "later.example.com": 8, "past.example.com": -1} {
		storetest.Exec(t, st,
			"INSERT INTO service_domains (service_id, name, created_at) VALUES ($1, $2, now())", id, name)
		storetest.Exec(t, st,
			`UPDATE certificates SET state = 'issued', chain_pem = 'x', key = decode(repeat('00', 40), 'hex'),
               not_after = $2, last_error = 'refused' WHERE name = $1`,
			name, time.Now().Add(time.Duration(days)*24*time.Hour))
	}
	var now []problem
	n := &Notifier{Store: st}
	if err := n.certificates(context.Background(), "https://meridian.example.com", &now); err != nil {
		t.Fatal(err)
	}
	keys := []string{}
	for _, p := range now {
		keys = append(keys, p.Key)
	}
	if want := []string{"certificate:past.example.com", "certificate:soon.example.com"}; !slices.Equal(keys, want) {
		t.Fatalf("problems %v, not %v", keys, want)
	}
}
