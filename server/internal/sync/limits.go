package sync

import (
	"fmt"
	"maps"
	"unicode"
	"unicode/utf8"

	"github.com/bigint/meridian/server/internal/kamalconfig"
	"github.com/bigint/meridian/server/internal/store"
)

// What one parse may describe. A config is the repository's to write, and ERB
// can make a list of any length: a hundred thousand hosts would hold SQLite's
// one write lock for minutes, and sign-in and every save with it.
const (
	maxRoles          = 100
	maxAccessories    = 100
	maxHostsPerConfig = 1000  // its roles' hosts and its accessories'
	maxHostsPerSync   = 10000 // of every config of the project
	maxHostnames      = 1000  // the proxy's hostnames, of one config
	maxSecrets        = 1000  // the secret names one config reads, its accessories' included
	maxName           = 253   // bytes of a host or a role name: a DNS name's most
)

// refusedClass is the class of a config error Meridian, not Kamal, found.
const refusedClass = "Meridian::ConfigError"

// checkResults refuses, as that config's error, a parsed config too big to
// record or naming a server Rails could not save. A config refused keeps its
// app, as one that fails to parse does. It caps the text of every other result
// as it is stored. It runs after the parse and before anything is written.
func checkResults(entries []kamalconfig.Entry, results []kamalconfig.Result) {
	hosts := 0
	for i := range results {
		r := &results[i]
		if r.Error != nil {
			continue
		}
		n, problem := checkResult(*r)
		if problem == "" && hosts+n > maxHostsPerSync {
			problem = fmt.Sprintf("more than %d hosts across the project's configs", maxHostsPerSync)
		}
		if problem != "" {
			file := entries[i].Path
			*r = kamalconfig.Result{
				Path: entries[i].Path, Destination: entries[i].Destination,
				Error: &store.ConfigError{Class: refusedClass, Message: problem, File: &file},
			}
			continue
		}
		hosts += n
		capResult(r)
	}
}

// checkResult is how many hosts the config lists, and what is wrong with it,
// if anything, in Kamal's manner: the key, then the problem.
func checkResult(r kamalconfig.Result) (int, string) {
	if len(r.Roles) > maxRoles {
		return 0, fmt.Sprintf("servers: more than %d roles", maxRoles)
	}
	if len(r.Accessories) > maxAccessories {
		return 0, fmt.Sprintf("accessories: more than %d accessories", maxAccessories)
	}
	hosts, secrets := 0, len(r.Secrets)
	for _, role := range r.Roles {
		hosts += len(role.Hosts)
	}
	for _, a := range r.Accessories {
		hosts += len(a.Hosts)
		secrets += len(a.Secrets)
	}
	switch {
	case hosts > maxHostsPerConfig:
		return 0, fmt.Sprintf("servers: more than %d hosts", maxHostsPerConfig)
	case len(r.Hostnames) > maxHostnames:
		return 0, fmt.Sprintf("proxy: more than %d hostnames", maxHostnames)
	case secrets > maxSecrets:
		return 0, fmt.Sprintf("env: more than %d secrets", maxSecrets)
	}

	if problem := nameProblem(r.Service, 0); problem != "" {
		return 0, "service: " + problem
	}
	for _, role := range r.Roles {
		if problem := nameProblem(role.Name, maxName); problem != "" {
			return 0, "servers: a role name " + problem
		}
		for _, host := range role.Hosts {
			if problem := nameProblem(host, maxName); problem != "" {
				return 0, "servers/" + role.Name + "/hosts: a host " + problem
			}
		}
	}
	for _, a := range r.Accessories {
		for _, host := range a.Hosts {
			if problem := nameProblem(host, maxName); problem != "" {
				return 0, "accessories/" + capText(a.Name) + "/hosts: a host " + problem
			}
		}
	}
	return hosts, ""
}

// nameProblem is what keeps name from naming a server, a role or a service,
// or "": blank as Ruby's strip sees it, longer than most bytes (when most is
// not 0; a service is capped instead), or holding whitespace, a control
// character or bytes that are not UTF-8.
func nameProblem(name string, most int) string {
	switch {
	case rubyStrip(name) == "":
		return "is blank"
	case most > 0 && len(name) > most:
		return fmt.Sprintf("is longer than %d bytes", most)
	case !utf8.ValidString(name):
		return "is not valid UTF-8"
	}
	for _, c := range name {
		if unicode.IsSpace(c) || unicode.IsControl(c) {
			return "has whitespace or a control character in it"
		}
	}
	return ""
}

// capResult caps the text of a config that passed checkResult as it is
// stored. Hosts and role names are already within maxName.
func capResult(r *kamalconfig.Result) {
	r.Service = capText(r.Service)
	r.Image = capText(r.Image)
	r.Hostnames = capAll(r.Hostnames)
	r.Secrets = capAll(r.Secrets)
	if r.Labels != nil {
		labels := maps.Clone(r.Labels)
		for k, v := range labels {
			labels[k] = capText(v)
		}
		r.Labels = labels
	}
	if r.Accessories != nil {
		accessories := make(store.Accessories, len(r.Accessories))
		for i, a := range r.Accessories {
			a.Name, a.Service, a.Image = capText(a.Name), capText(a.Service), capText(a.Image)
			a.Secrets = capAll(a.Secrets)
			accessories[i] = a
		}
		r.Accessories = accessories
	}
}

// capAll is every item of list through capText, in a new list.
func capAll[S ~[]string](list S) S {
	if list == nil {
		return nil
	}
	out := make(S, len(list))
	for i, s := range list {
		out[i] = capText(s)
	}
	return out
}
