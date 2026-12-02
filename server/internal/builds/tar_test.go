package builds

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"strings"
	"testing"
)

// entry is one tar member as the tests write and read it.
type entry struct {
	name, link, body string
	flag             byte
	mode             int64
}

// gitHubTarball is a gzip tar in GitHub's shape: a global pax header, then
// everything under one top directory.
func gitHubTarball(t *testing.T, top string, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write := func(h *tar.Header, body string) {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if body != "" {
			if _, err := io.WriteString(tw, body); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": strings.Repeat("a", 40)}}, "")
	write(&tar.Header{Typeflag: tar.TypeDir, Name: top + "/", Mode: 0o775}, "")
	for _, e := range entries {
		h := &tar.Header{Typeflag: e.flag, Name: top + "/" + e.name, Mode: e.mode, Linkname: e.link, Size: int64(len(e.body))}
		if e.flag == tar.TypeLink {
			h.Linkname = top + "/" + e.link
		}
		write(h, e.body)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readTar(t *testing.T, r io.Reader) []entry {
	t.Helper()
	var out []entry
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, entry{name: h.Name, link: h.Linkname, body: string(body), flag: h.Typeflag, mode: h.Mode})
	}
}

func TestStripTopDir(t *testing.T) {
	in := gitHubTarball(t, "acme-web-abc1234", []entry{
		{name: "Dockerfile", body: "FROM scratch\nCOPY . .\n", flag: tar.TypeReg, mode: 0o644},
		{name: "bin/", flag: tar.TypeDir, mode: 0o755},
		{name: "bin/run", body: "#!/bin/sh\n", flag: tar.TypeReg, mode: 0o755},
		{name: "current", link: "bin/run", flag: tar.TypeSymlink, mode: 0o777},
		{name: "again", link: "bin/run", flag: tar.TypeLink, mode: 0o755},
	})
	var out bytes.Buffer
	if err := StripTopDir(bytes.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	got := readTar(t, &out)
	want := []entry{
		{name: "Dockerfile", body: "FROM scratch\nCOPY . .\n", flag: tar.TypeReg, mode: 0o644},
		{name: "bin/", flag: tar.TypeDir, mode: 0o755},
		{name: "bin/run", body: "#!/bin/sh\n", flag: tar.TypeReg, mode: 0o755},
		{name: "current", link: "bin/run", flag: tar.TypeSymlink, mode: 0o777},
		{name: "again", link: "bin/run", flag: tar.TypeLink, mode: 0o755},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries %+v, want %+v", len(got), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestStripTopDirRefusesWhatIsNoGzip(t *testing.T) {
	if err := StripTopDir(strings.NewReader("not gzip"), io.Discard); err == nil {
		t.Fatal("no error for input that is no gzip")
	}
}

func TestStripTopDirRefusesEscapes(t *testing.T) {
	in := gitHubTarball(t, "acme-web-abc1234", []entry{{name: "../outside", body: "x", flag: tar.TypeReg, mode: 0o644}})
	if err := StripTopDir(bytes.NewReader(in), io.Discard); err == nil {
		t.Fatal("no error for a path out of the repository")
	}
}
