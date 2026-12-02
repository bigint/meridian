package builds

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"strings"
)

// StripTopDir re-tars a GitHub tarball, a gzip tar with the repository under
// one top directory (owner-repo-sha7/), as a plain tar with the repository's
// files at its root: the build context Docker's /build takes, where the
// Dockerfile and COPY . . see the repository. Modes, directories, symlinks
// and hard links are kept; the global pax header GitHub adds is dropped. A
// path that leaves the repository is an error.
func StripTopDir(gz io.Reader, w io.Writer) error {
	zr, err := gzip.NewReader(gz)
	if err != nil {
		return fmt.Errorf("read the tarball: %w", err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	tw := tar.NewWriter(w)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("read the tarball: %w", err)
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		name, ok := stripped(h.Name)
		if !ok {
			return fmt.Errorf("the tarball's %q leaves the repository", h.Name)
		}
		if name == "" {
			continue // the top directory itself
		}
		out := *h
		out.Name = name
		if h.Typeflag == tar.TypeLink {
			link, ok := stripped(h.Linkname)
			if !ok || link == "" {
				return fmt.Errorf("the tarball's link %q points out of the repository", h.Name)
			}
			out.Linkname = link
		}
		// The reader already applied pax path records to Name and Linkname;
		// written again they would bring the top directory back.
		out.PAXRecords = maps.Clone(h.PAXRecords)
		delete(out.PAXRecords, "path")
		delete(out.PAXRecords, "linkpath")
		out.Format = tar.FormatUnknown
		if err := tw.WriteHeader(&out); err != nil {
			return fmt.Errorf("write the build context: %w", err)
		}
		if _, err := io.Copy(tw, tr); err != nil {
			return fmt.Errorf("copy %s into the build context: %w", name, err)
		}
	}
	if err := tw.Close(); err != nil {
		return fmt.Errorf("write the build context: %w", err)
	}
	return nil
}

// stripped is name without its first path element, "" for that element
// itself. It is false for a name that would land outside the root.
func stripped(name string) (string, bool) {
	_, rest, _ := strings.Cut(name, "/")
	if rest == "" {
		return "", true
	}
	dir := strings.HasSuffix(rest, "/")
	clean := path.Clean(rest)
	if path.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	if clean == "." {
		return "", true
	}
	if dir {
		clean += "/"
	}
	return clean, true
}
