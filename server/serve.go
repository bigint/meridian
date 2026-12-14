package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/api"
	"github.com/bigint/meridian/server/builds"
	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/desired"
	"github.com/bigint/meridian/server/github"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/ingest"
	"github.com/bigint/meridian/server/join"
	"github.com/bigint/meridian/server/listen"
	"github.com/bigint/meridian/server/migrations"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
	"github.com/bigint/meridian/server/telemetry"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

const (
	drainTimeout = 10 * time.Second
	// Fits within the 30 seconds the container gets to stop.
	shutdownTimeout = 25 * time.Second
)

// runServe serves until a signal, and is the exit code.
func runServe() int {
	proto.InitLogging()
	cfg, err := config.FromEnv()
	if err != nil {
		slog.Error("can't start: fix the configuration", "error", err.Error())
		return proto.ExitConfig
	}
	if err := serve(cfg); err != nil {
		slog.Error("stopped", "error", err.Error())
		if errors.Is(err, store.ErrURL) || errors.Is(err, vault.ErrWrongKey) {
			return proto.ExitConfig
		}
		return 1
	}
	return 0
}

func serve(cfg config.Config) error {
	st, err := store.Open(context.Background(), cfg.DatabaseURL, migrations.Files)
	if err != nil {
		return err
	}
	served := serveStore(cfg, st)
	st.Close()
	return served
}

func serveStore(cfg config.Config, st *store.Store) error {
	ctx := context.Background()
	port := cfg.Port
	started, err := presence.StartedNow(ctx, st.Read())
	if err != nil {
		return err
	}
	changes, err := world.Listen(ctx, st)
	if err != nil {
		return fmt.Errorf("listen for changes: %w", err)
	}
	worlds, err := world.Load(ctx, st)
	if err != nil {
		changes.Close()
		return fmt.Errorf("load desired state: %w", err)
	}
	state := api.NewAppState(cfg, st, started, worlds)
	if err := vault.CheckKey(ctx, state.Store, state.Vault); err != nil {
		changes.Close()
		return err
	}
	hasUser, err := state.Auth.HasUser(ctx)
	if err != nil {
		changes.Close()
		return fmt.Errorf("look for a user: %w", err)
	}
	if !hasUser {
		announceSetup(state)
	}
	github.UseApp(ctx, state.Store, state.Vault, state.Git)

	// Groups stop in the reverse of this order.
	t := tasks.New()
	// First, so it stops last and writes back what the others heard.
	spawnLiveness(state, t)
	world.Spawn(state.Store, state.World, state.Live, changes, t)
	hub.Spawn(state.Live, t)
	github.Spawn(githubHandler(state), t)
	ingest.Spawn(state.Ingest, state.Store, state.Live, t)
	clickhouse.Spawn(state.Clickhouse, state.Store, t)
	// Last, so it stops first and no job starts while requests drain.
	spawnLeader(state, t)

	signals := make(chan os.Signal, 2)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)

	listener, err := listenTCP(port)
	if err != nil {
		t.Shutdown(time.Now().Add(shutdownTimeout))
		return fmt.Errorf("listen: %w", err)
	}
	stop, stopServing := context.WithCancel(context.Background())
	defer stopServing()
	served := make(chan struct{})
	go func() {
		defer close(served)
		listen.Serve(stop, listener, siteChecks(state.Router(otherRoutes(state)), state.Config), drainTimeout)
	}()
	slog.Info("Meridian is listening", "port", port, "version", proto.Version())

	var outcome error
	stoppedServing := false
	select {
	case <-served:
		stoppedServing = true
	case <-t.Failed():
		outcome = errors.New("a background task panicked")
	case <-signals:
	}
	exitOnSecondSignal(signals)
	deadline := time.Now().Add(shutdownTimeout)
	if stoppedServing {
		t.Shutdown(deadline)
		return errors.New("the server stopped")
	}
	slog.Info("shutting down")
	// Stop the background work first so no job starts while requests drain.
	t.Cancel("leader")
	stopServing()
	<-served
	t.Shutdown(deadline)
	return outcome
}

// otherRoutes is the routes outside the API's own, each given what it needs of the state.
func otherRoutes(s *api.AppState) httpapi.Routes {
	var routes httpapi.Routes
	for _, more := range []httpapi.Routes{
		s.Viewers.Routes(),
		s.Live.Routes(),
		(&ingest.Handler{Store: s.Store, Queue: s.Ingest}).Routes(),
		(&join.Handler{Store: s.Store, Live: s.Live}).Routes(),
		(&desired.Handler{
			Store:   s.Store,
			Live:    s.Live,
			Vault:   s.Vault,
			HTTP:    s.HTTP,
			World:   s.World,
			Started: s.Started,
		}).Routes(),
		(&builds.Handler{Store: s.Store, Live: s.Live, Vault: s.Vault, Git: s.Git, World: s.World}).Routes(),
		(&telemetry.Handler{Store: s.Store, Clickhouse: s.Clickhouse, World: s.World}).Routes(),
		githubHandler(s).Routes(),
	} {
		routes = append(routes, more...)
	}
	return routes
}

// githubHandler is what GitHub's webhooks and redeliveries need of the state.
func githubHandler(s *api.AppState) *github.Handler {
	return &github.Handler{Store: s.Store, Live: s.Live, Vault: s.Vault, Git: s.Git, World: s.World}
}

// announceSetup shows a terminal the code; a shared log gets only the command that prints it.
func announceSetup(state *api.AppState) {
	info, err := os.Stdout.Stat()
	if err == nil && info.Mode()&os.ModeCharDevice != 0 {
		proto.Announce(fmt.Sprintf("Meridian setup code: %s", state.Auth.SetupCode()))
		return
	}
	proto.Announce("No account yet: print the setup code with docker exec meridian meridian setup-code")
}

func exitOnSecondSignal(signals chan os.Signal) {
	go func() {
		<-signals
		slog.Warn("signalled again; exiting now")
		os.Exit(proto.ExitInterrupted)
	}()
}

// listenTCP takes IPv6 and IPv4 where the host has IPv6, else IPv4 alone.
func listenTCP(port uint16) (net.Listener, error) {
	text := strconv.Itoa(int(port))
	listener, err := net.Listen("tcp", "[::]:"+text)
	if err == nil {
		return listener, nil
	}
	return net.Listen("tcp4", "0.0.0.0:"+text)
}
