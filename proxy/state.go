package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/bigint/meridian/proto"
)

// The proxy's state, kept across restarts in its own volume.
const (
	servicesFile = "/var/lib/meridian-proxy/state.json"
	peeringFile  = "/var/lib/meridian-proxy/peering.json"
	// formerCertsDir is where v0.5 kept domains' certificates and keys.
	formerCertsDir = "/var/lib/meridian-proxy/certs"
)

func loadServices() ([]proto.Service, error) {
	var services []proto.Service
	if err := loadJSON(servicesFile, &services); err != nil {
		return nil, err
	}
	return services, nil
}

func saveServices(services []proto.Service) error {
	return saveJSON(servicesFile, services)
}

func loadPeering() (proto.Peering, error) {
	var peering proto.Peering
	if err := loadJSON(peeringFile, &peering); err != nil {
		return proto.Peering{}, err
	}
	return peering, nil
}

func savePeering(peering proto.Peering) error {
	return saveJSON(peeringFile, peering)
}

// loadJSON leaves value as it is when the file doesn't exist.
func loadJSON(path string, value any) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

func saveJSON(path string, value any) error {
	data, err := json.Marshal(value, jsontext.WithIndent("  "))
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	if err := proto.WriteAtomic(path, data); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}
