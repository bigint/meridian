package remote

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"

	"github.com/bigint/meridian/kaji/appconfig"
)

const (
	connectTimeout = 15 * time.Second
	dockerSocket   = "/var/run/docker.sock"
)

// ErrHostKeyChanged means the server presented a host key other than the pinned one.
var ErrHostKeyChanged = errors.New("the server's SSH host key changed")

// HostKeyPin pins the server's host key, replacing known_hosts checking.
type HostKeyPin struct {
	// Key is an ssh.MarshalAuthorizedKey line. When set, any other key fails
	// with ErrHostKeyChanged.
	Key string
	// OnFirst is called with the presented key (an authorized_keys line) when
	// Key is empty; the key is then trusted unless OnFirst returns an error.
	OnFirst func(key string) error
}

// Host is an open SSH connection to one host.
type Host struct {
	client  *ssh.Client
	release func()
}

// Dial connects to host and authenticates. Host keys are checked against
// cfg.KnownHosts (strict) if set, else against ~/.ssh/known_hosts when it
// lists the host (strict), else trusted and announced on out.
func Dial(ctx context.Context, host string, cfg appconfig.SSH, repoRoot string, a Auth, out io.Writer) (*Host, error) {
	h, err := dial(ctx, host, cfg, repoRoot, a, out, false)
	if err != nil && a.Pin != nil && a.Pin.Key != "" && strings.Contains(err.Error(), "no common algorithm for host key") {
		// The server has no key of the pinned type, so it can't be the pinned
		// key. Retry without the restriction so the key it does present is
		// compared and reported as ErrHostKeyChanged.
		return dial(ctx, host, cfg, repoRoot, a, out, true)
	}
	return h, err
}

func dial(ctx context.Context, host string, cfg appconfig.SSH, repoRoot string, a Auth, out io.Writer, anyHostKeyType bool) (*Host, error) {
	method, release, err := a.method()
	if err != nil {
		return nil, err
	}
	var (
		cb    ssh.HostKeyCallback
		algos []string
	)
	if a.Pin != nil {
		cb, algos, err = a.Pin.callback()
		if anyHostKeyType {
			algos = nil
		}
	} else {
		cb, algos, err = hostKeyCallback(host, cfg, repoRoot, a.Home, out)
	}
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
		User:              cfg.User,
		Auth:              []ssh.AuthMethod{method},
		HostKeyCallback:   cb,
		HostKeyAlgorithms: algos,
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

// callback checks the presented key against the pin, and asks for the pinned
// key's type so the server offers a key that can be compared.
func (p *HostKeyPin) callback() (ssh.HostKeyCallback, []string, error) {
	if p.Key == "" {
		return func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if p.OnFirst == nil {
				return nil
			}
			return p.OnFirst(string(ssh.MarshalAuthorizedKey(key)))
		}, nil, nil
	}
	want, _, _, _, err := ssh.ParseAuthorizedKey([]byte(p.Key))
	if err != nil {
		return nil, nil, fmt.Errorf("parse pinned host key: %w", err)
	}
	var algos []string
	if t := want.Type(); t == ssh.KeyAlgoRSA {
		algos = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	} else {
		algos = []string{t}
	}
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if !bytes.Equal(key.Marshal(), want.Marshal()) {
			return ErrHostKeyChanged
		}
		return nil
	}, algos, nil
}

func hostKeyCallback(host string, cfg appconfig.SSH, repoRoot, home string, out io.Writer) (ssh.HostKeyCallback, []string, error) {
	trust := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		_, err := fmt.Fprintf(out, "kaji: trusting %s %s\n", host, ssh.FingerprintSHA256(key))
		return err
	}
	if cfg.KnownHosts != "" {
		cb, algos, _, err := strict(host, cfg.Port, filepath.Join(repoRoot, cfg.KnownHosts))
		return cb, algos, err
	}
	if home != "" {
		path := filepath.Join(home, ".ssh", "known_hosts")
		if _, err := os.Stat(path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return trust, nil, nil
			}
			return nil, nil, fmt.Errorf("read known_hosts %s: %w", path, err)
		}
		cb, algos, listed, err := strict(host, cfg.Port, path)
		if err != nil {
			return nil, nil, err
		}
		if !listed {
			return trust, nil, nil
		}
		return cb, algos, nil
	}
	return trust, nil, nil
}

// strict checks keys against the known_hosts file at path. It reports whether
// the file has any entry (plain key or @cert-authority) for the host, and the
// host key algorithms matching those entries, so the server is asked for a
// key type that can actually be verified.
func strict(host string, port int, path string) (ssh.HostKeyCallback, []string, bool, error) {
	check, err := knownhosts.New(path)
	if err != nil {
		return nil, nil, false, fmt.Errorf("read known_hosts %s: %w", path, err)
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	cb := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if err := check(hostname, remote, key); err != nil {
			return fmt.Errorf("host key verification failed for %s (%s): %w", host, path, err)
		}
		return nil
	}

	_, probe, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, false, err
	}
	probeKey, err := ssh.NewPublicKey(probe.Public())
	if err != nil {
		return nil, nil, false, err
	}
	var ke *knownhosts.KeyError
	if !errors.As(check(address, fakeAddr(address), probeKey), &ke) || len(ke.Want) == 0 {
		return cb, nil, false, nil
	}

	var algos []string
	seen := map[string]bool{}
	add := func(as ...string) {
		for _, a := range as {
			if !seen[a] {
				seen[a] = true
				algos = append(algos, a)
			}
		}
	}
	lines := map[string][]string{}
	for _, k := range ke.Want {
		if isCALine(lines, k.Filename, k.Line) {
			add(certAlgos...)
			continue
		}
		switch t := k.Key.Type(); t {
		case ssh.KeyAlgoRSA:
			add(ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA)
		default:
			add(t)
		}
	}
	return cb, algos, true, nil
}

var certAlgos = []string{
	ssh.CertAlgoED25519v01,
	ssh.CertAlgoECDSA256v01, ssh.CertAlgoECDSA384v01, ssh.CertAlgoECDSA521v01,
	ssh.CertAlgoRSASHA512v01, ssh.CertAlgoRSASHA256v01, ssh.CertAlgoRSAv01,
}

func isCALine(cache map[string][]string, file string, line int) bool {
	ls, ok := cache[file]
	if !ok {
		data, err := os.ReadFile(file)
		if err == nil {
			ls = strings.Split(string(data), "\n")
		}
		cache[file] = ls
	}
	if line < 1 || line > len(ls) {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(ls[line-1]), "@cert-authority")
}

type fakeAddr string

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return string(a) }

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
