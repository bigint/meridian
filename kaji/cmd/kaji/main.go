// Command kaji runs on Meridian's servers: kaji node keeps a server's containers as
// Meridian wants them, and kaji build builds its deployments on a builder.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/mesh"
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
  node [--interval 5s]   (env: MERIDIAN_URL, MERIDIAN_TOKEN, KAJI_TORII_IMAGE, DOCKER_HOST, KAJI_NODE_STATE, KAJI_MESH_KEY)
  build [--interval 3s]  (env: MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PIN, BUILDKIT_HOST, KAJI_BUILD_DIR) build Meridian's deployments on a builder
  mesh-key               (env: KAJI_MESH_KEY) print this server's WireGuard public key, making the key once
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
	case "node":
		return cmdNode(ctx, rest, stderr, getenv)
	case "build":
		return cmdBuild(ctx, rest, stderr, getenv)
	case "mesh-key":
		if len(rest) != 0 {
			return usagef("mesh-key takes no arguments")
		}
		key, err := mesh.Key(orDefault(getenv("KAJI_MESH_KEY"), defaultMeshKey))
		if err != nil {
			return err
		}
		fmt.Fprintln(stdout, key)
		return nil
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
