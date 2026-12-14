package clickhouse

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
)

const (
	retryEvery = 10 * time.Second
	pingEvery  = 30 * time.Second
)

// Spawn keeps client's readiness and tables up to date until t stops.
func Spawn(client *Client, st *store.Store, t *tasks.Tasks) {
	group := t.Group("clickhouse")
	ctx := group.Context()
	group.Go(func() { client.keep(ctx, st) })
}

// keep watches ClickHouse until ctx ends. After an outage the tables are made again, since they
// may be lost.
func (c *Client) keep(ctx context.Context, st *store.Store) {
	conn := c.config
	wait := time.Duration(0)
	saidUnprepared := false
	for {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-c.kick:
		case <-timer.C:
		}
		timer.Stop()
		wait = retryEvery
		pinged := c.ping(ctx)
		if ctx.Err() != nil {
			return
		}
		if pinged != nil {
			if c.sayDown() {
				slog.Warn("ClickHouse isn't answering; history is unavailable",
					"error", firstLine(pinged, conn.Password))
			}
			continue
		}
		if !c.Ready() {
			prepared := c.prepare(ctx)
			if ctx.Err() != nil {
				return
			}
			if prepared != nil {
				if !saidUnprepared {
					saidUnprepared = true
					slog.Warn("ClickHouse: prepare history", "error", scrub(prepared.Error(), conn.Password))
				}
				continue
			}
			c.markReady()
			saidUnprepared = false
			slog.Info("ClickHouse is ready", "database", conn.Database)
			// Tables made anew have the schema's default TTL.
			c.ApplySavedRetention(ctx, st)
			if ctx.Err() != nil {
				return
			}
		}
		wait = pingEvery
	}
}

// ApplySavedRetention reads the saved retention and applies it; one at a time, so the newest save
// wins.
func (c *Client) ApplySavedRetention(ctx context.Context, st *store.Store) {
	c.retentionMu.Lock()
	defer c.retentionMu.Unlock()
	retention, err := SavedRetention(ctx, st)
	if err != nil {
		slog.Warn("read the saved retention", "error", err.Error())
		return
	}
	applied := c.active()
	if applied == nil {
		applied = c.note(c.retain(ctx, retention))
	}
	if applied != nil {
		slog.Warn("ClickHouse: apply the saved retention", "error", scrub(applied.Error(), c.config.Password))
	}
}

// ping names no database: it may not exist yet.
func (c *Client) ping(ctx context.Context) error {
	return c.run(ctx, true, "SELECT 1", Params{})
}

func (c *Client) prepare(ctx context.Context) error {
	db := Params{"db": c.config.Database}
	if err := c.run(ctx, true, "CREATE DATABASE IF NOT EXISTS {db:Identifier}", db); err != nil {
		return fmt.Errorf("make the database: %w", err)
	}
	if err := c.makeTables(ctx); err != nil {
		return fmt.Errorf("make the tables: %w", err)
	}
	return nil
}
