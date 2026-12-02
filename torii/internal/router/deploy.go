package router

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/bigint/meridian/torii/internal/health"
)

// DeployOptions tunes Deploy; zero values mean the defaults.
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

// Deploy waits for s.Target to pass its health check, swaps it in, then
// drains the previous target for up to DrainTimeout. A health failure or ctx
// cancellation leaves the old target serving. A drain that outlasts
// DrainTimeout is logged and Deploy still returns nil: stopping the old
// container is the caller's job. Callers must serialise Deploys themselves.
func (t *Table) Deploy(ctx context.Context, s Service, o DeployOptions, c *http.Client) error {
	drain, err := t.Promote(ctx, s, o, c)
	if err != nil {
		return err
	}
	drain()
	return nil
}

// Promote is Deploy without the drain: it waits for s.Target to pass its
// health check and swaps it in, then returns a func that drains the previous
// target for up to DrainTimeout (a no-op for a new service). Callers can hold
// their serialising lock across Promote only and drain after releasing it. If
// ctx ends before the swap, the old target keeps serving and ctx's error is
// returned.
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
