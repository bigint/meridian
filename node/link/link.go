// Package link is the node's one socket to Meridian, the control socket. Down it come the desired
// state, which this publishes for the pass, and the live line's leases; up go the revision held
// and the live line's frames. A change that doesn't fit asks for the whole state again. Nothing it
// holds is saved: after a restart it asks for the whole state.
package link

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/bigint/meridian/node/agent"
	"github.com/bigint/meridian/node/client"
	"github.com/bigint/meridian/proto"
)

const (
	backoffBase = 1 * time.Second
	backoffMax  = 30 * time.Second
	// Meridian knows a machine once its first snapshot lands, 15 s apart by default.
	helloAgain = 10 * time.Second
)

var (
	errSilent  = fmt.Errorf("nothing from Meridian for %s", proto.SilentFor)
	errRefused = errors.New("refused by Meridian: the token was revoked")
)

// refused is Meridian turning the token away.
func refused(err error) bool {
	if errors.Is(err, errRefused) {
		return true
	}
	var upgrade *client.UpgradeError
	return errors.As(err, &upgrade) && upgrade.Refused()
}

// Latest is the desired state as the link last had it; nil until the first arrives.
type Latest struct {
	mu      sync.Mutex
	desired *proto.Desired
	// Signalled (capacity 1) when desired moves.
	moved chan struct{}
}

func newLatest() *Latest {
	return &Latest{moved: make(chan struct{}, 1)}
}

// set publishes desired and wakes whoever waits on Changed.
func (l *Latest) set(desired *proto.Desired) {
	l.mu.Lock()
	l.desired = desired
	l.mu.Unlock()
	select {
	case l.moved <- struct{}{}:
	default:
	}
}

// Changed is ready once the state has moved since the last Get. It is never closed.
func (l *Latest) Changed() <-chan struct{} {
	return l.moved
}

// Get is the latest state, and marks it seen.
func (l *Latest) Get() *proto.Desired {
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-l.moved:
	default:
	}
	return l.desired
}

type Link struct {
	dialer *client.Dialer
	hello  string
	held   *proto.Desired
	latest *Latest
	line   *agent.LineEnd
}

// session is where a session stands.
type session struct {
	// Waiting for the whole state: changes until then don't fit what is held.
	asked bool
	// Meridian took the hello: live frames may go.
	ready bool
	// When to say hello again, after Meridian didn't know this machine; nil when not waiting.
	helloAt <-chan time.Time
}

// New is the link, and the desired state it publishes.
func New(server proto.Config, machineID string, live *agent.LineEnd) (*Link, *Latest) {
	latest := newLatest()
	link := &Link{
		dialer: client.NewDialer(server),
		hello:  encode(proto.FromNode{Type: proto.FromNodeHello, MachineID: machineID}),
		latest: latest,
		line:   live,
	}
	return link, latest
}

func (l *Link) Run(ctx context.Context) {
	failures := 0
	for ctx.Err() == nil {
		heard := false
		err := l.session(ctx, &heard)
		l.line.Ready.Store(false)
		if ctx.Err() != nil {
			return
		}
		// A refused token waits the longest; a session that heard from Meridian starts the backoff
		// over.
		var delay time.Duration
		if refused(err) {
			failures = 0
			delay = proto.Backoff(client.MaxBackoff, client.MaxBackoff, 0)
			slog.Error("meridian refused the link; is the node token valid?",
				"error", err.Error(),
				"retry_in", delay.Truncate(time.Second).String())
		} else {
			if heard {
				failures = 0
			}
			delay = proto.Backoff(backoffBase, backoffMax, failures)
			failures++
			slog.Warn("link down",
				"error", err.Error(),
				"retry_in", delay.Truncate(time.Millisecond).String())
		}
		l.pause(ctx, delay)
	}
}

// pause drops what the live line hands over meanwhile: it would be stale by then.
func (l *Link) pause(ctx context.Context, delay time.Duration) {
	wake := time.NewTimer(delay)
	defer wake.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake.C:
			return
		case <-l.line.Frames:
		}
	}
}

func (l *Link) session(ctx context.Context, heard *bool) error {
	socket, err := l.dialer.Dial(ctx)
	if ctx.Err() != nil {
		if socket != nil {
			socket.Close()
		}
		return ctx.Err()
	}
	if err != nil {
		return err
	}
	err = l.serve(ctx, socket, heard)
	socket.Close()
	return err
}

func (l *Link) serve(ctx context.Context, socket *client.Socket, heard *bool) error {
	var revision *string
	if l.held != nil {
		held := l.held.Revision
		revision = &held
	}
	session := session{asked: revision == nil}
	if err := socket.Send(encode(proto.FromNode{Type: proto.FromNodeHave, Revision: revision})); err != nil {
		return err
	}
	if err := socket.Send(l.hello); err != nil {
		return err
	}
	silent := time.NewTimer(proto.SilentFor)
	defer silent.Stop()
	// Any message, pings included, shows Meridian is alive.
	alive := func() {
		*heard = true
		silent.Reset(proto.SilentFor)
	}
	for {
		// What Meridian says comes before what the live line hands over.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case message := <-socket.Reads:
			if err := l.read(socket, message, &session, alive); err != nil {
				return err
			}
			continue
		case <-socket.Pings:
			alive()
			continue
		default:
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case message := <-socket.Reads:
			if err := l.read(socket, message, &session, alive); err != nil {
				return err
			}
		case <-socket.Pings:
			alive()
		case <-silent.C:
			return errSilent
		case <-session.helloAt:
			session.helloAt = nil
			if err := socket.Send(l.hello); err != nil {
				return err
			}
		case frame := <-l.line.Frames:
			// Frames from before Meridian took the hello are stale.
			if session.ready {
				if err := socket.Send(frame); err != nil {
					return err
				}
			}
		}
	}
}

func (l *Link) read(socket *client.Socket, message client.Message, session *session, alive func()) error {
	if message.Err != nil {
		return message.Err
	}
	alive()
	if message.Type != websocket.MessageText {
		return nil
	}
	return l.handle(socket, message.Data, session)
}

func (l *Link) handle(socket *client.Socket, text []byte, session *session) error {
	var message proto.ToNode
	if err := json.Unmarshal(text, &message); err != nil {
		slog.Warn("skipped a message from Meridian that doesn't parse", "error", err.Error())
		return nil
	}
	var next proto.Desired
	fits := false
	switch message.Type {
	case proto.ToNodeDesired:
		next, fits = *message.Desired, true
	case proto.ToNodeChange:
		if session.asked {
			return nil
		}
		if l.held != nil {
			next, fits = l.held.Changed(*message.Change)
		}
	case proto.ToNodeReady:
		if !session.ready {
			session.ready = true
			l.line.Ready.Store(true)
			slog.Info("live line ready")
		}
		return nil
	case proto.ToNodeRejected:
		if session.helloAt == nil {
			slog.Info("meridian doesn't know this machine yet; saying hello again soon")
			session.helloAt = time.After(helloAgain)
		}
		return nil
	case proto.ToNodeRefused:
		return errRefused
	case proto.ToNodeWatch:
		// Leases count only once the hello is taken, and never wait: the next renewal does the job.
		if session.ready {
			select {
			case l.line.Watches <- message.Seconds:
			default:
				slog.Debug("watch dropped: the sampler is busy")
			}
		}
		return nil
	case proto.ToNodeTail:
		if session.ready && agent.IsContainerID(message.Container) {
			tail := agent.TailRequest{
				Container: message.Container,
				Seconds:   message.Seconds,
				Backlog:   message.Backlog,
			}
			select {
			case l.line.Tails <- tail:
			default:
				slog.Debug("tail dropped: the tailer is busy")
			}
		}
		return nil
	default:
		return nil
	}
	if !fits {
		slog.Warn("a change didn't fit the desired state held: asking for all of it")
		session.asked = true
		return socket.Send(encode(proto.FromNode{Type: proto.FromNodeHave}))
	}
	session.asked = false
	published := next
	l.latest.set(&published)
	l.held = &next
	return nil
}

// encode never fails: the messages are strings and numbers only.
func encode(message proto.FromNode) string {
	text, err := json.Marshal(message)
	if err != nil {
		return ""
	}
	return string(text)
}
