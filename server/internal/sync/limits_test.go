package sync

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/kamalconfig"
	"github.com/bigint/meridian/server/internal/store"
)

// inflatingParser is a parser whose answer for one config lists as many
// hosts as asked.
type inflatingParser struct {
	Parser
	path  string
	hosts int
}

func (p inflatingParser) Parse(ctx context.Context, files map[string]string, entries []kamalconfig.Entry) ([]kamalconfig.Result, error) {
	results, err := p.Parser.Parse(ctx, files, entries)
	for i := range results {
		if entries[i].Path == p.path && results[i].Error == nil {
			hosts := make([]string, p.hosts)
			for h := range hosts {
				hosts[h] = fmt.Sprintf("web-%d.example.com", h)
			}
			results[i].Roles = store.Roles{{Name: "web", Hosts: hosts}}
		}
	}
	return results, err
}

// configError is the project's config error naming file, failing the test
// when there is none.
func (w *world) configError(file string) store.ConfigError {
	w.t.Helper()
	for _, e := range w.project().ConfigErrors {
		if e.File != nil && *e.File == file {
			return e
		}
	}
	w.t.Fatalf("no config error names %s: %+v", file, w.project().ConfigErrors)
	return store.ConfigError{}
}

func TestAConfigListingTooManyHostsIsRefusedAndKeepsItsApp(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	before := w.app("web", "production")
	servers := w.count(`SELECT count(*) FROM servers`)

	w.syncer.Parser = inflatingParser{Parser: w.parser, path: "deploy/web.yml", hosts: 50000}
	start := time.Now()
	if !w.sync(true) {
		t.Fatal("Sync = false, want true")
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("the sync took %s", took)
	}

	if e := w.configError("deploy/web.yml"); e.Message != "servers: more than 1000 hosts" || e.Class != refusedClass {
		t.Errorf("config error = %+v", e)
	}
	if after := w.app("web", "production"); !reflect.DeepEqual(after, before) {
		t.Errorf("web · production changed:\n%+v\nwas\n%+v", after, before)
	}
	if n := w.count(`SELECT count(*) FROM servers`); n != servers {
		t.Errorf("%d servers, want the %d there were", n, servers)
	}
	if !w.hasApp("api") || !w.hasApp("blog") {
		t.Error("the configs that passed were not recorded")
	}
}

// Kamal takes "" for a host: ERB reading an environment variable the parser
// doesn't have makes one. Rails can't save a server named "".
func TestABlankHostIsAConfigError(t *testing.T) {
	w := newWorld(t)
	w.sync(false)
	before := w.app("blog", "")

	blank := strings.Replace(w.fixture["deploy/blog.yml"], `<%= "web-1.example.com" %>`, `"<%= ENV['WEB_HOST'] %>"`, 1)
	w.setRepo(map[string]*string{"deploy/blog.yml": &blank}, sha("1"), nil)
	w.sync(false)

	if e := w.configError("deploy/blog.yml"); e.Message != "servers/web/hosts: a host is blank" {
		t.Errorf("config error = %+v", e)
	}
	if n := w.count(`SELECT count(*) FROM servers WHERE trim(name) = '' OR trim(hostname) = ''`); n != 0 {
		t.Errorf("%d blank servers", n)
	}
	if after := w.app("blog", ""); !reflect.DeepEqual(after, before) {
		t.Errorf("blog changed:\n%+v\nwas\n%+v", after, before)
	}
}

func TestCheckResult(t *testing.T) {
	hosts := func(n int) []string {
		list := make([]string, n)
		for i := range list {
			list[i] = fmt.Sprintf("web-%d.example.com", i)
		}
		return list
	}
	good := func() kamalconfig.Result {
		return kamalconfig.Result{
			Service: "web",
			Roles:   store.Roles{{Name: "web", Hosts: []string{"web-1.example.com", "192.0.2.1"}}},
			Accessories: store.Accessories{
				{Name: "db", Hosts: []string{"db-1.example.com"}, Secrets: []string{"DB_PASSWORD"}},
			},
		}
	}
	if n, problem := checkResult(good()); n != 3 || problem != "" {
		t.Fatalf("a good config = %d, %q; want 3 hosts and no problem", n, problem)
	}

	for _, c := range []struct {
		name    string
		change  func(*kamalconfig.Result)
		problem string
	}{
		{"a blank host", func(r *kamalconfig.Result) { r.Roles[0].Hosts[0] = "" }, "servers/web/hosts: a host is blank"},
		{"a host of spaces", func(r *kamalconfig.Result) { r.Roles[0].Hosts[0] = " \t" }, "servers/web/hosts: a host is blank"},
		{"a host with a space", func(r *kamalconfig.Result) { r.Roles[0].Hosts[0] = "web 1" }, "servers/web/hosts: a host has whitespace or a control character in it"},
		{"a host with a newline", func(r *kamalconfig.Result) { r.Roles[0].Hosts[0] = "web-1\n" }, "servers/web/hosts: a host has whitespace or a control character in it"},
		{"a host with a control character", func(r *kamalconfig.Result) { r.Roles[0].Hosts[0] = "web\x01" }, "servers/web/hosts: a host has whitespace or a control character in it"},
		{"a host with a no-break space", func(r *kamalconfig.Result) { r.Roles[0].Hosts[0] = "web 1" }, "servers/web/hosts: a host has whitespace or a control character in it"},
		{"a host not UTF-8", func(r *kamalconfig.Result) { r.Roles[0].Hosts[0] = "web\xff" }, "servers/web/hosts: a host is not valid UTF-8"},
		{"a long host", func(r *kamalconfig.Result) { r.Roles[0].Hosts[0] = strings.Repeat("a", 254) }, "servers/web/hosts: a host is longer than 253 bytes"},
		{"a blank role name", func(r *kamalconfig.Result) { r.Roles[0].Name = "" }, "servers: a role name is blank"},
		{"a role name with a space", func(r *kamalconfig.Result) { r.Roles[0].Name = "web job" }, "servers: a role name has whitespace or a control character in it"},
		{"a long role name", func(r *kamalconfig.Result) { r.Roles[0].Name = strings.Repeat("a", 254) }, "servers: a role name is longer than 253 bytes"},
		{"a blank service", func(r *kamalconfig.Result) { r.Service = " " }, "service: is blank"},
		{"a service with a space", func(r *kamalconfig.Result) { r.Service = "my web" }, "service: has whitespace or a control character in it"},
		{"a blank accessory host", func(r *kamalconfig.Result) { r.Accessories[0].Hosts[0] = "" }, "accessories/db/hosts: a host is blank"},
		{"too many roles", func(r *kamalconfig.Result) {
			r.Roles = make(store.Roles, 101)
			for i := range r.Roles {
				r.Roles[i] = store.Role{Name: fmt.Sprintf("r%d", i)}
			}
		}, "servers: more than 100 roles"},
		{"too many accessories", func(r *kamalconfig.Result) { r.Accessories = make(store.Accessories, 101) }, "accessories: more than 100 accessories"},
		{"too many hosts", func(r *kamalconfig.Result) { r.Roles[0].Hosts = hosts(1000) }, "servers: more than 1000 hosts"},
		{"too many hostnames", func(r *kamalconfig.Result) { r.Hostnames = hosts(1001) }, "proxy: more than 1000 hostnames"},
		{"too many secrets", func(r *kamalconfig.Result) { r.Secrets = hosts(1000) }, "env: more than 1000 secrets"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := good()
			c.change(&r)
			if _, problem := checkResult(r); problem != c.problem {
				t.Errorf("problem = %q, want %q", problem, c.problem)
			}
		})
	}
}

func TestCheckResultsCountsHostsAcrossTheSync(t *testing.T) {
	var entries []kamalconfig.Entry
	var results []kamalconfig.Result
	for i := range 11 {
		path := fmt.Sprintf("deploy/app-%02d.yml", i)
		hosts := make([]string, 1000)
		for h := range hosts {
			hosts[h] = fmt.Sprintf("web-%d.example.com", h)
		}
		entries = append(entries, kamalconfig.Entry{Path: path})
		results = append(results, kamalconfig.Result{Path: path, Service: "app", Roles: store.Roles{{Name: "web", Hosts: hosts}}})
	}
	checkResults(entries, results)
	for i, r := range results[:10] {
		if r.Error != nil {
			t.Errorf("config %d refused: %s", i, r.Error.Message)
		}
	}
	last := results[10]
	if last.Error == nil || last.Error.Message != "more than 10000 hosts across the project's configs" ||
		last.Error.File == nil || *last.Error.File != "deploy/app-10.yml" || len(last.Roles) != 0 {
		t.Errorf("the eleventh config = %+v", last)
	}
}

func TestCheckResultsCapsStoredText(t *testing.T) {
	long := strings.Repeat("é", 400) // 800 bytes
	entries := []kamalconfig.Entry{{Path: "deploy/web.yml"}}
	results := []kamalconfig.Result{{
		Service: "web" + long, Image: long, Hostnames: store.Strings{long}, Secrets: store.Strings{long},
		Labels:      map[string]string{"meridian.source": long},
		Roles:       store.Roles{{Name: "web", Hosts: []string{"web-1.example.com"}}},
		Accessories: store.Accessories{{Name: long, Service: long, Image: long, Secrets: []string{long}}},
	}}
	checkResults(entries, results)
	r := results[0]
	if r.Error != nil {
		t.Fatalf("refused: %s", r.Error.Message)
	}
	a := r.Accessories[0]
	for what, text := range map[string]string{
		"service": r.Service, "image": r.Image, "hostname": r.Hostnames[0], "secret": r.Secrets[0], "label": r.Labels["meridian.source"],
		"accessory name": a.Name, "accessory service": a.Service, "accessory image": a.Image, "accessory secret": a.Secrets[0],
	} {
		if len(text) == 0 || len(text) > maxText {
			t.Errorf("%s is %d bytes", what, len(text))
		}
	}
}
