package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/join"
)

// joinCommand asks for a join line for roles and returns it.
func joinCommand(t *testing.T, s *testServer, cookie, roles string) string {
	t.Helper()
	w := s.do("POST", "/api/join-tokens", `{"roles":`+roles+`}`, cookie)
	if w.Code != 201 {
		t.Fatalf("join token: %d %s", w.Code, w.Body)
	}
	var body struct{ Command string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Command
}

// tokenIn is the value after --token in a join line.
func tokenIn(t *testing.T, command string) string {
	t.Helper()
	f := strings.Fields(command)
	for i, v := range f {
		if v == "--token" && i+1 < len(f) {
			return f[i+1]
		}
	}
	t.Fatalf("no --token in %q", command)
	return ""
}

func TestJoinTokenCommand(t *testing.T) {
	s, cookie, _ := clockedServer(t)
	got := joinCommand(t, s, cookie, `["node","builder"]`)
	want := "curl -fsSL https://raw.githubusercontent.com/bigint/meridian/test-version/install.sh | sh -s -- --role node,builder --join http://meridian.test --token meridian_join_"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("command = %q\nwant prefix %q", got, want)
	}
	// A joining server runs the same release's images as this Meridian.
	if !strings.Contains(got, " --version test-version") {
		t.Fatalf("command = %q, want --version test-version", got)
	}
	if strings.Contains(got, "--pin") {
		t.Fatalf("no MERIDIAN_PIN, yet the command pins: %q", got)
	}
}

func TestJoinTokenCommandPins(t *testing.T) {
	s, cookie, _ := clockedServer(t)
	s.deps.Config.Pin = "sha256//abc="
	s.handler = NewHandler(s.deps)
	got := joinCommand(t, s, cookie, `["node"]`)
	if !strings.HasSuffix(got, " --pin sha256//abc=") {
		t.Fatalf("command = %q, want it to end with the pin", got)
	}
}

func TestJoinTokenRefusesUnknownRoles(t *testing.T) {
	s, cookie, _ := clockedServer(t)
	for _, roles := range []string{`[]`, `["web"]`, `["node","node"]`} {
		if w := s.do("POST", "/api/join-tokens", `{"roles":`+roles+`}`, cookie); w.Code != 422 {
			t.Errorf("roles %s: %d %s, want 422", roles, w.Code, w.Body)
		}
	}
}

func TestDeleteServerRevokesItsToken(t *testing.T) {
	s, cookie, now := clockedServer(t)
	token := tokenIn(t, joinCommand(t, s, cookie, `["node"]`))
	res, err := join.Join(context.Background(), s.deps.Store, nodeapi.JoinRequest{
		Token: token, Hostname: "web-1", MachineID: "m1", PublicIP: "203.0.113.5", WGPublicKey: "k1",
	}, *now)
	if err != nil {
		t.Fatal(err)
	}
	joins := &join.Handler{Store: s.deps.Store, Now: s.deps.Now}
	desired := func() int {
		r := httptest.NewRequest("GET", "/agent/desired", nil)
		r.Header.Set("Authorization", "Bearer "+res.AgentToken)
		w := httptest.NewRecorder()
		joins.ServeDesired(w, r)
		return w.Code
	}
	if c := desired(); c != http.StatusOK {
		t.Fatalf("desired before delete: %d", c)
	}
	path := "/api/servers/" + strconv.FormatInt(res.ServerID, 10)
	if w := s.do("DELETE", path, "", cookie); w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if c := desired(); c != http.StatusUnauthorized {
		t.Fatalf("desired after delete: %d, want 401", c)
	}
	if w := s.do("DELETE", path, "", cookie); w.Code != 404 {
		t.Fatalf("second delete: %d, want 404", w.Code)
	}
}
