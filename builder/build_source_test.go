package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tarball is a gzipped tarball of entries, as GitHub sends one.
func tarball(t *testing.T, entries ...tar.Header) []byte {
	t.Helper()
	var packed bytes.Buffer
	zipped := gzip.NewWriter(&packed)
	archive := tar.NewWriter(zipped)
	for _, entry := range entries {
		body := ""
		if entry.Typeflag == tar.TypeReg {
			body = "from " + entry.Name
			entry.Size = int64(len(body))
		}
		if entry.Mode == 0 && entry.Typeflag != tar.TypeXGlobalHeader {
			entry.Mode = 0o644
		}
		if err := archive.WriteHeader(&entry); err != nil {
			t.Fatal(err)
		}
		if _, err := archive.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(archive.Close(), zipped.Close()); err != nil {
		t.Fatal(err)
	}
	return packed.Bytes()
}

func file(name string) tar.Header {
	return tar.Header{Typeflag: tar.TypeReg, Name: name}
}

func symlink(name, target string) tar.Header {
	return tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: target}
}

func hardLink(name, target string) tar.Header {
	return tar.Header{Typeflag: tar.TypeLink, Name: name, Linkname: target}
}

func TestUnpack(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "src")
	script := file("o-r-sha/bin/run")
	script.Mode = 0o4777
	packed := tarball(t,
		tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header", PAXRecords: map[string]string{"comment": "sha"}},
		tar.Header{Typeflag: tar.TypeDir, Name: "o-r-sha/", Mode: 0o755},
		file("o-r-sha/README"),
		script,
		symlink("o-r-sha/apps/web/README", "../../README"),
		symlink("o-r-sha/dangling", "missing"),
		hardLink("o-r-sha/COPY", "o-r-sha/README"),
		tar.Header{Typeflag: tar.TypeFifo, Name: "o-r-sha/pipe"},
	)
	if err := unpack(bytes.NewReader(packed), dir); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"README", "apps/web/README", "COPY"} {
		if text, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(text) != "from o-r-sha/README" {
			t.Errorf("%s: got %q, %v", name, text, err)
		}
	}
	info, err := os.Stat(filepath.Join(dir, "bin/run"))
	if err != nil || info.Mode()&fs.ModeSetuid != 0 || info.Mode()&0o100 == 0 || info.Mode()&0o022 != 0 {
		t.Errorf("bin/run: got %v, %v, want it executable, without setuid or others' write", info.Mode(), err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "pipe")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("pipe: got %v, want it left out", err)
	}
}

func TestUnpackRefusesWhatLeaves(t *testing.T) {
	for name, entries := range map[string][]tar.Header{
		"absolute path":                {file("/etc/passwd")},
		"path above the top":           {file("../escaped")},
		"path that climbs out":         {file("top/../../escaped")},
		"path that climbs from inside": {file("top/a/../../escaped")},
		"absolute symlink":             {symlink("top/link", "/etc/passwd")},
		"symlink that climbs out":      {symlink("top/link", "../escaped")},
		"write through a symlink":      {symlink("top/link", "dir"), file("top/link/escaped")},
		"hard link to a symlink":       {symlink("top/a/link", "../b"), hardLink("top/link", "top/a/link")},
		"hard link above the top":      {hardLink("top/link", "../escaped")},
		"hard link that climbs out":    {hardLink("top/link", "top/../../escaped")},
		// Each is harmless alone; together deep/up/.. is above the checkout.
		"chain of symlinks": {
			file("top/one/two/file"),
			symlink("top/up", "one/two"),
			symlink("top/one/two/back", "../.."),
			symlink("top/out", "up/back/../escaped"),
		},
	} {
		t.Run(name, func(t *testing.T) {
			work := t.TempDir()
			outside := filepath.Join(work, "escaped")
			if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := unpack(bytes.NewReader(tarball(t, entries...)), filepath.Join(work, "src")); err == nil {
				t.Error("unpacked, want it refused")
			}
			if text, err := os.ReadFile(outside); err != nil || string(text) != "outside" {
				t.Errorf("outside the checkout: got %q, %v", text, err)
			}
		})
	}
}

func TestUnpackRefusesACutArchive(t *testing.T) {
	packed := tarball(t, file("top/README"))
	if err := unpack(bytes.NewReader(packed[:len(packed)/2]), filepath.Join(t.TempDir(), "src")); err == nil {
		t.Error("unpacked half an archive")
	}
}

func TestWriteFileStopsPastItsLimit(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	written, err := writeFile(root, "big", &tar.Header{Mode: 0o644}, strings.NewReader("0123456789"), 4)
	if err != nil || written != 5 {
		t.Errorf("got %d bytes, %v, want 5, one past the limit", written, err)
	}
}

func TestFetchSourceCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	api, id := testAPI(t, nil)
	if err := fetchSource(ctx, api, id, t.TempDir()); !errors.Is(err, errCancelled) {
		t.Errorf("got %v, want errCancelled", err)
	}
}
