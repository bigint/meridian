package reconcile

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/proto"
)

const (
	// probeEvery: each edge probes its few nearest others this often.
	probeEvery   = 15 * time.Second
	probeTimeout = 3 * time.Second
	// probeBodyMax: an edge answers its id, 36 bytes.
	probeBodyMax = 64
	// probesKept: results waiting to be reported, so a long silence doesn't grow them.
	probesKept = 64
)

// Prober probes other edges' public addresses, as Meridian names them, and keeps what it found
// until a report takes it.
type Prober struct {
	client  *http.Client
	mu      sync.Mutex
	targets []proto.ProbeTarget
	found   []proto.ProbeResult
}

func NewProber() *Prober {
	return &Prober{client: &http.Client{
		Timeout: probeTimeout,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			Proxy:             nil,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Set is the edges to probe from now on.
func (p *Prober) Set(targets []proto.ProbeTarget) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.targets = append([]proto.ProbeTarget(nil), targets...)
}

// Take is what was found since the last Take.
func (p *Prober) Take() []proto.ProbeResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	found := p.found
	p.found = nil
	return found
}

// Pending is whether there is something to report.
func (p *Prober) Pending() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.found) > 0
}

// Run probes every probeEvery until ctx ends.
func (p *Prober) Run(ctx context.Context) {
	ticker := time.NewTicker(probeEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		p.mu.Lock()
		targets := p.targets
		p.mu.Unlock()
		if len(targets) == 0 {
			continue
		}
		results := probeAll(ctx, p.client, targets)
		p.mu.Lock()
		p.found = append(p.found, results...)
		if len(p.found) > probesKept {
			p.found = p.found[len(p.found)-probesKept:]
		}
		p.mu.Unlock()
	}
}

// probeAll probes the targets at once; each is OK when its proxy answers its own id.
func probeAll(ctx context.Context, client *http.Client, targets []proto.ProbeTarget) []proto.ProbeResult {
	results := make([]proto.ProbeResult, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Go(func() {
			results[i] = proto.ProbeResult{Target: target.Server, OK: probeOne(ctx, client, target)}
		})
	}
	wg.Wait()
	return results
}

func probeOne(ctx context.Context, client *http.Client, target proto.ProbeTarget) bool {
	address := netip.AddrPortFrom(target.Address, 80)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address.String()+proto.EdgeHealthPath, nil)
	if err != nil {
		return false
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, probeBodyMax))
	if err != nil || response.StatusCode != http.StatusOK {
		return false
	}
	return strings.TrimSpace(string(body)) == target.Server.String()
}
