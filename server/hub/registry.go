package hub

import (
	"context"
	"math"
	"time"

	"github.com/google/uuid"
)

const lease = 30 * time.Second
const renewGap = 5 * time.Second
const sendBuffer = 256

// ConnID names one line: a page, an agent or a peer.
type ConnID = uint64

// Outbox is one line's queue. A message that can't wait is dropped: nothing live is worth blocking
// the sender for.
type Outbox struct {
	messages chan string
	closed   context.Context
	cancel   context.CancelFunc
	// tag is a first line put before each message: a peer's link tells by it what the message
	// is for. Empty for a page's or an agent's line.
	tag string
}

// newOutbox is a line's queue and the channel its writer reads; it closes with parent.
func newOutbox(parent context.Context) (Outbox, <-chan string) {
	messages := make(chan string, sendBuffer)
	closed, cancel := context.WithCancel(parent)
	return Outbox{messages: messages, closed: closed, cancel: cancel}, messages
}

// tagged is the same line, each message after the tag.
func (o Outbox) tagged(tag string) Outbox {
	o.tag = tag
	return o
}

// Send queues the message, or drops it if the line is closed or full.
func (o Outbox) Send(message string) {
	if o.closed.Err() != nil {
		return
	}
	if o.tag != "" {
		message = o.tag + "\n" + message
	}
	select {
	case o.messages <- message:
	default:
	}
}

// Close closes the line; its writer sends what is queued, then hangs up.
func (o Outbox) Close() {
	o.cancel()
}

// Done is closed once the line is.
func (o Outbox) Done() <-chan struct{} {
	return o.closed.Done()
}

// isPeer is another replica's link, which passes what it gets on to that replica's browsers.
func (o Outbox) isPeer() bool {
	return o.tag != ""
}

// sets is the lines of each key.
type sets[K comparable] struct {
	byKey map[K]map[ConnID]Outbox
}

func newSets[K comparable]() sets[K] {
	return sets[K]{byKey: map[K]map[ConnID]Outbox{}}
}

func (s *sets[K]) add(key K, id ConnID, outbox Outbox) {
	set, ok := s.byKey[key]
	if !ok {
		set = map[ConnID]Outbox{}
		s.byKey[key] = set
	}
	set[id] = outbox
}

func (s *sets[K]) remove(key K, id ConnID) {
	set, ok := s.byKey[key]
	if !ok {
		return
	}
	delete(set, id)
	if len(set) == 0 {
		delete(s.byKey, key)
	}
}

func (s *sets[K]) empty() bool {
	return len(s.byKey) == 0
}

func (s *sets[K]) has(key K) bool {
	_, ok := s.byKey[key]
	return ok
}

func (s *sets[K]) send(key K, message string) {
	for _, outbox := range s.byKey[key] {
		outbox.Send(message)
	}
}

// sendRelayed sends a frame another replica relayed to this replica's browsers only: sent on to a
// peer, it would come back, and go round for as long as anyone watched.
func (s *sets[K]) sendRelayed(key K, message string) {
	for _, outbox := range s.byKey[key] {
		if !outbox.isPeer() {
			outbox.Send(message)
		}
	}
}

// lines is each line of the key once, by its id.
func (s *sets[K]) lines(key K) map[ConnID]Outbox {
	return s.byKey[key]
}

// members is the key's lines.
func (s *sets[K]) members(key K) []Outbox {
	set := s.byKey[key]
	out := make([]Outbox, 0, len(set))
	for _, outbox := range set {
		out = append(out, outbox)
	}
	return out
}

// reader is a page's line and the session that opened it.
type reader struct {
	session uuid.UUID
	outbox  Outbox
}

// leases are what agents were asked to send, and until when.
type leases struct {
	stats     map[uuid.UUID]time.Time
	statsSent map[uuid.UUID]time.Time
	tails     map[uuid.UUID]time.Time
	tailsSent map[uuid.UUID]time.Time
	traffic   map[uuid.UUID]time.Time
}

func newLeases() leases {
	return leases{
		stats:     map[uuid.UUID]time.Time{},
		statsSent: map[uuid.UUID]time.Time{},
		tails:     map[uuid.UUID]time.Time{},
		tailsSent: map[uuid.UUID]time.Time{},
		traffic:   map[uuid.UUID]time.Time{},
	}
}

// watch leases the server's stats; false when it was renewed within renewGap.
func (l *leases) watch(server uuid.UUID, now time.Time) bool {
	if sent, ok := l.statsSent[server]; ok && now.Sub(sent) < renewGap {
		return false
	}
	l.statsSent[server] = now
	l.stats[server] = now.Add(lease)
	return true
}

// tail lets a new reader always get through; renewals at most once per renewGap.
func (l *leases) tail(placement uuid.UUID, backlog uint32, now time.Time) bool {
	if backlog == 0 {
		if sent, ok := l.tailsSent[placement]; ok && now.Sub(sent) < renewGap {
			return false
		}
	}
	l.tailsSent[placement] = now
	l.tails[placement] = now.Add(lease)
	return true
}

// watchTraffic reads traffic from these servers' proxies.
func (l *leases) watchTraffic(servers []uuid.UUID, now time.Time) {
	until := now.Add(lease)
	for _, server := range servers {
		l.traffic[server] = until
	}
}

func (l *leases) trafficRead(server uuid.UUID, now time.Time) bool {
	until, ok := l.traffic[server]
	return ok && now.Before(until)
}

func (l *leases) statsLeft(server uuid.UUID, now time.Time) (time.Duration, bool) {
	return left(l.stats, server, now)
}

func (l *leases) tailLeft(placement uuid.UUID, now time.Time) (time.Duration, bool) {
	return left(l.tails, placement, now)
}

func (l *leases) sweep(now time.Time) {
	current := func(leases map[uuid.UUID]time.Time) {
		for key, until := range leases {
			if !until.After(now) {
				delete(leases, key)
			}
		}
	}
	recent := func(sent map[uuid.UUID]time.Time) {
		for key, at := range sent {
			if now.Sub(at) > lease {
				delete(sent, key)
			}
		}
	}
	current(l.stats)
	current(l.tails)
	current(l.traffic)
	recent(l.statsSent)
	recent(l.tailsSent)
}

// left is how long the key's lease still runs; false when it has none or it ran out.
func left(leases map[uuid.UUID]time.Time, key uuid.UUID, now time.Time) (time.Duration, bool) {
	until, ok := leases[key]
	if !ok {
		return 0, false
	}
	left := until.Sub(now)
	if left <= 0 {
		return 0, false
	}
	return left, true
}

// wholeSeconds rounds up, so an agent never stops before the lease does.
func wholeSeconds(left time.Duration) uint32 {
	seconds := uint64(left / time.Second)
	if left%time.Second > 0 {
		seconds++
	}
	if seconds > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(seconds)
}

// registry is every line this replica holds, by what it is for.
type registry struct {
	agents sets[uuid.UUID]
	tokens sets[uuid.UUID]
	stats  sets[uuid.UUID]
	logs   sets[uuid.UUID]
	// traffic is the fleet's: one set.
	traffic sets[struct{}]
	builds  sets[uuid.UUID]
	topics  sets[Topic]
	readers map[ConnID]reader
	leases  leases
}

func newRegistry() registry {
	return registry{
		agents:  newSets[uuid.UUID](),
		tokens:  newSets[uuid.UUID](),
		stats:   newSets[uuid.UUID](),
		logs:    newSets[uuid.UUID](),
		traffic: newSets[struct{}](),
		builds:  newSets[uuid.UUID](),
		topics:  newSets[Topic](),
		readers: map[ConnID]reader{},
		leases:  newLeases(),
	}
}
