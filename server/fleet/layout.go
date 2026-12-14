package fleet

import (
	"cmp"
	"slices"
	"strings"

	"github.com/google/uuid"
)

const quietItems = 3

// AttentionItem is a cell, or several quiet servers, that needs a look.
type AttentionItem struct {
	State    State
	AppID    *uuid.UUID
	ServerID *uuid.UUID
	Count    int
}

// Attention is what needs a look, most urgent first.
func (b Board) Attention() []AttentionItem {
	var items []AttentionItem
	type quietServer struct {
		id    uuid.UUID
		count int
	}
	var quiet []quietServer
	for _, cell := range b.All {
		switch cell.State {
		case StateMissing, StateStray:
			app, server := cell.AppID, cell.ServerID
			items = append(items, AttentionItem{
				State:    cell.State,
				AppID:    &app,
				ServerID: &server,
				Count:    1,
			})
		case StateStale:
			at := slices.IndexFunc(quiet, func(q quietServer) bool { return q.id == cell.ServerID })
			if at >= 0 {
				quiet[at].count++
			} else {
				quiet = append(quiet, quietServer{id: cell.ServerID, count: 1})
			}
		}
	}
	if len(quiet) > quietItems {
		items = append(items, AttentionItem{State: StateStale, Count: len(quiet)})
	} else {
		for _, q := range quiet {
			id := q.id
			items = append(items, AttentionItem{State: StateStale, ServerID: &id, Count: q.count})
		}
	}
	appName := func(item AttentionItem) string {
		if item.AppID == nil {
			return ""
		}
		return b.Apps[*item.AppID].Service
	}
	serverName := func(item AttentionItem) string {
		if item.ServerID == nil {
			return ""
		}
		host, ok := b.Servers[*item.ServerID]
		if !ok {
			return ""
		}
		return host.Name()
	}
	slices.SortStableFunc(items, func(x, y AttentionItem) int {
		return cmp.Or(
			cmp.Compare(x.State.attentionRank(), y.State.attentionRank()),
			strings.Compare(appName(x), appName(y)),
			strings.Compare(serverName(x), serverName(y)),
		)
	})
	return items
}

// StrayCounts is how many stray cells each server has.
func (b Board) StrayCounts() map[uuid.UUID]int {
	out := map[uuid.UUID]int{}
	for _, cell := range b.All {
		if cell.State == StateStray {
			out[cell.ServerID]++
		}
	}
	return out
}
