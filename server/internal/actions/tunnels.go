package actions

import (
	"context"
	"errors"
	"reflect"
	"slices"

	"github.com/bigint/meridian/server/internal/auth"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/kamalconfig"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/tunnels"
)

// ErrNoTunnel is a tunnel that isn't there.
var ErrNoTunnel = errors.New("no such tunnel")

// FindTunnel is the project's tunnel reading secret.
func (a *Actions) FindTunnel(ctx context.Context, projectID int64, secret string) (*tunnels.World, *tunnels.Tunnel, error) {
	w, err := tunnels.Load(ctx, db.New(a.Store.ReadDB()), a.now())
	if err != nil {
		return nil, nil, err
	}
	for _, t := range w.All(projectID) {
		if t.SecretName == secret {
			return w, t, nil
		}
	}
	return nil, nil, ErrNoTunnel
}

// CheckConnectors reads the connector config and checks the change: the
// problems it has, as the Rails validations said them, or none.
func (a *Actions) CheckConnectors(ctx context.Context, c *tunnels.ConnectorChange) ([]string, error) {
	if problems := c.Problems(); len(problems) > 0 {
		return problems, nil
	}
	p := c.Tunnel.Project
	repo := githost.Repo{FullName: p.RepoFullName, Branch: p.DefaultBranch, InstallationID: p.InstallationID.Int64}
	file, err := a.Git.File(ctx, repo, c.Path(), "")
	if err != nil {
		var gh *githost.Error
		if errors.As(err, &gh) {
			msg := gh.Message
			if r := []rune(msg); len(r) > 120 {
				msg = string(r[:117]) + "..."
			}
			return []string{"Couldn't read " + c.Path() + ": " + msg}, nil
		}
		return nil, err
	}
	c.Source = file.Content
	parse := func(text string) (*kamalconfig.Result, string, error) {
		results, err := a.Parser.Parse(ctx, map[string]string{c.Path(): text}, []kamalconfig.Entry{{Path: c.Path()}})
		var parseErr *kamalconfig.Error
		if errors.As(err, &parseErr) {
			return nil, parseErr.Message, nil
		}
		if err != nil {
			return nil, "", err
		}
		if len(results) != 1 {
			return nil, "it read no config", nil
		}
		if results[0].Error != nil {
			return nil, results[0].Error.Message, nil
		}
		return &results[0], "", nil
	}
	before, _, err := parse(c.Source)
	if err != nil {
		return nil, err
	}
	after, rejected, err := parse(c.Content())
	if err != nil {
		return nil, err
	}
	if after == nil {
		return []string{"Kamal rejected the change: " + rejected}, nil
	}
	split := func(r *kamalconfig.Result) (hosts []string, others store.Accessories) {
		if r == nil {
			return nil, nil
		}
		for _, acc := range r.Accessories {
			if tunnels.Cloudflared(acc) {
				hosts = append(hosts, acc.Hosts...)
			} else {
				others = append(others, acc)
			}
		}
		return hosts, others
	}
	hostsAfter, othersAfter := split(after)
	_, othersBefore := split(before)
	want := slices.Clone(c.Hosts)
	slices.Sort(hostsAfter)
	slices.Sort(want)
	if !slices.Equal(hostsAfter, want) || !reflect.DeepEqual(othersAfter, othersBefore) {
		return []string{"The change didn't come out as planned; edit " + c.Path() + " in Git"}, nil
	}
	return nil, nil
}

// ProposeConnectors checks the change and proposes it. problems is set
// instead when it can't be proposed.
func (a *Actions) ProposeConnectors(ctx context.Context, w *tunnels.World, c *tunnels.ConnectorChange, u auth.User) (Proposal, []string, error) {
	problems, err := a.CheckConnectors(ctx, c)
	if err != nil || len(problems) > 0 {
		return Proposal{}, problems, err
	}
	coverage := w.Coverage(w.Deployable(c.Tunnel.Project.ID), c.Hosts)
	p, err := a.Propose(ctx, c.Tunnel.Project, []File{{c.Path(), c.Content()}}, c.Title(), c.Body(coverage), "tunnel-"+c.Tunnel.Name(), u)
	return p, nil, err
}
