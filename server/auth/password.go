package auth

// Hashing holds 19 MiB, so only a few run at once.

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

var running = make(chan struct{}, 4)

const minLength = 12

// A cap bounds what one request can make the server hash.
const maxLength = 72

// Argon2's defaults, as every hash Meridian makes is written: argon2id, version 19, 19 MiB, two
// passes, one lane, a 16-byte salt and a 32-byte hash.
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonSalt    = 16
	argonOutput  = 32
	argonVersion = 0x13
)

var ErrPasswordBusy = errors.New("every password check is in use")

// The PHC string's base64: the standard alphabet, no padding.
var b64 = base64.RawStdEncoding

func hashPassword(ctx context.Context, password string) (string, error) {
	select {
	case running <- struct{}{}:
	case <-ctx.Done():
		return "", fmt.Errorf("password hashing stopped: %w", ctx.Err())
	}
	defer func() { <-running }()
	return hashNow(password)
}

// verify checks against a dummy hash when hash is nil, so an unknown email can't be told apart
// by timing. Busy rather than waiting, so a flood of sign-ins can't queue the owner out.
func verify(password string, hash *string) (bool, error) {
	select {
	case running <- struct{}{}:
	default:
		return false, ErrPasswordBusy
	}
	defer func() { <-running }()
	if hash != nil {
		return check(password, *hash)
	}
	dummy, err := dummyHash()
	if err != nil {
		return false, err
	}
	return check(password, dummy)
}

func hashNow(password string) (string, error) {
	salt := make([]byte, argonSalt)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	out := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonOutput)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argonVersion, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(out)), nil
}

// check hashes the password again with the PHC string's own algorithm, parameters and salt,
// and compares in constant time.
func check(password string, phc string) (bool, error) {
	parts := strings.Split(phc, "$")
	// "", algorithm, [version,] params, salt, hash
	if len(parts) != 5 && len(parts) != 6 {
		return false, errors.New("check password: password hash string invalid")
	}
	if parts[0] != "" {
		return false, errors.New("check password: password hash string invalid")
	}
	algorithm := parts[1]
	rest := parts[2:]
	version := uint64(argonVersion)
	if strings.HasPrefix(rest[0], "v=") && len(rest) == 4 {
		v, err := strconv.ParseUint(strings.TrimPrefix(rest[0], "v="), 10, 32)
		if err != nil {
			return false, errors.New("check password: invalid version")
		}
		version = v
		rest = rest[1:]
	}
	if len(rest) != 3 {
		return false, errors.New("check password: password hash string invalid")
	}
	if version != argonVersion {
		return false, errors.New("check password: unsupported version")
	}
	var memory, passes, lanes uint64
	for param := range strings.SplitSeq(rest[0], ",") {
		name, value, ok := strings.Cut(param, "=")
		if !ok {
			return false, errors.New("check password: invalid parameter")
		}
		n, err := strconv.ParseUint(value, 10, 32)
		switch name {
		case "m":
			memory = n
		case "t":
			passes = n
		case "p":
			lanes = n
		default:
			return false, fmt.Errorf("check password: unsupported parameter %q", name)
		}
		if err != nil {
			return false, fmt.Errorf("check password: invalid parameter %q", name)
		}
	}
	if memory == 0 || passes == 0 || lanes == 0 || lanes > 255 {
		return false, errors.New("check password: invalid parameters")
	}
	salt, err := b64.DecodeString(rest[1])
	if err != nil || len(salt) < 8 {
		return false, errors.New("check password: invalid salt")
	}
	want, err := b64.DecodeString(rest[2])
	if err != nil || len(want) < 4 {
		return false, errors.New("check password: invalid output")
	}
	var got []byte
	switch algorithm {
	case "argon2id":
		got = argon2.IDKey([]byte(password), salt, uint32(passes), uint32(memory), uint8(lanes), uint32(len(want)))
	case "argon2i":
		got = argon2.Key([]byte(password), salt, uint32(passes), uint32(memory), uint8(lanes), uint32(len(want)))
	default:
		return false, fmt.Errorf("check password: unsupported algorithm %q", algorithm)
	}
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash is made once, the first time an unknown email signs in.
var dummyHash = sync.OnceValues(func() (string, error) {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return hashNow(hex.EncodeToString(secret))
})

// lengthProblem is what is wrong with the password's length; "" when nothing is.
func lengthProblem(password string) string {
	chars := utf8.RuneCountInString(password)
	if chars < minLength {
		return fmt.Sprintf("is too short (minimum is %d characters)", minLength)
	}
	if chars > maxLength {
		return fmt.Sprintf("is too long (maximum is %d characters)", maxLength)
	}
	return ""
}
