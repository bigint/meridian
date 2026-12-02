// Package appconfigstest gives tests in other packages a real parser and a
// config that parses.
package appconfigstest

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/bigint/meridian/server/internal/appconfigs"
)

// Good returns a small Kaji config that parses, for the given app.
func Good(service string) string {
	return "app: " + service + "\n" +
		"image: example/" + service + "\n" +
		"servers:\n" +
		"  web:\n" +
		"    hosts: [web-9.example.com]\n" +
		"registry:\n" +
		"  server: ghcr.io\n" +
		"  username: example\n" +
		"  password: REGISTRY_PASSWORD\n"
}

// CachedRunner is the real parser, counting how often it is asked.
type CachedRunner struct {
	calls atomic.Int64
}

// Cached returns the real parser with a call counter. The name is kept from
// the old helper; parsing in process is fast, so nothing is cached.
func Cached(t testing.TB) *CachedRunner {
	t.Helper()
	return &CachedRunner{}
}

// Parse is appconfigs.Parser.Parse, counted.
func (c *CachedRunner) Parse(ctx context.Context, files map[string]string, entries []appconfigs.Entry) ([]appconfigs.Result, error) {
	c.calls.Add(1)
	return appconfigs.Parser{}.Parse(ctx, files, entries)
}

// Calls is the number of parses asked of this parser.
func (c *CachedRunner) Calls() int { return int(c.calls.Load()) }
