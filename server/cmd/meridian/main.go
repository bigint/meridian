// Command meridian serves Meridian: the API, and the Next.js server it starts,
// supervises and reverse-proxies to.
//
//	meridian                       serve
//	meridian setup-code            print the code that opens first run
//	meridian check-config [file|-] read a Kaji config, as the server would
//	meridian agent-token LABEL...  make agent tokens
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/live"
	"github.com/bigint/meridian/server/internal/store/db"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/bigint/meridian/server/internal/api"
	"github.com/bigint/meridian/server/internal/appconfigs"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/builds"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/nodes"
	"github.com/bigint/meridian/server/internal/scheduler"
	"github.com/bigint/meridian/server/internal/store"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/vault"
	"github.com/bigint/meridian/server/internal/web"
)

const shutdownTimeout = 10 * time.Second

const usage = `usage: meridian [setup-code | check-config [file|-] | agent-token LABEL...]

check-config reads a Kaji config as the server would, from the file, from
stdin (-), or a small built-in one, and prints its app and image or what is
wrong with it.

agent-token makes a token for each label, in the database in MERIDIAN_DATA_DIR,
and prints "LABEL TOKEN" lines. Tokens with that label before are deleted. The
lab uses it to hand each of its servers a token of its own.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	code := run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run is main with its inputs passed in. It serves until ctx ends, and returns
// the exit status. The log goes to stdout; a command's errors go to stderr,
// so $(meridian setup-code) never captures one as the code.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "setup-code":
			secret := getenv("SECRET_KEY_BASE")
			if secret == "" {
				fmt.Fprintln(stderr, "meridian: SECRET_KEY_BASE is required")
				return 1
			}
			fmt.Fprintln(stdout, auth.SetupCode(secret))
			return 0
		case "check-config":
			return checkConfig(ctx, args[1:], stdout, stderr)
		case "agent-token":
			return agentToken(ctx, args[1:], getenv, stdout, stderr)
		default:
			fmt.Fprintf(stderr, "meridian: unknown command %q\n%s", args[0], usage)
			return 2
		}
	}

	cfg, err := config.Load(getenv)
	if err != nil {
		slog.New(slog.NewTextHandler(stdout, nil)).Error("can't start", "error", err)
		return 1
	}
	log := slog.New(slog.NewTextHandler(stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))
	// The setup code is how the owner gets in, so it is logged whatever the
	// level.
	announce := slog.New(slog.NewTextHandler(stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))
	if err := serve(ctx, cfg, log, announce); err != nil {
		log.Error("stopped", "error", err)
		return 1
	}
	return 0
}

// agentToken replaces each label's tokens with a new one and prints them.
func agentToken(ctx context.Context, labels []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(labels) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	dir := getenv("MERIDIAN_DATA_DIR")
	if dir == "" {
		dir = "storage"
	}
	st, err := store.Open(ctx, filepath.Join(dir, "production.sqlite3"))
	if err != nil {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 1
	}
	defer st.Close()
	if err := store.Migrate(ctx, st); err != nil {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 1
	}
	var lines []string
	err = st.WriteTx(ctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		for _, label := range labels {
			if err := q.DeleteAgentTokensByLabel(ctx, label); err != nil {
				return err
			}
			_, token, err := agents.Create(ctx, q, label, false, time.Now())
			if err != nil {
				return err
			}
			lines = append(lines, label+" "+token)
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 1
	}
	for _, l := range lines {
		fmt.Fprintln(stdout, l)
	}
	return 0
}

// smokeConfig is what check-config reads when given no file, so an image can
// check its config reader with nothing mounted.
const smokeConfig = `app: web
image: acme/web
servers:
  web:
    hosts: [web-1.example.com]
registry:
  server: ghcr.io
  username: acme
  password: REGISTRY_PASSWORD
`

// checkConfig reads one config, from the file named in args, stdin ("-") or
// smokeConfig, with the parser sync uses.
func checkConfig(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 1
	}
	path, config := "config/web.yml", smokeConfig
	if len(args) > 0 {
		var b []byte
		var err error
		if args[0] == "-" {
			path = "stdin"
			b, err = io.ReadAll(os.Stdin)
		} else {
			path = args[0]
			b, err = os.ReadFile(path)
		}
		if err != nil {
			return fail(err)
		}
		config = string(b)
	}

	results, err := appconfigs.Parser{}.Parse(ctx, map[string]string{path: config}, []appconfigs.Entry{{Path: path}})
	if err != nil {
		return fail(err)
	}
	result := results[0]
	if e := result.Error; e != nil {
		where := path
		if e.Line != nil {
			where = fmt.Sprintf("%s:%d", path, *e.Line)
		}
		fmt.Fprintf(stderr, "meridian: %s: %s\n", where, e.Message)
		return 1
	}
	fmt.Fprintf(stdout, "Read %s: app %s, image %s\n", path, result.Service, result.Image)
	return 0
}

// githubConfig is the GitHub settings as the client takes them.
func githubConfig(cfg config.Config) githost.Config {
	return githost.Config{
		AppID:      cfg.GitHubAppID,
		PrivateKey: cfg.GitHubAppPrivateKey,
		Token:      cfg.GitHubToken,
		APIURL:     cfg.GitHubAPIURL,
	}
}

// serve runs until ctx ends, then stops the scheduler, stops accepting, lets
// requests finish for up to 10 seconds, waits for the scheduler's syncs,
// stops the Next.js server and closes the store. While no user exists it
// writes the setup code to announce.
func serve(ctx context.Context, cfg config.Config, log, announce *slog.Logger) error {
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
		announce.Info("Meridian setup code: " + auth.SetupCode(cfg.SecretKeyBase))
	}

	argv, env := web.Command(cfg)
	sup := &web.Supervisor{
		Command: argv,
		Env:     env,
		Token:   cfg.InternalToken,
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

	ghCfg := githubConfig(cfg)
	// The message names the setting, never its value.
	if err := ghCfg.CheckApp(); err != nil {
		log.Warn("the GitHub App settings can't be used", "error", err)
	}
	// One client for the process: a hold after GitHub says too many requests
	// applies to every project on that installation or token.
	git := githost.NewGitHub(ghCfg, time.Now)
	log.Info("Git host", "github", ghCfg.Mode())
	// The live hub: agents' lines, browsers' streams, and pages' refreshes.
	hub := live.NewHub(st, live.NewGrants(cfg.SecretKeyBase, time.Now), log, time.Now)
	syncer := &gitsync.Syncer{Store: st, Git: git, Parser: appconfigs.Parser{}, Now: time.Now, Log: log, Changed: hub.Changed}
	// After each sync, a nodes project's Build-on-push apps whose source
	// repos moved on get a build queued.
	syncer.PollBuilds = func(ctx context.Context, projectID int64) error {
		return builds.Poll(ctx, st, git, projectID, time.Now())
	}
	schedCtx, stopSched := context.WithCancel(context.Background())
	sched := scheduler.New(schedCtx, st, syncer, authSvc, log)
	schedDone := make(chan struct{})
	go func() { sched.Run(); close(schedDone) }()
	defer func() {
		stopSched()
		select {
		case <-schedDone:
		case <-time.After(shutdownTimeout):
			// A sync that ignores its context is left behind, so the store
			// still closes.
			log.Error("syncs are still running; closing anyway")
		}
	}()

	// Agents' snapshots: validated in the request, applied one write
	// transaction each from a bounded queue, until shutdown.
	snapshots := &ingest.Ingest{Service: &ingest.Service{Store: st, Now: time.Now}, Log: log, Now: time.Now, Changed: hub.Changed}
	// Kaji nodes: their desired state, with the secrets their units read
	// opened by the vault (none without MERIDIAN_SECRETS_KEY), and their
	// reports.
	var secrets *vault.Vault
	if cfg.SecretsKey != nil {
		v, err := vault.New(cfg.SecretsKey)
		if err != nil {
			return fmt.Errorf("MERIDIAN_SECRETS_KEY: %w", err)
		}
		secrets = v
	}
	nodeAPI := &nodes.Handler{Store: st, Vault: secrets, Log: log, Now: time.Now, Changed: hub.Changed}
	// Builds: one at a time on the build server, over SSH, until shutdown.
	// TODO(Task 8): set Deploy to the Actions once it has DeployBuilt;
	// until then pushed builds deploy nowhere.
	buildRunner := &builds.Runner{Store: st, Git: git, Vault: secrets, Log: log, Now: time.Now}
	buildCtx, stopBuilds := context.WithCancel(context.Background())
	buildsDone := make(chan struct{})
	go func() { buildRunner.Run(buildCtx); close(buildsDone) }()
	defer func() {
		stopBuilds()
		<-buildsDone
	}()
	ingestCtx, stopIngest := context.WithCancel(context.Background())
	ingestDone := make(chan struct{})
	go func() { snapshots.Run(ingestCtx); close(ingestDone) }()
	// Live lines are hijacked connections: the server's shutdown doesn't
	// close them, so the hub hangs them up when ingestCtx ends.
	go hub.Run(ingestCtx)
	defer func() {
		stopIngest()
		<-ingestDone
	}()

	srv := &http.Server{
		Addr: net.JoinHostPort("", cfg.Port),
		Handler: api.NewHandler(api.Deps{
			Config:        cfg,
			Store:         st,
			Auth:          authSvc,
			Signer:        auth.NewSigner(cfg.SecretKeyBase),
			SignIns:       auth.NewLimiter(10, 3*time.Minute, time.Now),
			DeployLimit:   auth.NewLimiter(10, time.Minute, time.Now),
			RedeployLimit: auth.NewLimiter(5, time.Minute, time.Now),
			SecretLimit:   auth.NewLimiter(20, time.Minute, time.Now),
			Live:          hub,
			Actions:       &actions.Actions{Store: st, Git: git, Reader: git, KajiVersion: cfg.Version, Parser: appconfigs.Parser{}, Now: time.Now},
			Web:           web.Proxy(&url.URL{Scheme: "http", Host: web.Addr}, sup.Ready, cfg.HTTPS, log),
			WebReady:      sup.Ready,
			Log:           log,

			Vault:       secrets,
			Syncs:       sched,
			Git:         git,
			GitHub:      ghCfg,
			KajiVersion: cfg.Version,
			Now:         time.Now,
			Snapshots:   snapshots,
			Desired:     http.HandlerFunc(nodeAPI.Desired),
			Reports:     http.HandlerFunc(nodeAPI.Reports),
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
	// The deferred wait for the scheduler comes after the drain.
	return drain(srv, stopSched)
}

// drain stops new syncs at once, so none begins while requests finish, then
// lets requests finish for up to shutdownTimeout.
func drain(srv *http.Server, stopSyncs func()) error {
	stopSyncs()
	shutCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		// Requests still running are cut off here, before the store closes
		// under them.
		srv.Close()
		if !errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("shut down: %w", err)
		}
	}
	return nil
}
