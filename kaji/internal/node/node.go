// Package node is the reconciler behind `kaji node`: it pulls the units
// Meridian wants on this server, applies each one whose fingerprint changed,
// removes the ones Meridian lists for removal, and reports back.
package node

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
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
	// Mesh puts this server on Meridian's mesh. Each pass calls it before
	// any unit when the mesh changed or the last call failed; nil skips it.
	Mesh func(context.Context, nodeapi.Mesh) error

	started bool
	st      state
	last    *nodeapi.Desired // the last Desired a fetch returned
	// reportAt is when reports may be sent again: after a refusal, the
	// next pass; after a Retry-After, that long.
	reportAt time.Time
	held     bool // a report failed this pass: send no more in it
	// meshApplied is the mesh the last successful Mesh call set up.
	meshApplied *nodeapi.Mesh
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

// Pass sends the reports Meridian has not accepted yet, fetches the desired
// state, applies each unit that changed or whose failure is due for a retry,
// removes each listed unit it knows, and reports as it goes. A fetch error
// changes nothing.
func (n *Node) Pass(ctx context.Context) error {
	if !n.started {
		return errors.New("node: Pass before Start")
	}
	n.held = false
	if err := n.flush(ctx); err != nil {
		return err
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
	if err := n.applyMesh(ctx, cur.Mesh); err != nil {
		return err
	}

	// Connector units go last: Cloudflare Tunnel sends traffic to any node
	// whose connector is up, so it comes up only once every other unit
	// here has succeeded.
	units := slices.Clone(cur.Units)
	slices.SortFunc(units, func(a, b nodeapi.Unit) int {
		if a.Connector != b.Connector {
			if b.Connector {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Key, b.Key)
	})
	wanted := map[string]bool{}
	for _, u := range units {
		wanted[u.Key] = true
	}
	held := false
	for _, u := range units {
		if !n.due(u) {
			continue
		}
		if u.Connector && !n.appsUp(units) {
			if !held {
				n.logf("%s: connector held until every other unit succeeds", u.Key)
			}
			held = true
			continue
		}
		if err := n.apply(ctx, u); err != nil {
			return err
		}
	}

	// Connector units go first, so no traffic reaches what is being taken off.
	removes := slices.Clone(cur.Remove)
	slices.Sort(removes)
	removes = slices.Compact(removes)
	slices.SortStableFunc(removes, func(a, b string) int {
		ca, cb := n.st.Units[a].Connector, n.st.Units[b].Connector
		switch {
		case ca == cb:
			return 0
		case ca:
			return -1
		default:
			return 1
		}
	})
	// While a connector listed for removal is still here (its removal failed
	// or waits for a retry), the other units stay too: they are removed on a
	// later pass, once it is gone.
	connectorPending := false
	for _, key := range removes {
		us, ok := n.st.Units[key]
		if !ok || wanted[key] {
			continue
		}
		if !us.Connector && connectorPending {
			continue
		}
		if n.retryDue(us) {
			if err := n.remove(ctx, key, us); err != nil {
				return err
			}
		}
		if _, still := n.st.Units[key]; still && us.Connector {
			connectorPending = true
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
	return n.flush(ctx)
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

// appsUp reports whether every non-connector unit in units has succeeded at
// its current fingerprint.
func (n *Node) appsUp(units []nodeapi.Unit) bool {
	for _, u := range units {
		if u.Connector {
			continue
		}
		us, ok := n.st.Units[u.Key]
		if !ok || us.Status != nodeapi.StatusSucceeded || us.Fingerprint != fingerprint(u) {
			return false
		}
	}
	return true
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
	// The last unit's outcome goes in the same post as this one's start.
	n.report(u.Key, u.Project, u.Version, fp, nodeapi.StatusApplying, "")
	if err := n.flush(ctx); err != nil {
		return err
	}
	n.logf("%s: applying %s", u.Key, describe(u))

	app, accessories, err := n.deploy(ctx, u)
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
	if u.Connector {
		// Remembered so the connector can be taken down after it leaves
		// the desired state; a config that didn't load keeps the last list.
		us.Connector = true
		us.Accessories = prev.Accessories
		if accessories != nil {
			us.Accessories = accessories
		}
		if err == nil {
			err = n.staleConnectorsDown(ctx, prev, &us)
			if ctx.Err() != nil {
				return ctx.Err()
			}
		} else {
			us.Accessories = keepStale(prev, us)
		}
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
	n.report(u.Key, u.Project, u.Version, fp, us.Status, msg)
	return saveState(n.StatePath, n.st)
}

func describe(u nodeapi.Unit) string {
	if u.Version == "" {
		return "accessories"
	}
	return "version " + u.Version
}

// deploy loads the unit's config, brings up its accessories on this host and,
// when it has a version, deploys the app here. It returns the config's app
// name and the names of the accessories that run on this host when the
// config loaded; accessories is nil when it did not.
func (n *Node) deploy(ctx context.Context, u nodeapi.Unit) (app string, accessories []string, err error) {
	cfg, err := appconfig.Load(u.Files, u.ConfigPath, u.Destination)
	if err != nil {
		return "", nil, err
	}
	// "*" names this server only when Meridian marked it a node.
	cfg.ResolveAllNodes(u.Host, u.Node)
	accessories = []string{}
	for _, a := range cfg.Accessories {
		if a.RunsOn(u.Host) {
			accessories = append(accessories, a.Name)
		}
	}
	o := n.options(u)
	for _, a := range cfg.Accessories {
		if !a.RunsOn(u.Host) {
			continue
		}
		// AccessoryUp runs on every host the accessory names; give it a
		// config where that is only this one.
		one := *cfg
		a.Hosts = []string{u.Host}
		one.Accessories = []appconfig.Accessory{a}
		if err := deploy.AccessoryUp(ctx, &one, a.Name, o); err != nil {
			return cfg.App, accessories, fmt.Errorf("accessory %s: %w", a.Name, err)
		}
	}
	if u.Version == "" {
		return cfg.App, accessories, nil
	}
	o.Version = u.Version
	return cfg.App, accessories, deploy.RunHost(ctx, cfg, u.Host, n.Docker, o)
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
// retried after RetryAfter, across restarts too. A connector unit's
// accessories are taken down too: the only accessories a node removes.
func (n *Node) remove(ctx context.Context, key string, us unitState) error {
	var err error
	if us.Connector && us.App != "" {
		err = n.connectorDown(ctx, us)
	}
	if err == nil && us.App != "" {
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
		n.report(key, us.Project, "", us.Fingerprint, nodeapi.StatusFailed, msg)
		return saveState(n.StatePath, n.st)
	}
	delete(n.st.Units, key)
	n.report(key, us.Project, "", us.Fingerprint, nodeapi.StatusRemoved, "")
	if err := saveState(n.StatePath, n.st); err != nil {
		return err
	}
	n.logf("%s: removed", key)
	return nil
}

// staleConnectorsDown takes down the accessories the connector unit ran
// here before this apply (prev) that it no longer runs, as when a connector
// is renamed: left up, an old connector would keep sending the tunnel's
// traffic here after the unit is gone. Accessories of the app it ran under
// another name are all stale. On a failure the stale names stay in
// us.Accessories, so a retry or the unit's removal takes them down.
func (n *Node) staleConnectorsDown(ctx context.Context, prev unitState, us *unitState) error {
	if !prev.Connector || prev.App == "" {
		return nil
	}
	var stale []string
	for _, name := range prev.Accessories {
		if prev.App != us.App || !slices.Contains(us.Accessories, name) {
			stale = append(stale, name)
		}
	}
	if len(stale) == 0 {
		return nil
	}
	old := unitState{App: prev.App, Destination: prev.Destination}
	for _, name := range stale {
		old.Accessories = []string{name}
		if err := n.connectorDown(ctx, old); err != nil {
			us.Accessories = keepStale(prev, *us)
			return fmt.Errorf("take down replaced connector: %w", err)
		}
		n.logf("%s: replaced connector %s taken down", prev.App, name)
	}
	return nil
}

// keepStale is us.Accessories plus those of prev it lacks, so a connector
// replaced by an apply that failed is still taken down later. state.json
// keeps one app per unit: names under another app are not kept.
func keepStale(prev, us unitState) []string {
	out := slices.Clone(us.Accessories)
	if !prev.Connector || prev.App != us.App {
		return out
	}
	for _, name := range prev.Accessories {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// connectorDown stops and removes each accessory a connector unit ran here.
// The unit has left the desired state, so its config is rebuilt from
// state.json: enough for deploy.AccessoryDown, on this host only.
func (n *Node) connectorDown(ctx context.Context, us unitState) error {
	o := deploy.Options{
		ToriiImage: n.ToriiImage,
		Holder:     n.holder(),
		Connect: func(context.Context, string) (deploy.Docker, func() error, error) {
			return n.Docker, func() error { return nil }, nil
		},
		Out: n.out(),
	}
	for _, name := range us.Accessories {
		cfg := &appconfig.Config{
			App:         us.App,
			Destination: us.Destination,
			Accessories: []appconfig.Accessory{{Name: name, Hosts: []string{n.Hostname}}},
		}
		if err := deploy.AccessoryDown(ctx, cfg, name, o); err != nil {
			return fmt.Errorf("accessory %s: %w", name, err)
		}
	}
	return nil
}

// report records one unit's status as unsent, replacing an older one of the
// same unit: Meridian keeps only the newest. flush sends it; the caller saves
// state.
func (n *Node) report(key string, project int64, version, fp, status, msg string) {
	n.st.Unsent[key] = nodeapi.UnitReport{
		Key:         key,
		Project:     project,
		Version:     version,
		Fingerprint: fp,
		Status:      status,
		Error:       msg,
		At:          n.now(),
	}
}

// maxReportUnits is the most units in one post: each error is at most 4 KiB,
// so a post stays well under Meridian's 256 KiB.
const maxReportUnits = 40

// flush sends every unsent status, in posts of at most maxReportUnits, and
// forgets each one Meridian accepted. Reporting never blocks applying: a
// failure is logged, and the rest stay unsent for the next pass, or until a
// Retry-After has passed. A post Meridian refuses as invalid is sent again
// one unit at a time, and a unit refused on its own is dropped, so one bad
// report never holds back the others. It returns an error only when
// state.json can't be saved.
func (n *Node) flush(ctx context.Context) error {
	if len(n.st.Unsent) == 0 {
		return nil
	}
	if n.held || n.now().Before(n.reportAt) {
		return saveState(n.StatePath, n.st)
	}
	keys := slices.Sorted(maps.Keys(n.st.Unsent))
	var batches [][]string
	for len(keys) > 0 {
		batch := keys[:min(len(keys), maxReportUnits)]
		keys = keys[len(batch):]
		batches = append(batches, batch)
	}
	for len(batches) > 0 {
		batch := batches[0]
		batches = batches[1:]
		r := nodeapi.Report{Units: make([]nodeapi.UnitReport, 0, len(batch))}
		for _, k := range batch {
			r.Units = append(r.Units, n.st.Unsent[k])
		}
		err := n.Source.Report(ctx, r)
		var rejected *RejectedError
		switch {
		case errors.As(err, &rejected) && len(batch) > 1:
			// Find the bad unit: the others go through on their own.
			singles := make([][]string, 0, len(batch))
			for _, k := range batch {
				singles = append(singles, []string{k})
			}
			batches = append(singles, batches...)
			continue
		case errors.As(err, &rejected):
			n.logf("report %s refused, dropped: %v", strings.Join(statusesOf(r), ", "), err)
		case err != nil:
			n.held = true
			var later *RetryAfterError
			if errors.As(err, &later) {
				n.reportAt = n.now().Add(later.After)
			}
			n.logf("report %s: %v", strings.Join(statusesOf(r), ", "), err)
			return saveState(n.StatePath, n.st)
		}
		for _, sent := range r.Units {
			if cur, ok := n.st.Unsent[sent.Key]; ok && cur == sent {
				delete(n.st.Unsent, sent.Key)
			}
		}
	}
	return saveState(n.StatePath, n.st)
}

func statusesOf(r nodeapi.Report) []string {
	out := make([]string, 0, len(r.Units))
	for _, u := range r.Units {
		out = append(out, u.Key+" "+u.Status)
	}
	return out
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

// network is the bridge every unit's containers join; on the mesh it is made
// on this server's container subnet, so other servers can route to it.
const network = "meridian"

// applyMesh brings the mesh up when it changed, then makes sure the unit
// network is on this server's subnet. Units wait until both are done.
func (n *Node) applyMesh(ctx context.Context, m nodeapi.Mesh) error {
	if n.Mesh == nil || m.Address == "" {
		return nil
	}
	if n.meshApplied == nil || !meshEqual(*n.meshApplied, m) {
		if err := n.Mesh(ctx, m); err != nil {
			return fmt.Errorf("mesh: %w", err)
		}
		applied := m
		n.meshApplied = &applied
		n.logf("on the mesh as %s with %d peer(s)", m.Address, len(m.Peers))
	}
	if m.Subnet == "" {
		return nil
	}
	if err := n.Docker.EnsureNetwork(ctx, network, m.Subnet); err != nil {
		return fmt.Errorf("network %s: %w", network, err)
	}
	return nil
}

func meshEqual(a, b nodeapi.Mesh) bool {
	return a.Address == b.Address && a.Subnet == b.Subnet && a.ListenPort == b.ListenPort &&
		slices.EqualFunc(a.Peers, b.Peers, func(x, y nodeapi.Peer) bool {
			return x.PublicKey == y.PublicKey && x.Endpoint == y.Endpoint && slices.Equal(x.AllowedIPs, y.AllowedIPs)
		})
}
