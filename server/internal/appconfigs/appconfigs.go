// Package appconfigs reads the Kaji configs of an infra repository, in
// process, and maps them to what Meridian stores about an app.
package appconfigs

import (
	"context"
	"errors"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/store"
)

// ErrorClass is the class of a config error that appconfig reported.
const ErrorClass = "appconfig.Error"

// Entry is one config to parse: a base config and its destination.
type Entry struct {
	Path        string  `json:"path"`
	Destination *string `json:"destination"` // nil: no destination
}

// Result is what was read from one Entry.
type Result struct {
	Path        string             `json:"path"`
	Destination *string            `json:"destination"`
	Service     string             `json:"service"`
	Image       string             `json:"image"`
	Roles       store.Roles        `json:"roles"`
	Accessories store.Accessories  `json:"accessories"`
	Hostnames   store.Strings      `json:"hostnames"`
	Secrets     store.Strings      `json:"secrets"`
	Labels      map[string]string  `json:"labels"`
	Error       *store.ConfigError `json:"error"` // set when this one config did not parse
}

// Parser parses Kaji configs with appconfig.
type Parser struct{}

// Parse reads each entry from files, in order. The only error it returns is
// the context's; a config's own problem is that result's Error.
func (Parser) Parse(ctx context.Context, files map[string]string, entries []Entry) ([]Result, error) {
	results := make([]Result, 0, len(entries))
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dest := ""
		if e.Destination != nil {
			dest = *e.Destination
		}
		r := Result{Path: e.Path, Destination: e.Destination}
		cfg, err := appconfig.Load(files, e.Path, dest)
		if err != nil {
			r.Error = configError(err)
		} else {
			fill(&r, cfg)
		}
		results = append(results, r)
	}
	return results, nil
}

func fill(r *Result, cfg *appconfig.Config) {
	r.Service = cfg.App
	r.Image = cfg.Image
	r.Hostnames = cfg.Hostnames()
	r.Secrets = cfg.Secrets()
	r.Labels = cfg.Labels
	for _, role := range cfg.Roles {
		r.Roles = append(r.Roles, store.Role{Name: role.Name, Hosts: role.Hosts, Proxy: role.HTTP != nil})
	}
	for _, a := range cfg.Accessories {
		var secrets []string
		for _, entry := range a.Env.Secret {
			_, source := appconfig.SecretRef(entry)
			secrets = append(secrets, source)
		}
		r.Accessories = append(r.Accessories, store.Accessory{
			Name: a.Name, Service: cfg.App + "-" + a.Name, Image: a.Image, Hosts: a.Hosts, Secrets: secrets,
		})
	}
}

func configError(err error) *store.ConfigError {
	var ce *appconfig.Error
	if !errors.As(err, &ce) {
		return &store.ConfigError{Class: ErrorClass, Message: err.Error()}
	}
	out := &store.ConfigError{Class: ErrorClass, Message: ce.Message}
	if ce.File != "" {
		out.File = &ce.File
	}
	if ce.Line != 0 {
		out.Line = &ce.Line
	}
	return out
}
