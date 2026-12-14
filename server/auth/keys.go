package auth

// Derived from `MERIDIAN_SECRET_KEY`, so nothing derived needs storing.

import (
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/hex"
)

// SetupCode is derived, so it needs no storage and survives restarts.
func SetupCode(secret string) string {
	// Key fails only past 8160 bytes.
	code, err := hkdf.Key(sha256.New, []byte(secret), nil, "meridian first run", 10)
	if err != nil {
		code = make([]byte, 10)
	}
	return hex.EncodeToString(code)
}
