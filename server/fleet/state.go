package fleet

// A container on another version than its deployment's isn't drift: the node redeploys it on its
// own.

import "slices"

// State is a cell's drift state (DriftState in the web's types).
type State string

const (
	// StateInSync runs as Meridian placed it.
	StateInSync State = "in_sync"
	// StateMissing is placed here, but nothing runs.
	StateMissing State = "missing"
	// StateStray runs here, but Meridian didn't place it here.
	StateStray State = "stray"
	// StateStale: the server's agent has gone quiet.
	StateStale State = "stale"
	// StateUnknown: nothing to judge by; the agent never reported, or there is no release.
	StateUnknown State = "unknown"
)

// attentionOrder is most urgent first.
var attentionOrder = []State{StateMissing, StateStray, StateStale}

func (s State) attentionRank() int {
	if at := slices.Index(attentionOrder, s); at >= 0 {
		return at
	}
	return len(attentionOrder)
}

// decide is the cell's state, and whether it is shown at all; the first rule that holds wins.
func decide(assigned bool, versions []string, tagged bool, host Host) (State, bool) {
	if !host.Reporting {
		return StateUnknown, assigned
	}
	if host.Stale {
		return StateStale, true
	}
	if !assigned {
		return StateStray, len(versions) > 0
	}
	if len(versions) == 0 {
		return StateMissing, true
	}
	if !tagged {
		return StateUnknown, true
	}
	return StateInSync, true
}
