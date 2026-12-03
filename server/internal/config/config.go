// Package config reads Meridian's settings from the environment.
package config

import (
	"crypto/rand"
	"encoding/base64"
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
	Port          string     // PORT, default "3000"
	LogLevel      slog.Level // MERIDIAN_LOG_LEVEL, default info
	Version       string     // MERIDIAN_VERSION, default "dev"
	WebDir        string     // MERIDIAN_WEB_DIR; empty means don't start the child
	WebUser       string     // MERIDIAN_WEB_USER; empty means run it as this user
	InternalToken string     // MERIDIAN_INTERNAL_TOKEN, else 32 random bytes as hex
	Pin           string     // MERIDIAN_PIN, sha256//<base64 SPKI> of this server's certificate; empty means system roots

	GitHubAppID         string // GITHUB_APP_ID
	GitHubAppPrivateKey string // GITHUB_APP_PRIVATE_KEY, every literal `\n` turned into a newline
	GitHubToken         string // GITHUB_TOKEN
	GitHubAPIURL        string // GITHUB_API_URL, default "https://api.github.com/"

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

	c.SecretKeyBase = getenv("SECRET_KEY_BASE")
	if c.SecretKeyBase == "" {
		return c, fmt.Errorf("SECRET_KEY_BASE is required")
	}

	c.DataDir = orDefault(getenv("MERIDIAN_DATA_DIR"), "storage")
	c.Port = orDefault(getenv("PORT"), "3000")
	c.Version = orDefault(getenv("MERIDIAN_VERSION"), "dev")
	c.WebDir = getenv("MERIDIAN_WEB_DIR")
	c.WebUser = getenv("MERIDIAN_WEB_USER")
	c.Pin = strings.TrimSpace(getenv("MERIDIAN_PIN"))

	c.GitHubAppID = getenv("GITHUB_APP_ID")
	// A key in one line of an environment file writes its newlines as \n.
	c.GitHubAppPrivateKey = strings.ReplaceAll(getenv("GITHUB_APP_PRIVATE_KEY"), `\n`, "\n")
	c.GitHubToken = getenv("GITHUB_TOKEN")
	c.GitHubAPIURL = orDefault(getenv("GITHUB_API_URL"), "https://api.github.com/")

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
