package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func do(args ...string) (code int, stdout, stderr string) {
	var o, e bytes.Buffer
	code = run(args, &o, &e, func(string) string { return "" })
	return code, o.String(), e.String()
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"nope"},
		{"deploy", "--version", "1"},
		{"node", "--bogus"},
	} {
		if code, _, stderr := do(args...); code != 2 || !strings.Contains(stderr, "kaji") {
			t.Errorf("%v: code=%d stderr=%q", args, code, stderr)
		}
	}
}

func TestVersion(t *testing.T) {
	code, stdout, _ := do("version")
	if code != 0 || stdout != "dev\n" {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
}

// A build from source has no Torii image of its own version, so the lab
// names one in KAJI_TORII_IMAGE; --torii-image still wins.
func TestToriiImageDefault(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "KAJI_TORII_IMAGE" {
				return v
			}
			return ""
		}
	}
	for _, tc := range []struct{ flag, env, want string }{
		{"", "", toriiRepo + ":" + version},
		{"", "open-registry:5000/meridian-torii:lab", "open-registry:5000/meridian-torii:lab"},
		{"x/torii:1", "open-registry:5000/meridian-torii:lab", "x/torii:1"},
	} {
		if got := toriiImageFor(tc.flag, env(tc.env)); got != tc.want {
			t.Errorf("flag %q env %q: %q, want %q", tc.flag, tc.env, got, tc.want)
		}
	}
}

func runEnv(env map[string]string, args ...string) (int, string) {
	var o, e bytes.Buffer
	code := run(args, &o, &e, func(k string) string { return env[k] })
	return code, e.String()
}

func TestNodeCommandNeedsURLAndToken(t *testing.T) {
	code, stderr := runEnv(nil, "node")
	if code != 2 || !strings.Contains(stderr, "MERIDIAN_URL") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	code, stderr = runEnv(map[string]string{"MERIDIAN_URL": "https://m.example"}, "node")
	if code != 2 || !strings.Contains(stderr, "MERIDIAN_TOKEN") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestNodeCommandRejectsBadInterval(t *testing.T) {
	env := map[string]string{"MERIDIAN_URL": "https://m.example", "MERIDIAN_TOKEN": "t"}
	for _, iv := range []string{"0s", "-5s"} {
		if code, stderr := runEnv(env, "node", "--interval", iv); code != 2 || !strings.Contains(stderr, "interval") {
			t.Fatalf("%s: code=%d stderr=%q", iv, code, stderr)
		}
	}
}

func TestBuildCommandNeedsURLTokenAndAGoodPin(t *testing.T) {
	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{nil, "MERIDIAN_URL"},
		{map[string]string{"MERIDIAN_URL": "https://m.example"}, "MERIDIAN_TOKEN"},
		{map[string]string{"MERIDIAN_URL": "https://m.example", "MERIDIAN_TOKEN": "t", "MERIDIAN_PIN": "md5//abc"}, "MERIDIAN_PIN"},
	} {
		if code, stderr := runEnv(tc.env, "build"); code != 2 || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: code=%d stderr=%q", tc.env, code, stderr)
		}
	}
}

func TestNodeCommandRejectsABadPin(t *testing.T) {
	env := map[string]string{"MERIDIAN_URL": "https://203.0.113.5", "MERIDIAN_TOKEN": "t", "MERIDIAN_PIN": "md5//abc"}
	if code, stderr := runEnv(env, "node"); code != 2 || !strings.Contains(stderr, "MERIDIAN_PIN") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestMeshKeyPrintsTheSamePublicKey(t *testing.T) {
	env := map[string]string{"KAJI_MESH_KEY": filepath.Join(t.TempDir(), "wg.key")}
	var first string
	for i := 0; i < 2; i++ {
		var o, e bytes.Buffer
		if code := run([]string{"mesh-key"}, &o, &e, func(k string) string { return env[k] }); code != 0 {
			t.Fatalf("code=%d stderr=%q", code, e.String())
		}
		key := strings.TrimSpace(o.String())
		if len(key) != 44 {
			t.Fatalf("key = %q", key)
		}
		if first != "" && key != first {
			t.Fatalf("second run made a new key: %q then %q", first, key)
		}
		first = key
	}
}
