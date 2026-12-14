package agent

import (
	"context"
	"encoding/json/v2"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

// remoteService is a request forwarded to another node's proxy, which logs it there.
const remoteService = "remote"

type requestTarget struct {
	ID  string
	IDs proto.IDs
}

// requestTargets are the containers by their 12-digit id.
type requestTargets map[string]requestTarget

// verdict is what becomes of a line.
type verdict int

const (
	verdictShip verdict = iota
	// Not the table's: never shipped, and no drop.
	verdictSkip
	// The table's, but it can't ship: a drop.
	verdictDrop
)

type requests struct {
	Docker  *docker.Engine
	Targets *atomic.Pointer[requestTargets]
	Cache   map[string]requestTarget
}

func newRequests(engine *docker.Engine, targets *atomic.Pointer[requestTargets]) *requests {
	return &requests{Docker: engine, Targets: targets, Cache: map[string]requestTarget{}}
}

// Row is the request row a proxy line makes, when the verdict is to ship it.
func (r *requests) Row(ts time.Time, message string) (proto.Row, verdict) {
	if !strings.Contains(message, `"`+proto.AccessMsg+`"`) {
		return nil, verdictSkip
	}
	var line proto.AccessLine
	if err := json.Unmarshal([]byte(message), &line); err != nil {
		// Cut at the message limit, most likely.
		if strings.Contains(message, `"msg":"`+proto.AccessMsg+`"`) {
			return nil, verdictDrop
		}
		return nil, verdictSkip
	}
	if line.Msg != proto.AccessMsg || line.Service == remoteService {
		return nil, verdictSkip
	}
	target, verdict := r.target(line.Target)
	if verdict != verdictShip {
		return nil, verdict
	}
	return proto.HTTPRow{
		Ts:         ts,
		Container:  target.ID,
		IDs:        target.IDs,
		Method:     line.Method,
		Host:       line.Host,
		Path:       line.Path,
		Query:      line.Query,
		Status:     line.Status,
		DurationUs: line.Duration / 1000,
		RxBytes:    line.ReqContentLength,
		TxBytes:    line.RespContentLength,
		ClientIP:   line.ClientIP,
		Country:    line.Country,
		UserAgent:  line.UserAgent,
		Proto:      line.Proto,
		CfRay:      line.CfRay,
		Trace:      line.Trace,
	}, verdictShip
}

// target inspects a target missing from the follower's map; Docker takes the 12-digit prefix.
func (r *requests) target(raw string) (requestTarget, verdict) {
	colon := strings.LastIndexByte(raw, ':')
	if colon < 0 {
		return requestTarget{}, verdictSkip
	}
	id := raw[:colon]
	if len(id) != 12 || !isHex(id) {
		return requestTarget{}, verdictSkip
	}
	target, known := (*r.Targets.Load())[id]
	if !known {
		target, known = r.Cache[id]
	}
	if !known {
		inspected, err := r.Docker.Inspect(context.Background(), id)
		if err != nil {
			// Docker failed: ask again next time.
			return requestTarget{}, verdictDrop
		}
		target = requestTarget{}
		if inspected != nil && strings.HasPrefix(inspected.ID, id) {
			target = requestTarget{ID: inspected.ID, IDs: labelIDs(inspected.Labels)}
		}
		r.Cache[id] = target
	}
	if target.ID == "" {
		return requestTarget{}, verdictDrop
	}
	if target.IDs.Service == uuid.Nil {
		return requestTarget{}, verdictSkip
	}
	return target, verdictShip
}
