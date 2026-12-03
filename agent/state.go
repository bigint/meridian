package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	stateFile      = "ship.json"
	stateSaveEvery = 2 * time.Second
	maxStateFile   = 16 << 20
)

// stateDoc is ship.json: per followed container, the timestamp of the last
// log line Meridian accepted, so a restart resumes with Docker's since.
type stateDoc struct {
	Containers map[string]string `json:"containers"` // id -> RFC 3339 with nanoseconds
}

// state is the shipped positions, kept in memory and saved to
// <MERIDIAN_STATE_DIR>/ship.json atomically (a temp file, then a rename), at
// most every stateSaveEvery. A state dir that cannot be written costs a
// warning: positions are then only kept until the agent restarts.
type state struct {
	path string
	log  *slog.Logger
	now  func() time.Time

	// writeMu is held from building a document to its rename, so two
	// flushes never overlap and an older document never lands last.
	writeMu sync.Mutex

	mu      sync.Mutex
	pos     map[string]time.Time
	dirty   bool
	savedAt time.Time
	warned  bool // a failed save has been logged; the next success is too
}

// loadState reads dir/ship.json. A missing or unreadable file is an empty
// state: followers then start where a new container would.
func loadState(dir string, log *slog.Logger) *state {
	s := &state{path: filepath.Join(dir, stateFile), log: log, now: time.Now, pos: map[string]time.Time{}}
	removeTemps(dir)
	data, err := readLimited(s.path, maxStateFile)
	if errors.Is(err, fs.ErrNotExist) {
		return s
	}
	if err != nil {
		log.Warn("cannot read the shipped positions; starting without them", "path", s.path, "error", err)
		return s
	}
	var doc stateDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		log.Warn("shipped positions are not valid JSON; starting without them", "path", s.path, "error", err)
		return s
	}
	for id, raw := range doc.Containers {
		if ts, err := time.Parse(time.RFC3339Nano, raw); err == nil && validContainerID(id) {
			s.pos[id] = ts
		}
	}
	return s
}

// get is the last shipped timestamp of container id.
func (s *state) get(id string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ts, ok := s.pos[id]
	return ts, ok
}

// advance moves container id's position to ts, never backwards.
func (s *state) advance(id string, ts time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.pos[id]; ok && !ts.After(cur) {
		return
	}
	s.pos[id] = ts
	s.dirty = true
}

// forget drops the positions of containers that are gone for good.
func (s *state) forget(ids ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if _, ok := s.pos[id]; ok {
			delete(s.pos, id)
			s.dirty = true
		}
	}
}

// containers is every container id with a saved position.
func (s *state) containers() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.pos))
	for id := range s.pos {
		out = append(out, id)
	}
	return out
}

// save writes the file when something changed and the last save is at least
// stateSaveEvery ago; otherwise run writes it once that time has passed.
func (s *state) save() {
	s.mu.Lock()
	if !s.dirty || s.now().Sub(s.savedAt) < stateSaveEvery {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	s.flush()
}

// flush writes the file now if anything changed.
func (s *state) flush() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.mu.Lock()
	if !s.dirty {
		s.mu.Unlock()
		return
	}
	doc := stateDoc{Containers: make(map[string]string, len(s.pos))}
	for id, ts := range s.pos {
		doc.Containers[id] = ts.UTC().Format(time.RFC3339Nano)
	}
	s.dirty = false
	s.savedAt = s.now()
	s.mu.Unlock()

	err := writeAtomic(s.path, doc)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.dirty = true // try again at the next save
		if !s.warned {
			s.log.Warn("cannot save the shipped positions; a restart will re-read logs from where they were last saved", "path", s.path, "error", err)
			s.warned = true
		}
		return
	}
	if s.warned {
		s.log.Info("shipped positions saved again", "path", s.path)
		s.warned = false
	}
}

// run saves pending changes every stateSaveEvery until ctx ends. The last
// flush is the caller's, once nothing can advance a position any more.
func (s *state) run(ctx context.Context) {
	defer recoverPanic(s.log, "state")
	t := time.NewTicker(stateSaveEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.save()
		}
	}
}

// writeAtomic writes v as JSON to a temp file beside path and renames it over
// path, so a crash leaves either the old file or the new one.
func writeAtomic(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	// The rename lives in the directory: sync it too, or a power cut can
	// undo it. Best effort: not every filesystem lets a directory sync.
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// removeTemps deletes the temp files a crash mid-save left beside ship.json.
func removeTemps(dir string) {
	tmps, _ := filepath.Glob(filepath.Join(dir, "."+stateFile+".*"))
	for _, t := range tmps {
		os.Remove(t)
	}
}
