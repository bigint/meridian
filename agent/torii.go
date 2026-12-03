package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
)

// maxTargetCache bounds the targets one Torii stream looked up itself.
const maxTargetCache = 1024

// toriiRequest is what the http table keeps of one of Torii's access lines:
// a JSON object with msg "Request" (torii/internal/accesslog).
type toriiRequest struct {
	Msg       string `json:"msg"`
	Service   string `json:"service"`
	Target    string `json:"target"` // <12-digit container id>:<port>
	Host      string `json:"host"`
	Path      string `json:"path"`
	Query     string `json:"query"`
	Method    string `json:"method"`
	Status    int64  `json:"status"`
	Duration  int64  `json:"duration"` // nanoseconds
	ClientIP  string `json:"client_ip"`
	Country   string `json:"country"`
	ReqBytes  int64  `json:"req_content_length"`
	RespBytes int64  `json:"resp_content_length"`
	UserAgent string `json:"user_agent"`
	Proto     string `json:"proto"`
	CFRay     string `json:"cf_ray"`
}

// requestShipper turns one Torii stream's access lines into http rows, filed
// under the container each request was proxied to.
type requestShipper struct {
	f      *follower
	source string            // Torii's container id, whose position the rows move
	cache  map[string]target // targets missing from the list, inspected here
}

func newRequestShipper(f *follower, source string) *requestShipper {
	return &requestShipper{f: f, source: source, cache: map[string]target{}}
}

// row turns l into an http row when it is a request Torii proxied to one of
// this node's service containers. Torii's own lines, requests forwarded to
// another node ("remote", whose Torii logs them), and requests to a target
// that is not a service's container (Torii's control service, meridian:80)
// are skipped: they were never the table's. A request line that cannot be
// read, or whose container cannot be found, is dropped and counted.
func (r *requestShipper) row(ctx context.Context, _ *followed, l logLine) (any, verdict) {
	if !strings.Contains(l.M, `"Request"`) {
		return nil, skipLine
	}
	var req toriiRequest
	if err := json.Unmarshal([]byte(l.M), &req); err != nil {
		if strings.Contains(l.M, `"msg":"Request"`) {
			return nil, dropLine // cut at 8 KiB, most likely
		}
		return nil, skipLine
	}
	if req.Msg != "Request" || req.Service == "remote" {
		return nil, skipLine
	}
	t, v := r.target(ctx, req.Target)
	if v != shipRow {
		return nil, v
	}
	return httpRow{
		TS:         l.at.UTC(),
		Container:  t.id,
		ids:        t.ids,
		Method:     req.Method,
		Host:       req.Host,
		Path:       req.Path,
		Query:      req.Query,
		Status:     uint16(min(max(req.Status, 0), math.MaxUint16)),
		DurationUS: uint64(max(req.Duration, 0)) / 1000,
		RxBytes:    uint64(max(req.ReqBytes, 0)),
		TxBytes:    uint64(max(req.RespBytes, 0)),
		ClientIP:   req.ClientIP,
		Country:    req.Country,
		UserAgent:  req.UserAgent,
		Proto:      req.Proto,
		CFRay:      req.CFRay,
		Source:     r.source,
	}, shipRow
}

// target is the container a Torii target names: from the follower's map (the
// latest list, and containers gone within the hour), else inspected (Docker
// takes the 12-digit prefix) and remembered. A target that is not
// container-shaped, or a container without a service id, is skipped; one
// that cannot be found is dropped.
func (r *requestShipper) target(ctx context.Context, raw string) (target, verdict) {
	i := strings.LastIndexByte(raw, ':')
	if i != 12 || !isHex(raw[:i]) {
		return target{}, skipLine
	}
	id := raw[:i]
	t, ok := target{}, false
	if m := r.f.targets.Load(); m != nil {
		t, ok = (*m)[id]
	}
	if !ok {
		t, ok = r.cache[id]
	}
	if !ok {
		ictx, cancel := context.WithTimeout(ctx, dockerTimeout)
		in, err := r.f.docker.inspectContainer(ictx, id)
		cancel()
		switch {
		case err == nil && strings.HasPrefix(in.ID, id):
			t = target{id: in.ID, ids: labelIDs(in.Config.Labels)}
		case err != nil && !errors.Is(err, errNotFound):
			return target{}, dropLine // Docker failed: ask again next time
		}
		if len(r.cache) >= maxTargetCache {
			clear(r.cache)
		}
		r.cache[id] = t
	}
	switch {
	case t.id == "":
		return t, dropLine
	case t.ids.Service == 0:
		return t, skipLine
	}
	return t, shipRow
}
