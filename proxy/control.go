// The control socket: meridian-node deploys, removes and lists services and sets the peering
// here. Changes are serialized and saved before answering; health checks block only the same
// service.

package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/bigint/meridian/proto"
)

// errWaitPassed refuses a deploy whose wait ran out before its target could be switched to.
var errWaitPassed = errors.New("not switched: the wait passed")

type ControlState struct {
	Table  *Table
	Remote *Remote
	Peers  *KnownPeers
	Hop    *Hop
	Side   *Side
	Zone   *Zone
	Certs  *CertStore
	Health *HealthClient
	// Never held across a health check or a drain.
	Changes *ContextLock
	// Keeps each service's deploys and removes in order, health checks included.
	Services *ServiceLocks
	Instance string
}

// ContextLock is a mutex whose Lock gives up when its context ends.
type ContextLock struct {
	held chan struct{}
}

func newContextLock() *ContextLock {
	return &ContextLock{held: make(chan struct{}, 1)}
}

func (l *ContextLock) Lock(ctx context.Context) error {
	select {
	case l.held <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *ContextLock) Unlock() {
	<-l.held
}

// saveAndUnlock saves the table and lets the changes lock go; it runs to the end even if the
// request goes away, so two writes of the state never overlap.
func (s *ControlState) saveAndUnlock() error {
	defer s.Changes.Unlock()
	return saveServices(s.Table.Services())
}

// ServiceLocks is FIFO; a lock is dropped from the map once nobody holds or waits for it.
type ServiceLocks struct {
	mu    sync.Mutex
	locks map[string]*serviceLock
}

type serviceLock struct {
	lock *ContextLock
	// Holders and waiters.
	users int
}

func newServiceLocks() *ServiceLocks {
	return &ServiceLocks{locks: map[string]*serviceLock{}}
}

// Lock is the unlock function, once the service's lock is held.
func (l *ServiceLocks) Lock(ctx context.Context, name string) (func(), error) {
	l.mu.Lock()
	entry, ok := l.locks[name]
	if !ok {
		entry = &serviceLock{lock: newContextLock()}
		l.locks[name] = entry
	}
	entry.users++
	l.mu.Unlock()

	if err := entry.lock.Lock(ctx); err != nil {
		l.leave(name, entry, false)
		return nil, err
	}
	return func() { l.leave(name, entry, true) }, nil
}

func (l *ServiceLocks) leave(name string, entry *serviceLock, held bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if held {
		entry.lock.Unlock()
	}
	entry.users--
	if entry.users == 0 {
		delete(l.locks, name)
	}
}

func (s *ControlState) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /services", s.handleList)
	mux.HandleFunc("PUT /services/{name}", s.handleDeploy)
	mux.HandleFunc("DELETE /services/{name}", s.handleRemove)
	mux.HandleFunc("PUT /peering", s.handleSetPeering)
	mux.HandleFunc("GET /instance", s.handleInstance)
	mux.HandleFunc("GET /certificates", s.handleCertificates)
	mux.HandleFunc("PUT /certificates/{name}", s.handlePutCertificate)
	mux.HandleFunc("DELETE /certificates/{name}", s.handleDropCertificate)
	return mux
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, proto.ErrorBody{Error: message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	body, err := json.Marshal(value)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// readJSON decodes the request body into value; when it can't, it answers the refusal and is
// false.
func readJSON(w http.ResponseWriter, r *http.Request, value any) bool {
	if err := json.UnmarshalRead(r.Body, value); err != nil {
		writeError(w, http.StatusBadRequest, "read request body: "+err.Error())
		return false
	}
	return true
}

// drain waits for old's requests to finish; stopping the old container is the caller's job
// either way.
func drain(ctx context.Context, service string, old *Target) {
	if err := old.Drain(ctx); err != nil {
		slog.Warn("drain timed out; old target still has requests in flight",
			"service", service,
			"old_target", old.Addr,
			"timeout", proto.DrainTimeout.String(),
			"error", err,
		)
	}
}

func (s *ControlState) handleDeploy(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req proto.DeployRequest
	if !readJSON(w, r, &req) {
		return
	}
	probe, err := healthProbe(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	service := proto.Service{Name: name, Target: req.Target, Hosts: req.Hosts}

	unlockService, err := s.waitReady(r.Context(), name, probe, time.Duration(req.HealthTimeoutMs)*time.Millisecond, time.Duration(req.WaitMs)*time.Millisecond)
	if err != nil {
		status := http.StatusGatewayTimeout
		if _, ok := errors.AsType[*HealthError](err); ok {
			status = http.StatusUnprocessableEntity
		}
		writeError(w, status, err.Error())
		return
	}

	old := s.Table.Swap(service)
	saved := s.saveAndUnlock()
	unlockService()

	// Drain outside the lock, and before answering so a stop right after drops nothing.
	if old != nil {
		drain(r.Context(), name, old)
	}
	if saved != nil {
		writeError(w, http.StatusInternalServerError, "service is live but not persisted: "+saved.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// healthProbe: no path checks only a connect; a path is asked by the first host, as a visitor
// would.
func healthProbe(req proto.DeployRequest) (Probe, error) {
	if req.HealthPath == nil {
		return Probe{Addr: req.Target}, nil
	}
	address := "http://" + req.Target + *req.HealthPath
	parsed, err := url.Parse(address)
	if err == nil && parsed.Host != req.Target {
		err = fmt.Errorf("invalid authority %q", req.Target)
	}
	if err != nil {
		return Probe{}, fmt.Errorf("invalid health URL %s: %w", strconv.Quote(address), err)
	}
	host := ""
	for _, candidate := range req.Hosts {
		if normalized := normalizeHost(candidate); normalized != "" {
			host = normalized
			break
		}
	}
	return Probe{URL: address, Host: host}, nil
}

// waitReady bounds the queue and health check together; once past, the caller discards this
// container. It is the service's unlock function with the changes lock held, or a *HealthError
// or errWaitPassed.
func (s *ControlState) waitReady(ctx context.Context, name string, probe Probe, healthTimeout, wait time.Duration) (func(), error) {
	deadline := time.Now().Add(wait)
	bounded, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	unlockService, err := s.Services.Lock(bounded, name)
	if err != nil {
		return nil, errWaitPassed
	}
	err = waitHealthy(bounded, s.Health, probe, healthTimeout)
	if unhealthy, ok := errors.AsType[*HealthError](err); ok {
		unlockService()
		return nil, unhealthy
	}
	if err == nil {
		err = s.Changes.Lock(bounded)
	}
	if err != nil {
		unlockService()
		return nil, errWaitPassed
	}
	// The deadline may pass between the last health check and here.
	if !time.Now().Before(deadline) {
		s.Changes.Unlock()
		unlockService()
		return nil, errWaitPassed
	}
	return unlockService, nil
}

func (s *ControlState) handleRemove(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	unlockService, err := s.Services.Lock(r.Context(), name)
	if err != nil {
		return
	}
	if err := s.Changes.Lock(r.Context()); err != nil {
		unlockService()
		return
	}
	old := s.Table.Remove(name)
	if old == nil {
		s.Changes.Unlock()
		unlockService()
		writeError(w, http.StatusNotFound, fmt.Sprintf("no service %q", name))
		return
	}
	saved := s.saveAndUnlock()
	unlockService()

	drain(r.Context(), name, old)
	if saved != nil {
		writeError(w, http.StatusInternalServerError, "service removed but not persisted: "+saved.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *ControlState) handleList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Table.Services())
}

func (s *ControlState) handleInstance(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Instance)
}

func (s *ControlState) handleSetPeering(w http.ResponseWriter, r *http.Request) {
	var body proto.Peering
	if !readJSON(w, r, &body) {
		return
	}
	if err := s.Changes.Lock(r.Context()); err != nil {
		return
	}
	s.Remote.Set(body.Routes)
	s.Peers.Set(body.Peers)
	s.Hop.Set(body.Region, body.Name)
	s.Side.Set(body)
	s.Zone.Set(body)
	saved := savePeering(body)
	s.Changes.Unlock()
	if saved != nil {
		writeError(w, http.StatusInternalServerError, "peering set but not persisted: "+saved.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *ControlState) handleCertificates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.Certs.Refs())
}

func (s *ControlState) handlePutCertificate(w http.ResponseWriter, r *http.Request) {
	var body proto.Certificate
	if !readJSON(w, r, &body) {
		return
	}
	if body.Name != r.PathValue("name") {
		writeError(w, http.StatusBadRequest, "the certificate's name isn't the path's")
		return
	}
	if err := s.Certs.Put(body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *ControlState) handleDropCertificate(w http.ResponseWriter, r *http.Request) {
	if err := s.Certs.Drop(r.PathValue("name")); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
