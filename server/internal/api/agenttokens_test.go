package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// The agent's install snippet is one docker run with the token in it.
func TestAgentInstallIsADockerRun(t *testing.T) {
	s := signedUp(t)
	w := s.do("GET", "/api/agent_tokens", "", cookieFor(t, s))
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	var body struct{ Install string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(body.Install, "docker run -d --name meridian-agent") ||
		!strings.Contains(body.Install, "ghcr.io/bigint/meridian-agent:test-version") ||
		!strings.Contains(body.Install, "MERIDIAN_URL=http://meridian.test") {
		t.Fatalf("install:\n%s", body.Install)
	}
}
