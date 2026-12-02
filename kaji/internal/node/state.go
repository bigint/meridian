package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// state is what a node remembers between passes and restarts, in
// state.json. It holds no secrets.
type state struct {
	ETag  string               `json:"etag"`
	Units map[string]unitState `json:"units"` // by key
	// Unsent is each unit's newest status Meridian has not accepted yet, by
	// key; it is sent again until it is.
	Unsent map[string]nodeapi.UnitReport `json:"unsent,omitempty"`
}

// unitState is the last apply of one unit.
type unitState struct {
	Project     int64     `json:"project"`
	App         string    `json:"app"`
	Destination string    `json:"destination"`
	Fingerprint string    `json:"fingerprint"`
	Status      string    `json:"status"`
	FailedAt    time.Time `json:"failed_at,omitzero"`
	// Connector and Accessories let a connector unit be removed after it
	// has left the desired state: the accessories it ran on this host.
	Connector   bool     `json:"connector,omitempty"`
	Accessories []string `json:"accessories,omitempty"`
}

// loadState reads path; a missing file is an empty state.
func loadState(path string) (state, error) {
	st := state{Units: map[string]unitState{}, Unsent: map[string]nodeapi.UnitReport{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, fmt.Errorf("read state: %w", err)
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("read state %s: %w", path, err)
	}
	if st.Units == nil {
		st.Units = map[string]unitState{}
	}
	if st.Unsent == nil {
		st.Unsent = map[string]nodeapi.UnitReport{}
	}
	return st, nil
}

// saveState writes st to path atomically: a temp file in the same directory,
// synced, then renamed over path.
func saveState(path string, st state) (err error) {
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".state-*.json")
	if err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("save state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return nil
}
