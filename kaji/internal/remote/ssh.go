package remote

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/bigint/meridian/kaji/appconfig"
)

const (
	connectTimeout = 15 * time.Second
	dockerSocket   = "/var/run/docker.sock"
)

// Host is an open SSH connection to one host.
type Host struct {
	client  *ssh.Client
	release func()
}

// Dial connects to host and authenticates. Host keys are checked against
// cfg.KnownHosts (strict) if set, else against ~/.ssh/known_hosts when it
// lists the host (strict), else trusted and announced on out.
func Dial(ctx context.Context, host string, cfg appconfig.SSH, repoRoot string, a Auth, out io.Writer) (*Host, error) {
	method, release, err := a.method()
	if err != nil {
		return nil, err
	}
	cb, err := hostKeyCallback(host, cfg, repoRoot, a.Home, out)
	if err != nil {
		release()
		return nil, err
	}

	ctx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()

	addr := net.JoinHostPort(host, strconv.Itoa(cfg.Port))
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		release()
		return nil, fmt.Errorf("connect to %s: %w", addr, err)
	}
	// Closing the connection aborts a handshake stuck past ctx.
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			conn.Close()
		case <-stop:
		}
	}()

	sc, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            []ssh.AuthMethod{method},
		HostKeyCallback: cb,
	})
	close(stop)
	<-done
	if err != nil {
		conn.Close()
		release()
		if ctx.Err() != nil {
			return nil, fmt.Errorf("connect to %s: %w", addr, ctx.Err())
		}
		return nil, fmt.Errorf("ssh %s@%s: %w", cfg.User, addr, err)
	}
	return &Host{client: ssh.NewClient(sc, chans, reqs), release: release}, nil
}

func hostKeyCallback(host string, cfg appconfig.SSH, repoRoot, home string, out io.Writer) (ssh.HostKeyCallback, error) {
	trust := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		_, err := fmt.Fprintf(out, "kaji: trusting %s %s\n", host, ssh.FingerprintSHA256(key))
		return err
	}
	strict := func(path string, fallbackIfUnlisted bool) (ssh.HostKeyCallback, error) {
		check, err := knownhosts.New(path)
		if err != nil {
			return nil, fmt.Errorf("read known_hosts %s: %w", path, err)
		}
		return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			err := check(hostname, remote, key)
			if err == nil {
				return nil
			}
			var ke *knownhosts.KeyError
			if fallbackIfUnlisted && errors.As(err, &ke) && len(ke.Want) == 0 {
				return trust(hostname, remote, key)
			}
			return fmt.Errorf("host key verification failed for %s (%s): %w", host, path, err)
		}, nil
	}

	if cfg.KnownHosts != "" {
		return strict(filepath.Join(repoRoot, cfg.KnownHosts), false)
	}
	if home != "" {
		path := filepath.Join(home, ".ssh", "known_hosts")
		if _, err := os.Stat(path); err == nil {
			return strict(path, true)
		}
	}
	return trust, nil
}

// DialDocker opens a connection to the Docker Engine socket on the host.
func (h *Host) DialDocker(ctx context.Context) (net.Conn, error) {
	return h.client.DialContext(ctx, "unix", dockerSocket)
}

// Close closes the SSH connection.
func (h *Host) Close() error {
	err := h.client.Close()
	h.release()
	return err
}
