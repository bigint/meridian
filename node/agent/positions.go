package agent

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/bigint/meridian/proto"
)

const (
	positionsFile = "/var/lib/meridian-node/ship.json"
	saveEvery     = 2 * time.Second
)

// positions are how far each container's logs have shipped, saved as RFC 3339 stamps by id.
type positions struct {
	// The follower reads while the shipper moves them; never held across a write.
	Mu    sync.Mutex
	State positionsState
}

type positionsState struct {
	Stamps map[string]time.Time
	Dirty  bool
	Warned bool
}

func loadPositions() *positions {
	stamps := map[string]time.Time{}
	text, err := os.ReadFile(positionsFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		slog.Warn("cannot read the shipped positions; starting without them",
			"path", positionsFile,
			"error", err.Error())
	default:
		if err := json.Unmarshal(text, &stamps); err != nil {
			slog.Warn("shipped positions are not valid JSON; starting without them",
				"path", positionsFile,
				"error", err.Error())
			stamps = map[string]time.Time{}
		}
	}
	return &positions{State: positionsState{Stamps: stamps}}
}

func (p *positions) Get(id string) (time.Time, bool) {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	at, ok := p.State.Stamps[id]
	return at, ok
}

func (p *positions) Advance(id string, at time.Time) {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	if current, ok := p.State.Stamps[id]; ok && !at.After(current) {
		return
	}
	p.State.Stamps[id] = at.UTC()
	p.State.Dirty = true
}

func (p *positions) Forget(ids []string) {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	for _, id := range ids {
		if _, ok := p.State.Stamps[id]; ok {
			delete(p.State.Stamps, id)
			p.State.Dirty = true
		}
	}
}

func (p *positions) Containers() []string {
	p.Mu.Lock()
	defer p.Mu.Unlock()
	ids := make([]string, 0, len(p.State.Stamps))
	for id := range p.State.Stamps {
		ids = append(ids, id)
	}
	return ids
}

// Run saves every few seconds; the last save is the caller's, once nothing can move a position.
func (p *positions) Run(ctx context.Context) {
	ticker := time.NewTicker(saveEvery)
	defer ticker.Stop()
	for {
		p.Save()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *positions) Save() {
	p.Mu.Lock()
	if !p.State.Dirty {
		p.Mu.Unlock()
		return
	}
	p.State.Dirty = false
	document, err := json.Marshal(p.State.Stamps)
	p.Mu.Unlock()
	if err == nil {
		err = proto.WriteAtomic(positionsFile, document)
	}
	p.Mu.Lock()
	defer p.Mu.Unlock()
	if err == nil {
		if p.State.Warned {
			slog.Info("shipped positions saved again", "path", positionsFile)
			p.State.Warned = false
		}
		return
	}
	// Tried again at the next save.
	p.State.Dirty = true
	if !p.State.Warned {
		slog.Warn("cannot save the shipped positions; a restart will re-read logs from where they were last saved",
			"path", positionsFile,
			"error", err.Error())
		p.State.Warned = true
	}
}
