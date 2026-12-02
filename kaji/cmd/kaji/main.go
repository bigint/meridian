// Command kaji deploys Meridian apps to their hosts over SSH.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/internal/deploy"
	"github.com/bigint/meridian/kaji/internal/docker"
	"github.com/bigint/meridian/kaji/internal/kamalimport"
	"github.com/bigint/meridian/kaji/internal/remote"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2

	toriiRepo = "ghcr.io/bigint/meridian-torii"
)

const usageText = `usage: kaji <command> [flags]

commands:
  deploy -c <config> [-d <destination>] --version <v> [--parallel N] [--holder <s>] [--torii-image <ref>]
  accessory up|down <name> -c <config> [-d <destination>]
  torii upgrade -c <config> [-d <destination>] [--torii-image <ref>]
  lock release -c <config> [-d <destination>]
  check -c <config> [-d <destination>]
  import <kamal deploy.yml> [-o <out.yml>]
  node [--interval 5s]   (env: MERIDIAN_URL, MERIDIAN_TOKEN, KAJI_TORII_IMAGE, DOCKER_HOST, KAJI_NODE_STATE)
  version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, os.Getenv))
}

// usageError is a mistake in how kaji was called; it exits 2.
type usageError struct{ error }

func usagef(format string, args ...any) error { return usageError{fmt.Errorf(format, args...)} }

func run(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := dispatch(ctx, args, stdout, stderr, getenv)
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
		return exitOK
	}
	var ue usageError
	var ce *appconfig.Error
	if errors.As(err, &ue) || errors.As(err, &ce) {
		fmt.Fprintf(stderr, "kaji: %v\n", err)
		return exitUsage
	}
	fmt.Fprintf(stderr, "kaji: %v\n", err)
	return exitFailure
}

func dispatch(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usageText)
		return usagef("no command")
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version":
		fmt.Fprintln(stdout, version)
		return nil
	case "check":
		return cmdCheck(rest, stdout, stderr)
	case "deploy":
		return cmdDeploy(ctx, rest, stdout, stderr, getenv)
	case "accessory":
		return cmdAccessory(ctx, rest, stdout, stderr, getenv)
	case "torii":
		return cmdTorii(ctx, rest, stdout, stderr, getenv)
	case "lock":
		return cmdLock(ctx, rest, stdout, stderr, getenv)
	case "import":
		return cmdImport(rest, stdout, stderr)
	case "node":
		return cmdNode(ctx, rest, stderr, getenv)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usageText)
		return nil
	}
	fmt.Fprint(stderr, usageText)
	return usagef("unknown command %q", cmd)
}

// parse parses args with fs, allowing flags after positional arguments, and
// returns the positionals.
func parse(fs *flag.FlagSet, args []string, stderr io.Writer) ([]string, error) {
	fs.SetOutput(stderr)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError{err}
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

// target is the config a command works on.
type target struct {
	config, destination string
}

func (t *target) flags(fs *flag.FlagSet) {
	fs.StringVar(&t.config, "c", "", "config file, relative to the repository root")
	fs.StringVar(&t.destination, "d", "", "destination, for the overlay config")
}

// load finds the repository root and reads the config and its overlay.
func (t *target) load() (cfg *appconfig.Config, root string, err error) {
	if t.config == "" {
		return nil, "", usagef("-c <config> is required")
	}
	root, err = repoRoot()
	if err != nil {
		return nil, "", err
	}
	files := map[string]string{}
	read := func(path string, required bool) error {
		abs := path
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(root, path)
		}
		b, err := os.ReadFile(abs)
		if errors.Is(err, os.ErrNotExist) && !required {
			return nil // Load reports the missing overlay
		}
		if err != nil {
			return usagef("read %s: %v", path, err)
		}
		files[path] = string(b)
		return nil
	}
	if err := read(t.config, true); err != nil {
		return nil, "", err
	}
	if t.destination != "" {
		ext := filepath.Ext(t.config)
		if err := read(strings.TrimSuffix(t.config, ext)+"."+t.destination+ext, false); err != nil {
			return nil, "", err
		}
	}
	cfg, err = appconfig.Load(files, t.config, t.destination)
	if err != nil {
		return nil, "", err
	}
	return cfg, root, nil
}

// repoRoot walks up from the current directory to the first one holding .git.
func repoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", usagef("not inside a git repository: no .git found above the current directory")
		}
		dir = parent
	}
}

func cmdCheck(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	var t target
	t.flags(fs)
	if _, err := parse(fs, args, stderr); err != nil {
		return err
	}
	if _, _, err := t.load(); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "ok")
	return nil
}

// connector returns a Connect that dials a host over SSH and speaks Docker
// through it; the close func closes the Docker client, then the SSH session.
func connector(cfg *appconfig.Config, root string, stderr io.Writer, getenv func(string) string) func(ctx context.Context, host string) (deploy.Docker, func() error, error) {
	return func(ctx context.Context, host string) (deploy.Docker, func() error, error) {
		h, err := remote.Dial(ctx, host, cfg.SSH, root, remote.AuthFromEnv(getenv), stderr)
		if err != nil {
			return nil, nil, err
		}
		c := docker.New(h.DialDocker)
		return c, func() error {
			c.Close()
			return h.Close()
		}, nil
	}
}

// options are the deploy options every command shares. Holder is the default
// lock holder; a command with --holder overrides it.
func (t *target) options(cfg *appconfig.Config, root, toriiImage string, stdout, stderr io.Writer, getenv func(string) string) deploy.Options {
	return deploy.Options{
		ToriiImage: toriiImage,
		Holder:     defaultHolder(getenv),
		Getenv:     getenv,
		Out:        stdout,
		Connect:    connector(cfg, root, stderr, getenv),
	}
}

// toriiImageFor is the Torii image to run: --torii-image, else
// KAJI_TORII_IMAGE, else the release's own. A build from source (version
// dev) has no published Torii, so a lab or CI that builds Kaji names one.
func toriiImageFor(override string, getenv func(string) string) string {
	if override != "" {
		return override
	}
	if v := getenv("KAJI_TORII_IMAGE"); v != "" {
		return v
	}
	return toriiRepo + ":" + version
}

func cmdDeploy(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	var t target
	t.flags(fs)
	v := fs.String("version", "", "the version to deploy; it becomes the image tag")
	parallel := fs.Int("parallel", 10, "how many hosts to deploy at once")
	holder := fs.String("holder", "", "who holds the deploy lock (default: the CI run, or user@host)")
	toriiImage := fs.String("torii-image", "", "Torii image (default $KAJI_TORII_IMAGE, else ghcr.io/bigint/meridian-torii:<kaji version>)")
	pos, err := parse(fs, args, stderr)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usagef("unexpected argument %q", pos[0])
	}
	if !appconfig.ValidVersion(*v) {
		return usagef("--version is required and must be letters, digits, '_', '.' and '-', starting with a letter or digit (got %q)", *v)
	}
	if *parallel < 1 {
		return usagef("--parallel must be at least 1")
	}
	cfg, root, err := t.load()
	if err != nil {
		return err
	}
	if cfg.AccessoriesOnly() {
		return fmt.Errorf("%s runs only accessories: use kaji accessory up", cfg.App)
	}
	o := t.options(cfg, root, toriiImageFor(*toriiImage, getenv), stdout, stderr, getenv)
	o.Version, o.Parallel = *v, *parallel
	if *holder != "" {
		o.Holder = *holder
	}
	return deploy.Run(ctx, cfg, o)
}

// defaultHolder names who is deploying: the CI run when there is one,
// otherwise user@hostname.
func defaultHolder(getenv func(string) string) string {
	if id := getenv("GITHUB_RUN_ID"); id != "" {
		return "github-run-" + id
	}
	name := ""
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	if name == "" {
		name = getenv("USER")
	}
	if name == "" {
		name = "unknown"
	}
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	return name + "@" + host
}

func cmdAccessory(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("accessory", flag.ContinueOnError)
	var t target
	t.flags(fs)
	pos, err := parse(fs, args, stderr)
	if err != nil {
		return err
	}
	if len(pos) != 2 || (pos[0] != "up" && pos[0] != "down") {
		return usagef("usage: kaji accessory up|down <name> -c <config> [-d <destination>]")
	}
	cfg, root, err := t.load()
	if err != nil {
		return err
	}
	o := t.options(cfg, root, toriiImageFor("", getenv), stdout, stderr, getenv)
	if pos[0] == "up" {
		return deploy.AccessoryUp(ctx, cfg, pos[1], o)
	}
	return deploy.AccessoryDown(ctx, cfg, pos[1], o)
}

func cmdTorii(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("torii", flag.ContinueOnError)
	var t target
	t.flags(fs)
	toriiImage := fs.String("torii-image", "", "Torii image (default $KAJI_TORII_IMAGE, else ghcr.io/bigint/meridian-torii:<kaji version>)")
	pos, err := parse(fs, args, stderr)
	if err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "upgrade" {
		return usagef("usage: kaji torii upgrade -c <config> [-d <destination>]")
	}
	cfg, root, err := t.load()
	if err != nil {
		return err
	}
	return deploy.ToriiUpgrade(ctx, cfg, t.options(cfg, root, toriiImageFor(*toriiImage, getenv), stdout, stderr, getenv))
}

func cmdLock(ctx context.Context, args []string, stdout, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("lock", flag.ContinueOnError)
	var t target
	t.flags(fs)
	pos, err := parse(fs, args, stderr)
	if err != nil {
		return err
	}
	if len(pos) != 1 || pos[0] != "release" {
		return usagef("usage: kaji lock release -c <config> [-d <destination>]")
	}
	cfg, root, err := t.load()
	if err != nil {
		return err
	}
	connect := connector(cfg, root, stderr, getenv)
	var failed []string
	for _, host := range cfg.Hosts() {
		if err := releaseOn(ctx, connect, host, cfg); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", host, err))
			continue
		}
		fmt.Fprintf(stdout, "%s: lock released\n", host)
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, "\n"))
	}
	return nil
}

func releaseOn(ctx context.Context, connect func(context.Context, string) (deploy.Docker, func() error, error), host string, cfg *appconfig.Config) error {
	d, closeFn, err := connect(ctx, host)
	if err != nil {
		return err
	}
	defer func() { _ = closeFn() }()
	return deploy.ReleaseLock(ctx, d, cfg.App, cfg.Destination)
}

func cmdImport(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("import", flag.ContinueOnError)
	outPath := fs.String("o", "", "write the Kaji config here instead of stdout")
	pos, err := parse(fs, args, stderr)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return usagef("usage: kaji import <kamal deploy.yml> [-o <out.yml>]")
	}
	src, err := os.ReadFile(pos[0])
	if err != nil {
		return usagef("read %s: %v", pos[0], err)
	}
	out, warnings, err := kamalimport.Convert(src)
	if err != nil {
		return usagef("import %s: %v", pos[0], err)
	}
	for _, w := range warnings {
		fmt.Fprintf(stderr, "kaji: import: %s\n", w)
	}
	if *outPath == "" {
		_, err = stdout.Write(out)
		return err
	}
	return os.WriteFile(*outPath, out, 0o644)
}
