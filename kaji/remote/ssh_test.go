package remote

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/bigint/meridian/kaji/appconfig"
)

func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "k")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func newKey(t *testing.T) (ed25519.PrivateKey, ssh.Signer) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return priv, s
}

func pemOf(t *testing.T, priv ed25519.PrivateKey) string {
	t.Helper()
	b, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(b))
}

type server struct {
	host     string
	port     int
	hostKey  ssh.Signer
	sockPath string
}

// startServer accepts exactly one client public key and serves
// direct-streamlocal channels by dialling the unix socket at sockPath.
func startServer(t *testing.T, authorized ssh.PublicKey) *server {
	t.Helper()
	_, hk := newKey(t)
	return startServerKeys(t, authorized, hk)
}

// startServerKeys is startServer with explicit host keys; the first is
// reported as server.hostKey.
func startServerKeys(t *testing.T, authorized ssh.PublicKey, hostKeys ...ssh.Signer) *server {
	t.Helper()
	dir := shortDir(t)
	sockPath := filepath.Join(dir, "d.sock")
	ul, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ul.Close() })
	go func() {
		for {
			c, err := ul.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				c.Write([]byte("hello"))
				io.Copy(io.Discard, c)
			}()
		}
	}()

	cfg := &ssh.ServerConfig{
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(k.Marshal(), authorized.Marshal()) {
				return nil, nil
			}
			return nil, io.ErrUnexpectedEOF
		},
	}
	for _, k := range hostKeys {
		cfg.AddHostKey(k)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			nc, err := l.Accept()
			if err != nil {
				return
			}
			go serveConn(nc, cfg, sockPath)
		}
	}()
	addr := l.Addr().(*net.TCPAddr)
	return &server{host: "127.0.0.1", port: addr.Port, hostKey: hostKeys[0], sockPath: sockPath}
}

func serveConn(nc net.Conn, cfg *ssh.ServerConfig, sock string) {
	conn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	if err != nil {
		nc.Close()
		return
	}
	defer conn.Close()
	go ssh.DiscardRequests(reqs)
	for nch := range chans {
		if nch.ChannelType() != "direct-streamlocal@openssh.com" {
			nch.Reject(ssh.UnknownChannelType, "no")
			continue
		}
		var p struct {
			Path string
			R1   string
			R2   uint32
		}
		if err := ssh.Unmarshal(nch.ExtraData(), &p); err != nil {
			nch.Reject(ssh.ConnectionFailed, "bad")
			continue
		}
		uc, err := net.Dial("unix", sock)
		if err != nil {
			nch.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		ch, creqs, err := nch.Accept()
		if err != nil {
			uc.Close()
			continue
		}
		go ssh.DiscardRequests(creqs)
		go func() { io.Copy(uc, ch); uc.Close() }()
		go func() { io.Copy(ch, uc); ch.Close() }()
	}
}

func (s *server) cfg() appconfig.SSH {
	return appconfig.SSH{User: "root", Port: s.port}
}

func readHello(t *testing.T, h *Host) {
	t.Helper()
	c, err := h.DialDocker(context.Background())
	if err != nil {
		t.Fatalf("DialDocker: %v", err)
	}
	defer c.Close()
	buf := make([]byte, 5)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "hello" {
		t.Fatalf("read = %q, %v", buf, err)
	}
}

func TestDialWithKeyPEM(t *testing.T) {
	priv, signer := newKey(t)
	s := startServer(t, signer.PublicKey())
	var out bytes.Buffer
	h, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Home: t.TempDir()}, &out)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	readHello(t, h)
}

func TestKnownHostsStrict(t *testing.T) {
	priv, signer := newKey(t)
	s := startServer(t, signer.PublicKey())
	_, other := newKey(t)
	repo := t.TempDir()
	line := knownHostLine(s.host, s.port, other.PublicKey())
	if err := os.WriteFile(filepath.Join(repo, "kh"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := s.cfg()
	cfg.KnownHosts = "kh"
	_, err := Dial(context.Background(), s.host, cfg, repo, Auth{KeyPEM: pemOf(t, priv)}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "host key") || !strings.Contains(err.Error(), s.host) {
		t.Fatalf("err = %v", err)
	}

	// matching entry connects
	if err := os.WriteFile(filepath.Join(repo, "kh"), []byte(knownHostLine(s.host, s.port, s.hostKey.PublicKey())), 0o600); err != nil {
		t.Fatal(err)
	}
	h, err := Dial(context.Background(), s.host, cfg, repo, Auth{KeyPEM: pemOf(t, priv)}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()

	// missing file is an error
	cfg.KnownHosts = "nope"
	if _, err := Dial(context.Background(), s.host, cfg, repo, Auth{KeyPEM: pemOf(t, priv)}, io.Discard); err == nil {
		t.Fatal("missing known_hosts accepted")
	}
}

func knownHostLine(host string, port int, k ssh.PublicKey) string {
	h := host
	if port != 22 {
		h = "[" + host + "]:" + strconv.Itoa(port)
	}
	return h + " " + string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(k))) + "\n"
}

func TestUnknownHostTrusted(t *testing.T) {
	priv, signer := newKey(t)
	s := startServer(t, signer.PublicKey())
	var out bytes.Buffer
	h, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Home: t.TempDir()}, &out)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	want := "kaji: trusting " + s.host + " " + ssh.FingerprintSHA256(s.hostKey.PublicKey()) + "\n"
	if out.String() != want {
		t.Fatalf("out = %q, want %q", out.String(), want)
	}
}

func TestHomeKnownHostsStrictWhenListed(t *testing.T) {
	priv, signer := newKey(t)
	s := startServer(t, signer.PublicKey())
	_, other := newKey(t)
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(knownHostLine(s.host, s.port, other.PublicKey())), 0o600)
	_, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Home: home}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "host key") {
		t.Fatalf("err = %v", err)
	}
	// a known_hosts that lists only other hosts falls back to trust
	os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(knownHostLine("other.example", 22, other.PublicKey())), 0o600)
	var out bytes.Buffer
	h, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Home: home}, &out)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	if !strings.HasPrefix(out.String(), "kaji: trusting ") {
		t.Fatalf("out = %q", out.String())
	}
}

func TestAuthOrder(t *testing.T) {
	privA, signerA := newKey(t) // env key
	privB, signerB := newKey(t) // agent key
	privC, signerC := newKey(t) // file key

	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "id_ed25519"), []byte(pemOf(t, privC)), 0o600)

	kr := agent.NewKeyring()
	if err := kr.Add(agent.AddedKey{PrivateKey: privB}); err != nil {
		t.Fatal(err)
	}
	asock := filepath.Join(shortDir(t), "a.sock")
	al, err := net.Listen("unix", asock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { al.Close() })
	go func() {
		for {
			c, err := al.Accept()
			if err != nil {
				return
			}
			go agent.ServeAgent(kr, c)
		}
	}()

	ctx := context.Background()
	all := Auth{KeyPEM: pemOf(t, privA), AgentSock: asock, Home: home}

	// env key wins: server accepts only A.
	s := startServer(t, signerA.PublicKey())
	h, err := Dial(ctx, s.host, s.cfg(), t.TempDir(), all, io.Discard)
	if err != nil {
		t.Fatalf("env key: %v", err)
	}
	h.Close()
	// no fallthrough: server accepts only B, env key present -> fail.
	s = startServer(t, signerB.PublicKey())
	if _, err := Dial(ctx, s.host, s.cfg(), t.TempDir(), all, io.Discard); err == nil {
		t.Fatal("env key failure fell through to agent")
	}
	// agent wins over file: server accepts B.
	all.KeyPEM = ""
	h, err = Dial(ctx, s.host, s.cfg(), t.TempDir(), all, io.Discard)
	if err != nil {
		t.Fatalf("agent: %v", err)
	}
	h.Close()
	// agent present, server accepts only C -> fail.
	s = startServer(t, signerC.PublicKey())
	if _, err := Dial(ctx, s.host, s.cfg(), t.TempDir(), all, io.Discard); err == nil {
		t.Fatal("agent failure fell through to file")
	}
	// file key used when nothing else.
	all.AgentSock = ""
	h, err = Dial(ctx, s.host, s.cfg(), t.TempDir(), all, io.Discard)
	if err != nil {
		t.Fatalf("file: %v", err)
	}
	h.Close()
}

func TestNoAuthSource(t *testing.T) {
	_, err := Dial(context.Background(), "127.0.0.1", appconfig.SSH{User: "root", Port: 1}, t.TempDir(), Auth{Home: t.TempDir()}, io.Discard)
	if err == nil {
		t.Fatal("expected error")
	}
	for _, n := range []string{"KAJI_SSH_KEY", "SSH_AUTH_SOCK", ".ssh/id_ed25519"} {
		if !strings.Contains(err.Error(), n) {
			t.Errorf("error %q lacks %q", err, n)
		}
	}
}

func TestEncryptedKeyError(t *testing.T) {
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	b, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("pw"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = Dial(context.Background(), "127.0.0.1", appconfig.SSH{User: "root", Port: 1}, t.TempDir(), Auth{KeyPEM: string(pem.EncodeToMemory(b))}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "passphrase") {
		t.Fatalf("err = %v", err)
	}
}

func TestAuthFromEnv(t *testing.T) {
	env := map[string]string{"KAJI_SSH_KEY": "k", "SSH_AUTH_SOCK": "s", "HOME": "/h"}
	a := AuthFromEnv(func(k string) string { return env[k] })
	if a.KeyPEM != "k" || a.AgentSock != "s" || a.Home != "/h" {
		t.Fatalf("%+v", a)
	}
}

func TestDialHonoursContext(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0") // accepts but never speaks SSH
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	priv, _ := newKey(t)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = Dial(ctx, "127.0.0.1", appconfig.SSH{User: "root", Port: l.Addr().(*net.TCPAddr).Port}, t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Home: t.TempDir()}, io.Discard)
	if err == nil || time.Since(start) > 3*time.Second {
		t.Fatalf("err = %v after %v", err, time.Since(start))
	}
}

func newECDSASigner(t *testing.T) ssh.Signer {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// A server holding ecdsa and ed25519 keys, pinned only by its ed25519 key,
// must still connect even though Go prefers ecdsa.
func TestPinnedNonPreferredKeyType(t *testing.T) {
	priv, signer := newKey(t)
	_, ed := newKey(t)
	s := startServerKeys(t, signer.PublicKey(), newECDSASigner(t), ed)
	repo := t.TempDir()
	os.WriteFile(filepath.Join(repo, "kh"), []byte(knownHostLine(s.host, s.port, ed.PublicKey())), 0o600)
	cfg := s.cfg()
	cfg.KnownHosts = "kh"
	h, err := Dial(context.Background(), s.host, cfg, repo, Auth{KeyPEM: pemOf(t, priv)}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()

	// same through the home known_hosts
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(knownHostLine(s.host, s.port, ed.PublicKey())), 0o600)
	var out bytes.Buffer
	h, err = Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Home: home}, &out)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	if out.Len() != 0 {
		t.Fatalf("unexpected trust output %q", out.String())
	}
}

func caLine(host string, port int, ca ssh.PublicKey) string {
	return "@cert-authority [" + host + "]:" + strconv.Itoa(port) + " " + string(bytes.TrimSpace(ssh.MarshalAuthorizedKey(ca))) + "\n"
}

func TestCertAuthorityStrict(t *testing.T) {
	priv, signer := newKey(t)
	_, caSigner := newKey(t)
	_, hk := newKey(t)

	cert := &ssh.Certificate{
		Key:             hk.PublicKey(),
		CertType:        ssh.HostCert,
		ValidPrincipals: []string{"127.0.0.1"},
		ValidBefore:     ssh.CertTimeInfinity,
	}
	if err := cert.SignCert(rand.Reader, caSigner); err != nil {
		t.Fatal(err)
	}
	certSigner, err := ssh.NewCertSigner(cert, hk)
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	writeKH := func(s *server, ca ssh.PublicKey) {
		os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(caLine(s.host, s.port, ca)), 0o600)
	}
	auth := Auth{KeyPEM: pemOf(t, priv), Home: home}

	// host certificate signed by the CA is accepted without trusting anew
	s := startServerKeys(t, signer.PublicKey(), certSigner)
	writeKH(s, caSigner.PublicKey())
	var out bytes.Buffer
	h, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), auth, &out)
	if err != nil {
		t.Fatalf("cert: %v", err)
	}
	h.Close()
	if out.Len() != 0 {
		t.Fatalf("unexpected trust output %q", out.String())
	}

	// a plain-key server is rejected, not trusted
	plain := startServer(t, signer.PublicKey())
	writeKH(plain, caSigner.PublicKey())
	out.Reset()
	_, err = Dial(context.Background(), plain.host, plain.cfg(), t.TempDir(), auth, &out)
	if err == nil || !strings.Contains(err.Error(), "host key") {
		t.Fatalf("plain key under CA: err = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("trusted anyway: %q", out.String())
	}

	// a certificate from another CA is rejected
	_, otherCA := newKey(t)
	writeKH(s, otherCA.PublicKey())
	if _, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), auth, io.Discard); err == nil {
		t.Fatal("cert from untrusted CA accepted")
	}
}

func TestUnreadableHomeKnownHostsFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	priv, signer := newKey(t)
	s := startServer(t, signer.PublicKey())
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	os.MkdirAll(sshDir, 0o700)
	path := filepath.Join(sshDir, "known_hosts")
	os.WriteFile(path, []byte(knownHostLine("other.example", 22, s.hostKey.PublicKey())), 0o600)
	os.Chmod(path, 0)
	t.Cleanup(func() { os.Chmod(path, 0o600) })
	var out bytes.Buffer
	_, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Home: home}, &out)
	if err == nil || !strings.Contains(err.Error(), "known_hosts") {
		t.Fatalf("err = %v", err)
	}
	if out.Len() != 0 {
		t.Fatalf("trusted anyway: %q", out.String())
	}

	// unreadable directory (stat fails with permission denied) also fails closed
	os.Chmod(path, 0o600)
	os.Chmod(sshDir, 0)
	t.Cleanup(func() { os.Chmod(sshDir, 0o700) })
	if _, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Home: home}, &out); err == nil {
		t.Fatal("trusted with unreadable .ssh")
	}
}

func TestPinRefusesChangedKey(t *testing.T) {
	priv, signer := newKey(t)
	s := startServer(t, signer.PublicKey())
	_, other := newKey(t)
	pin := &HostKeyPin{Key: string(ssh.MarshalAuthorizedKey(other.PublicKey()))}
	_, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Pin: pin}, io.Discard)
	if !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("err = %v, want ErrHostKeyChanged", err)
	}

	pin = &HostKeyPin{Key: string(ssh.MarshalAuthorizedKey(s.hostKey.PublicKey()))}
	h, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Pin: pin}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	readHello(t, h)
}

func TestPinCallsOnFirst(t *testing.T) {
	priv, signer := newKey(t)
	s := startServer(t, signer.PublicKey())
	var got string
	pin := &HostKeyPin{OnFirst: func(key string) error { got = key; return nil }}
	h, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Pin: pin}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if want := string(ssh.MarshalAuthorizedKey(s.hostKey.PublicKey())); got != want {
		t.Fatalf("OnFirst key = %q, want %q", got, want)
	}

	boom := errors.New("store failed")
	pin = &HostKeyPin{OnFirst: func(string) error { return boom }}
	_, err = Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Pin: pin}, io.Discard)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want OnFirst's error", err)
	}
}

func TestPinOtherKeyTypeIsChanged(t *testing.T) {
	priv, signer := newKey(t)
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecSigner, err := ssh.NewSignerFromKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	s := startServerKeys(t, signer.PublicKey(), ecSigner)
	_, pinned := newKey(t) // ed25519
	pin := &HostKeyPin{Key: string(ssh.MarshalAuthorizedKey(pinned.PublicKey()))}
	_, err = Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{KeyPEM: pemOf(t, priv), Pin: pin}, io.Discard)
	if !errors.Is(err, ErrHostKeyChanged) {
		t.Fatalf("err = %v, want ErrHostKeyChanged", err)
	}
}

func TestDialWithSigner(t *testing.T) {
	_, signer := newKey(t)
	s := startServer(t, signer.PublicKey())
	// The signer comes first, ahead of every other source.
	h, err := Dial(context.Background(), s.host, s.cfg(), t.TempDir(), Auth{Signer: signer, KeyPEM: "not a key"}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	readHello(t, h)
}
