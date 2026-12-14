// Package config reads the server's settings from its environment.
//
// Names, defaults and messages here match what the installer, `bin/dev` and the image document.
package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const minSecretKey = 32

var (
	ErrNoSecretKey   = errors.New("MERIDIAN_SECRET_KEY is required")
	ErrNoDatabaseURL = errors.New(
		"MERIDIAN_DATABASE_URL is required: the Postgres Meridian keeps its records in, such as postgres://meridian:…@localhost/meridian",
	)
	ErrNoClickHouseURL = errors.New(
		"MERIDIAN_CLICKHOUSE_URL is required: the ClickHouse Meridian keeps its history in, such as http://localhost:8123",
	)
	ErrNoSecretsKey = errors.New(
		"MERIDIAN_SECRETS_KEY is required: it seals the secrets Meridian keeps (make one with openssl rand -base64 32)",
	)
	// The value is a secret, so the message doesn't echo it.
	ErrSecretsKeyEncoding = errors.New(
		"MERIDIAN_SECRETS_KEY must be standard base64 of 32 random bytes (make one with openssl rand -base64 32)",
	)
)

func urlError(got string) error {
	return fmt.Errorf("MERIDIAN_URL must be the address Meridian is reached at, such as https://meridian.example.com (got %q)", got)
}

func peerURLError(got string) error {
	return fmt.Errorf("MERIDIAN_PEER_URL must be where other Meridian replicas reach this one, such as http://meridian-2:80 (got %q)", got)
}

// The value is a secret, so the message doesn't echo it.
func shortSecretKeyError(length int) error {
	return fmt.Errorf("MERIDIAN_SECRET_KEY must be at least %d bytes, got %d (make one with openssl rand -hex 64)", minSecretKey, length)
}

func portError(got string) error {
	return fmt.Errorf("PORT must be a port number (got %q)", got)
}

func webDirError(got string) error {
	return fmt.Errorf("MERIDIAN_WEB_DIR must be the built web app, a folder holding index.html (got %q)", got)
}

func secretsKeyLengthError(length int) error {
	return fmt.Errorf("MERIDIAN_SECRETS_KEY must decode to 32 bytes, got %d (make one with openssl rand -base64 32)", length)
}

// Config is the server's settings.
type Config struct {
	// Meridian speaks plain HTTP; an `https://` URL means a proxy in front does HTTPS.
	URL         url.URL
	HTTPS       bool
	SecretKey   string
	DatabaseURL string
	Port        uint16
	// Empty when Meridian serves no web app.
	WebDir     string
	ClickHouse ClickHouse
	SecretsKey [32]byte
	// Where other replicas reach this one: `MERIDIAN_PEER_URL`, or this host's name and port.
	PeerURL url.URL
}

// ClickHouse is where Meridian keeps its history.
type ClickHouse struct {
	URL string
	// Empty is ClickHouse's `default`.
	User     string
	Password string
	Database string
}

// String leaves out the password, so a log line never carries it.
func (c ClickHouse) String() string {
	return fmt.Sprintf("url=%s user=%s database=%s", c.URL, c.User, c.Database)
}

// FromEnv reads every setting, and fails on the first that is missing or wrong.
func FromEnv() (Config, error) {
	get := func(name string) string {
		value, _ := trimmed(name)
		return value
	}
	or := func(name string, fallback string) string {
		value, ok := trimmed(name)
		if !ok {
			return fallback
		}
		return value
	}

	rawURL := get("MERIDIAN_URL")
	siteURL, ok := parseHTTPURL(rawURL)
	if !ok || siteURL.Hostname() == "" {
		return Config{}, urlError(rawURL)
	}
	https := siteURL.Scheme == "https"

	secretKey, err := SecretKeyFromEnv()
	if err != nil {
		return Config{}, err
	}

	port, err := PortFromEnv()
	if err != nil {
		return Config{}, err
	}

	databaseURL, err := DatabaseURLFromEnv()
	if err != nil {
		return Config{}, err
	}

	clickhouse := ClickHouse{
		URL:      get("MERIDIAN_CLICKHOUSE_URL"),
		User:     get("MERIDIAN_CLICKHOUSE_USER"),
		Password: get("MERIDIAN_CLICKHOUSE_PASSWORD"),
		Database: or("MERIDIAN_CLICKHOUSE_DB", "meridian"),
	}
	if clickhouse.URL == "" {
		return Config{}, ErrNoClickHouseURL
	}

	webDir := get("MERIDIAN_WEB_DIR")
	if webDir != "" {
		info, err := os.Stat(filepath.Join(webDir, "index.html"))
		if err != nil || !info.Mode().IsRegular() {
			return Config{}, webDirError(webDir)
		}
	}

	rawPeer, ok := trimmed("MERIDIAN_PEER_URL")
	if !ok {
		host := or("HOSTNAME", "localhost")
		rawPeer = fmt.Sprintf("http://%s:%d", host, port)
	}
	peerURL, ok := parseHTTPURL(rawPeer)
	if !ok {
		return Config{}, peerURLError(rawPeer)
	}

	rawKey, ok := trimmed("MERIDIAN_SECRETS_KEY")
	if !ok {
		return Config{}, ErrNoSecretsKey
	}
	secretsKey, err := decodeSecretsKey(rawKey)
	if err != nil {
		return Config{}, err
	}

	return Config{
		URL:         siteURL,
		HTTPS:       https,
		SecretKey:   secretKey,
		DatabaseURL: databaseURL,
		Port:        port,
		WebDir:      webDir,
		ClickHouse:  clickhouse,
		SecretsKey:  secretsKey,
		PeerURL:     peerURL,
	}, nil
}

// An http or https URL with a host, written the one way a browser writes it: host in lower case,
// no default port, and a path of at least "/".
func parseHTTPURL(raw string) (url.URL, bool) {
	parsed, err := url.Parse(raw)
	if err != nil {
		return url.URL{}, false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return url.URL{}, false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return url.URL{}, false
	}
	port := parsed.Port()
	if (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
		port = ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	parsed.Host = host
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return *parsed, true
}

// A variable that is set, trimmed, and not empty.
func trimmed(name string) (string, bool) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return "", false
	}
	return value, true
}

// SecretKeyFromEnv reads `MERIDIAN_SECRET_KEY`, at least 32 bytes.
func SecretKeyFromEnv() (string, error) {
	key, ok := trimmed("MERIDIAN_SECRET_KEY")
	if !ok {
		return "", ErrNoSecretKey
	}
	if len(key) < minSecretKey {
		return "", shortSecretKeyError(len(key))
	}
	return key, nil
}

// PortFromEnv reads `PORT`, 3000 when it isn't set.
func PortFromEnv() (uint16, error) {
	raw, ok := trimmed("PORT")
	if !ok {
		raw = "3000"
	}
	port, err := strconv.ParseUint(raw, 10, 16)
	if err != nil {
		return 0, portError(raw)
	}
	return uint16(port), nil
}

// DatabaseURLFromEnv reads `MERIDIAN_DATABASE_URL`.
func DatabaseURLFromEnv() (string, error) {
	databaseURL, ok := trimmed("MERIDIAN_DATABASE_URL")
	if !ok {
		return "", ErrNoDatabaseURL
	}
	return databaseURL, nil
}

func decodeSecretsKey(raw string) ([32]byte, error) {
	var key [32]byte
	decoded, err := base64.StdEncoding.Strict().DecodeString(raw)
	if err != nil {
		return key, ErrSecretsKeyEncoding
	}
	if len(decoded) != len(key) {
		return key, secretsKeyLengthError(len(decoded))
	}
	copy(key[:], decoded)
	return key, nil
}
