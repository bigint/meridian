package router

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/bigint/meridian/torii/internal/health"
)

// DeployOptions tunes Promote; zero values mean the defaults.
type DeployOptions struct {
	HealthPath    string        // default "/up"
	HealthTimeout time.Duration // default 30s
	DrainTimeout  time.Duration // default 30s
	Interval      time.Duration // health poll interval, default 1s
}

func (o DeployOptions) withDefaults() DeployOptions {
	if o.HealthPath == "" {
		o.HealthPath = "/up"
	}
	if o.HealthTimeout <= 0 {
		o.HealthTimeout = 30 * time.Second
	}
	if o.DrainTimeout <= 0 {
		o.DrainTimeout = 30 * time.Second
	}
	if o.Interval <= 0 {
		o.Interval = time.Second
	}
	return o
}

// Promote waits for s.Target to pass its health check and swaps it in, then
// returns a func that drains the previous target for up to DrainTimeout (a
// no-op for a new service). A drain that outlasts DrainTimeout is logged:
// stopping the old container is the caller's job. Callers must serialise
// Promotes themselves, and can hold their lock across Promote only and drain
// after releasing it. A health failure, or ctx ending before the swap, leaves
// the old target serving and returns the error.
func (t *Table) Promote(ctx context.Context, s Service, o DeployOptions, c *http.Client) (drain func(), err error) {
	o = o.withDefaults()
	if err := health.Wait(ctx, c, "http://"+s.Target+o.HealthPath, o.Interval, o.HealthTimeout); err != nil {
		return nil, err
	}
	// The caller may have given up while the last health check was in flight.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	old := t.Swap(s)
	if old == nil {
		return func() {}, nil
	}
	return func() {
		dctx, cancel := context.WithTimeout(context.Background(), o.DrainTimeout)
		defer cancel()
		if err := old.Drain(dctx); err != nil {
			slog.Warn("drain timed out; old target still has requests in flight",
				"service", s.Name, "old_target", old.Addr, "timeout", o.DrainTimeout, "error", err)
		}
	}, nil
}
