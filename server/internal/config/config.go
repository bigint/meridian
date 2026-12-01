// Package config reads Meridian's settings from the environment.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/url"
	"path/filepath"
	"strings"
)

// Config is the process configuration. Only SECRET_KEY_BASE and MERIDIAN_URL
// are required.
type Config struct {
	URL           *url.URL   // MERIDIAN_URL
	HTTPS         bool       // URL.Scheme == "https"
	SecretKeyBase string     // SECRET_KEY_BASE
	DataDir       string     // MERIDIAN_DATA_DIR, default "storage"
	Port          string     // HTTP_PORT, default "3000"; PORT is not read
	LogLevel      slog.Level // MERIDIAN_LOG_LEVEL, else RAILS_LOG_LEVEL, default info
	Version       string     // MERIDIAN_VERSION, default "dev"
	WebDir        string     // MERIDIAN_WEB_DIR; empty means don't start the child
	WebUser       string     // MERIDIAN_WEB_USER; empty means run it as this user
	InternalToken string     // MERIDIAN_INTERNAL_TOKEN, else 32 random bytes as hex
	ParseUser     string     // MERIDIAN_PARSE_USER; empty means parse configs as this user
	ParserDir     string     // MERIDIAN_PARSER_DIR, default "../parser"

	GitHubAppID         string // GITHUB_APP_ID
	GitHubAppPrivateKey string // GITHUB_APP_PRIVATE_KEY, every literal `\n` turned into a newline
	GitHubToken         string // GITHUB_TOKEN
	GitHubAPIURL        string // GITHUB_API_URL, default "https://api.github.com/"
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

	c.SecretKeyBase = getenv("SECRET_KEY_BASE")
	if c.SecretKeyBase == "" {
		return c, fmt.Errorf("SECRET_KEY_BASE is required")
	}

	c.DataDir = orDefault(getenv("MERIDIAN_DATA_DIR"), "storage")
	// HTTP_PORT, as v0.1 named the public port. v0.1 used PORT for an internal
	// port, so an install that set it must not move the server.
	c.Port = orDefault(getenv("HTTP_PORT"), "3000")
	c.Version = orDefault(getenv("MERIDIAN_VERSION"), "dev")
	c.WebDir = getenv("MERIDIAN_WEB_DIR")
	c.WebUser = getenv("MERIDIAN_WEB_USER")
	c.ParseUser = getenv("MERIDIAN_PARSE_USER")
	c.ParserDir = orDefault(getenv("MERIDIAN_PARSER_DIR"), "../parser")

	c.GitHubAppID = getenv("GITHUB_APP_ID")
	// A key in one line of an environment file writes its newlines as \n.
	c.GitHubAppPrivateKey = strings.ReplaceAll(getenv("GITHUB_APP_PRIVATE_KEY"), `\n`, "\n")
	c.GitHubToken = getenv("GITHUB_TOKEN")
	c.GitHubAPIURL = orDefault(getenv("GITHUB_API_URL"), "https://api.github.com/")

	level := orDefault(getenv("MERIDIAN_LOG_LEVEL"), getenv("RAILS_LOG_LEVEL"))
	if c.LogLevel, err = parseLevel(level); err != nil {
		return c, err
	}

	c.InternalToken = getenv("MERIDIAN_INTERNAL_TOKEN")
	if c.InternalToken == "" {
		b := make([]byte, 32)
		if _, err := rand.Read(b); err != nil {
			return c, fmt.Errorf("generate internal token: %w", err)
		}
		c.InternalToken = hex.EncodeToString(b)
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

// parseLevel accepts slog names plus the ones RAILS_LOG_LEVEL took in v0.1
// (warning, fatal, unknown), which is still read.
func parseLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "info":
		return slog.LevelInfo, nil
	case "debug":
		return slog.LevelDebug, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error", "fatal", "unknown":
		return slog.LevelError, nil
	}
	return slog.LevelInfo, fmt.Errorf("unknown log level %q", s)
}
