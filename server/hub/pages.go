package hub

import (
	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// StreamKind is what a page reads.
type StreamKind int

const (
	StreamTopics StreamKind = iota
	StreamBuild
	StreamStats
	StreamLogs
	// StreamTraffic is the fleet's proxies.
	StreamTraffic
)

// Stream is what one page reads: its topics, a build (ID), a server (ID) or placements.
type Stream struct {
	Kind       StreamKind
	Topics     []Topic
	ID         uuid.UUID
	Placements []Placement
}

// Page is one page's line, open from Join until Leave.
type Page struct {
	id     connID
	stream Stream
	// Outbox is what the page is sent; its writer reads Outgoing.
	Outbox   Outbox
	Outgoing <-chan string
}

// Join opens a page's line for the stream, confirms it, and asks the agents for what it reads,
// backlog included.
func (h *Hub) Join(stream Stream, session uuid.UUID) *Page {
	outbox, outgoing := h.newOutbox()
	page := &Page{id: h.nextID(), stream: stream, Outbox: outbox, Outgoing: outgoing}
	h.mu.Lock()
	registry := &h.registry
	switch stream.Kind {
	case StreamTopics:
		for _, topic := range stream.Topics {
			registry.topics.add(topic, page.id, outbox)
		}
	case StreamBuild:
		registry.builds.add(stream.ID, page.id, outbox)
	case StreamStats:
		registry.stats.add(stream.ID, page.id, outbox)
	case StreamTraffic:
		registry.traffic.add(struct{}{}, page.id, outbox)
	case StreamLogs:
		for _, placement := range stream.Placements {
			registry.logs.add(placement.ID, page.id, outbox)
		}
	}
	registry.readers[page.id] = reader{session: session, outbox: outbox}
	h.mu.Unlock()
	outbox.Send(confirmMessage)
	h.Renew(page, proto.Backlog)
	return page
}

// Renew renews the leases of what the page reads; backlog is how many past lines a new reader
// gets.
func (h *Hub) Renew(page *Page, backlog uint32) {
	stream := page.stream
	switch stream.Kind {
	case StreamStats:
		h.watch(stream.ID)
	case StreamTraffic:
		h.watchTraffic(stream.Placements)
		// Live only: traffic drops history.
		for _, proxy := range stream.Placements {
			h.tail(proxy, 0, true)
		}
	case StreamLogs:
		for _, placement := range stream.Placements {
			h.tail(placement, backlog, false)
		}
	}
}

// Leave closes the page's line.
func (h *Hub) Leave(page *Page) {
	stream := page.stream
	h.mu.Lock()
	registry := &h.registry
	delete(registry.readers, page.id)
	switch stream.Kind {
	case StreamTopics:
		for _, topic := range stream.Topics {
			registry.topics.remove(topic, page.id)
		}
	case StreamBuild:
		registry.builds.remove(stream.ID, page.id)
	case StreamStats:
		registry.stats.remove(stream.ID, page.id)
	case StreamTraffic:
		registry.traffic.remove(struct{}{}, page.id)
	case StreamLogs:
		for _, placement := range stream.Placements {
			registry.logs.remove(placement.ID, page.id)
		}
	}
	h.mu.Unlock()
	page.Outbox.Close()
}
