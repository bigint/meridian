// Package state persists Torii's routing table across restarts.
package state

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/bigint/meridian/torii/internal/router"
)

// Save writes s to path atomically: it writes path+".tmp", fsyncs it, renames
// it over path and fsyncs the directory. The parent directory is created
// (mode 0700) if missing.
func Save(path string, s []router.Service) error {
	if s == nil {
		s = []router.Service{}
	}
	return save(path, s)
}

// SaveRemote writes the remote routes to path, as Save writes services.
func SaveRemote(path string, routes map[string][]string) error {
	if routes == nil {
		routes = map[string][]string{}
	}
	return save(path, routes)
}

// LoadRemote reads the remote routes saved at path. A missing file is none.
func LoadRemote(path string) (map[string][]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string][]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var routes map[string][]string
	if err := json.Unmarshal(data, &routes); err != nil {
		return nil, err
	}
	return routes, nil
}

func save(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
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
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// Load reads the services saved at path. A missing file is an empty state.
func Load(path string) ([]router.Service, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return []router.Service{}, nil
	}
	if err != nil {
		return nil, err
	}
	var s []router.Service
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, err
	}
	if s == nil {
		s = []router.Service{}
	}
	return s, nil
}
