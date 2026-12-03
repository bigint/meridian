// Package control is Torii's control API: HTTP over a unix socket, served by
// the proxy and called by the CLI.
package control

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/bigint/meridian/torii/internal/router"
	"github.com/bigint/meridian/torii/internal/state"
)

// DeployRequest is the body of PUT /services/{name}. Durations are Go
// duration strings; empty means the default.
type DeployRequest struct {
	Target            string   `json:"target"`
	Hosts             []string `json:"hosts"`
	TLS               bool     `json:"tls"`
	HealthPath        string   `json:"health_path"`
	HealthTimeout     string   `json:"health_timeout"`
	DrainTimeout      string   `json:"drain_timeout"`
	LogRequestHeaders []string `json:"log_request_headers"`
}

// nameRE matches a service name, <app>-<role>[-<destination>]. A destination
// may hold underscores, so the name may too.
var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// Restore loads saved services into t without health-checking them: their
// containers may still be starting.
func Restore(t *router.Table, svcs []router.Service) {
	for _, s := range svcs {
		t.Swap(s)
	}
}

type server struct {
	table      *router.Table
	statePath  string
	remote     *router.Remote
	remotePath string
	client     *http.Client

	// sem is a one-slot semaphore serialising deploys, removes and the saves
	// after them. Unlike a mutex, waiting for it can be abandoned when the
	// caller goes away.
	sem chan struct{}
}

// lock takes the semaphore, or returns ctx's error if ctx ends first.
func (s *server) lock(ctx context.Context) error {
	select {
	case s.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	// Both cases may be ready at once; never act for a caller who has gone.
	if err := ctx.Err(); err != nil {
		s.unlock()
		return err
	}
	return nil
}

func (s *server) unlock() { <-s.sem }

// promote health-checks and switches svc, then saves, holding the lock the
// caller took; it gives the lock back on every path, a panic included.
func (s *server) promote(ctx context.Context, svc router.Service, opts router.DeployOptions) (drain func(), saveErr, err error) {
	defer s.unlock()
	drain, err = s.table.Promote(ctx, svc, opts, s.client)
	if err != nil {
		return nil, nil, err
	}
	return drain, s.save(), nil
}

// NewServer returns the control API handler. It saves state to statePath
// after every successful change, and remote's routes to remotePath.
func NewServer(t *router.Table, statePath string, remote *router.Remote, remotePath string) http.Handler {
	s := &server{table: t, statePath: statePath, remote: remote, remotePath: remotePath,
		client: &http.Client{Timeout: 5 * time.Second}, sem: make(chan struct{}, 1)}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /services/{name}", s.deploy)
	mux.HandleFunc("DELETE /services/{name}", s.remove)
	mux.HandleFunc("GET /services", s.list)
	mux.HandleFunc("PUT /remote", s.setRemote)
	mux.HandleFunc("GET /remote", s.listRemote)
	return mux
}

// setRemote replaces the remote routes: host to the other nodes' Torii
// addresses that serve it.
func (s *server) setRemote(w http.ResponseWriter, r *http.Request) {
	var routes map[string][]string
	if err := json.NewDecoder(r.Body).Decode(&routes); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid routes: %v", err)
		return
	}
	if err := s.lock(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "gave up waiting for another change: %v", err)
		return
	}
	defer s.unlock()
	s.remote.Set(routes)
	if err := state.SaveRemote(s.remotePath, s.remote.Routes()); err != nil {
		writeErr(w, http.StatusInternalServerError, "routes set but not persisted: %v", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) listRemote(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.remote.Routes())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, format string, args ...any) {
	writeJSON(w, code, map[string]string{"error": fmt.Sprintf(format, args...)})
}

func parseDuration(label, v string) (time.Duration, error) {
	if v == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %v", label, v, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("invalid %s %q: must not be negative", label, v)
	}
	return d, nil
}

func (s *server) deploy(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !nameRE.MatchString(name) {
		writeErr(w, http.StatusBadRequest, "invalid service name %q", name)
		return
	}
	var req DeployRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body: %v", err)
		return
	}
	if req.Target == "" {
		writeErr(w, http.StatusBadRequest, "target is required")
		return
	}
	if len(req.Hosts) == 0 {
		writeErr(w, http.StatusBadRequest, "at least one host is required")
		return
	}
	ht, err := parseDuration("health_timeout", req.HealthTimeout)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "%v", err)
		return
	}
	dt, err := parseDuration("drain_timeout", req.DrainTimeout)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "%v", err)
		return
	}
	path := req.HealthPath
	if path != "" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	svc := router.Service{
		Name: name, Target: req.Target, Hosts: req.Hosts, TLS: req.TLS,
		LogRequestHeaders: req.LogRequestHeaders,
	}
	opts := router.DeployOptions{HealthPath: path, HealthTimeout: ht, DrainTimeout: dt}

	// A caller that gives up while queued (its context ends) must not have
	// its target switched in later: it may already be removing the container.
	if err := s.lock(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "gave up waiting for another change: %v", err)
		return
	}
	drain, saveErr, err := s.promote(r.Context(), svc, opts)
	if err != nil {
		writeErr(w, http.StatusUnprocessableEntity, "%v", err)
		return
	}

	// Drain outside the lock, as remove does, so a slow drain does not block
	// other services' deploys; answering only afterwards means a caller who
	// stops the old container next drops nothing.
	drain()

	if saveErr != nil {
		writeErr(w, http.StatusInternalServerError, "service is live but not persisted: %v", saveErr)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *server) remove(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !nameRE.MatchString(name) {
		writeErr(w, http.StatusBadRequest, "invalid service name %q", name)
		return
	}
	if err := s.lock(r.Context()); err != nil {
		writeErr(w, http.StatusServiceUnavailable, "gave up waiting for another change: %v", err)
		return
	}
	old, ok := s.table.Remove(name)
	if !ok {
		s.unlock()
		writeErr(w, http.StatusNotFound, "no service %q", name)
		return
	}
	saveErr := s.save()
	s.unlock()

	// Drain outside the lock so a slow drain does not block other changes;
	// answering only afterwards means a caller who stops the container next
	// drops nothing.
	dctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	_ = old.Drain(dctx)

	if saveErr != nil {
		writeErr(w, http.StatusInternalServerError, "service removed but not persisted: %v", saveErr)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) list(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.table.Services())
}

func (s *server) save() error {
	return state.Save(s.statePath, s.table.Services())
}
