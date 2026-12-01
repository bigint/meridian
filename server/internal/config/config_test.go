package config

import (
	"log/slog"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestLoadRequiresURLWithHost(t *testing.T) {
	for _, u := range []string{"", "https://"} {
		_, err := Load(env(map[string]string{"MERIDIAN_URL": u, "SECRET_KEY_BASE": "s"}))
		if err == nil || !strings.Contains(err.Error(), "MERIDIAN_URL must be the address Meridian is reached at") {
			t.Fatalf("url %q: got %v", u, err)
		}
	}
}

func TestLoadRequiresSecretKeyBase(t *testing.T) {
	_, err := Load(env(map[string]string{"MERIDIAN_URL": "http://localhost:3000"}))
	if err == nil || !strings.Contains(err.Error(), "SECRET_KEY_BASE") {
		t.Fatalf("got %v", err)
	}
}

func TestLoadDefaults(t *testing.T) {
	c, err := Load(env(map[string]string{"MERIDIAN_URL": "http://localhost:3000", "SECRET_KEY_BASE": "s"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != "3000" || c.DataDir != "storage" || c.Version != "dev" || c.LogLevel != slog.LevelInfo {
		t.Fatalf("defaults: %+v", c)
	}
	if len(c.InternalToken) != 64 {
		t.Fatalf("token length %d", len(c.InternalToken))
	}
	if c.DatabasePath() != "storage/production.sqlite3" {
		t.Fatalf("db path %q", c.DatabasePath())
	}
}

func TestLoadHTTPS(t *testing.T) {
	for u, want := range map[string]bool{"https://meridian.example.com": true, "http://localhost:3000": false} {
		c, err := Load(env(map[string]string{"MERIDIAN_URL": u, "SECRET_KEY_BASE": "s"}))
		if err != nil {
			t.Fatal(err)
		}
		if c.HTTPS != want {
			t.Fatalf("%s: HTTPS = %v", u, c.HTTPS)
		}
	}
}

func TestLoadLogLevelFallsBackToRails(t *testing.T) {
	base := map[string]string{"MERIDIAN_URL": "http://localhost:3000", "SECRET_KEY_BASE": "s", "RAILS_LOG_LEVEL": "debug"}
	c, err := Load(env(base))
	if err != nil || c.LogLevel != slog.LevelDebug {
		t.Fatalf("got %v, %v", c.LogLevel, err)
	}
	base["MERIDIAN_LOG_LEVEL"] = "warn"
	c, err = Load(env(base))
	if err != nil || c.LogLevel != slog.LevelWarn {
		t.Fatalf("got %v, %v", c.LogLevel, err)
	}
}

func TestLoadPortIsHTTPPortNotPort(t *testing.T) {
	base := map[string]string{"MERIDIAN_URL": "http://localhost:3000", "SECRET_KEY_BASE": "s", "PORT": "4000"}
	c, err := Load(env(base))
	if err != nil || c.Port != "3000" {
		t.Fatalf("PORT=4000 alone: Port = %q, %v; want the default 3000", c.Port, err)
	}
	base["HTTP_PORT"] = "80"
	c, err = Load(env(base))
	if err != nil || c.Port != "80" {
		t.Fatalf("HTTP_PORT=80: Port = %q, %v", c.Port, err)
	}
}

func TestLoadParser(t *testing.T) {
	base := map[string]string{"MERIDIAN_URL": "http://localhost:3000", "SECRET_KEY_BASE": "s"}
	c, err := Load(env(base))
	if err != nil || c.ParseUser != "" || c.ParserDir != "../parser" {
		t.Fatalf("defaults: ParseUser %q, ParserDir %q, %v", c.ParseUser, c.ParserDir, err)
	}
	base["MERIDIAN_PARSE_USER"] = "meridian-parse"
	base["MERIDIAN_PARSER_DIR"] = "/rails/parser"
	c, err = Load(env(base))
	if err != nil || c.ParseUser != "meridian-parse" || c.ParserDir != "/rails/parser" {
		t.Fatalf("set: ParseUser %q, ParserDir %q, %v", c.ParseUser, c.ParserDir, err)
	}
}

func TestLoadGitHub(t *testing.T) {
	base := map[string]string{"MERIDIAN_URL": "http://localhost:3000", "SECRET_KEY_BASE": "s"}
	c, err := Load(env(base))
	if err != nil || c.GitHubAPIURL != "https://api.github.com/" || c.GitHubAppID != "" || c.GitHubAppPrivateKey != "" || c.GitHubToken != "" {
		t.Fatalf("defaults: %q %q %q %q, %v", c.GitHubAPIURL, c.GitHubAppID, c.GitHubAppPrivateKey, c.GitHubToken, err)
	}

	base["GITHUB_APP_ID"] = "12345"
	base["GITHUB_APP_PRIVATE_KEY"] = `-----BEGIN RSA PRIVATE KEY-----\nMIIB\nOgIB\n-----END RSA PRIVATE KEY-----\n`
	base["GITHUB_TOKEN"] = "ghp_test"
	base["GITHUB_API_URL"] = "https://github.example.com/api/v3/"
	c, err = Load(env(base))
	if err != nil {
		t.Fatal(err)
	}
	want := "-----BEGIN RSA PRIVATE KEY-----\nMIIB\nOgIB\n-----END RSA PRIVATE KEY-----\n"
	if c.GitHubAppPrivateKey != want || strings.Contains(c.GitHubAppPrivateKey, `\`) {
		t.Fatalf("key %q, want %q", c.GitHubAppPrivateKey, want)
	}
	if c.GitHubAppID != "12345" || c.GitHubToken != "ghp_test" || c.GitHubAPIURL != "https://github.example.com/api/v3/" {
		t.Fatalf("set: %q %q %q", c.GitHubAppID, c.GitHubToken, c.GitHubAPIURL)
	}
}
