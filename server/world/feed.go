package world

// The feed takes the changes of finished transactions, in order, and swaps in the world they make.

import (
	"context"
	"log/slog"
	"time"

	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
	"github.com/google/uuid"
)

const channel = "changes"

// An older transaction with no change of its own may still hold newer ones back, and it sends no
// notification when it ends.
const lookAgainAfter = 100 * time.Millisecond

// Notifications only hurry the feed: one whose listener died unseen still catches up this often.
const catchUpEvery = 5 * time.Second

const keep = time.Hour
const forgetEvery = time.Minute

// Well inside keep, so a feed that couldn't read for this long loads afresh before any change
// it missed is gone.
const reloadAfter = 30 * time.Minute

const retry = time.Second

// Listen listens before the first load, so nothing committed after its snapshot goes unheard.
func Listen(ctx context.Context, st *store.Store) (*hub.Listener, error) {
	return hub.Listen(ctx, st, channel)
}

// Spawn runs the feed: it hears the listener's notifications and swaps each next world into worlds.
func Spawn(st *store.Store, worlds *Worlds, h *hub.Hub, listener *hub.Listener, t *tasks.Tasks) {
	group := t.Group("world")
	wake := make(chan struct{}, 1)
	ctx := group.Context()
	group.Go(func() { hear(ctx, listener, wake) })
	group.Go(func() { follow(ctx, st, worlds, h, wake) })
}

// hear wakes the feed: one wake stands for any number of notifications, so a burst makes one
// catch-up.
func hear(ctx context.Context, listener *hub.Listener, wake chan struct{}) {
	defer listener.Close()
	for {
		_, err := listener.Receive(ctx)
		if ctx.Err() != nil {
			return
		}
		// No notification is a connection dropped and made again: what was sent meanwhile is in
		// the table.
		if err != nil {
			slog.Warn("world: couldn't hear changes", "error", err.Error())
			if !hub.Sleep(ctx, retry) {
				return
			}
		}
		select {
		case wake <- struct{}{}:
		default:
		}
	}
}

func follow(ctx context.Context, st *store.Store, worlds *Worlds, h *hub.Hub, wake chan struct{}) {
	catchUp := time.NewTicker(catchUpEvery)
	defer catchUp.Stop()
	forget := time.NewTicker(forgetEvery)
	defer forget.Stop()
	caughtUp := time.Now()
	behind := false
	forgetOld := func() {
		if err := st.ForgetChanges(ctx, store.Now().Add(-keep)); err != nil {
			slog.Warn("world: couldn't forget old changes", "error", err.Error())
		}
	}
	// Both tick at once at first: the catch-up for what was sent between the listen and now.
	forgetOld()
	first := true
	for {
		if !first {
			var lookAgain <-chan time.Time
			if behind {
				lookAgain = time.After(lookAgainAfter)
			}
			select {
			case <-ctx.Done():
				return
			case <-forget.C:
				forgetOld()
				continue
			case <-wake:
			case <-catchUp.C:
			case <-lookAgain:
			}
		}
		first = false
		if ctx.Err() != nil {
			return
		}
		world := worlds.Now()
		var next *World
		var more bool
		var err error
		if time.Since(caughtUp) > reloadAfter {
			next, err = read(ctx, st)
			if err == nil {
				next.version = max(next.version, world.version)
				// What moved isn't known.
				h.RefreshAll()
				more = true
			}
		} else {
			next, more, err = take(ctx, st, world, h)
		}
		if err != nil {
			behind = false
			slog.Warn("world: couldn't catch up", "error", err.Error())
			continue
		}
		caughtUp = time.Now()
		behind = more
		if next != nil {
			worlds.set(next)
		}
	}
}

// take takes changes only from transactions below every running one, so one that commits late
// can't leave a change behind the cursor. True if changes remain past the cursor.
func take(ctx context.Context, st *store.Store, world *World, h *hub.Hub) (*World, bool, error) {
	rows, err := st.Read().Query(ctx,
		`SELECT xid::text::bigint, topic, key FROM changes
           WHERE xid > $1::bigint::text::xid8 AND xid < pg_snapshot_xmin(pg_current_snapshot())
           ORDER BY xid, id`, world.version)
	if err != nil {
		return nil, false, err
	}
	changed := newChanged()
	var version int64
	count := 0
	for rows.Next() {
		var topic string
		var key *uuid.UUID
		if err := rows.Scan(&version, &topic, &key); err != nil {
			rows.Close()
			return nil, false, err
		}
		changed.note(topic, key)
		count++
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	var next *World
	if count > 0 {
		next, err = world.apply(ctx, st, &changed, version)
		if err != nil {
			return nil, false, err
		}
		h.PublishHere(changed.topics(world, next))
	}
	cursor := world.version
	if next != nil {
		cursor = next.version
	}
	var more bool
	err = st.Read().QueryRow(ctx,
		"SELECT EXISTS (SELECT 1 FROM changes WHERE xid > $1::bigint::text::xid8)", cursor).Scan(&more)
	if err != nil {
		return nil, false, err
	}
	return next, more, nil
}
