package reconcile

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
)

// Pinned by digest: it holds the tunnel's token.
const tunnelImage = "cloudflare/cloudflared:2026.12.0@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254"

const (
	// Only containers carrying this label are ours to remove.
	tunnelHashLabel  = "meridian.tunnel.hash"
	tunnelTokenLabel = "meridian.tunnel.token"
)

// HTTP/2: QUIC needs UDP 7844, often blocked, and cloudflared never falls back.
var tunnelCommand = []string{"tunnel", "--no-autoupdate", "--protocol", "http2", "run"}

const (
	tunnelRegisteredValue         = "Registered tunnel connection"
	tunnelConnectorID             = "Generated Connector ID: "
	tunnelLogTail          uint32 = 1000
	tunnelRegisterTimeout         = 20 * time.Second
	tunnelRegisterInterval        = 1 * time.Second
	// Longer than cloudflared's own 30 s drain grace period.
	tunnelStopTimeout = 35 * time.Second
	// How long a connector being replaced or removed keeps serving once it needn't: time for
	// Meridian to see the change and point the domains elsewhere, and for Cloudflare's edges to
	// follow, so no request finds the tunnel empty.
	tunnelDrain = 5 * time.Minute
)

var (
	errTunnelInTheWay      = errors.New("a container named " + proto.ConnectorName + " that meridian-node didn't make is in the way")
	errTunnelNotRegistered = errors.New("the new connector hasn't connected to Cloudflare yet, so the old one keeps serving")
	errTunnelCancelled     = errors.New("interrupted")
)

// runningConnector is a connector container as it runs now. Each container start, Docker's restarts
// included, makes a new connector id.
type runningConnector struct {
	Container string          `json:"container"`
	StartedAt string          `json:"started_at"`
	Connector proto.Connector `json:"connector"`
}

// tunnelApply runs the connector Meridian wants, make-before-break: a stopping cloudflared
// leaves the edge at once. unwanted is when the node was first told to run no connector (zero when
// not), kept by the caller across passes. dns is the node's private DNS: the firewall keeps
// containers off a private resolver Docker would hand them.
func tunnelApply(engine *docker.Engine, tunnel *proto.Tunnel, dns *netip.Addr, unwanted *time.Time, shutdown context.Context) error {
	ours, err := tunnelOurs(engine)
	if err != nil {
		return err
	}
	if tunnel == nil {
		if len(ours) == 0 {
			*unwanted = time.Time{}
			return nil
		}
		if !tunnelUnwantedLongEnough(unwanted, time.Now()) {
			return nil
		}
		for _, container := range ours {
			if err := tunnelDropConnector(engine, container); err != nil {
				return err
			}
			slog.Info("tunnel connector " + container.Name + " removed")
		}
		*unwanted = time.Time{}
		return nil
	}
	*unwanted = time.Time{}
	// The name is the alias the proxy takes requests from.
	named, err := engine.Inspect(context.Background(), proto.ConnectorName)
	if err != nil {
		return err
	}
	if named != nil {
		if _, ok := named.Labels[tunnelHashLabel]; !ok {
			return errTunnelInTheWay
		}
	}

	want := tunnelHash(tunnelImage, tunnel.Token, dns)
	var current, stale []docker.Summary
	for _, container := range ours {
		if have, ok := container.Labels[tunnelHashLabel]; ok && have == want {
			current = append(current, container)
		} else {
			stale = append(stale, container)
		}
	}
	var id string
	var since int64
	switch {
	case len(current) > 0 && (current[0].State == docker.StateCreated || current[0].State == docker.StateExited):
		since = time.Now().Unix()
		if err := engine.Start(context.Background(), current[0].ID); err != nil {
			return err
		}
		id = current[0].ID
	case len(current) > 0:
		// Up since an earlier pass: whatever it logged counts.
		id, since = current[0].ID, 0
	default:
		since = time.Now().Unix()
		id, err = tunnelCreate(engine, *tunnel, dns, want, shutdown)
		if err != nil {
			return err
		}
	}
	if len(stale) == 0 {
		return nil
	}
	// Only one started this pass is waited for; a later pass looks once.
	patience := tunnelRegisterTimeout
	if since == 0 {
		patience = 0
	}
	registered, err := tunnelRegistered(engine, id, since, patience, shutdown)
	if err != nil {
		return err
	}
	if !registered {
		return errTunnelNotRegistered
	}
	// A later pass replaces the old ones, once the new one has served a while beside them.
	details, err := engine.Inspect(context.Background(), id)
	if err != nil {
		return err
	}
	if details != nil {
		if started, ok := details.Started(); ok && !tunnelDrained(started, time.Now()) {
			return nil
		}
	}
	for _, container := range stale {
		if err := tunnelDropConnector(engine, container); err != nil {
			return err
		}
		slog.Info("tunnel connector " + container.Name + " replaced")
	}
	return nil
}

func tunnelOurs(engine *docker.Engine) ([]docker.Summary, error) {
	return engine.ListLabelled(context.Background(), tunnelHashLabel)
}

func tunnelCreate(engine *docker.Engine, tunnel proto.Tunnel, dns *netip.Addr, want string, shutdown context.Context) (string, error) {
	if err := engine.Pull(shutdown, tunnelImage, nil); err != nil {
		return "", err
	}
	short := want
	if len(short) > 12 {
		short = short[:12]
	}
	name := proto.ConnectorName + "-" + short
	stopTimeout := tunnelStopTimeout
	var servers []netip.Addr
	if dns != nil {
		servers = append(servers, *dns)
	}
	spec := docker.Spec{
		Image: proto.ParseImageRef(tunnelImage).Pinned(),
		Cmd:   append([]string(nil), tunnelCommand...),
		Env:   []string{"TUNNEL_TOKEN=" + tunnel.Token},
		Labels: map[string]string{
			tunnelHashLabel:  want,
			tunnelTokenLabel: proto.TokenHash(tunnel.Token),
		},
		Network:     network.Network,
		Aliases:     []string{proto.ConnectorName},
		DNS:         servers,
		Restart:     docker.Restart{Policy: docker.RestartAlways},
		Sysctls:     map[string]string{},
		StopTimeout: &stopTimeout,
		Healthcheck: true,
	}
	id, err := engine.Create(context.Background(), name, spec)
	if err != nil {
		return "", err
	}
	if err := engine.Start(context.Background(), id); err != nil {
		return "", err
	}
	slog.Info("tunnel connector " + name + " started (" + tunnelImage + ")")
	return id, nil
}

func tunnelRegistered(engine *docker.Engine, id string, since int64, wait time.Duration, shutdown context.Context) (bool, error) {
	deadline := time.Now().Add(wait)
	for {
		logged, err := engine.LastLogged(context.Background(), id, since, tunnelLogTail, tunnelRegisteredValue)
		if err != nil {
			return false, err
		}
		if logged != nil {
			return true, nil
		}
		if !time.Now().Before(deadline) {
			return false, nil
		}
		if shutdown.Err() != nil {
			return false, errTunnelCancelled
		}
		timer := time.NewTimer(tunnelRegisterInterval)
		select {
		case <-shutdown.Done():
			timer.Stop()
			return false, errTunnelCancelled
		case <-timer.C:
		}
	}
}

// tunnelRunning is our connectors that run, with the connector id each logged.
func tunnelRunning(engine *docker.Engine, known []runningConnector) ([]runningConnector, error) {
	ours, err := tunnelOurs(engine)
	if err != nil {
		return nil, err
	}
	running := []runningConnector{}
	for _, container := range ours {
		tokenHash, ok := container.Labels[tunnelTokenLabel]
		if !ok {
			continue
		}
		if container.State != docker.StateRunning {
			continue
		}
		details, err := engine.Inspect(context.Background(), container.ID)
		if err != nil {
			return nil, err
		}
		if details == nil {
			continue
		}
		same := -1
		for i, one := range known {
			if one.Container == container.ID && one.StartedAt == details.StartedAt {
				same = i
				break
			}
		}
		if same >= 0 {
			running = append(running, known[same])
			continue
		}
		var since int64
		if started, ok := details.Started(); ok {
			since = started.Unix()
		}
		logged, err := engine.LastLogged(context.Background(), container.ID, since, 0, tunnelConnectorID)
		if err != nil {
			return nil, err
		}
		if logged == nil {
			continue
		}
		words := strings.Fields(*logged)
		if len(words) == 0 {
			continue
		}
		running = append(running, runningConnector{
			Connector: proto.Connector{ID: words[0], TokenHash: tokenHash},
			Container: container.ID,
			StartedAt: details.StartedAt,
		})
	}
	return running, nil
}

// tunnelPause stops our connectors. If one won't stop, the stopped ones start again so the
// node isn't half out of the tunnel.
func tunnelPause(engine *docker.Engine) ([]string, error) {
	ours, err := tunnelOurs(engine)
	if err != nil {
		return nil, err
	}
	var stopped []string
	for _, container := range ours {
		if container.State != docker.StateRunning && container.State != docker.StateRestarting {
			continue
		}
		if err := engine.Stop(context.Background(), container.ID, tunnelStopTimeout); err != nil {
			tunnelResume(engine, stopped)
			return nil, err
		}
		stopped = append(stopped, container.ID)
	}
	if len(stopped) > 0 {
		slog.Info("tunnel connector stopped: this server takes no traffic until it is back")
	}
	return stopped, nil
}

func tunnelResume(engine *docker.Engine, ids []string) {
	started := false
	for _, id := range ids {
		if err := engine.Start(context.Background(), id); err != nil {
			slog.Warn("tunnel connector: " + err.Error())
			continue
		}
		started = true
	}
	if started {
		slog.Info("tunnel connector started again")
	}
}

func tunnelDropConnector(engine *docker.Engine, container docker.Summary) error {
	if container.State == docker.StateRunning || container.State == docker.StateRestarting {
		if err := engine.Stop(context.Background(), container.ID, tunnelStopTimeout); err != nil {
			return err
		}
	}
	if err := engine.Remove(context.Background(), container.ID); err != nil {
		return err
	}
	if err := engine.RemoveImage(context.Background(), container.ImageID); err != nil {
		slog.Warn(err.Error())
	}
	return nil
}

// tunnelDrained is whether a connector that started at started has served long enough for the
// one it replaces to go.
func tunnelDrained(started time.Time, now time.Time) bool {
	return now.Sub(started) >= tunnelDrain
}

// tunnelUnwantedLongEnough notes when a connector first became unwanted; true once that was
// tunnelDrain ago.
func tunnelUnwantedLongEnough(since *time.Time, now time.Time) bool {
	if since.IsZero() {
		*since = now
	}
	return now.Sub(*since) >= tunnelDrain
}

// tunnelHash tells whether a connector runs what is wanted now. It is hashed so the token never
// lands in a label.
func tunnelHash(image string, token string, dns *netip.Addr) string {
	identity := struct {
		Image       string
		Command     []string
		StopTimeout time.Duration `json:",format:units"`
		Token       string
		DNS         *netip.Addr
	}{image, tunnelCommand, tunnelStopTimeout, token, dns}
	// Strings, a duration and an address always encode.
	made, _ := json.Marshal(identity)
	return proto.SHA256Hex(made)[:32]
}
