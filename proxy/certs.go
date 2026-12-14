// The certificates an edge serves, by name, kept in the proxy's volume so a restart serves them
// before meridian-node says anything.

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/proto"
)

const certsDir = "/var/lib/meridian-proxy/certs"

// CertStore picks the certificate for a TLS handshake by the name the visitor asked for.
type CertStore struct {
	dir string
	mu  sync.RWMutex
	// By name, lowercase.
	held map[string]heldCert
	// For a name with none: the handshake completes, and the browser says the certificate is
	// wrong, rather than the connection just failing.
	fallback *tls.Certificate
}

type heldCert struct {
	serial string
	cert   *tls.Certificate
}

func newCertStore(dir string) (*CertStore, error) {
	fallback, err := selfSigned()
	if err != nil {
		return nil, err
	}
	store := &CertStore{dir: dir, held: map[string]heldCert{}, fallback: fallback}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", dir, err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		var saved proto.Certificate
		if err := loadJSON(filepath.Join(dir, entry.Name()), &saved); err != nil {
			slog.Warn("certificate skipped", "file", entry.Name(), "error", err)
			continue
		}
		held, err := parseCert(saved)
		if err != nil {
			slog.Warn("certificate skipped", "file", entry.Name(), "error", err)
			continue
		}
		store.held[saved.Name] = held
	}
	return store, nil
}

func parseCert(c proto.Certificate) (heldCert, error) {
	if !validCertName(c.Name) {
		return heldCert{}, fmt.Errorf("%q isn't a domain", c.Name)
	}
	pair, err := tls.X509KeyPair([]byte(c.ChainPEM), []byte(c.KeyPEM))
	if err != nil {
		return heldCert{}, fmt.Errorf("certificate of %s: %w", c.Name, err)
	}
	return heldCert{serial: c.Serial, cert: &pair}, nil
}

// validCertName is a lowercase domain: it names a file.
func validCertName(name string) bool {
	if name == "" || len(name) > 253 || strings.HasPrefix(name, ".") || strings.Contains(name, "..") {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		if !(b >= 'a' && b <= 'z') && !(b >= '0' && b <= '9') && b != '-' && b != '.' {
			return false
		}
	}
	return true
}

// Get is the certificate for the handshake's name.
func (s *CertStore) Get(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	name := strings.TrimSuffix(strings.ToLower(hello.ServerName), ".")
	s.mu.RLock()
	held, ok := s.held[name]
	s.mu.RUnlock()
	if ok {
		return held.cert, nil
	}
	return s.fallback, nil
}

// Refs is each certificate held, with its serial.
func (s *CertStore) Refs() []proto.CertRef {
	s.mu.RLock()
	defer s.mu.RUnlock()
	refs := make([]proto.CertRef, 0, len(s.held))
	for _, name := range slices.Sorted(maps.Keys(s.held)) {
		refs = append(refs, proto.CertRef{Name: name, Serial: s.held[name].serial})
	}
	return refs
}

// Put keeps c, on disk first: a restart serves what was last answered as kept.
func (s *CertStore) Put(c proto.Certificate) error {
	held, err := parseCert(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(c)
	if err != nil {
		return err
	}
	// 0600: it holds the key.
	if err := proto.WriteAtomic(s.path(c.Name), data); err != nil {
		return err
	}
	s.mu.Lock()
	s.held[c.Name] = held
	s.mu.Unlock()
	return nil
}

func (s *CertStore) Drop(name string) error {
	if !validCertName(name) {
		return fmt.Errorf("%q isn't a domain", name)
	}
	s.mu.Lock()
	delete(s.held, name)
	s.mu.Unlock()
	if err := os.Remove(s.path(name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (s *CertStore) path(name string) string {
	return filepath.Join(s.dir, name+".json")
}

func selfSigned() (*tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 64))
	if err != nil {
		return nil, err
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Meridian"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	return &tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}
