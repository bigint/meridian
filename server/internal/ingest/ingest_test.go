package ingest_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/agents"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

// web1 is the v0.1 fixture snapshot: web-1, five containers.
func web1(t *testing.T) map[string]any {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "testdata", "snapshots", "web-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

type world struct {
	t     *testing.T
	st    *store.Store
	q     *db.Queries
	svc   *ingest.Service
	now   time.Time
	web1  db.AgentToken // a per-server token
	fleet db.AgentToken
}

func newWorld(t *testing.T) *world {
	t.Helper()
	st := storetest.NewSeeded(t)
	w := &world{t: t, st: st, q: db.New(st.ReadDB()), now: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)}
	w.svc = &ingest.Service{Store: st, Now: func() time.Time { return w.now }}
	w.web1 = w.token("web-1", false)
	w.fleet = w.token("homelab", true)
	return w
}

func (w *world) token(label string, fleet bool) db.AgentToken {
	w.t.Helper()
	var row db.AgentToken
	err := w.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		var err error
		row, _, err = agents.Create(context.Background(), db.New(tx), label, fleet, w.now)
		return err
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return row
}

func (w *world) ingest(payload map[string]any, token db.AgentToken) (db.Server, error) {
	w.t.Helper()
	raw, _ := json.Marshal(payload)
	snap, err := ingest.Parse(raw)
	if err != nil {
		w.t.Fatal(err)
	}
	if errs := snap.Errors(); len(errs) > 0 {
		w.t.Fatalf("invalid snapshot: %v", errs)
	}
	if _, err := w.svc.Apply(context.Background(), snap, token.ID); err != nil {
		return db.Server{}, err
	}
	server, err := w.q.GetServerByMachineID(context.Background(), sql.NullString{String: snap.MachineID, Valid: true})
	if err != nil {
		w.t.Fatal(err)
	}
	return server, nil
}

func (w *world) placements(serverID int64) []db.ListPlacementsShownRow {
	w.t.Helper()
	rows, err := w.q.ListPlacementsShown(context.Background(), serverID)
	if err != nil {
		w.t.Fatal(err)
	}
	return rows
}

func TestClaimsTheGitServerByShortHostnameAndBindsAPerServerToken(t *testing.T) {
	w := newWorld(t)
	server, err := w.ingest(web1(t), w.web1)
	if err != nil {
		t.Fatal(err)
	}
	if server.Name != "web-1.example.com" {
		t.Fatalf("claimed %q, want web-1.example.com", server.Name)
	}
	if server.Labels["region"] != "sgp" || server.Labels["provider"] != "example" || len(server.Labels) != 2 {
		t.Fatalf("labels = %v", server.Labels)
	}
	token, _ := w.q.GetAgentToken(context.Background(), w.web1.ID)
	if token.ServerID.Int64 != server.ID {
		t.Fatalf("token bound to %v, want %d", token.ServerID, server.ID)
	}
	if !token.LastUsedAt.Valid {
		t.Fatal("last_used_at not set")
	}
}

func TestPlacementsAreUpsertedAndGoneContainersDeleted(t *testing.T) {
	w := newWorld(t)
	payload := web1(t)
	server, _ := w.ingest(payload, w.web1)
	if n := len(w.placements(server.ID)); n != 5 {
		t.Fatalf("%d placements, want 5", n)
	}

	containers := payload["containers"].([]any)
	payload["containers"] = containers[1:] // aaa111 is gone
	w.ingest(payload, w.web1)
	rows := w.placements(server.ID)
	if len(rows) != 4 {
		t.Fatalf("%d placements, want 4", len(rows))
	}
	for _, r := range rows {
		if r.ContainerID == "aaa111" {
			t.Fatal("aaa111 should be gone")
		}
	}
}

func TestATruncatedSnapshotKeepsPlacementsItDidntMention(t *testing.T) {
	w := newWorld(t)
	payload := web1(t)
	server, _ := w.ingest(payload, w.web1)
	payload["containers"] = payload["containers"].([]any)[:1]
	payload["truncated"] = true
	w.ingest(payload, w.web1)
	if n := len(w.placements(server.ID)); n != 5 {
		t.Fatalf("%d placements, want 5", n)
	}
}

func TestContainersMapToAppsByServiceAndDestination(t *testing.T) {
	w := newWorld(t)
	server, _ := w.ingest(web1(t), w.web1)
	apps := map[string]int64{}
	for _, r := range w.placements(server.ID) {
		apps[r.ContainerID] = r.ServiceID.Int64
	}
	if apps["aaa111"] != 3 || apps["bbb222"] != 2 {
		t.Fatalf("app ids = %v, want aaa111→3 (web production), bbb222→2 (blog)", apps)
	}
	if apps["ccc333"] != 0 || apps["ddd444"] != 0 {
		t.Fatalf("unknown service and the proxy map to no app: %v", apps)
	}
}

func TestAReportThatChangesNothingWritesNoPlacement(t *testing.T) {
	w := newWorld(t)
	payload := web1(t)
	w.ingest(payload, w.web1)

	// Count every placement written from here on.
	err := w.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`CREATE TABLE placement_writes (placement_id integer);
			CREATE TRIGGER placement_inserted AFTER INSERT ON placements BEGIN INSERT INTO placement_writes VALUES (NEW.id); END;
			CREATE TRIGGER placement_updated AFTER UPDATE ON placements BEGIN INSERT INTO placement_writes VALUES (NEW.id); END;`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	writes := func() int {
		var n int
		if err := w.st.ReadDB().QueryRow(`SELECT COUNT(*) FROM placement_writes`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	w.now = w.now.Add(15 * time.Second)
	raw, _ := json.Marshal(payload)
	snap, _ := ingest.Parse(raw)
	changed, err := w.svc.Apply(context.Background(), snap, w.web1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("a repeat report should change nothing a page draws")
	}
	if n := writes(); n != 0 {
		t.Fatalf("%d placements rewritten, want 0", n)
	}

	// Only the container that changed is written again.
	payload["containers"].([]any)[0].(map[string]any)["health"] = "unhealthy"
	w.now = w.now.Add(15 * time.Second)
	w.ingest(payload, w.web1)
	if n := writes(); n != 1 {
		t.Fatalf("%d placements rewritten, want 1", n)
	}
}

func TestAPerServerTokenCantReportForAnotherMachine(t *testing.T) {
	w := newWorld(t)
	w.ingest(web1(t), w.web1)
	other := web1(t)
	other["machine_id"] = "m-other"
	other["hostname"] = "web-2"
	raw, _ := json.Marshal(other)
	snap, _ := ingest.Parse(raw)
	errs, err := w.svc.Check(context.Background(), snap, w.web1)
	if err != nil {
		t.Fatal(err)
	}
	if len(errs) != 1 || !strings.HasPrefix(errs[0], "This token belongs to another server") {
		t.Fatalf("errors = %v", errs)
	}
	if _, err := w.svc.Apply(context.Background(), snap, w.web1.ID); err == nil {
		t.Fatal("the job must refuse it too")
	}
}

func TestAFleetTokenCantReportForAServerWithATokenOfItsOwn(t *testing.T) {
	w := newWorld(t)
	w.ingest(web1(t), w.web1)
	raw, _ := json.Marshal(web1(t))
	snap, _ := ingest.Parse(raw)
	errs, _ := w.svc.Check(context.Background(), snap, w.fleet)
	if len(errs) != 1 || !strings.HasPrefix(errs[0], "This server has a token of its own") {
		t.Fatalf("errors = %v", errs)
	}
}

func TestAFleetTokenIdentifiesServersByMachineID(t *testing.T) {
	w := newWorld(t)
	a := web1(t)
	a["machine_id"], a["hostname"] = "m1", "web-1"
	b := web1(t)
	b["machine_id"], b["hostname"] = "m2", "web-2"
	sa, _ := w.ingest(a, w.fleet)
	sb, _ := w.ingest(b, w.fleet)
	if sa.ID == sb.ID || sa.Name != "web-1.example.com" || sb.Name != "web-2.example.com" {
		t.Fatalf("fleet servers: %q and %q", sa.Name, sb.Name)
	}
	token, _ := w.q.GetAgentToken(context.Background(), w.fleet.ID)
	if token.ServerID.Valid {
		t.Fatal("a fleet token never belongs to one server")
	}
}

func TestAHostnameThatIsntAHostNameIsRefused(t *testing.T) {
	for _, host := range []string{"web-9<%= `id` %>", "web-9\nenv: {}", "web 9"} {
		p := map[string]any{"machine_id": "m", "hostname": host, "containers": []any{}}
		raw, _ := json.Marshal(p)
		snap, _ := ingest.Parse(raw)
		if errs := snap.Errors(); len(errs) == 0 {
			t.Errorf("%q accepted", host)
		}
	}
	raw, _ := json.Marshal(map[string]any{"machine_id": "m", "hostname": "ip-10-0-0-5.ec2.internal", "containers": []any{}})
	snap, _ := ingest.Parse(raw)
	if errs := snap.Errors(); len(errs) != 0 {
		t.Fatalf("valid host refused: %v", errs)
	}
}

func TestAnAgentAtAnIPGitDoesntListNeverClaimsAnotherIPsServer(t *testing.T) {
	w := newWorld(t)
	var gitID int64
	w.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		r, err := db.New(tx).CreateAgentServer(context.Background(), db.CreateAgentServerParams{Name: "10.0.0.5", Hostname: "10.0.0.5", CreatedAt: store.Time{Time: w.now}, UpdatedAt: store.Time{Time: w.now}})
		gitID = r.ID
		return err
	})
	p := web1(t)
	p["machine_id"], p["hostname"] = "m-9", "10.0.0.9"
	server, _ := w.ingest(p, w.fleet)
	if server.ID == gitID {
		t.Fatal("10.0.0.9 claimed 10.0.0.5's server")
	}
}

func TestARebuiltMachineTakesBackTheServerGitPlacesOnceTheOldOneIsSilent(t *testing.T) {
	w := newWorld(t)
	old := web1(t)
	old["hostname"] = "web-1.example.com"
	first, _ := w.ingest(old, w.fleet)

	rebuilt := web1(t)
	rebuilt["machine_id"], rebuilt["hostname"] = "rebuilt", "web-1.example.com"
	w.now = w.now.Add(time.Minute)
	early, _ := w.ingest(rebuilt, w.fleet)
	if early.ID == first.ID {
		t.Fatal("taken over while the old machine may be alive")
	}

	w.now = w.now.Add(11 * time.Minute)
	later, _ := w.ingest(rebuilt, w.fleet)
	if later.ID != first.ID {
		t.Fatalf("not taken back after 10 silent minutes: got server %d, want %d", later.ID, first.ID)
	}
	if _, err := w.q.GetServer(context.Background(), early.ID); err == nil {
		t.Fatal("the rebuild's own row should be gone once it moved onto Git's")
	}
}

func TestASilentServerGitDoesntPlaceIsNeverTakenOver(t *testing.T) {
	w := newWorld(t)
	lone := map[string]any{"machine_id": "m-old", "hostname": "spare", "containers": []any{}}
	first, _ := w.ingest(lone, w.fleet)
	w.now = w.now.Add(24 * time.Hour)
	second, _ := w.ingest(map[string]any{"machine_id": "m-new", "hostname": "spare", "containers": []any{}}, w.fleet)
	if second.ID == first.ID {
		t.Fatal("a silent server Git doesn't place was taken over")
	}
}

func TestTheAgentsIntervalIsKeptAndNonsenseIgnored(t *testing.T) {
	for raw, want := range map[string]int{`60`: 60, `0`: 0, `86401`: 0, `15.0`: 0, `"15"`: 0, `null`: 0} {
		body := []byte(`{"machine_id":"m","hostname":"h","containers":[],"interval_seconds":` + raw + `}`)
		snap, _ := ingest.Parse(body)
		if snap.Interval != want {
			t.Errorf("interval %s = %d, want %d", raw, snap.Interval, want)
		}
	}
}

func TestAgentsCanReportTheirLocationAsLabels(t *testing.T) {
	w := newWorld(t)
	server, _ := w.ingest(map[string]any{"machine_id": "m1", "hostname": "staging-1", "labels": map[string]any{"lat": "48.85", "lng": "2.35"}, "containers": []any{}}, w.fleet)
	if !server.Latitude.Valid || server.Latitude.Float64 != 48.85 || server.Longitude.Float64 != 2.35 {
		t.Fatalf("location = %v %v", server.Latitude, server.Longitude)
	}
}

func TestBodiesThatArentSnapshotsAreRefused(t *testing.T) {
	for body, want := range map[string]string{
		`not json`: "Body must be JSON",
		`[]`:       "Machine can't be blank",
		`{"machine_id":"m","hostname":"h","containers":{}}`:             "Containers must be a list",
		`{"machine_id":"m","hostname":"h","containers":[],"labels":[]}`: "Labels must be an object",
	} {
		snap, err := ingest.Parse([]byte(body))
		if err != nil {
			if !errors.Is(err, ingest.ErrNotJSON) || want != ingest.NotJSON {
				t.Errorf("%s: %v", body, err)
			}
			continue
		}
		if errs := snap.Errors(); !contains(errs, want) {
			t.Errorf("%s: errors %v, want %q", body, errs, want)
		}
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// The endpoint.

type endpoint struct {
	*world
	in      *ingest.Ingest
	web1Raw string
}

func newEndpoint(t *testing.T) *endpoint {
	w := newWorld(t)
	e := &endpoint{world: w, in: &ingest.Ingest{Service: w.svc, Now: func() time.Time { return w.now }}}
	// The world made its tokens without keeping their values; make one we know.
	err := w.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		row, raw, err := agents.Create(context.Background(), db.New(tx), "endpoint", false, w.now)
		e.web1, e.web1Raw = row, raw
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *endpoint) post(token string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/agent/snapshots", bytes.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	e.in.ServeHTTP(rec, r)
	return rec
}

func TestTheEndpointAcceptsAValidSnapshotAndQueuesIt(t *testing.T) {
	e := newEndpoint(t)
	raw, _ := json.Marshal(web1(t))
	rec := e.post(e.web1Raw, raw)
	if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if e.in.Pending() != 1 {
		t.Fatalf("%d queued, want 1", e.in.Pending())
	}
}

func TestTheEndpointRefusesUnknownAndRevokedTokens(t *testing.T) {
	e := newEndpoint(t)
	raw, _ := json.Marshal(web1(t))
	for _, token := range []string{"", "meridian_nope"} {
		if rec := e.post(token, raw); rec.Code != http.StatusUnauthorized {
			t.Errorf("%q: %d", token, rec.Code)
		}
	}
	e.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, _, err := agents.Revoke(context.Background(), db.New(tx), e.web1.ID, e.now)
		return err
	})
	if rec := e.post(e.web1Raw, raw); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", rec.Code)
	}
}

func TestTheEndpointRefusesBadBodiesWithoutQueuing(t *testing.T) {
	e := newEndpoint(t)
	if rec := e.post(e.web1Raw, []byte("nope")); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Body must be JSON") {
		t.Fatalf("not JSON: %d %s", rec.Code, rec.Body)
	}
	if rec := e.post(e.web1Raw, []byte(`{"hostname":"web 1"}`)); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("invalid: %d %s", rec.Code, rec.Body)
	}
	if e.in.Pending() != 0 {
		t.Fatal("a refused body was queued")
	}
}

func TestAnOversizedBodyIsRefusedBeforeTheToken(t *testing.T) {
	e := newEndpoint(t)
	r := httptest.NewRequest(http.MethodPost, "/agent/snapshots", strings.NewReader("{}"))
	r.ContentLength = ingest.MaxBytes + 1
	rec := httptest.NewRecorder()
	e.in.ServeHTTP(rec, r)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("got %d", rec.Code)
	}
	big := bytes.Repeat([]byte(" "), ingest.MaxBytes+1)
	if rec := e.post(e.web1Raw, big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("a body over the limit without Content-Length: %d", rec.Code)
	}
}

func TestATokenIsLimitedTo120AMinute(t *testing.T) {
	e := newEndpoint(t)
	raw, _ := json.Marshal(web1(t))
	for i := 0; i < ingest.PerSender; i++ {
		if rec := e.post(e.web1Raw, raw); rec.Code != http.StatusAccepted {
			t.Fatalf("request %d: %d", i+1, rec.Code)
		}
	}
	rec := e.post(e.web1Raw, raw)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "60" {
		t.Fatalf("the 121st: %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
	}
	e.now = e.now.Add(ingest.RateWindow)
	if rec := e.post(e.web1Raw, raw); rec.Code != http.StatusAccepted {
		t.Fatalf("after the window: %d", rec.Code)
	}
}

func TestAFleetTokensRateLimitIsPerServerWithACeiling(t *testing.T) {
	e := newEndpoint(t)
	var fleetRaw string
	e.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, raw, err := agents.Create(context.Background(), db.New(tx), "fleet", true, e.now)
		fleetRaw = raw
		return err
	})
	body := func(machine string) []byte {
		raw, _ := json.Marshal(map[string]any{"machine_id": machine, "hostname": "h-" + machine, "containers": []any{}})
		return raw
	}
	for i := 0; i < ingest.PerSender; i++ {
		e.post(fleetRaw, body("a"))
	}
	if rec := e.post(fleetRaw, body("a")); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("machine a past its limit: %d", rec.Code)
	}
	if rec := e.post(fleetRaw, body("b")); rec.Code != http.StatusAccepted {
		t.Fatalf("machine b has its own limit: %d", rec.Code)
	}
}

func TestAFullQueueAnswersTooManyRequests(t *testing.T) {
	e := newEndpoint(t)
	var fleetRaw string
	e.st.WriteTx(context.Background(), func(tx *sql.Tx) error {
		_, raw, err := agents.Create(context.Background(), db.New(tx), "fleet", true, e.now)
		fleetRaw = raw
		return err
	})
	accepted := 0
	for i := 0; i < ingest.QueueSize+1; i++ {
		raw, _ := json.Marshal(map[string]any{"machine_id": "m" + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676)), "hostname": "h", "containers": []any{}})
		rec := e.post(fleetRaw, raw)
		if rec.Code == http.StatusAccepted {
			accepted++
			continue
		}
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Fatalf("request %d: %d", i+1, rec.Code)
		}
		break
	}
	if accepted != ingest.QueueSize {
		t.Fatalf("accepted %d before refusing, want %d", accepted, ingest.QueueSize)
	}
}

func TestQueuedSnapshotsAreApplied(t *testing.T) {
	e := newEndpoint(t)
	raw, _ := json.Marshal(web1(t))
	e.post(e.web1Raw, raw)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.in.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for {
		server, err := e.q.GetServerByMachineID(context.Background(), sql.NullString{String: "4c4c4544004a3110804ab2c04f4e4a31", Valid: true})
		if err == nil && server.Name == "web-1.example.com" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the queued snapshot was never applied")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}
