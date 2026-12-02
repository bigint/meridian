// Package node is the reconciler behind `kaji node`: it pulls the units
// Meridian wants on this server, applies each one whose fingerprint changed,
// removes the ones Meridian lists for removal, and reports back.
package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/internal/deploy"
	"github.com/bigint/meridian/kaji/nodeapi"
)

// Source is where a node gets its desired state and sends its reports.
type Source interface {
	// Desired fetches the desired state. changed is false when it is the
	// one etag names (an HTTP 304); d is then empty.
	Desired(ctx context.Context, etag string) (d nodeapi.Desired, changed bool, err error)
	Report(ctx context.Context, r nodeapi.Report) error
}

// defaultRetryAfter is how long a failed unit waits before it is retried.
const defaultRetryAfter = 60 * time.Second

// Node reconciles the units Meridian serves for one server.
type Node struct {
	Source     Source
	Docker     deploy.Docker
	Hostname   string // holder is "kaji-node@" + Hostname
	ToriiImage string
	StatePath  string        // /var/lib/kaji-node/state.json
	RetryAfter time.Duration // failed units; zero means 60s
	Now        func() time.Time
	Out        io.Writer
	// Settle is passed to deploy.Options; zero means deploy's default.
	Settle time.Duration

	started bool
	st      state
	last    *nodeapi.Desired // the last Desired a fetch returned
}

func (n *Node) holder() string { return "kaji-node@" + n.Hostname }

func (n *Node) now() time.Time {
	if n.Now != nil {
		return n.Now()
	}
	return time.Now()
}

func (n *Node) retryAfter() time.Duration {
	if n.RetryAfter > 0 {
		return n.RetryAfter
	}
	return defaultRetryAfter
}

func (n *Node) out() io.Writer {
	if n.Out != nil {
		return n.Out
	}
	return io.Discard
}

func (n *Node) logf(format string, args ...any) {
	fmt.Fprintf(n.out(), "kaji node: "+format+"\n", args...)
}

// Start loads state.json and releases every deploy lock this node holds on
// the host: such a lock was left by a pass that crashed.
func (n *Node) Start(ctx context.Context) error {
	st, err := loadState(n.StatePath)
	if err != nil {
		return err
	}
	n.st = st
	n.last = nil
	// Any lock this node holds was left by a pass that crashed, including
	// one for a unit whose first deploy never reached state.json.
	released, err := deploy.ReleaseLocksHeldBy(ctx, n.Docker, n.holder())
	if err != nil {
		return fmt.Errorf("release own locks: %w", err)
	}
	if released > 0 {
		n.logf("released %d lock(s) left by an earlier run", released)
	}
	n.started = true
	return nil
}

// Run starts the node, then runs a pass every every until ctx ends. A failed
// pass is logged and the next one runs on time.
func (n *Node) Run(ctx context.Context, every time.Duration) error {
	if err := n.Start(ctx); err != nil {
		return err
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := n.Pass(ctx); err != nil && ctx.Err() == nil {
			n.logf("pass: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}

// Pass fetches the desired state, applies each unit that changed or whose
// failure is due for a retry, removes each listed unit it knows, and reports
// as it goes. A fetch error changes nothing.
func (n *Node) Pass(ctx context.Context) error {
	if !n.started {
		return errors.New("node: Pass before Start")
	}
	etag := n.st.ETag
	if n.last == nil && n.anyFailed() {
		// After a restart the failed unit itself is gone from memory;
		// ask for the full desired state so it can be retried.
		etag = ""
	}
	d, changed, err := n.Source.Desired(ctx, etag)
	if err != nil {
		return fmt.Errorf("fetch desired: %w", err)
	}
	if changed {
		n.last = &d
	}
	if n.last == nil {
		return nil
	}
	cur := n.last

	units := slices.Clone(cur.Units)
	slices.SortFunc(units, func(a, b nodeapi.Unit) int { return strings.Compare(a.Key, b.Key) })
	wanted := map[string]bool{}
	for _, u := range units {
		wanted[u.Key] = true
		if !n.due(u) {
			continue
		}
		if err := n.apply(ctx, u); err != nil {
			return err
		}
	}

	removes := slices.Clone(cur.Remove)
	slices.Sort(removes)
	for _, key := range slices.Compact(removes) {
		us, ok := n.st.Units[key]
		if !ok || wanted[key] || !n.retryDue(us) {
			continue
		}
		if err := n.remove(ctx, key, us); err != nil {
			return err
		}
	}

	// Every unit in the response is applied or failed: only now is its
	// revision safe to send back as the ETag.
	if n.st.ETag != cur.Revision {
		n.st.ETag = cur.Revision
		if err := saveState(n.StatePath, n.st); err != nil {
			return err
		}
	}
	return nil
}

func (n *Node) anyFailed() bool {
	for _, us := range n.st.Units {
		if us.Status == nodeapi.StatusFailed {
			return true
		}
	}
	return false
}

func fingerprint(u nodeapi.Unit) string {
	if u.Fingerprint != "" {
		return u.Fingerprint
	}
	return nodeapi.Fingerprint(u)
}

// due reports whether u needs applying: its fingerprint is new, or it failed
// and RetryAfter has passed since.
func (n *Node) due(u nodeapi.Unit) bool {
	us, ok := n.st.Units[u.Key]
	if !ok || us.Fingerprint != fingerprint(u) {
		return true
	}
	if us.Status != nodeapi.StatusFailed {
		return false
	}
	return n.retryDue(us)
}

// retryDue reports whether a unit may be tried now: it has not failed, or
// RetryAfter has passed since it did.
func (n *Node) retryDue(us unitState) bool {
	if us.Status != nodeapi.StatusFailed {
		return true
	}
	return !n.now().Before(us.FailedAt.Add(n.retryAfter()))
}

// apply deploys one unit and records the outcome. It returns an error only
// when the outcome cannot be trusted: ctx ended, or state.json can't be saved.
func (n *Node) apply(ctx context.Context, u nodeapi.Unit) error {
	fp := fingerprint(u)
	n.report(ctx, u.Key, u.Project, u.Version, fp, nodeapi.StatusApplying, "")
	n.logf("%s: applying %s", u.Key, describe(u))

	app, err := n.deploy(ctx, u)
	if ctx.Err() != nil {
		// Interrupted: leave state as it was so the next run applies it again.
		return ctx.Err()
	}
	prev := n.st.Units[u.Key]
	if app == "" {
		app = prev.App
	}
	us := unitState{
		Project:     u.Project,
		App:         app,
		Destination: u.Destination,
		Fingerprint: fp,
		Status:      nodeapi.StatusSucceeded,
	}
	msg := ""
	if err != nil {
		us.Status = nodeapi.StatusFailed
		us.FailedAt = n.now()
		msg = truncate(err.Error(), nodeapi.MaxErrorBytes)
		n.logf("%s: failed: %s", u.Key, msg)
	} else {
		n.logf("%s: succeeded", u.Key)
	}
	n.st.Units[u.Key] = us
	if err := saveState(n.StatePath, n.st); err != nil {
		return err
	}
	n.report(ctx, u.Key, u.Project, u.Version, fp, us.Status, msg)
	return nil
}

func describe(u nodeapi.Unit) string {
	if u.Version == "" {
		return "accessories"
	}
	return "version " + u.Version
}

// deploy loads the unit's config, brings up its accessories on this host and,
// when it has a version, deploys the app here. It returns the config's app
// name when the config loaded.
func (n *Node) deploy(ctx context.Context, u nodeapi.Unit) (string, error) {
	cfg, err := appconfig.Load(u.Files, u.ConfigPath, u.Destination)
	if err != nil {
		return "", err
	}
	o := n.options(u)
	for _, a := range cfg.Accessories {
		if !slices.Contains(a.Hosts, u.Host) {
			continue
		}
		// AccessoryUp runs on every host the accessory names; give it a
		// config where that is only this one.
		one := *cfg
		a.Hosts = []string{u.Host}
		one.Accessories = []appconfig.Accessory{a}
		if err := deploy.AccessoryUp(ctx, &one, a.Name, o); err != nil {
			return cfg.App, fmt.Errorf("accessory %s: %w", a.Name, err)
		}
	}
	if u.Version == "" {
		return cfg.App, nil
	}
	o.Version = u.Version
	return cfg.App, deploy.RunHost(ctx, cfg, u.Host, n.Docker, o)
}

func (n *Node) options(u nodeapi.Unit) deploy.Options {
	return deploy.Options{
		ToriiImage: n.ToriiImage,
		Holder:     n.holder(),
		Getenv:     func(name string) string { return u.Secrets[name] },
		Connect: func(context.Context, string) (deploy.Docker, func() error, error) {
			return n.Docker, func() error { return nil }, nil
		},
		Out:    n.out(),
		Settle: n.Settle,
	}
}

// remove takes a unit Meridian listed for removal off this host and forgets
// it. A failure is reported and recorded as failed in state.json, so it is
// retried after RetryAfter, across restarts too.
func (n *Node) remove(ctx context.Context, key string, us unitState) error {
	var err error
	if us.App != "" {
		o := deploy.Options{ToriiImage: n.ToriiImage, Holder: n.holder(), Out: n.out()}
		err = deploy.RemoveHost(ctx, n.Docker, us.App, us.Destination, o)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		msg := truncate(err.Error(), nodeapi.MaxErrorBytes)
		n.logf("%s: remove failed: %s", key, msg)
		us.Status = nodeapi.StatusFailed
		us.FailedAt = n.now()
		n.st.Units[key] = us
		if err := saveState(n.StatePath, n.st); err != nil {
			return err
		}
		n.report(ctx, key, us.Project, "", us.Fingerprint, nodeapi.StatusFailed, msg)
		return nil
	}
	delete(n.st.Units, key)
	if err := saveState(n.StatePath, n.st); err != nil {
		return err
	}
	n.logf("%s: removed", key)
	n.report(ctx, key, us.Project, "", us.Fingerprint, nodeapi.StatusRemoved, "")
	return nil
}

// report sends one unit's status. Reporting never blocks applying: a failure
// is logged and dropped.
func (n *Node) report(ctx context.Context, key string, project int64, version, fp, status, msg string) {
	r := nodeapi.Report{Units: []nodeapi.UnitReport{{
		Key:         key,
		Project:     project,
		Version:     version,
		Fingerprint: fp,
		Status:      status,
		Error:       msg,
		At:          n.now(),
	}}}
	if err := n.Source.Report(ctx, r); err != nil {
		n.logf("%s: report %s: %v", key, status, err)
	}
}

// truncate cuts s to at most limit bytes without splitting a rune.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	i := limit
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}
