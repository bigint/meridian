package main

// A copy of kaji/pin, since the agent is its own module.

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// validPin reports whether pin is "sha256//" and the standard base64 of 32
// bytes.
func validPin(pin string) error {
	b64, ok := strings.CutPrefix(pin, "sha256//")
	if raw, err := base64.StdEncoding.DecodeString(b64); !ok || err != nil || len(raw) != sha256.Size {
		return fmt.Errorf("MERIDIAN_PIN must be sha256// and the base64 of a SHA-256, got %q", pin)
	}
	return nil
}

// pinnedTLS trusts only the certificate key pin names, whatever its name or
// issuer; nil, the system roots, when pin is empty.
func pinnedTLS(pin string) *tls.Config {
	if pin == "" {
		return nil
	}
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true, // verified below, by the pin alone
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("meridian sent no certificate")
			}
			sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
			if got := "sha256//" + base64.StdEncoding.EncodeToString(sum[:]); got != pin {
				return fmt.Errorf("meridian's certificate is %s, which doesn't match the pin %s", got, pin)
			}
			return nil
		},
	}
}
