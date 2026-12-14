package agent

import (
	"context"
	"encoding/json/v2"
	"errors"
	"sync"
	"time"

	"github.com/bigint/meridian/proto"
)

const (
	// Each batch is a new ClickHouse part, so fewer is cheaper.
	shipEvery = 10 * time.Second
	// NDJSON before gzip: as much as Meridian takes in one batch.
	maxBatchBytes    = proto.MaxTelemetryBytes
	maxMetricsBuffer = 16 << 20
	// Room for the next batch while one is sent, so reading never waits on a send.
	maxEventsPending = 2 * maxBatchBytes
	eventsWaiting    = 64
)

// queuedPosition is the container line a row came from, which its shipping moves past.
type queuedPosition struct {
	Container string
	At        time.Time
}

type queued struct {
	Line     []byte
	Position *queuedPosition
}

// shipper queues rows by table and ships each table's in batches. Metrics and drops never wait;
// Log and request rows wait for room, so reading slows down rather than piling up.
type shipper struct {
	Logs chan queued
	HTTP chan queued
	// Guards Queues; never held across a send.
	Mu     sync.Mutex
	Queues map[proto.Table]*tableQueue
	// Signalled (capacity 1) when the queues changed outside the loop.
	Wake      chan struct{}
	Sender    *sender
	Positions *positions
	Shutdown  context.Context
	Batches   sync.WaitGroup
}

func newShipper(sender *sender, positions *positions, shutdown context.Context) *shipper {
	queues := map[proto.Table]*tableQueue{}
	for _, table := range proto.TableAll {
		queues[table] = &tableQueue{}
	}
	return &shipper{
		Logs:      make(chan queued, eventsWaiting),
		HTTP:      make(chan queued, eventsWaiting),
		Queues:    queues,
		Wake:      make(chan struct{}, 1),
		Sender:    sender,
		Positions: positions,
		Shutdown:  shutdown,
	}
}

func (s *shipper) wake() {
	select {
	case s.Wake <- struct{}{}:
	default:
	}
}

func (s *shipper) AddMetric(row proto.Row) {
	queued, ok := encode(row, nil)
	if !ok {
		s.Dropped(row.Table(), 1)
		return
	}
	s.Mu.Lock()
	if queue, ok := s.Queues[row.Table()]; ok {
		queue.Push(queued)
		s.trimMetrics(row.Table())
	}
	s.Mu.Unlock()
	s.wake()
}

// AddEvent queues a log or request row; false when ctx ended first.
func (s *shipper) AddEvent(ctx context.Context, row proto.Row, position queuedPosition) bool {
	queued, ok := encode(row, &position)
	if !ok {
		s.Dropped(row.Table(), 1)
		return true
	}
	queue := s.Logs
	if row.Table() == proto.TableHTTP {
		queue = s.HTTP
	}
	select {
	case queue <- queued:
		return true
	case <-ctx.Done():
		return false
	}
}

func (s *shipper) Dropped(table proto.Table, rows int64) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if queue, ok := s.Queues[table]; ok {
		queue.Drops.Count(rows)
	}
}

func (s *shipper) Health() map[proto.Table]proto.SourceHealth {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	health := make(map[proto.Table]proto.SourceHealth, len(s.Queues))
	for table, queue := range s.Queues {
		health[table] = proto.SourceHealth{
			LastBatchAt:   queue.LastBatchAt,
			RowsDropped1h: queue.Drops.LastHour(),
			LastError:     queue.LastError,
		}
	}
	return health
}

// retrying takes word that a batch failed and is tried again.
func (s *shipper) retrying(table proto.Table, reason string) {
	s.Mu.Lock()
	if queue, ok := s.Queues[table]; ok {
		queue.LastError = &reason
		queue.Retrying = true
	}
	s.Mu.Unlock()
	s.wake()
}

// done takes word that a batch has ended, as Send ended it.
func (s *shipper) done(table proto.Table, skipped int64, err error) {
	s.Mu.Lock()
	if queue, ok := s.Queues[table]; ok {
		queue.InFlight = false
		queue.Retrying = false
		var refused *refusedError
		switch {
		case err == nil:
			queue.Drops.Count(skipped)
			now := time.Now().UTC()
			queue.LastBatchAt = &now
			queue.LastError = nil
		case errors.As(err, &refused):
			text := refused.Error()
			queue.LastError = &text
			queue.Drops.Count(refused.rows)
		}
	}
	s.Mu.Unlock()
	s.wake()
}

func encode(row proto.Row, position *queuedPosition) (queued, bool) {
	line, err := json.Marshal(row)
	if err != nil {
		return queued{}, false
	}
	return queued{Line: append(line, '\n'), Position: position}, true
}

type tableQueue struct {
	Rows  []queued
	Bytes int
	// Zero when empty.
	First       time.Time
	InFlight    bool
	Retrying    bool
	LastBatchAt *time.Time
	LastError   *string
	Drops       drops
}

func (q *tableQueue) Push(row queued) {
	if len(q.Rows) == 0 {
		q.First = time.Now()
	}
	q.Bytes += len(row.Line)
	q.Rows = append(q.Rows, row)
}

func (q *tableQueue) PopFront() queued {
	row := q.Rows[0]
	q.Rows[0] = queued{}
	q.Rows = q.Rows[1:]
	return row
}

func (q *tableQueue) Due() (time.Time, bool) {
	if q.InFlight || len(q.Rows) == 0 {
		return time.Time{}, false
	}
	// A full batch has been due since its first row: a fresh now would land after dispatch's and
	// never ship.
	if q.Bytes >= maxBatchBytes {
		return q.First, true
	}
	return q.First.Add(shipEvery), true
}

func (q *tableQueue) Cut() []queued {
	size, n := 0, 0
	for _, row := range q.Rows {
		if n > 0 && size+len(row.Line) > maxBatchBytes {
			break
		}
		size += len(row.Line)
		n++
	}
	q.Bytes -= size
	batch := make([]queued, n)
	for i := range batch {
		batch[i] = q.PopFront()
	}
	q.First = time.Time{}
	if len(q.Rows) > 0 {
		q.First = time.Now()
	}
	return batch
}

// Run ships until shutdown, then waits for the batches in flight.
func (s *shipper) Run() {
	for {
		s.Mu.Lock()
		due, hasDue := s.nextDue()
		takesLogs := s.takes(proto.TableLogs)
		takesHTTP := s.takes(proto.TableHTTP)
		s.Mu.Unlock()

		var logs, http <-chan queued
		if takesLogs {
			logs = s.Logs
		}
		if takesHTTP {
			http = s.HTTP
		}
		var timer *time.Timer
		var fire <-chan time.Time
		if hasDue {
			timer = time.NewTimer(time.Until(due))
			fire = timer.C
		}
		stopped := false
		select {
		case <-s.Shutdown.Done():
			stopped = true
		case <-s.Wake:
		case row := <-logs:
			s.add(proto.TableLogs, row)
		case row := <-http:
			s.add(proto.TableHTTP, row)
		case <-fire:
		}
		if timer != nil {
			timer.Stop()
		}
		if stopped {
			break
		}
		s.dispatch()
	}
	s.Batches.Wait()
}

func (s *shipper) nextDue() (time.Time, bool) {
	var earliest time.Time
	found := false
	for _, queue := range s.Queues {
		due, ok := queue.Due()
		if ok && (!found || due.Before(earliest)) {
			earliest, found = due, true
		}
	}
	return earliest, found
}

func (s *shipper) takes(table proto.Table) bool {
	queue, ok := s.Queues[table]
	return ok && !queue.Retrying && queue.Bytes < maxEventsPending
}

func (s *shipper) add(table proto.Table, row queued) {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if queue, ok := s.Queues[table]; ok {
		queue.Push(row)
	}
}

// trimMetrics drops added's oldest rows first, then the other's, never added's newest row.
func (s *shipper) trimMetrics(added proto.Table) {
	other := proto.TableHostMetrics
	if added == proto.TableHostMetrics {
		other = proto.TableContainerMetrics
	}
	total := 0
	for _, table := range []proto.Table{added, other} {
		if queue, ok := s.Queues[table]; ok {
			total += queue.Bytes
		}
	}
	for _, step := range []struct {
		table proto.Table
		keep  int
	}{{added, 1}, {other, 0}} {
		queue, ok := s.Queues[step.table]
		if !ok {
			continue
		}
		var dropped int64
		for total > maxMetricsBuffer && len(queue.Rows) > step.keep {
			row := queue.PopFront()
			total -= len(row.Line)
			queue.Bytes -= len(row.Line)
			dropped++
		}
		if len(queue.Rows) == 0 {
			queue.First = time.Time{}
		}
		queue.Drops.Count(dropped)
	}
}

func (s *shipper) dispatch() {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	now := time.Now()
	for _, table := range proto.TableAll {
		queue := s.Queues[table]
		due, ok := queue.Due()
		if !ok || due.After(now) {
			continue
		}
		batch := queue.Cut()
		queue.InFlight = true
		s.Batches.Go(func() {
			skipped, err := s.Sender.Send(s.Shutdown, table, batch, s.Positions, s)
			s.done(table, skipped, err)
		})
	}
}
