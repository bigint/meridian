package github

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/bigint/meridian/server/githost"
)

// RedeliverEvery is how often missed deliveries are asked for again.
const RedeliverEvery = time.Hour

// lookBack: GitHub keeps deliveries three days.
const lookBack = 3 * 24 * time.Hour

// maxAttempts is how many tries of a delivery GitHub makes before it is left alone.
const maxAttempts = 3

// events is what the webhook acts on.
var events = []string{"push", "installation", "installation_repositories"}

// RedeliverMissed asks GitHub to send again each delivery that never reached Meridian, and
// says how many it asked for.
func RedeliverMissed(ctx context.Context, s *Handler) (int, error) {
	if _, ok := s.Git.App(); !ok {
		return 0, nil
	}
	since := time.Now().UTC().Add(-lookBack)
	deliveries, err := s.Git.Deliveries(ctx, since)
	if err != nil {
		return 0, err
	}
	byGUID := map[string][]githost.Delivery{}
	for _, delivery := range deliveries {
		if slices.Contains(events, delivery.Event) {
			byGUID[delivery.GUID] = append(byGUID[delivery.GUID], delivery)
		}
	}
	var missed []githost.Delivery
	for _, attempts := range byGUID {
		if len(attempts) >= maxAttempts {
			continue
		}
		if slices.ContainsFunc(attempts, githost.Delivery.Delivered) {
			continue
		}
		latest := attempts[0]
		for _, attempt := range attempts[1:] {
			if !attempt.DeliveredAt.Before(latest.DeliveredAt) {
				latest = attempt
			}
		}
		missed = append(missed, latest)
	}
	// Oldest first, so pushes to one branch arrive in order.
	slices.SortStableFunc(missed, func(a, b githost.Delivery) int {
		return a.DeliveredAt.Compare(b.DeliveredAt)
	})
	sent := 0
	for _, delivery := range missed {
		if err := s.Git.Redeliver(ctx, delivery.ID); err != nil {
			slog.Warn("ask GitHub to send a delivery again", "delivery", delivery.GUID, "error", err.Error())
			continue
		}
		sent++
	}
	return sent, nil
}
