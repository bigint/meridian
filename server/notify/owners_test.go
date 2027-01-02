package notify

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"testing"

	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/githost"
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
	err := tellOwners(ctx, st, problem{Key: "tunnel"}, owners, func(to string) error {
		if to == "one@example.com" {
			return errors.New("refused")
		}
		sent = append(sent, to)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sent, owners[1:]) || !slices.Equal(openAlerts(t, st), []string{"tunnel"}) {
		t.Fatalf("sent to %v, open %v", sent, openAlerts(t, st))
	}
}

func TestTunnelDownIsAProblem(t *testing.T) {
	st := storetest.Open(t)
	storetest.Exec(t, st,
		`INSERT INTO tunnel (account_id, name, tunnel_id, status, created_at, updated_at)
         VALUES ('account', 'meridian', 'id', 'healthy', now(), now())`)
	n := &Notifier{Store: st}
	for status, want := range map[string]int{"healthy": 0, "down": 1} {
		storetest.Exec(t, st, "UPDATE tunnel SET status = $1", status)
		var now []problem
		if err := n.tunnel(context.Background(), "https://meridian.example.com", &now); err != nil {
			t.Fatal(err)
		}
		if len(now) != want {
			t.Errorf("%s: %d problems, want %d", status, len(now), want)
		}
	}
}
