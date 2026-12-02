package api

import (
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

// The agent's install snippet is a Kaji config once the reader names a
// server in place of SERVER.
func TestAgentInstallIsAKajiConfig(t *testing.T) {
	s := newProjectsServer(t, storetest.NewFromV01Synced(t))
	w := s.call("GET", "/api/agent_tokens", "")
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	install := decode[struct{ Install string }](t, w).Install
	if strings.Contains(install, "Meridian fills these in") || !strings.Contains(install, "hosts: [SERVER]") || !strings.Contains(install, "ghcr.io/bigint/meridian-agent:test-version") {
		t.Fatalf("install:\n%s", install)
	}
	text := strings.ReplaceAll(install, "[SERVER]", "[web-1.example.com]")
	cfg, err := appconfig.Load(map[string]string{"config/meridian-agent.yml": text}, "config/meridian-agent.yml", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, text)
	}
	if cfg.App != "meridian-agent" || len(cfg.Accessories) != 2 {
		t.Fatalf("config = %+v", cfg)
	}
}
