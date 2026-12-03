package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/internal/build"
	"github.com/bigint/meridian/kaji/pin"
)

// defaultBuildkitHost is buildkitd as the installer runs it: its TCP port
// published on the builder's loopback. kaji build runs with --network host,
// where Docker's names for containers don't resolve.
const defaultBuildkitHost = "tcp://127.0.0.1:1234"

func cmdBuild(ctx context.Context, args []string, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	interval := fs.Duration("interval", 3*time.Second, "how often to ask Meridian for a build")
	pos, err := parse(fs, args, stderr)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usagef("unexpected argument %q", pos[0])
	}
	if *interval <= 0 {
		return usagef("--interval must be positive (got %s)", *interval)
	}
	base, token := getenv("MERIDIAN_URL"), getenv("MERIDIAN_TOKEN")
	if base == "" {
		return usagef("MERIDIAN_URL is required")
	}
	if token == "" {
		return usagef("MERIDIAN_TOKEN is required")
	}
	meridianPin := strings.TrimSpace(getenv("MERIDIAN_PIN"))
	if meridianPin != "" {
		if err := pin.Valid(meridianPin); err != nil {
			return usagef("%v", err)
		}
	}
	if plainHTTP(base) {
		fmt.Fprintln(stderr, "kaji build: MERIDIAN_URL is plain http: the token and every build log cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet")
	}
	buildkit := orDefault(getenv("BUILDKIT_HOST"), defaultBuildkitHost)
	build.Version = version
	// Each request sets its own deadline; a source download may take minutes.
	client := pin.Client(meridianPin)
	client.Timeout = 0
	b := &build.Builder{
		URL:     base,
		Token:   token,
		Client:  client,
		Env:     []string{"BUILDKIT_HOST=" + buildkit},
		WorkDir: getenv("KAJI_BUILD_DIR"),
		Out:     stderr,
	}
	fmt.Fprintf(stderr, "kaji build: %s starting, BuildKit at %s, asking %s every %s\n", version, buildkit, base, *interval)
	return b.Run(ctx, *interval)
}
