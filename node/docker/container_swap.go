// A container replaced without a gap: the next one starts beside it, under its own name, then
// takes the container's name, and the one it replaced goes. A swap cut short is finished on the
// next start.

package docker

import (
	"context"
	"log/slog"
	"time"
)

// Swap is the names one swap moves through.
type Swap struct {
	Name string
	// The new one, until it takes Name.
	Next string
	// The replaced one, until it's gone.
	Old string
}

// Recover finishes a swap cut short: a next with no current one takes the name; otherwise it
// goes, as does any old one.
func (e *Engine) Recover(ctx context.Context, swap Swap) error {
	next, err := e.Inspect(ctx, swap.Next)
	if err != nil {
		return err
	}
	if next != nil {
		current, err := e.Inspect(ctx, swap.Name)
		if err != nil {
			return err
		}
		if current != nil {
			err = e.Remove(ctx, next.ID)
		} else {
			err = e.Rename(ctx, next.ID, swap.Name)
		}
		if err != nil {
			return err
		}
	}
	old, err := e.Inspect(ctx, swap.Old)
	if err != nil {
		return err
	}
	if old != nil {
		return e.Remove(ctx, old.ID)
	}
	return nil
}

// TakeOver has the next one, ready under swap.Next, take the name from current, which then stops
// and goes.
func (e *Engine) TakeOver(ctx context.Context, swap Swap, current string, stop time.Duration) error {
	if err := e.Rename(ctx, current, swap.Old); err != nil {
		return err
	}
	if err := e.Rename(ctx, swap.Next, swap.Name); err != nil {
		return err
	}
	slog.Info("the new " + swap.Name + " took over: stopping the old one")
	if err := e.Stop(ctx, current, stop); err != nil {
		return err
	}
	return e.Remove(ctx, current)
}
