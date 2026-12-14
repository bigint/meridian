package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/bigint/meridian/proto"
)

func usage() {
	out := flag.CommandLine.Output()
	fmt.Fprint(out, `Usage: meridian-proxy [flags] <command>

Commands:
  run   run the proxy
  hold  hold the proxy's network for the proxies that join it, until a signal
  list  print the routed services, one per line: name, target and hosts, tab-separated

Flags:
`)
	flag.PrintDefaults()
}

// list asks the running proxy for its services over the control socket.
func list(ctx context.Context) error {
	services, err := proto.ControlClient{}.List(ctx)
	if err != nil {
		return err
	}
	out := bufio.NewWriter(os.Stdout)
	for _, service := range services {
		fmt.Fprintf(out, "%s\t%s\t%s\n", service.Name, service.Target, strings.Join(service.Hosts, ","))
	}
	if err := out.Flush(); err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	return nil
}
