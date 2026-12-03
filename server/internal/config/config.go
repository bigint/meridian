// Package config reads Meridian's settings from the environment.
package config

import (
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
)

// Config is the process configuration. Only MERIDIAN_SECRET_KEY and MERIDIAN_URL
// are required.
type Config struct {
	URL       *url.URL   // MERIDIAN_URL
	HTTPS     bool       // URL.Scheme == "https"
	SecretKey string     // MERIDIAN_SECRET_KEY
	DataDir   string     // MERIDIAN_DATA_DIR, default "storage"
	Port      string     // PORT, default "3000"
	LogLevel  slog.Level // MERIDIAN_LOG_LEVEL, default info
	Version   string     // MERIDIAN_VERSION, default "dev"
	WebDir    string     // MERIDIAN_WEB_DIR; empty means don't start the child
	WebUser   string     // MERIDIAN_WEB_USER; empty means run it as this user
	Pin       string     // MERIDIAN_PIN, sha256//<base64 SPKI> of this server's certificate; empty means system roots

	GitHubToken  string // GITHUB_PAT, used when none is kept in settings
	GitHubAPIURL string // GITHUB_API_URL, default "https://api.github.com/"

	// A dev seed: when nothing is connected, Meridian saves these on first
	// start. Empty means no seed.
	ClickHouseURL      string // MERIDIAN_CLICKHOUSE_URL
	ClickHouseUser     string // MERIDIAN_CLICKHOUSE_USER
	ClickHousePassword string // MERIDIAN_CLICKHOUSE_PASSWORD
	ClickHouseDB       string // MERIDIAN_CLICKHOUSE_DB

	SecretsKey []byte // MERIDIAN_SECRETS_KEY, standard base64 of 32 bytes; nil when unset
}

// Load builds a Config from getenv (usually os.Getenv).
func Load(getenv func(string) string) (Config, error) {
	var c Config

	raw := strings.TrimSpace(getenv("MERIDIAN_URL"))
	u, err := url.Parse(raw)
	if raw == "" || err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return c, fmt.Errorf("MERIDIAN_URL must be the address Meridian is reached at, such as https://meridian.example.com (got %q)", raw)
	}
	c.URL = u
	c.HTTPS = u.Scheme == "https"

	c.SecretKey = getenv("MERIDIAN_SECRET_KEY")
	if c.SecretKey == "" {
		return c, fmt.Errorf("MERIDIAN_SECRET_KEY is required")
	}

	c.DataDir = orDefault(getenv("MERIDIAN_DATA_DIR"), "storage")
	c.Port = orDefault(getenv("PORT"), "3000")
	c.Version = orDefault(getenv("MERIDIAN_VERSION"), "dev")
	c.WebDir = getenv("MERIDIAN_WEB_DIR")
	c.WebUser = getenv("MERIDIAN_WEB_USER")
	c.Pin = strings.TrimSpace(getenv("MERIDIAN_PIN"))

	c.GitHubToken = getenv("GITHUB_PAT")
	c.GitHubAPIURL = orDefault(getenv("GITHUB_API_URL"), "https://api.github.com/")

	c.ClickHouseURL = strings.TrimSpace(getenv("MERIDIAN_CLICKHOUSE_URL"))
	c.ClickHouseUser = strings.TrimSpace(getenv("MERIDIAN_CLICKHOUSE_USER"))
	c.ClickHousePassword = strings.TrimSpace(getenv("MERIDIAN_CLICKHOUSE_PASSWORD"))
	c.ClickHouseDB = strings.TrimSpace(getenv("MERIDIAN_CLICKHOUSE_DB"))

	if c.LogLevel, err = parseLevel(getenv("MERIDIAN_LOG_LEVEL")); err != nil {
		return c, err
	}

	// The error names the variable only: the value is a secret, so it is never echoed.
	if raw := strings.TrimSpace(getenv("MERIDIAN_SECRETS_KEY")); raw != "" {
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil {
			return c, fmt.Errorf("MERIDIAN_SECRETS_KEY must be standard base64 of 32 random bytes (make one with openssl rand -base64 32)")
		}
		if len(key) != 32 {
			return c, fmt.Errorf("MERIDIAN_SECRETS_KEY must decode to 32 bytes, got %d (make one with openssl rand -base64 32)", len(key))
		}
		c.SecretsKey = key
	}

	return c, nil
}

// DatabasePath is the SQLite file inside the data directory.
func (c Config) DatabasePath() string {
	return filepath.Join(c.DataDir, "production.sqlite3")
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

// parseLevel reads a log level: debug, info, warn or error.
func parseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("unknown log level %q", s)
}
