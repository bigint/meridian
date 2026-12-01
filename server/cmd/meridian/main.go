// Command meridian serves Meridian: the API, and the Next.js server it starts,
// supervises and reverse-proxies to.
//
//	meridian              serve
//	meridian setup-code   print the code that opens first run
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/bigint/meridian/server/internal/api"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/web"
)

const shutdownTimeout = 10 * time.Second

func main() {
	os.Exit(run(os.Args[1:], os.Getenv, os.Stdout))
}

// run is main with its inputs passed in. It returns the exit status.
func run(args []string, getenv func(string) string, stdout io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "setup-code":
			secret := getenv("SECRET_KEY_BASE")
			if secret == "" {
				fmt.Fprintln(stdout, "meridian: SECRET_KEY_BASE is required")
				return 1
			}
			fmt.Fprintln(stdout, auth.SetupCode(secret))
			return 0
		default:
			fmt.Fprintf(stdout, "meridian: unknown command %q\nusage: meridian [setup-code]\n", args[0])
			return 2
		}
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		slog.New(slog.NewTextHandler(stdout, nil)).Error("can't start", "error", err)
		return 1
	}
	log := slog.New(slog.NewTextHandler(stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	if err := serve(cfg, log); err != nil {
		log.Error("stopped", "error", err)
		return 1
	}
	return 0
}

// serve runs until SIGTERM or SIGINT, then stops accepting, lets requests
// finish for up to 10 seconds, stops the Next.js server and closes the store.
func serve(cfg config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()

	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	if err := os.Chmod(cfg.DataDir, 0o700); err != nil {
		return fmt.Errorf("restrict data directory: %w", err)
	}
	st, err := store.Open(ctx, cfg.DatabasePath())
	if err != nil {
		return err
	}
	defer st.Close()
	if err := store.Migrate(ctx, st); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	authSvc := auth.NewService(st, cfg.SecretKeyBase, time.Now)
	has, err := authSvc.HasUser(ctx)
	if err != nil {
		return fmt.Errorf("look for a user: %w", err)
	}
	if !has {
		log.Info("Meridian setup code: " + auth.SetupCode(cfg.SecretKeyBase))
	}

	argv, env := web.Command(cfg)
	sup := &web.Supervisor{
		Command: argv,
		Env:     env,
		Dir:     cfg.WebDir,
		Probe:   "http://" + web.Addr + "/healthz",
		Log:     log,
	}
	supCtx, stopSup := context.WithCancel(context.Background())
	supDone := make(chan error, 1)
	go func() { supDone <- sup.Run(supCtx) }()
	defer func() {
		stopSup()
		if err := <-supDone; err != nil {
			log.Error("stop web server", "error", err)
		}
	}()

	srv := &http.Server{
		Addr: net.JoinHostPort("", cfg.Port),
		Handler: api.NewHandler(api.Deps{
			Config:   cfg,
			Store:    st,
			Auth:     authSvc,
			Signer:   auth.NewSigner(cfg.SecretKeyBase),
			SignIns:  auth.NewLimiter(10, 3*time.Minute, time.Now),
			Web:      web.Proxy(&url.URL{Scheme: "http", Host: web.Addr}, sup.Ready, cfg.HTTPS),
			WebReady: sup.Ready,
			Log:      log,
		}),
		ReadHeaderTimeout: 10 * time.Second,
	}
	served := make(chan error, 1)
	go func() { served <- srv.ListenAndServe() }()
	log.Info("Meridian is listening", "port", cfg.Port, "version", cfg.Version)

	select {
	case err := <-served:
		return fmt.Errorf("listen: %w", err)
	case <-ctx.Done():
	}
	log.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("shut down: %w", err)
	}
	return nil
}
