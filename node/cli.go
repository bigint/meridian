package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"time"

	"github.com/bigint/meridian/node/agent"
	"github.com/bigint/meridian/node/dns"
	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/link"
	"github.com/bigint/meridian/node/reconcile"
	"github.com/bigint/meridian/proto"
)

const (
	binary      = "meridian-node"
	linkGoodbye = 2 * time.Second
	// A command line that doesn't parse.
	exitUsage = 2
)

const commands = `Commands:
  run      Keep this server's containers as Meridian wants them, and run the agent. Reads
           MERIDIAN_URL, MERIDIAN_TOKEN, MERIDIAN_PROXY_IMAGE, MERIDIAN_NODE_IMAGE,
           MERIDIAN_PRIVATE_INTERFACE and MERIDIAN_LABELS
  dns      Run the private DNS, which run starts in a container of its own
  version  Print the version
`

// run runs the command line and gives the exit code.
func run(args []string) int {
	flags := flag.NewFlagSet(binary, flag.ContinueOnError)
	version := flags.Bool("version", false, "print the version and exit")
	flags.Usage = func() {
		out := flags.Output()
		fmt.Fprintf(out, "Usage: %s [-version] <command>\n\n", binary)
		fmt.Fprint(out, "Keeps this server's containers and firewall as Meridian wants them, and observes the server.\n\n")
		fmt.Fprint(out, commands)
		fmt.Fprint(out, "\nFlags:\n")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return exitUsage
	}
	if *version {
		fmt.Printf("%s %s\n", binary, proto.Version())
		return 0
	}
	if flags.NArg() != 1 {
		if flags.NArg() == 0 {
			fmt.Fprintln(flags.Output(), "no command given")
		} else {
			fmt.Fprintf(flags.Output(), "unexpected argument %q\n", flags.Arg(1))
		}
		flags.Usage()
		return exitUsage
	}
	var err error
	switch command := flags.Arg(0); command {
	case "run":
		err = runNode()
	case "dns":
		err = runDNS()
	case "version":
		_, err = fmt.Println(proto.Version())
	default:
		fmt.Fprintf(flags.Output(), "unknown command %q\n", command)
		flags.Usage()
		return exitUsage
	}
	return proto.ExitCode(binary, err)
}

func runDNS() error {
	proto.InitLogging()
	slog.Info(fmt.Sprintf("meridian-node dns: %s starting", proto.Version()))
	dns.Run(proto.ShutdownSignal())
	return nil
}

func runNode() error {
	config, err := reconcile.ConfigFromEnv()
	if err != nil {
		return proto.BadConfig(err)
	}
	agentConfig, err := agent.ConfigFromEnv()
	if err != nil {
		return proto.BadConfig(err)
	}
	proto.InitLogging()
	slog.Info(fmt.Sprintf("meridian-node: %s starting, Meridian at %s", proto.Version(), config.Meridian.URL))
	return runAll(proto.ShutdownSignal(), config, agentConfig)
}

// runAll runs the node and the agent, and the link to Meridian they share; whichever of the node
// and the agent stops first stops the other, so systemd starts both again.
func runAll(ctx context.Context, config reconcile.Config, agentConfig agent.Config) error {
	engine, err := docker.Connect(ctx)
	if err != nil {
		return err
	}
	live, leases := agent.Line()
	meridian, latest := link.New(config.Meridian, agentConfig.MachineID, live)
	observer := agent.New(agentConfig, config.Meridian, engine, leases)
	stop, cancel := context.WithCancel(ctx)
	defer cancel()

	linking := make(chan struct{})
	go func() {
		meridian.Run(stop)
		close(linking)
	}()
	observing := make(chan error, 1)
	go func() {
		observing <- observer.Run(stop)
	}()
	deploying := make(chan error, 1)
	go func() {
		deploying <- reconcile.Run(stop, config, engine, latest)
	}()

	var deployed, observed error
	select {
	case deployed = <-deploying:
		cancel()
		observed = <-observing
	case observed = <-observing:
		cancel()
		deployed = <-deploying
	}
	// Let the link say goodbye, but never hold up shutdown.
	goodbye := time.NewTimer(linkGoodbye)
	defer goodbye.Stop()
	select {
	case <-linking:
	case <-goodbye.C:
	}
	if deployed != nil {
		return deployed
	}
	return observed
}
