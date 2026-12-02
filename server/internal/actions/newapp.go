package actions

import (
	"context"
	"errors"
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/bigint/meridian/server/internal/appconfigs"
	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/templates"
	"github.com/bigint/meridian/server/internal/tunnels"
)

// Kinds are the kinds of app "New app" writes, with their ports and words.
var (
	Kinds = []string{"image", "static", "node", "rails", "other"}
	// Ports are the kinds' ports. An image has none: the form asks (0).
	Ports        = map[string]int{"image": 0, "static": 80, "node": 3000, "rails": 80, "other": 3000}
	Descriptions = map[string]string{"image": "a ready-made image", "static": "a static site served by nginx", "node": "a Next.js app (standalone output)", "rails": "a Rails app", "other": "a container"}
)

// Behind a Cloudflare Tunnel, Torii sees cloudflared, not the visitor. These
// headers put the visitor, their country and the Cloudflare location on each
// request line, which the app's Traffic page shows.
const tunnelHeaders = "      log_request_headers: [Cf-Connecting-Ip, Cf-Ipcountry, Cf-Ray]\n"

const railsEnv = "env:\n  secret: [SECRET_KEY_BASE]\n"

// Kaji's names: an app is lowercase letters, digits and dashes, at most 40
// characters; a destination may also hold underscores.
var (
	serviceFormat     = regexp.MustCompile(`\A[a-z0-9][a-z0-9-]{0,39}\z`)
	sourceFormat      = regexp.MustCompile(`\A[\w.-]+/[\w.-]+\z`)
	hostnameFormat    = regexp.MustCompile(`(?i)\A[a-z0-9.-]+\.[a-z]{2,}\z`)
	destinationFormat = regexp.MustCompile(`\A[a-z0-9][a-z0-9_-]{0,39}\z`)
	registryFormat    = regexp.MustCompile(`(?i)\A[a-z0-9][a-z0-9.-]*(:\d{1,5})?(/[a-z0-9._-]+)*\z`)
	// An image reference without a tag or digest: an optional registry host,
	// then the repository path. As Docker reads it, the first part is a host
	// only with a dot or a port, or as localhost; a host's case doesn't
	// matter, but a repository must be lower-case.
	imageFormat   = regexp.MustCompile(`\A(` + imageLabel + `((\.` + imageLabel + `)+(:\d{1,5})?|:\d{1,5})/|localhost/)?[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*\z`)
	selectorSplit = regexp.MustCompile(`[\s,]+`)
)

// imageLabel is one label of a registry host, in either case.
const imageLabel = `[a-zA-Z0-9]([a-zA-Z0-9-]*[a-zA-Z0-9])?`

// Parser reads configs as sync does: appconfigs.Parser.
type Parser interface {
	Parse(ctx context.Context, files map[string]string, entries []appconfigs.Entry) ([]appconfigs.Result, error)
}

// Draft is the form behind "New app": it renders a Kaji config from a
// template, checks it as sync would read it, and proposes it to the infra
// repository.
type Draft struct {
	ProjectID     int64
	Service       string
	SourceRepo    string
	Image         string // for the "image" kind: the reference without a tag, such as ghcr.io/acme/web
	Kind          string
	Hostname      string
	ServerIDs     []int64
	LabelSelector string
	Destination   string
	AppPort       string // "" for the kind's port
	Registry      string
	Version       string

	project *db.Project
	servers []db.Server
	world   *tunnels.World
	errors  map[string][]string
}

// Errors are the draft's problems by field; "base" is the form's own.
func (d *Draft) Errors() map[string][]string { return d.errors }

func (d *Draft) add(field, msg string) {
	if d.errors == nil {
		d.errors = map[string][]string{}
	}
	d.errors[field] = append(d.errors[field], msg)
}

func (d *Draft) Project() *db.Project { return d.project }
func (d *Draft) Servers() []db.Server { return d.servers }

func (d *Draft) port() int {
	if n, err := strconv.Atoi(strings.TrimSpace(d.AppPort)); err == nil {
		return n
	}
	if p, ok := Ports[d.Kind]; ok {
		return p
	}
	return 3000
}

// isImage is whether the app is a ready-made image: no source repository, no
// Dockerfile.
func (d *Draft) isImage() bool { return d.Kind == "image" }

// nodes is whether the project's Kaji nodes deploy it, with no CI.
func (d *Draft) nodes() bool { return d.project != nil && d.project.DeployMode == NodesMode }

// hasTag is Kaji's rule (appconfig's hasTag, which isn't exported): a colon
// before the last slash is a registry port, not a tag.
func hasTag(image string) bool {
	return strings.ContainsAny(image[strings.LastIndex(image, "/")+1:], ":@")
}

// imageRef is the image Kaji pulls: Kaji takes the registry from the image's
// own name (ghcr.io/acme/shop), never from registry.server.
func (d *Draft) imageRef() string {
	if d.isImage() {
		return strings.ToLower(d.Image)
	}
	return d.Registry + "/" + strings.ToLower(d.SourceRepo)
}

func (d *Draft) registryUsername() string {
	owner, _, _ := strings.Cut(d.SourceRepo, "/")
	return strings.ToLower(owner)
}

func (d *Draft) selectorTerms() [][]string {
	var out [][]string
	for _, t := range selectorSplit.Split(d.LabelSelector, -1) {
		if t != "" {
			out = append(out, strings.SplitN(t, "=", 2))
		}
	}
	return out
}

// ConfigPath is where the config goes.
func (d *Draft) ConfigPath() string {
	if d.project == nil {
		return tunnels.ConfigPathFor(db.Project{}, d.Service)
	}
	return tunnels.ConfigPathFor(*d.project, d.Service)
}

func (d *Draft) versionPath() string { return gitsync.VersionPath(d.ConfigPath(), d.Destination) }

// FileList is the files the draft writes, in order.
func (d *Draft) FileList() []File {
	if d.Destination != "" {
		return []File{
			{d.ConfigPath(), d.config(false)},
			{gitsync.DestinationPath(d.ConfigPath(), d.Destination), d.destinationConfig()},
			{d.versionPath(), d.Version + "\n"},
		}
	}
	return []File{{d.ConfigPath(), d.config(true)}, {d.versionPath(), d.Version + "\n"}}
}

// Instructions are the Dockerfile notes for the kind. An image has none.
func (d *Draft) Instructions() string {
	if d.isImage() {
		return ""
	}
	return strings.ReplaceAll(templates.Read("dockerfiles/"+d.Kind+".md"), "<service>", d.Service)
}

func (d *Draft) tunnel() *tunnels.Tunnel {
	if d.world == nil || d.project == nil {
		return nil
	}
	return d.world.For(d.project.ID)
}

// ManualSteps are what a person still does by hand.
func (d *Draft) ManualSteps() []string {
	var hosts []string
	for _, s := range d.servers {
		hosts = append(hosts, s.Hostname)
	}
	steps := []string{
		fmt.Sprintf("Point DNS for %s at %s (or at your tunnel or load balancer).", d.Hostname, words.Sentence(hosts)),
		fmt.Sprintf("If the servers are behind NAT, route %s through your tunnel to port 80/443 on them.", d.Hostname),
	}
	if t := d.tunnel(); t != nil {
		steps = append(steps, fmt.Sprintf("To serve it through Cloudflare Tunnel %s, run it on %s and add a route for %s to http://torii:80 on the tunnel.", t.Name(), words.Sentence(t.ConnectorHosts()), d.Hostname))
	}
	if d.isImage() {
		if d.nodes() {
			return append(steps, "Merge the pull request. The servers' nodes then pull "+d.imageRef()+":"+d.Version+" and start it.")
		}
		return append(steps, "Merge the pull request. Deploys then go through the app's Deploy button.")
	}
	rails := ""
	if d.Kind == "rails" {
		rails = " and SECRET_KEY_BASE"
	}
	if d.nodes() {
		return append(steps,
			fmt.Sprintf("Add a Dockerfile to %s (see below) and push %s:<tag> to the registry.", d.SourceRepo, d.imageRef()),
			"Set the REGISTRY_PASSWORD secret"+rails+" for the app before the servers pull.",
			"Merge the pull request. The servers' nodes then deploy it.",
		)
	}
	return append(steps,
		fmt.Sprintf("Add a Dockerfile to %s (see below) and have its CI push %s:<tag>.", d.SourceRepo, d.imageRef()),
		"Make sure the infra repository has the REGISTRY_PASSWORD secret"+rails+".",
		"Merge the pull request. Deploys then go through the app's Deploy button.",
	)
}

func (d *Draft) pullRequestBody() string {
	var hosts, steps []string
	for _, s := range d.servers {
		hosts = append(hosts, "`"+s.Hostname+"`")
	}
	for _, s := range d.ManualSteps() {
		steps = append(steps, "- [ ] "+s)
	}
	dest := ""
	if d.Destination != "" {
		dest = " (destination `" + d.Destination + "`)"
	}
	if d.isImage() {
		return fmt.Sprintf("Adds **%s**, %s, from `%s`.\n\n- Config: `%s`%s\n- Hosts: %s\n- URL: https://%s\n- First version: `%s` in `%s`\n\n### Before merging\n\n%s\n",
			d.Service, Descriptions[d.Kind], d.imageRef(), d.ConfigPath(), dest, strings.Join(hosts, ", "), d.Hostname, d.Version, d.versionPath(), strings.Join(steps, "\n"))
	}
	return fmt.Sprintf("Adds **%s**, %s, from `%s`.\n\n- Config: `%s`%s\n- Hosts: %s\n- URL: https://%s\n- First version: `%s` in `%s`\n\n### Before merging\n\n%s\n\n### Dockerfile\n\n%s\n",
		d.Service, Descriptions[d.Kind], d.SourceRepo, d.ConfigPath(), dest, strings.Join(hosts, ", "), d.Hostname, d.Version, d.versionPath(), strings.Join(steps, "\n"), d.Instructions())
}

// hostsYAML is the servers picked, as a YAML flow list.
func (d *Draft) hostsYAML() string {
	var hosts []string
	for _, s := range d.servers {
		hosts = append(hosts, s.Hostname)
	}
	return "[" + strings.Join(hosts, ", ") + "]"
}

// httpYAML is the web role's http block, indented under it.
func (d *Draft) httpYAML() string {
	out := "    http:\n      hosts: [" + d.Hostname + "]\n"
	if d.tunnel() != nil {
		out += tunnelHeaders
	}
	return out
}

// config is the base config. A base for a destination leaves the hosts and
// the http block to its overlay.
func (d *Draft) config(withServers bool) string {
	if d.isImage() {
		vars := map[string]string{
			"app": d.Service, "description": Descriptions[d.Kind], "image": d.imageRef(), "port": strconv.Itoa(d.port()),
			"hosts": "[]", "http": "", "env": "",
		}
		if withServers {
			vars["hosts"] = d.hostsYAML()
			vars["http"] = d.httpYAML()
		}
		return templates.Render("kaji/image.yml", vars)
	}
	vars := map[string]string{
		"app": d.Service, "description": Descriptions[d.Kind], "kind": d.Kind, "source_repo": d.SourceRepo,
		"image": d.imageRef(), "registry": d.Registry, "registry_username": d.registryUsername(), "port": strconv.Itoa(d.port()),
		"hosts": "[]", "http": "", "env": "",
	}
	if withServers {
		vars["hosts"] = d.hostsYAML()
		vars["http"] = d.httpYAML()
	}
	if d.Kind == "rails" {
		vars["env"] = railsEnv
	}
	// Meridian builds an app with a source repo in a nodes project: it
	// starts with Build on push and Deploy on push on.
	vars["build"] = ""
	if d.nodes() {
		vars["build"] = "  " + gitsync.BuildOnPushLabel + ": \"true\"\n"
	}
	return templates.Render("kaji/app.yml", vars)
}

func (d *Draft) destinationConfig() string {
	return fmt.Sprintf("# %s in %s. Generated by Meridian.\nservers:\n  web:\n    hosts: %s\n%s", d.Service, d.Destination, d.hostsYAML(), d.httpYAML())
}

// load reads the project and the servers picked.
func (a *Actions) loadDraft(ctx context.Context, d *Draft) error {
	q := db.New(a.Store.ReadDB())
	if p, err := q.GetProject(ctx, d.ProjectID); err == nil {
		d.project = &p
	}
	w, err := tunnels.Load(ctx, q, a.now())
	if err != nil {
		return err
	}
	d.world = w
	if strings.TrimSpace(d.LabelSelector) != "" {
		wanted := map[string]string{}
		for _, t := range d.selectorTerms() {
			if len(t) == 2 {
				wanted[t[0]] = t[1]
			}
		}
		if len(wanted) > 0 {
			for _, s := range w.Servers {
				match := true
				for k, v := range wanted {
					if s.Labels[k] != v {
						match = false
					}
				}
				if match {
					d.servers = append(d.servers, s)
				}
			}
		}
		return nil
	}
	for _, s := range w.Servers {
		if slices.Contains(d.ServerIDs, s.ID) {
			d.servers = append(d.servers, s)
		}
	}
	return nil
}

// Validate checks the draft as AppDraft's validations did, in their order and
// words. It reports whether there are no problems.
func (a *Actions) Validate(ctx context.Context, d *Draft) (bool, error) {
	d.errors = nil
	d.Service, d.SourceRepo, d.Hostname = strings.TrimSpace(d.Service), strings.TrimSpace(d.SourceRepo), strings.TrimSpace(d.Hostname)
	d.Image = strings.TrimSpace(d.Image)
	d.Destination, d.Registry, d.Version = strings.TrimSpace(d.Destination), strings.TrimSpace(d.Registry), strings.TrimSpace(d.Version)
	if err := a.loadDraft(ctx, d); err != nil {
		return false, err
	}
	if d.project == nil {
		d.add("project", "can't be blank")
	}
	if d.Service == "" {
		d.add("service", "can't be blank")
	} else if !serviceFormat.MatchString(d.Service) {
		d.add("service", "must be lowercase letters, digits or -, at most 40")
	}
	switch {
	case d.isImage():
		switch {
		case d.Image == "":
			d.add("image", "can't be blank")
		case hasTag(d.Image):
			d.add("image", "must not have a tag or digest; the first version is the tag")
		case !imageFormat.MatchString(d.Image):
			d.add("image", "must be an image name such as ghcr.io/acme/web")
		}
	case d.SourceRepo == "":
		d.add("source_repo", "can't be blank")
	case !sourceFormat.MatchString(d.SourceRepo):
		d.add("source_repo", "must look like owner/name")
	}
	if d.Hostname == "" {
		d.add("hostname", "can't be blank")
	} else if !hostnameFormat.MatchString(d.Hostname) {
		d.add("hostname", "must be a domain name")
	}
	if !slices.Contains(Kinds, d.Kind) {
		d.add("kind", "is not included in the list")
	}
	if d.Destination != "" && !destinationFormat.MatchString(d.Destination) {
		d.add("destination", "is invalid")
	}
	if !VersionFormat.MatchString(d.Version) {
		d.add("version", "is invalid")
	}
	if d.isImage() && strings.TrimSpace(d.AppPort) == "" {
		d.add("app_port", "can't be blank")
	}
	if p := strings.TrimSpace(d.AppPort); p != "" {
		if n, err := strconv.Atoi(p); err != nil {
			d.add("app_port", "is not a number")
		} else if n < 1 || n > 65535 {
			d.add("app_port", "must be in 1..65535")
		}
	}
	if !d.isImage() && !registryFormat.MatchString(d.Registry) {
		d.add("registry", "must be a registry host, such as ghcr.io")
	}

	// Agents report the hostnames of servers they create, and those go
	// into the config's YAML.
	if slices.ContainsFunc(d.selectorTerms(), func(t []string) bool { return len(t) < 2 }) {
		d.add("label_selector", "must be labels like role=web, separated by commas")
	}
	if len(d.servers) == 0 {
		d.add("base", "Choose at least one server, or a label selector that matches some")
	}
	var bad []string
	for _, s := range d.servers {
		if !ingest.HostFormat.MatchString(s.Hostname) {
			bad = append(bad, s.Name)
		}
	}
	if len(bad) > 0 {
		d.add("base", "Can't write these servers into a config, their hostnames aren't host names: "+words.Sentence(bad))
	}

	if d.project != nil && d.Service != "" {
		path := d.ConfigPath()
		if _, ok := gitsync.ConfigPaths(d.project.ConfigGlobs, []string{path})[path]; !ok {
			d.add("base", fmt.Sprintf("%s isn't matched by the project's config paths (%s), so Meridian would never see it. Add a path with a * to the project.", path, strings.Join(d.project.ConfigGlobs, ", ")))
		} else {
			paths := []string{path}
			if d.Destination != "" {
				paths = append(paths, gitsync.DestinationPath(path, d.Destination))
			}
			for _, app := range d.world.Apps {
				if app.ProjectID == d.project.ID && slices.Contains(paths, app.ConfigPath) {
					d.add("service", "already has a config at "+app.ConfigPath)
					break
				}
			}
		}
		// Two configs with one app and destination name the same
		// containers and Torii route.
		for _, app := range d.world.Apps {
			if app.ProjectID == d.project.ID && app.Service == d.Service && app.Destination == d.Destination {
				d.add("service", fmt.Sprintf("is already the service of %s, in %s", words.AppName(app.Service, app.Destination), app.ConfigPath))
				break
			}
		}
	}
	if d.Hostname != "" {
	owners:
		for _, app := range d.world.Apps {
			for _, h := range app.Hostnames {
				if strings.EqualFold(h, d.Hostname) {
					d.add("hostname", "is already served by "+words.AppName(app.Service, app.Destination))
					break owners
				}
			}
		}
	}

	// Never propose a config sync couldn't read.
	if len(d.errors) == 0 {
		files := map[string]string{}
		for _, f := range d.FileList() {
			files[f.Path] = f.Content
		}
		var dest *string
		if d.Destination != "" {
			dest = &d.Destination
		}
		results, err := a.Parser.Parse(ctx, files, []appconfigs.Entry{{Path: d.ConfigPath(), Destination: dest}})
		switch {
		case err != nil:
			return false, err
		case len(results) != 1:
			d.add("base", "The generated config is invalid: it read no config")
		case results[0].Error != nil:
			d.add("base", "The generated config is invalid: "+results[0].Error.Message)
		}
	}
	return len(d.errors) == 0, nil
}

// Submit checks the draft, makes sure none of its files exist in Git, and
// proposes it. ok is false when the draft has problems, in d.Errors().
func (a *Actions) Submit(ctx context.Context, d *Draft, u auth.User) (Proposal, bool, error) {
	ok, err := a.Validate(ctx, d)
	if err != nil || !ok {
		return Proposal{}, false, err
	}
	// A new app never replaces a file, even one Meridian doesn't list as an
	// app, such as a config that doesn't parse.
	repo := githost.Repo{FullName: d.project.RepoFullName, Branch: d.project.DefaultBranch, InstallationID: d.project.InstallationID.Int64}
	var taken []string
	for _, f := range d.FileList() {
		_, err := a.Git.File(ctx, repo, f.Path, "")
		switch {
		case err == nil:
			taken = append(taken, f.Path)
		case !errors.Is(err, githost.ErrNotFound):
			return Proposal{}, false, err
		}
	}
	if len(taken) > 0 {
		verb := "exist"
		if len(taken) == 1 {
			verb = "exists"
		}
		d.add("base", fmt.Sprintf("%s already %s in %s", words.Sentence(taken), verb, d.project.RepoFullName))
		return Proposal{}, false, nil
	}
	p, err := a.Propose(ctx, *d.project, d.FileList(), fmt.Sprintf("feat(%s): add %s app", d.Service, d.Kind), d.pullRequestBody(), "new-"+d.Service, u)
	return p, err == nil, err
}
