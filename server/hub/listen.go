package hub

import (
	"context"

	"github.com/bigint/meridian/server/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Listener is a connection that listens on Postgres channels, made again when it drops.
type Listener struct {
	store    *store.Store
	channels []string
	conn     *pgx.Conn
}

// Listen connects as the read pool does, outside it, and listens on the channels.
func Listen(ctx context.Context, st *store.Store, channels ...string) (*Listener, error) {
	listener := &Listener{store: st, channels: channels}
	if err := listener.connect(ctx); err != nil {
		return nil, err
	}
	return listener, nil
}

func (l *Listener) connect(ctx context.Context) error {
	conn, err := pgx.ConnectConfig(ctx, l.store.Read().Config().ConnConfig.Copy())
	if err != nil {
		return err
	}
	for _, channel := range l.channels {
		if _, err := conn.Exec(ctx, "LISTEN "+pgx.Identifier{channel}.Sanitize()); err != nil {
			_ = conn.Close(context.Background())
			return err
		}
	}
	l.conn = conn
	return nil
}

// Receive waits for the next notification. It returns nil and no error when the connection
// dropped, so what was sent meanwhile is lost; an error when it can't be made again.
func (l *Listener) Receive(ctx context.Context) (*pgconn.Notification, error) {
	if l.conn == nil {
		if err := l.connect(ctx); err != nil {
			return nil, err
		}
	}
	notification, err := l.conn.WaitForNotification(ctx)
	if err == nil {
		return notification, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	_ = l.conn.Close(context.Background())
	l.conn = nil
	return nil, nil
}

func (l *Listener) Close() {
	if l.conn != nil {
		_ = l.conn.Close(context.Background())
		l.conn = nil
	}
}
