package desired

// The node's control socket also carries the agent's live line. It runs in four parts, so live
// traffic never holds up the desired state:
//   - the reader hands each message on, and drops a live frame the live part has no room for;
//   - the live part runs the AgentLine, whose lookups may wait on Postgres;
//   - the writer sends what control queued before what the live line queued;
//   - control, here, pushes the desired state.
//
// Any part ending ends them all.

import (
	"context"
	"encoding/json/v2"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/store"
)

const (
	havesWaiting = 4
	queued       = 4
	// framesWaiting: past this, live frames are dropped; a live page misses a beat rather
	// than control waiting.
	framesWaiting  = 64
	goodbyeTimeout = time.Second
	writeTimeout   = 10 * time.Second
	flushTimeout   = time.Second
)

// heard marks the node heard and puts off its silence, for every message, ping or pong.
// It is made before the socket, which calls it from its own reads; it does nothing until start.
type heard struct {
	mu      sync.Mutex
	server  *uuid.UUID
	silence *time.Timer
}

func newHeard() *heard {
	return &heard{}
}

func (h *heard) start(server uuid.UUID, silent func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.server = &server
	h.silence = time.AfterFunc(proto.SilentFor, silent)
}

func (h *heard) mark() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.server == nil {
		return
	}
	h.silence.Reset(proto.SilentFor)
	presence.Default.HeardNode(*h.server, store.Now())
}

func (h *heard) stop() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.silence != nil {
		h.silence.Stop()
	}
}

type inbound struct {
	haves  chan *string
	hellos chan string
	frames chan proto.AgentFrame
}

// run serves the socket until any of its parts ends.
func run(ctx context.Context, control *control, conn *websocket.Conn, heard *heard) {
	line, outgoing := control.handler.Live.OpenAgentLine(control.token, control.server)
	lineClosed := line.Closed()
	done, cancel := context.WithCancel(ctx)
	defer cancel()
	inbound := inbound{
		haves: make(chan *string, havesWaiting),
		// One hello waiting is as good as more: it's the same machine.
		hellos: make(chan string, 1),
		frames: make(chan proto.AgentFrame, framesWaiting),
	}
	queue := make(chan string, queued)
	// The reader ends once the node goes quiet past SilentFor, or the socket closes.
	heard.start(control.server, cancel)
	defer heard.stop()

	var parts sync.WaitGroup
	parts.Go(func() { read(done, cancel, conn, inbound, heard) })
	parts.Go(func() { live(ctx, done, line, inbound.hellos, inbound.frames) })
	parts.Go(func() { write(done, cancel, conn, queue, outgoing, lineClosed) })

	recheck := time.NewTicker(recheckToken)
	defer recheck.Stop()
	again := time.NewTicker(lookAgain)
	defer again.Stop()
	moved := control.handler.World.Changed()
loop:
	for {
		var message *proto.ToNode
		select {
		case <-done.Done():
			break loop
		case <-recheck.C:
			if !control.tokenStands(ctx) {
				// The live line says so to the node and closes, which ends the rest.
				line.Refuse()
			}
		case <-moved:
			moved = control.handler.World.Changed()
			var gone bool
			if message, gone = control.push(ctx); gone {
				break loop
			}
		case <-again.C:
			var gone bool
			if message, gone = control.push(ctx); gone {
				break loop
			}
		case revision := <-inbound.haves:
			message = control.have(ctx, revision)
		}
		if message == nil {
			continue
		}
		text, err := json.Marshal(message, json.Deterministic(true))
		if err != nil {
			continue
		}
		select {
		case <-done.Done():
			break loop
		case queue <- string(text):
		}
	}
	cancel()
	parts.Wait()
}

func read(done context.Context, cancel context.CancelFunc, conn *websocket.Conn, inbound inbound, heard *heard) {
	defer cancel()
	for {
		// Not bound to done: the writer says goodbye, then closes the socket, which ends this.
		kind, data, err := conn.Read(context.Background())
		if done.Err() != nil {
			return
		}
		heard.mark()
		if err != nil {
			return
		}
		if kind != websocket.MessageText {
			continue
		}
		var message proto.FromNode
		if err := json.Unmarshal(data, &message); err != nil {
			continue
		}
		switch message.Type {
		case proto.FromNodeHave:
			// Rare, and never dropped: control keeps up.
			select {
			case <-done.Done():
				return
			case inbound.haves <- message.Revision:
			}
		case proto.FromNodeHello:
			select {
			case inbound.hellos <- message.MachineID:
			default:
			}
		case proto.FromNodeStats:
			select {
			case inbound.frames <- proto.AgentFrame{Stats: message.Stats}:
			default:
			}
		case proto.FromNodeLogs:
			select {
			case inbound.frames <- proto.AgentFrame{Logs: message.Logs}:
			default:
			}
		}
	}
}

func live(ctx context.Context, done context.Context, line *hub.AgentLine, hellos <-chan string, frames <-chan proto.AgentFrame) {
	defer line.Close()
	for {
		select {
		case <-done.Done():
			return
		case machineID := <-hellos:
			line.Hello(ctx, machineID)
		case frame := <-frames:
			line.Frame(ctx, frame)
		}
	}
}

// write sends control's messages first; then the live line's, as long as it stays open.
func write(done context.Context, cancel context.CancelFunc, conn *websocket.Conn, queued <-chan string, outgoing <-chan string, lineClosed <-chan struct{}) {
	defer func() {
		cancel()
		goodbye(conn)
	}()
	pings := time.NewTicker(proto.PingEvery)
	defer pings.Stop()
	for {
		next, text := waitNext(done, queued, outgoing, lineClosed, pings.C)
		switch next {
		case nextStop:
			return
		case nextFlush:
			// Refused, or Meridian is going: say what's left, then hang up.
			flush(conn, outgoing)
			return
		case nextOutboxClosed:
			// Nothing more comes from the live line.
			outgoing = nil
		case nextPing:
			ping(conn)
		case nextText:
			if !send(conn, text) {
				return
			}
		}
	}
}

type next int

const (
	nextStop next = iota
	nextFlush
	nextOutboxClosed
	nextPing
	nextText
)

// waitNext waits for what to do, first of: done, control's message, the live line closing,
// the live line's message, a ping.
func waitNext(done context.Context, queued <-chan string, outgoing <-chan string, lineClosed <-chan struct{}, ping <-chan time.Time) (next, string) {
	select {
	case <-done.Done():
		return nextStop, ""
	default:
	}
	select {
	case text := <-queued:
		return nextText, text
	default:
	}
	select {
	case <-lineClosed:
		return nextFlush, ""
	default:
	}
	select {
	case text, open := <-outgoing:
		return fromLine(text, open)
	default:
	}
	select {
	case <-done.Done():
		return nextStop, ""
	case text := <-queued:
		return nextText, text
	case <-lineClosed:
		return nextFlush, ""
	case text, open := <-outgoing:
		return fromLine(text, open)
	case <-ping:
		return nextPing, ""
	}
}

func fromLine(text string, open bool) (next, string) {
	if !open {
		return nextOutboxClosed, ""
	}
	return nextText, text
}

func send(conn *websocket.Conn, text string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	return conn.Write(ctx, websocket.MessageText, []byte(text)) == nil
}

// ping sends a ping; its pong, read by the reader, marks the node heard. A ping that
// can't be written in time closes the socket.
func ping(conn *websocket.Conn) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		_ = conn.Ping(ctx)
	}()
}

func flush(conn *websocket.Conn, outgoing <-chan string) {
	for {
		select {
		case text, open := <-outgoing:
			if !open {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
			err := conn.Write(ctx, websocket.MessageText, []byte(text))
			cancel()
			if err != nil {
				return
			}
		default:
			return
		}
	}
}

func goodbye(conn *websocket.Conn) {
	closed := make(chan struct{})
	go func() {
		_ = conn.Close(websocket.StatusNormalClosure, "")
		close(closed)
	}()
	select {
	case <-closed:
	case <-time.After(goodbyeTimeout):
		_ = conn.CloseNow()
	}
}
