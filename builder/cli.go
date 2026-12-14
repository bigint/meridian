package main

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"

	"github.com/bigint/meridian/proto"
)

const binary = "meridian-builder"

// exitUsage is the code a wrong command line exits with, as the flag package uses.
const exitUsage = 2

// runCLI runs the command line args and is the exit code: 0, 1 for a failure, 78 for a wrong
// setting, 2 for a wrong command line.
func runCLI(args []string) int {
	flags := flag.NewFlagSet(binary, flag.ContinueOnError)
	version := flags.Bool("version", false, "print the version and exit")
	flags.Usage = func() {
		out := flags.Output()
		fmt.Fprintf(out, "Usage: %s [flags] run\n\n", binary)
		fmt.Fprintln(out, "run builds Meridian's deployments. It reads MERIDIAN_URL, MERIDIAN_TOKEN,")
		fmt.Fprintln(out, "BUILDKIT_HOST, MERIDIAN_REGISTRY and MERIDIAN_REGISTRY_LOCK.")
		fmt.Fprintln(out, "\nFlags:")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if *version {
		fmt.Println(binary, proto.Version())
		return 0
	}
	switch {
	case flags.NArg() == 0:
		fmt.Fprintln(flags.Output(), "missing command")
	case flags.Arg(0) != "run":
		fmt.Fprintf(flags.Output(), "unknown command %q\n", flags.Arg(0))
	case flags.NArg() > 1:
		fmt.Fprintf(flags.Output(), "run takes no arguments, got %q\n", flags.Arg(1))
	default:
		return proto.ExitCode(binary, start())
	}
	flags.Usage()
	return exitUsage
}

// start reads the settings and builds until SIGINT or SIGTERM.
func start() error {
	config, err := configFromEnv()
	if err != nil {
		return proto.BadConfig(err)
	}
	proto.InitLogging()
	slog.Info(fmt.Sprintf(
		"meridian-builder: %s starting, BuildKit at %s, asking %s",
		proto.Version(),
		config.BuildkitHost,
		config.Meridian.URL,
	))
	return run(proto.ShutdownSignal(), config)
}
