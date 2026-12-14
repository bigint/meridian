// Command meridian-proxy is Meridian's reverse proxy: it routes each request by its host to a
// container on this node or to another node's proxy.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/bigint/meridian/proto"
)

// flushTimeout bounds how long the last log lines may take to reach stdout at exit.
const flushTimeout = 2 * time.Second

func main() {
	flag.Usage = usage
	version := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *version {
		fmt.Printf("meridian-proxy %s\n", proto.Version())
		return
	}
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	command := flag.Arg(0)
	if flag.NArg() > 1 {
		fmt.Fprintf(os.Stderr, "meridian-proxy %s: unexpected argument %q\n", command, flag.Arg(1))
		flag.Usage()
		os.Exit(2)
	}
	switch command {
	case "run":
		os.Exit(run())
	case "hold":
		hold()
	case "list":
		if err := list(context.Background()); err != nil {
			fmt.Fprintf(os.Stderr, "meridian-proxy: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintf(os.Stderr, "meridian-proxy: unknown command %q\n", command)
		flag.Usage()
		os.Exit(2)
	}
}

// run serves until a signal, and is the exit code.
func run() int {
	stdout := newStdout()
	proto.InitLoggingTo(stdout)

	code := 0
	if err := serve(proto.ShutdownSignal(), newAccessLog(stdout)); err != nil {
		slog.Error("stopped", "error", err)
		code = 1
	}
	stdout.Flush(flushTimeout)
	return code
}

// hold waits for a signal; it logs nothing, as the proxy it holds the network for logs.
func hold() {
	slog.SetDefault(slog.New(slog.DiscardHandler))
	<-proto.ShutdownSignal().Done()
}
