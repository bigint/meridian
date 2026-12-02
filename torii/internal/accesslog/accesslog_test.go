package accesslog

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/bigint/meridian/torii/internal/service"
)

func TestAccessLogShape(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf)
	r := httptest.NewRequest("POST", "http://shop.test/cart?a=1&b=2", strings.NewReader("abc"))
	r.RemoteAddr = "198.51.100.7:4242"
	r.Header.Set("User-Agent", "curl/8")
	r.Header.Set("Cf-Ray", "ray123")
	r.Header.Set("Cf-Connecting-Ip", "1.2.3.4")
	l.Request(r, service.Service{Name: "shop-web", Target: "abc123:3000", LogRequestHeaders: []string{"Cf-Ray", "Cf-Ipcountry"}}, 201, 42, 1500*time.Microsecond)

	if strings.Count(buf.String(), "\n") != 1 {
		t.Fatalf("want one line, got %q", buf.String())
	}
	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"level": "INFO", "msg": "Request", "service": "shop-web", "target": "abc123:3000",
		"host": "shop.test", "path": "/cart", "query": "a=1&b=2", "method": "POST",
		"status": float64(201), "duration": float64(1500000), "remote_addr": "198.51.100.7",
		"req_content_length": float64(3), "resp_content_length": float64(42),
		"user_agent": "curl/8", "proto": "HTTP/1.1", "scheme": "http", "req_cf_ray": "ray123",
	}
	for k, v := range want {
		if m[k] != v {
			t.Errorf("%s = %#v, want %#v", k, m[k], v)
		}
	}
	if _, ok := m["req_cf_connecting_ip"]; ok {
		t.Error("unlisted header was logged")
	}
	if _, ok := m["req_cf_ipcountry"]; ok {
		t.Error("absent header was logged")
	}
	if _, err := time.Parse(time.RFC3339Nano, m["time"].(string)); err != nil {
		t.Errorf("time: %v", err)
	}
	if !strings.Contains(buf.String(), `"duration":1500000,`) {
		t.Errorf("duration not a bare integer: %s", buf.String())
	}
}

func TestAccessLogSchemeHTTPS(t *testing.T) {
	var buf bytes.Buffer
	r := httptest.NewRequest("GET", "https://a.test/", nil)
	r.TLS = &tlsState
	New(&buf).Request(r, service.Service{Name: "a"}, 200, 0, time.Millisecond)
	if !strings.Contains(buf.String(), `"scheme":"https"`) {
		t.Fatal(buf.String())
	}
}
