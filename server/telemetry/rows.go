package telemetry

// Only the service is taken from a row: anything on a node can set container labels.

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/world"
)

const (
	maxMessage   = 8 << 10
	maxPath      = 2 << 10
	maxUserAgent = 512
	maxTrace     = 256
	maxShort     = 1 << 10
	// As the proxy and `docker ps` show them.
	replicaLen = 12
)

const (
	seconds = "2006-01-02 15:04:05"
	millis  = "2006-01-02 15:04:05.000"
	nanos   = "2006-01-02 15:04:05.000000000"
)

type convert struct {
	Server   uuid.UUID
	Store    *store.Store
	Resolver *resolver
	// World is where each service's project is read, so rows follow a service moved to another
	// project.
	World *world.World
}

type converted struct {
	Rows    []byte
	Skipped int
}

// errBad is a row that is skipped.
var errBad = errors.New("bad telemetry row")

// timestamp is ts in UTC. One ClickHouse's DateTime can't hold is bad, and so is a row that sent
// no time at all.
func timestamp(ts time.Time) (time.Time, error) {
	ts = ts.UTC()
	if ts.Year() < 1970 || ts.Year() > 2105 {
		return time.Time{}, errBad
	}
	return ts, nil
}

func replica(container string) string {
	return proto.Cut(container, replicaLen)
}

// project is the service's project. A row with no service is the node's own, such as the
// proxy's. One for a service that never ran here is skipped, so a node can't file rows under
// another's.
func (c *convert) project(ctx context.Context, service uuid.UUID) (uuid.UUID, error) {
	if service == uuid.Nil {
		return uuid.Nil, nil
	}
	project := uuid.Nil
	if svc, ok := c.World.Service(service); ok {
		project = svc.Named.ProjectID
	}
	if project == uuid.Nil {
		return uuid.Nil, errBad
	}
	runs, err := c.Resolver.RunsOn(ctx, c.Store, c.Server, service)
	if err != nil {
		return uuid.Nil, err
	}
	if !runs {
		return uuid.Nil, errBad
	}
	return project, nil
}

func (c *convert) ids(ctx context.Context, ids proto.IDs) (uuid.UUID, uuid.UUID, error) {
	project, err := c.project(ctx, ids.Service)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	if ids.Service == uuid.Nil || ids.Deployment == uuid.Nil {
		return project, uuid.Nil, nil
	}
	of, err := c.Resolver.Deployment(ctx, c.Store, ids.Deployment)
	if err != nil {
		return uuid.Nil, uuid.Nil, err
	}
	deployment := uuid.Nil
	if of == ids.Service {
		deployment = ids.Deployment
	}
	return project, deployment, nil
}

func (c *convert) Hosts(body []byte) converted {
	var out converted
	for _, line := range lines(body) {
		var r proto.HostRow
		if json.Unmarshal(line, &r) != nil || r.MemUsed < 0 || r.MemTotal < 0 ||
			r.NetRx < 0 || r.NetTx < 0 || r.DiskUsed != nil && *r.DiskUsed < 0 {
			out.Skipped++
			continue
		}
		ts, err := timestamp(r.Ts)
		if err != nil {
			out.Skipped++
			continue
		}
		diskUsed := int64(0)
		if r.DiskUsed != nil {
			diskUsed = *r.DiskUsed
		}
		out.push(hostOut{
			Ts:       ts.Format(seconds),
			ServerID: c.Server,
			CPUCores: r.CPUCores,
			Cores:    r.Cores,
			MemUsed:  r.MemUsed,
			MemTotal: r.MemTotal,
			Load1:    r.Load1,
			DiskUsed: diskUsed,
			NetRx:    r.NetRx,
			NetTx:    r.NetTx,
		})
	}
	return out
}

func (c *convert) Containers(ctx context.Context, body []byte) (converted, error) {
	var out converted
	for _, line := range lines(body) {
		var r proto.ContainerRow
		if json.Unmarshal(line, &r) != nil || r.MemUsed < 0 || r.NetRx < 0 ||
			r.NetTx < 0 || r.DiskRead < 0 || r.DiskWrite < 0 {
			out.Skipped++
			continue
		}
		row, err := c.container(ctx, r)
		if err := out.take(row, err); err != nil {
			return converted{}, err
		}
	}
	return out, nil
}

func (c *convert) container(ctx context.Context, r proto.ContainerRow) (containerOut, error) {
	ts, err := timestamp(r.Ts)
	if err != nil {
		return containerOut{}, err
	}
	project, err := c.project(ctx, r.IDs.Service)
	if err != nil {
		return containerOut{}, err
	}
	return containerOut{
		Ts:        ts.Format(seconds),
		ServerID:  c.Server,
		ProjectID: project,
		ServiceID: r.IDs.Service,
		Replica:   replica(r.Container),
		CPUCores:  r.CPUCores,
		MemUsed:   r.MemUsed,
		NetRx:     r.NetRx,
		NetTx:     r.NetTx,
		DiskRead:  r.DiskRead,
		DiskWrite: r.DiskWrite,
	}, nil
}

func (c *convert) Logs(ctx context.Context, body []byte) (converted, error) {
	var out converted
	for _, line := range lines(body) {
		var r proto.LogRow
		if json.Unmarshal(line, &r) != nil {
			out.Skipped++
			continue
		}
		row, err := c.log(ctx, r)
		if err := out.take(row, err); err != nil {
			return converted{}, err
		}
	}
	return out, nil
}

func (c *convert) log(ctx context.Context, r proto.LogRow) (logOut, error) {
	ts, err := timestamp(r.Ts)
	if err != nil {
		return logOut{}, err
	}
	project, deployment, err := c.ids(ctx, r.IDs)
	if err != nil {
		return logOut{}, err
	}
	message := proto.Cut(r.Message, maxMessage)
	stream := "stdout"
	if r.Stream == proto.LogStreamStderr {
		stream = "stderr"
	}
	level, attributes := level(message, stream)
	return logOut{
		Ts:           ts.Format(nanos),
		ServerID:     c.Server,
		ProjectID:    project,
		ServiceID:    r.IDs.Service,
		DeploymentID: deployment,
		Replica:      replica(r.Container),
		Stream:       stream,
		Level:        level,
		Message:      message,
		Attributes:   attributes,
	}, nil
}

func (c *convert) Requests(ctx context.Context, body []byte) (converted, error) {
	var out converted
	for _, line := range lines(body) {
		var r proto.HTTPRow
		if json.Unmarshal(line, &r) != nil || r.DurationUs < 0 || r.RxBytes < 0 || r.TxBytes < 0 {
			out.Skipped++
			continue
		}
		row, err := c.request(ctx, r)
		if err := out.take(row, err); err != nil {
			return converted{}, err
		}
	}
	return out, nil
}

func (c *convert) request(ctx context.Context, r proto.HTTPRow) (httpOut, error) {
	ts, err := timestamp(r.Ts)
	if err != nil {
		return httpOut{}, err
	}
	project, deployment, err := c.ids(ctx, r.IDs)
	if err != nil {
		return httpOut{}, err
	}
	return httpOut{
		Ts:           ts.Format(millis),
		ServerID:     c.Server,
		ProjectID:    project,
		ServiceID:    r.IDs.Service,
		DeploymentID: deployment,
		Replica:      replica(r.Container),
		Method:       proto.Cut(r.Method, 16),
		Host:         proto.Cut(r.Host, maxShort),
		Path:         proto.Cut(r.Path, maxPath),
		Query:        proto.Cut(r.Query, maxPath),
		Status:       r.Status,
		DurationUs:   r.DurationUs,
		RxBytes:      r.RxBytes,
		TxBytes:      r.TxBytes,
		ClientIP:     proto.Cut(r.ClientIP, 64),
		Country:      proto.Cut(r.Country, 8),
		UserAgent:    proto.Cut(r.UserAgent, maxUserAgent),
		Proto:        proto.Cut(r.Proto, 16),
		CfRay:        proto.Cut(r.CfRay, 64),
		Trace:        proto.Cut(r.Trace, maxTrace),
	}, nil
}

// lines is the body's lines that aren't blank.
func lines(body []byte) [][]byte {
	var lines [][]byte
	for line := range bytes.SplitSeq(body, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

// take adds a converted row, counts a bad one as skipped, and passes on a store's error.
func (c *converted) take(row any, err error) error {
	if errors.Is(err, errBad) {
		c.Skipped++
		return nil
	}
	if err != nil {
		return err
	}
	c.push(row)
	return nil
}

func (c *converted) push(row any) {
	// A struct of numbers and strings always encodes.
	encoded, err := json.Marshal(row)
	if err != nil {
		return
	}
	c.Rows = append(c.Rows, encoded...)
	c.Rows = append(c.Rows, '\n')
}

type hostOut struct {
	Ts       string    `json:"ts"`
	ServerID uuid.UUID `json:"server_id"`
	CPUCores float64   `json:"cpu_cores"`
	Cores    uint32    `json:"cores"`
	MemUsed  int64     `json:"mem_used"`
	MemTotal int64     `json:"mem_total"`
	Load1    float64   `json:"load1"`
	DiskUsed int64     `json:"disk_used"`
	NetRx    int64     `json:"net_rx"`
	NetTx    int64     `json:"net_tx"`
}

type containerOut struct {
	Ts        string    `json:"ts"`
	ServerID  uuid.UUID `json:"server_id"`
	ProjectID uuid.UUID `json:"project_id"`
	ServiceID uuid.UUID `json:"service_id"`
	Replica   string    `json:"replica"`
	CPUCores  float64   `json:"cpu_cores"`
	MemUsed   int64     `json:"mem_used"`
	NetRx     int64     `json:"net_rx"`
	NetTx     int64     `json:"net_tx"`
	DiskRead  int64     `json:"disk_read"`
	DiskWrite int64     `json:"disk_write"`
}

type logOut struct {
	Ts           string            `json:"ts"`
	ServerID     uuid.UUID         `json:"server_id"`
	ProjectID    uuid.UUID         `json:"project_id"`
	ServiceID    uuid.UUID         `json:"service_id"`
	DeploymentID uuid.UUID         `json:"deployment_id"`
	Replica      string            `json:"replica"`
	Stream       string            `json:"stream"`
	Level        string            `json:"level"`
	Message      string            `json:"message"`
	Attributes   map[string]string `json:"attributes"`
}

type httpOut struct {
	Ts           string    `json:"ts"`
	ServerID     uuid.UUID `json:"server_id"`
	ProjectID    uuid.UUID `json:"project_id"`
	ServiceID    uuid.UUID `json:"service_id"`
	DeploymentID uuid.UUID `json:"deployment_id"`
	Replica      string    `json:"replica"`
	Method       string    `json:"method"`
	Host         string    `json:"host"`
	Path         string    `json:"path"`
	Query        string    `json:"query"`
	Status       uint16    `json:"status"`
	DurationUs   int64     `json:"duration_us"`
	RxBytes      int64     `json:"rx_bytes"`
	TxBytes      int64     `json:"tx_bytes"`
	ClientIP     string    `json:"client_ip"`
	Country      string    `json:"country"`
	UserAgent    string    `json:"user_agent"`
	Proto        string    `json:"proto"`
	CfRay        string    `json:"cf_ray"`
	Trace        string    `json:"trace"`
}
