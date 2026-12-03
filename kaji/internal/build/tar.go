package build

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

// Untar unpacks a gzipped tarball of a repository, as GitHub serves it, into
// dir, which it creates. The first path element (GitHub's
// "<owner>-<repo>-<sha>/") is stripped. An entry that would leave dir, by
// "..", an absolute path, a link pointing out, or a path through a symlink,
// stops it with an error.
func Untar(r io.Reader, dir string) error {
	zr, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("source: %w", err)
	}
	defer zr.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// Every write goes through root, so nothing lands outside dir even if a
	// check below misses a case.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()

	symlinks := map[string]bool{} // entries made as symlinks, by path
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("source: %w", err)
		}
		name, err := strip(h.Name, symlinks)
		if err != nil {
			return err
		}
		if name == "" {
			continue // the top directory itself
		}
		if err := mkParents(root, name); err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := writeFile(root, name, tr, h.FileInfo().Mode().Perm()); err != nil {
				return err
			}
		case tar.TypeSymlink:
			target := h.Linkname
			if path.IsAbs(target) || !local(path.Join(path.Dir(name), target)) {
				return leaves(h.Name)
			}
			if err := root.Symlink(target, name); err != nil {
				return err
			}
			symlinks[name] = true
		case tar.TypeLink:
			target, err := strip(h.Linkname, symlinks)
			if err != nil || target == "" {
				return leaves(h.Name)
			}
			if err := root.Link(target, name); err != nil {
				return err
			}
		default:
			// Devices, FIFOs and GitHub's pax comment headers have no place
			// in a build context.
		}
	}
}

// strip drops the first element of an entry's name and checks the rest stays
// inside the repository without passing through a symlink.
func strip(name string, symlinks map[string]bool) (string, error) {
	if path.IsAbs(name) || strings.HasPrefix(name, "/") {
		return "", leaves(name)
	}
	top, rest, _ := strings.Cut(name, "/")
	if top == ".." {
		return "", leaves(name)
	}
	rest = strings.TrimSuffix(rest, "/")
	if rest == "" {
		return "", nil
	}
	if !local(rest) {
		return "", leaves(name)
	}
	rest = path.Clean(rest)
	for p := path.Dir(rest); p != "."; p = path.Dir(p) {
		if symlinks[p] {
			return "", leaves(name)
		}
	}
	return rest, nil
}

func local(p string) bool {
	p = path.Clean(p)
	return p != ".." && !strings.HasPrefix(p, "../") && !path.IsAbs(p)
}

func leaves(name string) error {
	return fmt.Errorf("source: %q leaves the repository", name)
}

func mkParents(root *os.Root, name string) error {
	if d := path.Dir(name); d != "." {
		return root.MkdirAll(d, 0o755)
	}
	return nil
}

func writeFile(root *os.Root, name string, r io.Reader, perm os.FileMode) error {
	// Keep the executable bit; drop setuid and the like.
	f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm&0o755|0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
