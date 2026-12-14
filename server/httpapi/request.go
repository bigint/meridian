package httpapi

import (
	"bytes"
	"encoding"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"
)

const maxJSONBody = 1 << 20

var ErrTooLarge = errors.New("the body is too large")

// ReadBody reads at most limit bytes of the body.
func ReadBody(r *http.Request, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}

// ReadJSON decodes the body, at most 1 MiB, as a T, or answers ErrUnreadable. A string holding
// NUL (\u0000) is unreadable too: Postgres text can't keep it.
func ReadJSON[T any](r *http.Request) (T, error) {
	var v T
	body, err := ReadBody(r, maxJSONBody)
	if err != nil || hasNul(body) {
		return v, ErrUnreadable
	}
	if err := json.Unmarshal(body, &v); err != nil {
		return v, ErrUnreadable
	}
	return v, nil
}

// hasNul says whether a JSON text escapes NUL. Backslashes appear only in strings' escapes, so
// each one starts an escape.
func hasNul(text []byte) bool {
	rest := text
	for {
		at := bytes.IndexByte(rest, '\\')
		if at < 0 || at+1 >= len(rest) {
			return false
		}
		escape := rest[at+1:]
		if bytes.HasPrefix(escape, []byte("u0000")) {
			return true
		}
		// Skip the escaped character, so `\\` doesn't start another escape.
		rest = escape[1:]
	}
}

// Problems is what an agent is told of a snapshot or report it must not send again.
type Problems struct {
	Errors []string `json:"errors"`
}

// PathUUID is the path's {name} as a UUID, or ErrUnreadable.
func PathUUID(r *http.Request, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue(name))
	if err != nil {
		return uuid.UUID{}, ErrUnreadable
	}
	return id, nil
}

// QueryUUID is the query's name as a UUID: nil when it isn't there, ErrUnreadable when it isn't
// a UUID.
func QueryUUID(query url.Values, name string) (*uuid.UUID, error) {
	if !query.Has(name) {
		return nil, nil
	}
	id, err := uuid.Parse(query.Get(name))
	if err != nil {
		return nil, ErrUnreadable
	}
	return &id, nil
}

// QueryText reads the query's name into v when it is there, and says whether it was;
// ErrUnreadable when v refuses it.
func QueryText(query url.Values, name string, v encoding.TextUnmarshaler) (bool, error) {
	if !query.Has(name) {
		return false, nil
	}
	if err := v.UnmarshalText([]byte(query.Get(name))); err != nil {
		return true, ErrUnreadable
	}
	return true, nil
}

// QueryRequired is QueryText for a name that must be there.
func QueryRequired(query url.Values, name string, v encoding.TextUnmarshaler) error {
	found, err := QueryText(query, name, v)
	if err == nil && !found {
		return ErrUnreadable
	}
	return err
}

// QueryUint32 is the query's name as a whole number, which must be there.
func QueryUint32(query url.Values, name string) (uint32, error) {
	n, err := strconv.ParseUint(query.Get(name), 10, 32)
	if err != nil {
		return 0, ErrUnreadable
	}
	return uint32(n), nil
}
