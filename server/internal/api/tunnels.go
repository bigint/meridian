package api

import (
	"cmp"
	"context"
	"errors"
	"slices"

	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
	"github.com/bigint/meridian/server/internal/tunnels"
)

type tunnelProject = struct {
	DirectCommits bool   `json:"direct_commits"`
	Id            int64  `json:"id"`
	Name          string `json:"name"`
	RepoFullName  string `json:"repo_full_name"`
}

type setupProject = struct {
	Id           int64  `json:"id"`
	Name         string `json:"name"`
	RepoFullName string `json:"repo_full_name"`
}

func coverageInfo(list []tunnels.Coverage) []CoverageInfo {
	out := make([]CoverageInfo, 0, len(list))
	for _, c := range list {
		out = append(out, CoverageInfo{
			App: NamedRef{Id: c.App.ID, Name: gitsync.AppName(c.App.Service, c.App.Destination)}, ConfigPath: c.App.ConfigPath,
			Hostnames: nonNil([]string(c.App.Hostnames)), Missing: nonNil(c.Missing), Total: c.Total,
			Full: c.Full(), Partial: c.Partial(), None: c.None(),
		})
	}
	return out
}

func tunnelInfo(t *tunnels.Tunnel) TunnelInfo {
	out := TunnelInfo{
		Anchor: t.Anchor(), Name: t.Name(), SecretName: t.SecretName,
		Project:      tunnelProject{DirectCommits: t.Project.DirectCommits, Id: t.Project.ID, Name: t.Project.Name, RepoFullName: t.Project.RepoFullName},
		ConfigPaths:  []string{},
		State:        t.State(),
		Problems:     t.Problems(),
		RunningCount: t.RunningCount(),
		Connectors:   []ConnectorInfo{},
		Coverage:     coverageInfo(t.Coverage),
	}
	for _, c := range t.Configs() {
		out.ConfigPaths = append(out.ConfigPaths, c.ConfigPath)
	}
	if t.TokenSet() {
		out.TokenSetAt = nullTime(t.Secret.LastSetAt)
	}
	for _, c := range t.Connectors {
		info := ConnectorInfo{Host: c.Host, State: c.State, Name: c.Accessory.Name, BootCommand: c.BootCommand()}
		if c.Server != nil {
			info.ServerId = &c.Server.ID
		}
		out.Connectors = append(out.Connectors, info)
	}
	return out
}

func (s *server) ListTunnels(ctx context.Context, _ ListTunnelsRequestObject) (ListTunnelsResponseObject, error) {
	w, err := tunnels.Load(ctx, db.New(s.Store.ReadDB()), s.clock())
	if err != nil {
		return nil, err
	}
	out := TunnelList{Tunnels: []TunnelInfo{}}
	for _, t := range w.All(0) {
		out.Tunnels = append(out.Tunnels, tunnelInfo(t))
	}
	return ListTunnels200JSONResponse(out), nil
}

func candidate(w *tunnels.World, srv db.Server, apps []db.App) CandidateServer {
	n := 0
	for _, a := range apps {
		if slices.ContainsFunc(w.AppServers(a.ID), func(x *db.Server) bool { return x.ID == srv.ID }) {
			n++
		}
	}
	return CandidateServer{Id: srv.ID, Name: srv.Name, Hostname: srv.Hostname, Labels: labels(srv.Labels), AppsCount: n}
}

func (s *server) TunnelSetup(ctx context.Context, req TunnelSetupRequestObject) (TunnelSetupResponseObject, error) {
	w, err := tunnels.Load(ctx, db.New(s.Store.ReadDB()), s.clock())
	if err != nil {
		return nil, err
	}
	out := TunnelSetup{Projects: []NamedRef{}, Hosts: []string{}, Candidates: []CandidateServer{}, Coverage: []CoverageInfo{}}
	var projects []db.Project
	for _, p := range w.Projects {
		projects = append(projects, p)
	}
	slices.SortFunc(projects, func(a, b db.Project) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) })
	for _, p := range projects {
		out.Projects = append(out.Projects, NamedRef{Id: p.ID, Name: p.Name})
	}
	if len(projects) == 0 {
		return TunnelSetup200JSONResponse(out), nil
	}
	project := projects[0]
	if id := orZero(req.Params.Project); id != 0 {
		if p, ok := w.Projects[int64(id)]; ok {
			project = p
		}
	}
	setup := w.NewSetup(project, orZero(req.Params.Hosts))
	out.Project = &setupProject{Id: project.ID, Name: project.Name, RepoFullName: project.RepoFullName}
	out.Name, out.SecretName, out.SecretsLine = setup.Name(), setup.SecretName(), setup.SecretsLine()
	out.ConfigPath, out.BootCommand = setup.ConfigPath(), setup.BootCommand()
	out.Hosts = nonNil(setup.Hosts)
	apps := w.Deployable(project.ID)
	for _, srv := range setup.Candidates() {
		out.Candidates = append(out.Candidates, candidate(w, srv, apps))
	}
	out.Coverage = coverageInfo(setup.Coverage)
	if len(setup.Hosts) > 0 {
		out.EdgeConfig = setup.EdgeConfig()
	}
	out.TokenSaved, out.InConfig, out.Running = setup.TokenSaved(), setup.InConfig(), setup.Running()
	if setup.Tunnel != nil {
		out.ConnectorsRunning, out.ConnectorsCount = setup.Tunnel.RunningCount(), len(setup.Tunnel.Connectors)
	}
	return TunnelSetup200JSONResponse(out), nil
}

func (s *server) ConnectorChange(ctx context.Context, req ConnectorChangeRequestObject) (ConnectorChangeResponseObject, error) {
	w, t, err := s.Actions.FindTunnel(ctx, int64(orZero(req.Params.Project)), orZero(req.Params.Secret))
	if errors.Is(err, actions.ErrNoTunnel) {
		return ConnectorChange404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, err
	}
	hosts := orZero(req.Params.Hosts)
	if len(hosts) == 0 {
		hosts = t.ConnectorHosts()
	}
	change := tunnels.NewConnectorChange(t, hosts)
	out := ConnectorChangeView{
		Tunnel: tunnelInfo(t), Path: change.Path(), Hosts: nonNil(change.Hosts), Current: nonNil(t.ConnectorHosts()),
		Added: nonNil(change.Added()), Removed: nonNil(change.Removed()), Changed: change.Changed(), Problems: []string{},
		RemoveCommands: nonNil(change.RemoveCommands()), BootCommands: nonNil(change.BootCommands()),
		Coverage:   coverageInfo(w.Coverage(w.Deployable(t.Project.ID), change.Hosts)),
		Candidates: []CandidateServer{},
	}
	if change.Changed() {
		problems, err := s.Actions.CheckConnectors(ctx, change)
		if err != nil {
			if msg, ok := githubRefused(err); ok {
				problems = []string{msg}
			} else {
				return nil, err
			}
		}
		out.Problems = nonNil(problems)
		if len(problems) == 0 {
			content := change.Content()
			out.Content = &content
		}
	}
	// Every server the project's apps run on, and every one that runs a connector now.
	apps := w.Deployable(t.Project.ID)
	var servers []db.Server
	add := func(srv *db.Server) {
		if srv != nil && !slices.ContainsFunc(servers, func(x db.Server) bool { return x.ID == srv.ID }) {
			servers = append(servers, *srv)
		}
	}
	for _, a := range apps {
		for _, srv := range w.AppServers(a.ID) {
			add(srv)
		}
	}
	for _, c := range t.Connectors {
		add(c.Server)
	}
	slices.SortFunc(servers, func(a, b db.Server) int { return cmp.Compare(a.Name, b.Name) })
	for _, srv := range servers {
		out.Candidates = append(out.Candidates, candidate(w, srv, apps))
	}
	return ConnectorChange200JSONResponse(out), nil
}

func proposalInfo(p actions.Proposal) ProposalInfo {
	out := ProposalInfo{Url: p.URL, Direct: p.Direct}
	if !p.Direct {
		out.Number = &p.Number
	}
	return out
}

func (s *server) ProposeConnectors(ctx context.Context, req ProposeConnectorsRequestObject) (ProposeConnectorsResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	in := orZero(req.Body)
	w, t, err := s.Actions.FindTunnel(ctx, in.Project, in.Secret)
	if errors.Is(err, actions.ErrNoTunnel) {
		return ProposeConnectors404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, err
	}
	change := tunnels.NewConnectorChange(t, in.Hosts)
	p, problems, err := s.Actions.ProposeConnectors(ctx, w, change, u)
	if err != nil {
		if msg, ok := githubRefused(err); ok {
			return ProposeConnectors502JSONResponse{Error: msg}, nil
		}
		return nil, err
	}
	if len(problems) > 0 {
		return ProposeConnectors422JSONResponse{Errors: map[string][]string{"base": problems}}, nil
	}
	return ProposeConnectors201JSONResponse{
		Proposal: proposalInfo(p), TunnelName: t.Name(), SecretName: t.SecretName, Path: change.Path(),
		RemoveCommands: nonNil(change.RemoveCommands()), BootCommands: nonNil(change.BootCommands()),
	}, nil
}

type kindInfo = struct {
	Description string `json:"description"`
	Kind        string `json:"kind"`
	Port        int    `json:"port"`
}

type formProject = struct {
	Id           int64  `json:"id"`
	Name         string `json:"name"`
	RepoFullName string `json:"repo_full_name"`
}

type serverGroup = struct {
	Region  string     `json:"region"`
	Servers []NamedRef `json:"servers"`
}

func (s *server) NewAppForm(ctx context.Context, _ NewAppFormRequestObject) (NewAppFormResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	projects, err := q.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	servers, err := q.ListServersOrdered(ctx)
	if err != nil {
		return nil, err
	}
	out := NewAppForm{Kinds: []kindInfo{}, Projects: []formProject{}, ServerGroups: []serverGroup{}}
	for _, k := range actions.Kinds {
		out.Kinds = append(out.Kinds, kindInfo{Description: actions.Descriptions[k], Kind: k, Port: actions.Ports[k]})
	}
	for _, p := range projects {
		out.Projects = append(out.Projects, formProject{Id: p.ID, Name: p.Name, RepoFullName: p.RepoFullName})
	}
	groups := map[string][]NamedRef{}
	var regions []string
	for _, srv := range servers {
		region := srv.Labels["region"]
		if region == "" {
			region = "unlabelled"
		}
		if _, ok := groups[region]; !ok {
			regions = append(regions, region)
		}
		groups[region] = append(groups[region], NamedRef{Id: srv.ID, Name: srv.Name})
	}
	slices.Sort(regions)
	for _, r := range regions {
		out.ServerGroups = append(out.ServerGroups, serverGroup{Region: r, Servers: groups[r]})
	}
	return NewAppForm200JSONResponse(out), nil
}

func (s *server) ProposeApp(ctx context.Context, req ProposeAppRequestObject) (ProposeAppResponseObject, error) {
	u, err := s.actor(ctx)
	if err != nil {
		return nil, err
	}
	in := orZero(req.Body)
	d := &actions.Draft{
		ProjectID: in.ProjectId, Service: in.Service, SourceRepo: in.SourceRepo, Kind: in.Kind, Hostname: in.Hostname,
		ServerIDs: in.ServerIds, LabelSelector: in.LabelSelector, Destination: in.Destination, AppPort: in.AppPort,
		Registry: in.Registry, Version: in.Version,
	}
	p, ok, err := s.Actions.Submit(ctx, d, u)
	if err != nil {
		if msg, isGH := githubRefused(err); isGH {
			return ProposeApp502JSONResponse{Error: msg}, nil
		}
		return nil, err
	}
	if !ok {
		return ProposeApp422JSONResponse{Errors: d.Errors()}, nil
	}
	out := AppProposed{Proposal: proposalInfo(p), Service: d.Service, SourceRepo: d.SourceRepo, ManualSteps: d.ManualSteps(), Instructions: d.Instructions()}
	for _, f := range d.FileList() {
		out.Files = append(out.Files, struct {
			Content string `json:"content"`
			Path    string `json:"path"`
		}{f.Content, f.Path})
	}
	return ProposeApp201JSONResponse(out), nil
}
