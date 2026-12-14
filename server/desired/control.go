package desired

// A node's one socket. The node says which desired state it holds; it gets the whole state when
// that isn't the current one, then a Change whenever its state moves. Every message or pong from
// it marks it heard. The agent's live line shares it: see run.

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/agents"
	"github.com/bigint/meridian/server/servers"
)

const recheckToken = time.Minute

// lookAgain: desired state also moves with time; drops expire and a quiet node's units
// leave the routes.
const lookAgain = 30 * time.Second

func (s *Handler) handleControl(w http.ResponseWriter, r *http.Request) error {
	bearer, ok := servers.Bearer(r.Header)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	token, err := agents.Find(r.Context(), s.Store.Read(), bearer)
	if err != nil {
		slog.Error("control: token check failed", "error", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return nil
	}
	if token == nil || token.ServerID == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	server := *token.ServerID
	row, err := servers.Get(r.Context(), s.Store.Read(), server)
	if err != nil {
		slog.Error("control: server check failed", "error", err.Error())
		w.WriteHeader(http.StatusInternalServerError)
		return nil
	}
	if row == nil || row.DeletedAt != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return nil
	}
	heard := newHeard()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Nodes are no browsers: there is no origin to check.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
		OnPingReceived: func(context.Context, []byte) bool {
			heard.mark()
			return true
		},
		OnPongReceived: func(context.Context, []byte) {
			heard.mark()
		},
	})
	if err != nil {
		// Accept has answered the request.
		return nil
	}
	conn.SetReadLimit(proto.MaxControlBytes)
	run(context.WithoutCancel(r.Context()), newControl(s, *token, server), conn, heard)
	return nil
}

type control struct {
	handler *Handler
	token   agents.Token
	server  uuid.UUID
	// What the node holds, as far as this socket knows.
	sent *proto.Desired
	// The node asked and hasn't had its state yet: a new server may not be in the world yet.
	asked bool
}

func newControl(s *Handler, token agents.Token, server uuid.UUID) *control {
	return &control{handler: s, token: token, server: server}
}

// tokenStands: a failed check is no reason to hang up.
func (c *control) tokenStands(ctx context.Context) bool {
	token, err := agents.Get(ctx, c.handler.Store.Read(), c.token.ID)
	if err != nil {
		return true
	}
	return token != nil && token.RevokedAt == nil
}

// have: the node says which revision it holds. The message to send, if any.
func (c *control) have(ctx context.Context, revision *string) *proto.ToNode {
	c.asked = true
	c.sent = nil
	desired := c.desired(ctx)
	if desired == nil {
		return nil
	}
	c.asked = false
	c.sent = desired
	if revision != nil && *revision == desired.Revision {
		return nil
	}
	return &proto.ToNode{Type: proto.ToNodeDesired, Desired: desired}
}

// push is the message saying what moved, if anything did. gone: its server was removed and the
// node wasn't waiting for anything; let it go.
func (c *control) push(ctx context.Context) (message *proto.ToNode, gone bool) {
	if c.sent == nil && !c.asked {
		return nil, false
	}
	if _, ok := c.handler.World.Now().Server(c.server); !ok {
		// Its server was removed: the node keeps what it runs.
		return nil, !c.asked
	}
	desired := c.desired(ctx)
	if desired == nil {
		return nil, false
	}
	switch {
	case c.sent != nil && c.sent.Revision == desired.Revision:
		return nil, false
	case c.sent != nil:
		change := desired.ChangeFrom(*c.sent)
		message = &proto.ToNode{Type: proto.ToNodeChange, Change: &change}
	default:
		message = &proto.ToNode{Type: proto.ToNodeDesired, Desired: desired}
	}
	c.asked = false
	c.sent = desired
	return message, false
}

// desired is nil while the world doesn't have the server, or its state can't be built now.
func (c *control) desired(ctx context.Context) *proto.Desired {
	world := c.handler.World.Now()
	server, ok := world.Server(c.server)
	if !ok {
		return nil
	}
	desired, err := stateFor(ctx, world, c.handler.Store, c.handler.Vault, server, *c.handler.Started)
	if err != nil {
		slog.Warn("control: desired state", "server_id", c.server, "error", err.Error())
		return nil
	}
	return &desired
}
