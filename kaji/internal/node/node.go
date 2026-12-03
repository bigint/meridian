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
	// CloudflaredImage is the tunnel connector's image; empty means
	// DefaultCloudflaredImage.
	CloudflaredImage string
	StatePath        string        // /var/lib/kaji-node/state.json
	RetryAfter       time.Duration // failed units; zero means 60s
	Now              func() time.Time
	Out              io.Writer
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
	// routesApplied is the remote routes Torii last took; nil until it took
	// any since this process started.
	routesApplied map[string][]string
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

// Start loads state.json, releases every deploy lock this node holds on the
// host (such a lock was left by a pass that crashed) and brings Kaji's Torii
// to ToriiImage. A failed upgrade is only logged: before the old proxy stops
// it changes nothing, and after, the next deploy creates the proxy.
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
	if n.ToriiImage != "" {
		if err := deploy.UpgradeTorii(ctx, n.Docker, n.ToriiImage, n.out()); err != nil {
			n.logf("torii upgrade: %v", err)
		}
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
	// A connector that won't start holds back no unit: it's tried again
	// next pass. Torii comes first, so the connector always has somewhere
	// to send Cloudflare's requests.
	if err := n.applyTunnel(ctx, cur.Tunnel); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n.logf("tunnel: %v", err)
	}

	units := slices.Clone(cur.Units)
	slices.SortFunc(units, func(a, b nodeapi.Unit) int { return strings.Compare(a.Key, b.Key) })
	wanted := map[string]bool{}
	for _, u := range units {
		wanted[u.Key] = true
	}
	for _, u := range units {
		if !n.due(u) {
			continue
		}
		if err := n.apply(ctx, u); err != nil {
			return err
		}
	}

	removes := slices.Clone(cur.Remove)
	slices.Sort(removes)
	removes = slices.Compact(removes)
	for _, key := range removes {
		us, ok := n.st.Units[key]
		if !ok || wanted[key] || !n.retryDue(us) {
			continue
		}
		if err := n.remove(ctx, key, us); err != nil {
			return err
		}
	}

	// Routes and Torii's address come last: a first deploy may have just
	// made Torii.
	if err := n.applyRoutes(ctx, cur.Routes); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n.logf("routes: %v", err)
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
	n.report(u.Key, u.Deployment, fp, nodeapi.StatusApplying, "")
	if err := n.flush(ctx); err != nil {
		return err
	}
	cfg, version, digest := configFor(u)
	n.logf("%s: applying deployment %d (%s:%s)", u.Key, u.Deployment, cfg.Image, version)

	err := deploy.RunHost(ctx, cfg, unitHost, n.Docker, deploy.Options{
		Version:    version,
		Digest:     digest,
		ToriiImage: n.ToriiImage,
		Holder:     n.holder(),
		// Every value is in the unit's env: there are no secrets to read.
		Getenv: func(string) string { return "" },
		Out:    n.out(),
		Settle: n.Settle,
	})
	if ctx.Err() != nil {
		// Interrupted: leave state as it was so the next run applies it again.
		return ctx.Err()
	}
	us := unitState{
		Service:     u.Service,
		Deployment:  u.Deployment,
		App:         cfg.App,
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
	n.report(u.Key, u.Deployment, fp, us.Status, msg)
	return saveState(n.StatePath, n.st)
}

// remove takes a unit Meridian listed for removal off this host and forgets
// it. A failure is reported and recorded as failed in state.json, so it is
// retried after RetryAfter, across restarts too. A unit whose app isn't a
// service's (svc-<id>) is only forgotten: its containers and Torii route
// are someone else's, such as Meridian's own on a one-box install.
func (n *Node) remove(ctx context.Context, key string, us unitState) error {
	var err error
	if strings.HasPrefix(us.App, appPrefix) {
		o := deploy.Options{ToriiImage: n.ToriiImage, Holder: n.holder(), Out: n.out()}
		err = deploy.RemoveHost(ctx, n.Docker, us.App, o)
	} else {
		n.logf("%s: not a service's (app %q); forgotten, left running", key, us.App)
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
		n.report(key, us.Deployment, us.Fingerprint, nodeapi.StatusFailed, msg)
		return saveState(n.StatePath, n.st)
	}
	delete(n.st.Units, key)
	n.report(key, us.Deployment, us.Fingerprint, nodeapi.StatusRemoved, "")
	if err := saveState(n.StatePath, n.st); err != nil {
		return err
	}
	n.logf("%s: removed", key)
	return nil
}

// report records one unit's status as unsent, replacing an older one of the
// same unit: Meridian keeps only the newest. flush sends it; the caller saves
// state.
func (n *Node) report(key string, deployment int64, fp, status, msg string) {
	n.st.Unsent[key] = nodeapi.UnitReport{
		Key:         key,
		Deployment:  deployment,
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
	if len(n.st.Unsent) == 0 && (n.st.ToriiSent || n.st.Torii == "") {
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
	if len(batches) == 0 {
		batches = [][]string{{}} // Torii's address alone
	}
	for len(batches) > 0 {
		batch := batches[0]
		batches = batches[1:]
		r := nodeapi.Report{Units: make([]nodeapi.UnitReport, 0, len(batch)), Torii: n.st.Torii}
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
		if r.Torii == n.st.Torii {
			n.st.ToriiSent = true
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
