// Package remote connects Kaji to hosts over SSH.
package remote

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

// Auth names where SSH credentials come from, in priority order:
// Signer, then KeyPEM, then AgentSock, then the default key files under Home.
type Auth struct {
	// Signer is a key already in hand, such as one opened from a vault.
	Signer    ssh.Signer
	KeyPEM    string
	AgentSock string
	Home      string
	// Pin, when set, replaces known_hosts checking with a pinned host key.
	Pin *HostKeyPin
}

// AuthFromEnv reads KAJI_SSH_KEY, SSH_AUTH_SOCK and HOME.
func AuthFromEnv(getenv func(string) string) Auth {
	return Auth{
		KeyPEM:    getenv("KAJI_SSH_KEY"),
		AgentSock: getenv("SSH_AUTH_SOCK"),
		Home:      getenv("HOME"),
	}
}

var errNoAuth = errors.New("no SSH credentials: set KAJI_SSH_KEY (key text) or SSH_AUTH_SOCK (agent), or provide ~/.ssh/id_ed25519 or ~/.ssh/id_rsa")

// method returns the first available auth method and a function releasing
// anything it holds open.
func (a Auth) method() (ssh.AuthMethod, func(), error) {
	switch {
	case a.Signer != nil:
		return ssh.PublicKeys(a.Signer), func() {}, nil
	case a.KeyPEM != "":
		signer, err := parseKey([]byte(a.KeyPEM), "KAJI_SSH_KEY")
		if err != nil {
			return nil, nil, err
		}
		return ssh.PublicKeys(signer), func() {}, nil
	case a.AgentSock != "":
		conn, err := net.Dial("unix", a.AgentSock)
		if err != nil {
			return nil, nil, fmt.Errorf("connect to SSH agent %s: %w", a.AgentSock, err)
		}
		return ssh.PublicKeysCallback(agent.NewClient(conn).Signers), func() { conn.Close() }, nil
	}
	if a.Home != "" {
		for _, name := range []string{"id_ed25519", "id_rsa"} {
			path := filepath.Join(a.Home, ".ssh", name)
			data, err := os.ReadFile(path)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, nil, fmt.Errorf("read %s: %w", path, err)
			}
			signer, err := parseKey(data, path)
			if err != nil {
				return nil, nil, err
			}
			return ssh.PublicKeys(signer), func() {}, nil
		}
	}
	return nil, nil, errNoAuth
}

func parseKey(data []byte, source string) (ssh.Signer, error) {
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		var missing *ssh.PassphraseMissingError
		if errors.As(err, &missing) {
			return nil, fmt.Errorf("%s is an encrypted key and needs a passphrase; use an unencrypted key or load it into an SSH agent", source)
		}
		return nil, fmt.Errorf("parse %s: %w", source, err)
	}
	return signer, nil
}
