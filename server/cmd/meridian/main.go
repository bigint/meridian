// Command meridian serves Meridian: the API, and the Next.js server it starts,
// supervises and reverse-proxies to.
//
//	meridian                      serve
//	meridian setup-code           print the code that opens first run
//	meridian parse-check [file|-] parse a Kamal config, as the server would
//
// parse-check ends everything the parse user runs, as the server's parses
// do: run beside a live server, it can interrupt that server's parse in
// flight, and the server's can interrupt it.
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
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/bigint/meridian/server/internal/api"
	"github.com/bigint/meridian/server/internal/appconfigs"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/kamalconfig"
	"github.com/bigint/meridian/server/internal/scheduler"
	"github.com/bigint/meridian/server/internal/store"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/web"
)

const shutdownTimeout = 10 * time.Second

const usage = `usage: meridian [setup-code | parse-check [file|-] | agent-token LABEL...]

parse-check parses a Kamal config as the server would, as MERIDIAN_PARSE_USER
when that is set, and ends everything that user runs before and after: run
beside a live server, it can interrupt that server's parse in flight, and the
server's can interrupt it.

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
		case "parse-check":
			return parseCheck(ctx, args[1:], getenv, stdout, stderr)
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
	if err := serve(ctx, getenv, cfg, log, announce); err != nil {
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

// smokeConfig is what parse-check parses when given no file, so an image can
// check its parser with nothing mounted.
const smokeConfig = `service: web
image: acme/web
servers:
  - web-1.example.com
registry:
  server: ghcr.io
  username: acme
  password:
    - KAMAL_REGISTRY_PASSWORD
builder:
  arch: amd64
`

// parseCheck parses one config, from the file named in args, stdin ("-") or
// smokeConfig, the way the server parses one: as MERIDIAN_PARSE_USER when
// that is set. It reads no other Meridian setting than MERIDIAN_PARSER_DIR,
// and finds ruby on its own PATH. getenv is the process's environment, so
// the variables that say where the gems are reach the parse.
func parseCheck(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	const path = "config/deploy.yml"
	fail := func(err error) int {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 1
	}

	config := smokeConfig
	if len(args) > 0 {
		var b []byte
		var err error
		if args[0] == "-" {
			b, err = io.ReadAll(os.Stdin)
		} else {
			b, err = os.ReadFile(args[0])
		}
		if err != nil {
			return fail(err)
		}
		config = string(b)
	}

	dir := getenv("MERIDIAN_PARSER_DIR")
	if dir == "" {
		dir = "../parser"
	}
	runner, err := newRunner(dir, getenv("MERIDIAN_PARSE_USER"), getenv, slog.New(slog.NewTextHandler(stderr, nil)))
	if err != nil {
		return fail(err)
	}
	version, err := kamalconfig.Version(runner.Dir)
	if err != nil {
		return fail(err)
	}

	results, err := runner.Parse(ctx, map[string]string{path: config}, []kamalconfig.Entry{{Path: path}})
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
	fmt.Fprintf(stdout, "Parsed %s with Kamal %s: service %s, image %s\n", path, version, result.Service, result.Image)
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

// newRunner is the runner of the config parser, as the server and parse-check
// both set it up. dir is made absolute: the runner changes directory. Ruby is
// the one on PATH, or "" when there is none, which makes every parse fail with
// a message. A sweep after a parse that fails is logged to log.
func newRunner(dir, parseUser string, getenv func(string) string, log *slog.Logger) (*kamalconfig.Runner, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("find the parser: %w", err)
	}
	runner := &kamalconfig.Runner{Dir: dir, ParseUser: parseUser, Getenv: getenv, Log: log}
	if ruby, err := exec.LookPath("ruby"); err == nil {
		if runner.Ruby, err = filepath.Abs(ruby); err != nil {
			return nil, fmt.Errorf("find ruby: %w", err)
		}
	}
	return runner, nil
}

// serve runs until ctx ends, then stops the scheduler, stops accepting, lets
// requests finish for up to 10 seconds, waits for the scheduler's syncs,
// stops the Next.js server and closes the store. While no user exists it
// writes the setup code to announce.
func serve(ctx context.Context, getenv func(string) string, cfg config.Config, log, announce *slog.Logger) error {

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

	parser, err := newRunner(cfg.ParserDir, cfg.ParseUser, getenv, log)
	if err != nil {
		return err
	}
	if parser.Ruby == "" {
		log.Warn("Ruby isn't on PATH: no Kamal config can be parsed")
	}
	kamalVersion, err := kamalconfig.Version(parser.Dir)
	if err != nil {
		log.Warn("can't tell the Kamal version", "error", err)
		kamalVersion = "unknown"
	}
	ghCfg := githubConfig(cfg)
	// The message names the setting, never its value.
	if err := ghCfg.CheckApp(); err != nil {
		log.Warn("the GitHub App settings can't be used", "error", err)
	}
	// One client for the process: a hold after GitHub says too many requests
	// applies to every project on that installation or token.
	git := githost.NewGitHub(ghCfg, time.Now)
	log.Info("Git host", "github", ghCfg.Mode(), "kamal", kamalVersion)
	// The live hub: agents' lines, browsers' streams, and pages' refreshes.
	hub := live.NewHub(st, live.NewGrants(cfg.SecretKeyBase, time.Now), log, time.Now)
	syncer := &gitsync.Syncer{Store: st, Git: git, Parser: appconfigs.Parser{}, Now: time.Now, Log: log, Changed: hub.Changed}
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
			Actions:       &actions.Actions{Store: st, Git: git, Reader: git, KamalVersion: kamalVersion, Parser: parser, Now: time.Now},
			Web:           web.Proxy(&url.URL{Scheme: "http", Host: web.Addr}, sup.Ready, cfg.HTTPS, log),
			WebReady:      sup.Ready,
			Log:           log,

			Syncs:        sched,
			Git:          git,
			GitHub:       ghCfg,
			KamalVersion: kamalVersion,
			Now:          time.Now,
			Snapshots:    snapshots,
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
