package hub

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const writeTimeout = 10 * time.Second
const flushTimeout = time.Second

// CheckOrigin refuses another site, or this one over plain HTTP, so it can't open a stream with
// the user's cookie; no Origin means no browser.
func CheckOrigin(w http.ResponseWriter, r *http.Request, allowed string) bool {
	origin, ok := r.Header["Origin"]
	if ok && len(origin) > 0 && !strings.EqualFold(origin[0], allowed) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// Write sends a text message, giving up after writeTimeout.
func Write(ws *websocket.Conn, message string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	return ws.Write(ctx, websocket.MessageText, []byte(message)) == nil
}

// Read hands on each text message until reading fails or ctx ends; then the channel closes.
func Read(ctx context.Context, ws *websocket.Conn) <-chan string {
	received := make(chan string)
	go func() {
		defer close(received)
		for {
			kind, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			if kind != websocket.MessageText {
				continue
			}
			select {
			case received <- string(data):
			case <-ctx.Done():
				return
			}
		}
	}()
	return received
}

// Ping sends a ping without waiting for its pong: the pong counts as a read.
func Ping(ws *websocket.Conn) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
		defer cancel()
		_ = ws.Ping(ctx)
	}()
}

// Flush sends what is queued, each message within flushTimeout.
func Flush(ws *websocket.Conn, outbox <-chan string) {
	for {
		select {
		case message := <-outbox:
			ctx, cancel := context.WithTimeout(context.Background(), flushTimeout)
			err := ws.Write(ctx, websocket.MessageText, []byte(message))
			cancel()
			if err != nil {
				return
			}
		default:
			return
		}
	}
}

// Accept upgrades the request, without compression, for messages up to limit bytes; each pong
// calls ponged. A request that isn't an upgrade is answered here, with an error returned.
func Accept(w http.ResponseWriter, r *http.Request, limit int64, ponged func()) (*websocket.Conn, error) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Origins are checked before, by the routes that care.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled,
		OnPongReceived: func(context.Context, []byte) {
			if ponged != nil {
				ponged()
			}
		},
	})
	if err != nil {
		return nil, err
	}
	ws.SetReadLimit(limit)
	return ws, nil
}
