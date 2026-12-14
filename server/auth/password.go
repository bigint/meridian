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
	return hashNow(password), nil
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
	return check(password, dummyHash())
}

func hashNow(password string) string {
	salt := make([]byte, argonSalt)
	_, _ = rand.Read(salt)
	out := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonOutput)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argonVersion, argonMemory, argonTime, argonThreads,
		b64.EncodeToString(salt), b64.EncodeToString(out))
}

// check hashes the password again with the hash's own parameters and salt, and compares in
// constant time. It reads the one form hashNow writes; the parameters come from the hash, so one
// made with others still checks.
func check(password string, phc string) (bool, error) {
	parts := strings.Split(phc, "$")
	// "", algorithm, version, params, salt, hash
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v="+strconv.Itoa(argonVersion) {
		return false, errors.New("check password: password hash string invalid")
	}
	var memory, passes uint32
	var lanes uint8
	_, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &lanes)
	if err != nil || passes == 0 || lanes == 0 {
		return false, errors.New("check password: invalid parameters")
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, errors.New("check password: invalid salt")
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil || len(want) == 0 {
		return false, errors.New("check password: invalid output")
	}
	got := argon2.IDKey([]byte(password), salt, passes, memory, lanes, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

// dummyHash is made once, the first time an unknown email signs in.
var dummyHash = sync.OnceValue(func() string {
	secret := make([]byte, 32)
	_, _ = rand.Read(secret)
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
