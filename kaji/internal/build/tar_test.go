package build

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type entry struct {
	name, body, link string
	typ              byte
}

func tarball(t *testing.T, entries ...entry) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: 0o644, Typeflag: e.typ, Linkname: e.link, Size: int64(len(e.body))}
		switch e.typ {
		case tar.TypeDir:
			h.Mode = 0o755
			h.Size = 0
		case tar.TypeSymlink, tar.TypeLink:
			h.Size = 0
		case 0:
			h.Typeflag = tar.TypeReg
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestUntarStripsTopAndRefusesEscape(t *testing.T) {
	dir := t.TempDir()
	err := Untar(tarball(t,
		entry{name: "acme-hello-abc123/", typ: tar.TypeDir},
		entry{name: "acme-hello-abc123/package.json", body: `{"name":"hello"}`},
		entry{name: "acme-hello-abc123/src/index.js", body: "console.log(1)"},
		entry{name: "acme-hello-abc123/link", typ: tar.TypeSymlink, link: "src/index.js"},
		entry{name: "acme-hello-abc123/hard", typ: tar.TypeLink, link: "acme-hello-abc123/package.json"},
	), dir)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{
		"package.json": `{"name":"hello"}`, "src/index.js": "console.log(1)", "link": "console.log(1)", "hard": `{"name":"hello"}`,
	} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(b) != want {
			t.Errorf("%s = %q, %v; want %q", name, b, err, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "acme-hello-abc123")); err == nil {
		t.Error("the top directory was kept")
	}

	for name, bad := range map[string][]entry{
		"dot-dot":           {{name: "top/../../evil", body: "x"}},
		"absolute":          {{name: "/etc/evil", body: "x"}},
		"symlink out":       {{name: "top/out", typ: tar.TypeSymlink, link: "../../etc"}},
		"absolute symlink":  {{name: "top/out", typ: tar.TypeSymlink, link: "/etc/passwd"}},
		"hard link out":     {{name: "top/out", typ: tar.TypeLink, link: "../etc/passwd"}},
		"through a symlink": {{name: "top/s", typ: tar.TypeSymlink, link: "."}, {name: "top/s/t", typ: tar.TypeSymlink, link: ".."}},
	} {
		dir := t.TempDir()
		err := Untar(tarball(t, bad...), filepath.Join(dir, "src"))
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if !strings.Contains(err.Error(), "leaves the repository") {
			t.Errorf("%s: err = %v", name, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "evil")); err == nil {
			t.Errorf("%s: wrote outside", name)
		}
	}
}
