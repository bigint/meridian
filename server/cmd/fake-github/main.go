// Command fake-github serves directories as GitHub repositories, for the
// browser test suite to run the real server against. It is test tooling and
// never part of the image.
//
//	fake-github -addr 127.0.0.1:3190 -repo example/infra=server/testdata/infra [-token t]
//
// Each -repo (repeatable) is owner/name=directory. -token is a personal access
// token to accept besides the installation token the fake issues, for a server
// run with GITHUB_TOKEN; without it only the issued token is accepted. It
// serves until it is signalled.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/bigint/meridian/server/internal/githost/githubtest"
)

const shutdownTimeout = 5 * time.Second

// repos collects the -repo flags.
type repos []string

func (r *repos) String() string     { return strings.Join(*r, ",") }
func (r *repos) Set(v string) error { *r = append(*r, v); return nil }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("fake-github", flag.ContinueOnError)
	flags.SetOutput(stderr)
	addr := flags.String("addr", "127.0.0.1:3190", "address to listen on")
	token := flags.String("token", "", "personal access token to accept besides the installation token the fake issues")
	var list repos
	flags.Var(&list, "repo", "owner/name=directory to serve as a repository (repeatable)")
	if err := flags.Parse(args); err != nil {
		return 2
	}

	fake := githubtest.New()
	fake.PersonalToken = *token
	for _, spec := range list {
		name, dir, ok := strings.Cut(spec, "=")
		if !ok || !strings.Contains(name, "/") || dir == "" {
			fmt.Fprintf(stderr, "fake-github: -repo %q is not owner/name=directory\n", spec)
			return 2
		}
		files, err := githubtest.FilesFromDir(dir)
		if err != nil {
			fmt.Fprintf(stderr, "fake-github: %v\n", err)
			return 1
		}
		fake.SetRepo(name, githubtest.Repo{Files: files})
	}

	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintf(stderr, "fake-github: %v\n", err)
		return 1
	}
	server := &http.Server{Handler: fake, ReadHeaderTimeout: 10 * time.Second}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	fmt.Fprintf(stdout, "fake-github listening on %s\n", listener.Addr())

	select {
	case err := <-served:
		fmt.Fprintf(stderr, "fake-github: %v\n", err)
		return 1
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(stderr, "fake-github: %v\n", err)
		return 1
	}
	return 0
}
