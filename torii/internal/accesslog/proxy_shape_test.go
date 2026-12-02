package accesslog_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bigint/meridian/torii/internal/accesslog"
	"github.com/bigint/meridian/torii/internal/router"
)

func TestAccessLogShapeThroughProxy(t *testing.T) {
	be := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("ok"))
	}))
	defer be.Close()
	addr := strings.TrimPrefix(be.URL, "http://")
	tb := router.NewTable()
	tb.Swap(router.Service{Name: "shop-web", Target: addr, Hosts: []string{"shop.test"}, LogRequestHeaders: []string{"Cf-Ray"}})
	var buf bytes.Buffer
	h := router.NewProxy(tb, accesslog.New(&buf))

	req := httptest.NewRequest("GET", "http://shop.test/a?b=1", nil)
	req.Header.Set("Cf-Ray", "ray9")
	h.ServeHTTP(httptest.NewRecorder(), req)

	if strings.Count(buf.String(), "\n") != 1 {
		t.Fatalf("want exactly one line: %q", buf.String())
	}
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["msg"] != "Request" || m["service"] != "shop-web" || m["target"] != addr || m["req_cf_ray"] != "ray9" {
		t.Fatalf("fields: %v", m)
	}
	if !strings.Contains(buf.String(), `"duration":`) {
		t.Fatal("no duration")
	}
	d, ok := m["duration"].(float64)
	if !ok || d != float64(int64(d)) {
		t.Fatalf("duration = %v", m["duration"])
	}
	if strings.Contains(buf.String(), `"duration":"`) || strings.Contains(buf.String(), `"duration":0.`) || strings.Contains(buf.String(), "e+") {
		t.Fatalf("duration not a plain integer: %s", buf.String())
	}
}
