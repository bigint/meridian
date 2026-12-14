package httpapi

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/store"
)

// RequestIDHeader carries the request's id, in the request and in its answer.
const RequestIDHeader = "x-request-id"

// MsgSomethingWrong is what people read of a failure whose cause is only logged.
const MsgSomethingWrong = "Something went wrong."

const msgBusy = "Meridian is busy; try again in a moment."

// Error is a failed request's answer: the status, and {"error": Message} as the body. Every
// error body carries a sentence for people (the web app reads `error` or `message`).
type Error struct {
	Status  int
	Message string
	// Sent as Retry-After when set.
	RetryAfter time.Duration
	// The cause of a 500: logged with the request, never sent.
	Err error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Err.Error()
	}
	return e.Message
}

func (e *Error) Unwrap() error {
	return e.Err
}

// Respond writes the answer without logging anything.
func (e *Error) Respond(w http.ResponseWriter) {
	if e.RetryAfter > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int(e.RetryAfter/time.Second)))
	}
	ErrorBody(w, e.Status, e.Message)
}

var (
	ErrUnreadable  = &Error{Status: http.StatusBadRequest, Message: "That request couldn't be read."}
	ErrNotSignedIn = &Error{Status: http.StatusUnauthorized, Message: "Not signed in."}
	// ErrRouteNotFound is for a path no route takes; ErrNotFound is for a record that isn't
	// there.
	ErrRouteNotFound = &Error{Status: http.StatusNotFound, Message: "Not found."}
	ErrWrongMethod   = &Error{Status: http.StatusMethodNotAllowed, Message: "That method isn't allowed here."}
	ErrBusy          = &Error{Status: http.StatusTooManyRequests, Message: msgBusy, RetryAfter: 5 * time.Second}
	// errLocked is a write that waited too long for the write lock: retry it.
	errLocked = &Error{Status: http.StatusServiceUnavailable, Message: msgBusy, RetryAfter: 5 * time.Second}
)

// ErrNotFound is the one answer for a record that isn't there.
func ErrNotFound(kind string) *Error {
	return ErrMessage(http.StatusNotFound, fmt.Sprintf("No such %s.", kind))
}

func ErrMessage(status int, message string) *Error {
	return &Error{Status: status, Message: message}
}

func ErrUnavailable(message string) *Error {
	return ErrMessage(http.StatusServiceUnavailable, message)
}

// ErrInternal is a 500 whose cause is logged and never sent.
func ErrInternal(err error) *Error {
	return &Error{Status: http.StatusInternalServerError, Message: MsgSomethingWrong, Err: err}
}

// ErrorBody writes {"error": message}.
func ErrorBody(w http.ResponseWriter, status int, message string) {
	_ = WriteJSON(w, status, map[string]string{"error": message})
}

// WriteError writes the answer for err: an *Error as it is, form.FieldErrors as 422 with
// {"errors": fields}, a write that waited too long for the write lock as 503, and anything else
// as a 500. A 500 is logged with the request.
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var (
		e      *Error
		fields form.FieldErrors
		pgErr  *pgconn.PgError
	)
	switch {
	case errors.As(err, &e):
	case errors.As(err, &fields):
		_ = WriteJSON(w, http.StatusUnprocessableEntity, map[string]any{"errors": fields})
		return
	case errors.As(err, &pgErr) && pgErr.Code == store.LockNotAvailable:
		slog.Warn("waited too long for the write lock", "error", err.Error())
		e = errLocked
	default:
		e = ErrInternal(err)
	}
	if e.Status == http.StatusInternalServerError {
		slog.Error("request failed",
			"request_id", r.Header.Get(RequestIDHeader),
			"method", r.Method,
			"path", LoggablePath(r.URL.Path),
			"error", e.Error(),
		)
	}
	e.Respond(w)
}

// WriteJSON writes v as the JSON body with the status. Maps are written with sorted keys.
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	body, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return ErrInternal(err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
	return nil
}

// LoggablePath is a path that is safe to log: the token of a link is cut off, since anyone who
// reads it can use it.
func LoggablePath(path string) string {
	for _, prefix := range []string{"/api/links/", "/join/", "/reset/"} {
		if strings.HasPrefix(path, prefix) {
			return prefix + "…"
		}
	}
	return path
}
