// Command meridian serves Meridian: the API, and the Next.js server it starts,
// supervises and reverse-proxies to.
//
//	meridian                       serve
//	meridian setup-code            print the code that opens first run
//	meridian agent-token LABEL...  make agent tokens
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/api"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/buildjobs"
	"github.com/bigint/meridian/server/internal/config"
	"github.com/bigint/meridian/server/internal/desired"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/github"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/join"
	"github.com/bigint/meridian/server/internal/placement"
	"github.com/bigint/meridian/server/internal/scheduler"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/vault"
	"github.com/bigint/meridian/server/internal/web"
)

const shutdownTimeout = 10 * time.Second

const usage = `usage: meridian [setup-code | agent-token LABEL... | join-token --roles R[,R...]]

join-token makes a one-time token for a server joining with roles (control,
builder, node) and prints it. The installer uses it for the control server.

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
		case "agent-token":
			return agentToken(ctx, args[1:], getenv, stdout, stderr)
		case "join-token":
			return joinToken(ctx, args[1:], getenv, stdout, stderr)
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

// openStore opens and migrates the database in MERIDIAN_DATA_DIR, for a
// command run beside the server.
func openStore(ctx context.Context, getenv func(string) string) (*store.Store, error) {
	dir := getenv("MERIDIAN_DATA_DIR")
	if dir == "" {
		dir = "storage"
	}
	st, err := store.Open(ctx, filepath.Join(dir, "production.sqlite3"))
	if err != nil {
		return nil, err
	}
	if err := store.Migrate(ctx, st); err != nil {
		st.Close()
		return nil, err
	}
	return st, nil
}

// joinToken makes a one-time join token for --roles and prints it.
func joinToken(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(args) != 2 || args[0] != "--roles" {
		fmt.Fprint(stderr, usage)
		return 2
	}
	roles := strings.Split(args[1], ",")
	if err := join.ValidRoles(roles); err != nil {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 2
	}
	st, err := openStore(ctx, getenv)
	if err != nil {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 1
	}
	defer st.Close()
	token, err := join.CreateToken(ctx, st, roles, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, token)
	return 0
}

// agentToken replaces each label's tokens with a new one and prints them.
func agentToken(ctx context.Context, labels []string, getenv func(string) string, stdout, stderr io.Writer) int {
	if len(labels) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	st, err := openStore(ctx, getenv)
	if err != nil {
		fmt.Fprintf(stderr, "meridian: %v\n", err)
		return 1
	}
	defer st.Close()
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
// requests finish for up to 10 seconds, waits for the scheduler's running
// tasks, stops the Next.js server and closes the store. While no user exists it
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
	// Deployments' variables and Meridian's own secrets, such as the GitHub
	// App's key, are sealed by the vault: none without MERIDIAN_SECRETS_KEY.
	var secrets *vault.Vault
	if cfg.SecretsKey != nil {
		v, err := vault.New(cfg.SecretsKey)
		if err != nil {
			return fmt.Errorf("MERIDIAN_SECRETS_KEY: %w", err)
		}
		secrets = v
	}
	// One client for the process: a hold after GitHub says too many requests
	// applies to every project on that installation or token. The App
	// Meridian made for itself, kept in the database, wins over the
	// environment's settings.
	git := githost.NewGitHub(ghCfg, time.Now)
	useApp := func(app github.App) {
		git.SetConfig(githost.Config{AppID: strconv.FormatInt(app.ID, 10), PrivateKey: app.PrivateKey, APIURL: cfg.GitHubAPIURL})
		log.Info("Git host", "github", githost.ModeApp, "app", app.Slug)
	}
	if app, err := github.LoadApp(ctx, st, secrets); err == nil {
		useApp(app)
	} else if errors.Is(err, github.ErrNoApp) {
		log.Info("Git host", "github", ghCfg.Mode())
	} else {
		return fmt.Errorf("read the GitHub App: %w", err)
	}
	// The live hub: agents' lines, browsers' streams, and pages' refreshes.
	hub := live.NewHub(st, live.NewGrants(cfg.SecretKeyBase, time.Now), log, time.Now)
	// Pushes arrive by webhook, signed with the App's secret; the poll
	// catches what GitHub couldn't deliver.
	pushes := &github.Deps{Store: st, Vault: secrets, Git: git, Now: time.Now, Log: log, Changed: hub.Changed,
		Secret: func(ctx context.Context) (string, error) {
			app, err := github.LoadApp(ctx, st, secrets)
			if errors.Is(err, github.ErrNoApp) {
				return "", nil
			}
			return app.WebhookSecret, err
		}}
	callback := &github.Callback{Store: st, Vault: secrets, HTTP: &http.Client{Timeout: 30 * time.Second},
		APIURL: cfg.GitHubAPIURL, WebURL: ghCfg.WebURL(), StateKey: github.StateKey(cfg.SecretKeyBase), Now: time.Now, Log: log,
		Apply: func(_ context.Context, app github.App) { useApp(app) }}
	// A build claimed before a restart and never heard from goes back to
	// the queue, before the sweep below can fail it. A build whose builder
	// goes quiet while Meridian runs fails.
	if err := buildjobs.RequeueStale(ctx, st, time.Now()); err != nil {
		return fmt.Errorf("requeue stale builds: %w", err)
	}
	schedCtx, stopSched := context.WithCancel(context.Background())
	sched := scheduler.New(schedCtx, authSvc, log)
	sched.Every(github.PollInterval, "poll GitHub", func(ctx context.Context) {
		if err := pushes.Poll(ctx); err != nil && ctx.Err() == nil {
			log.Warn("poll GitHub", "error", err)
		}
	})
	sched.Every(buildjobs.SweepEvery, "fail quiet builds", func(ctx context.Context) {
		n, err := buildjobs.FailQuietBuilds(ctx, st, time.Now())
		if err != nil {
			if ctx.Err() == nil {
				log.Warn("fail quiet builds", "error", err)
			}
			return
		}
		if n > 0 {
			log.Info("failed quiet builds", "count", n)
			hub.Changed()
		}
	})
	schedDone := make(chan struct{})
	go func() { sched.Run(); close(schedDone) }()
	defer func() {
		stopSched()
		select {
		case <-schedDone:
		case <-time.After(shutdownTimeout):
			log.Error("scheduled tasks are still running; closing anyway")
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

	// Servers join with a one-time token and read their desired state: the
	// mesh, and a unit for each service placed on them, with its variables
	// opened by the vault. Nodes report how their units went.
	joins := &join.Handler{Store: st, Now: time.Now, Log: log,
		Units: func(r *http.Request, serverID int64, d *nodeapi.Desired) error {
			got, err := desired.For(r.Context(), st, secrets, serverID)
			d.Units, d.Remove = got.Units, got.Remove
			return err
		}}
	reports := &desired.Reports{Store: st, Now: time.Now, Log: log, Changed: hub.Changed}

	// Builders claim queued deployments. A finished build is placed on a
	// node.
	builds := &buildjobs.Handler{Store: st, Git: git, Now: time.Now, Log: log, Lines: hub.BuildLog, Changed: hub.Changed,
		Deploying: func(ctx context.Context, d db.Deployment) {
			if _, err := placement.Place(ctx, st, d.ServiceID); err != nil {
				log.Warn("place a service", "service", d.ServiceID, "error", err)
			}
		}}

	srv := &http.Server{
		Addr: net.JoinHostPort("", cfg.Port),
		Handler: api.NewHandler(api.Deps{
			Config:      cfg,
			Store:       st,
			Auth:        authSvc,
			Signer:      auth.NewSigner(cfg.SecretKeyBase),
			SignIns:     auth.NewLimiter(10, 3*time.Minute, time.Now),
			DeployLimit: auth.NewLimiter(10, time.Minute, time.Now),
			Live:        hub,
			Web:         web.Proxy(&url.URL{Scheme: "http", Host: web.Addr}, sup.Ready, cfg.HTTPS, log),
			WebReady:    sup.Ready,
			Log:         log,

			Vault:     secrets,
			Git:       git,
			GitHub:    ghCfg,
			Now:       time.Now,
			Snapshots: snapshots,
			Join:      http.HandlerFunc(joins.ServeJoin),
			Desired:   http.HandlerFunc(joins.ServeDesired),
			Reports:   reports,

			GitHubWebhook:  http.HandlerFunc(pushes.ServeWebhook),
			GitHubCallback: callback,
			Builds:         builds,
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

// drain stops the scheduler at once, so no scheduled task begins while
// requests finish, then lets requests finish for up to shutdownTimeout.
func drain(srv *http.Server, stopScheduler func()) error {
	stopScheduler()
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
