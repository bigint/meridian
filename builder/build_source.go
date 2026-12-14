package main

// Nothing in the archive may land outside the checkout; writes also go through an os.Root as a
// backstop.

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// maxUnpacked: so a hostile archive can't fill the builder's disk.
const maxUnpacked int64 = 4 << 30

var errTooLarge = fmt.Errorf("source: the repository unpacks to more than %d GiB", maxUnpacked>>30)

// fetchSource downloads build id's source and unpacks it into dir.
func fetchSource(ctx context.Context, api *API, id uuid.UUID, dir string) error {
	response, err := api.Source(ctx, id)
	if ctx.Err() != nil {
		if err == nil {
			response.Body.Close()
		}
		return errCancelled
	}
	if err != nil {
		return err
	}
	// A cancel ends the body early, which ends the unpacking with an error.
	unpacked := unpack(response.Body, dir)
	response.Body.Close()
	if ctx.Err() != nil {
		return errCancelled
	}
	return unpacked
}

func sourceReadError(err error) error {
	return fmt.Errorf("source: %w", err)
}

func leavesError(name string) error {
	return fmt.Errorf("source: %q leaves the repository", name)
}

func writeError(name string, err error) error {
	return fmt.Errorf("source: writing %s: %w", name, err)
}

// unpack unpacks a gzipped tarball into dir. It drops the first element of every path, GitHub's
// `<owner>-<repo>-<sha>/`.
func unpack(reader io.Reader, dir string) error {
	if err := os.MkdirAll(dir, 0o777); err != nil {
		return writeError(dir, err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return writeError(dir, err)
	}
	defer root.Close()
	unzipped, err := gzip.NewReader(reader)
	if err != nil {
		return sourceReadError(err)
	}
	// One gzip member, as GitHub sends.
	unzipped.Multistream(false)
	archive := tar.NewReader(unzipped)
	// Entries made as symlinks, by path: nothing may be written through one.
	symlinks := map[string]bool{}
	left := maxUnpacked
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if errors.Is(err, tar.ErrInsecurePath) {
			return leavesError(header.Name)
		}
		if err != nil {
			return sourceReadError(err)
		}
		name, err := stripTop(header.Name, symlinks)
		if err != nil {
			return err
		}
		if name == "" {
			continue
		}
		parent := parentDir(name)
		if parent != "" {
			if err := root.MkdirAll(parent, 0o777); err != nil {
				return writeError(name, err)
			}
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(name, 0o777); err != nil {
				return writeError(name, err)
			}
		case tar.TypeReg:
			written, err := writeFile(root, name, header, archive, left)
			if err != nil {
				return err
			}
			if written > left {
				return errTooLarge
			}
			left -= written
		case tar.TypeSymlink:
			target, err := linkTarget(header)
			if err != nil {
				return err
			}
			if path.IsAbs(target) || !filepath.IsLocal(path.Join(parent, target)) {
				return leavesError(header.Name)
			}
			if err := root.Symlink(target, name); err != nil {
				return writeError(name, err)
			}
			symlinks[name] = true
		case tar.TypeLink:
			linkName, err := linkTarget(header)
			if err != nil {
				return err
			}
			target, err := stripTop(linkName, symlinks)
			if err != nil {
				return err
			}
			// A hard link to a symlink copies its text elsewhere, where it may point anywhere.
			if target == "" || symlinks[target] {
				return leavesError(header.Name)
			}
			if err := root.Link(target, name); err != nil {
				return writeError(name, err)
			}
		default:
			// Devices, FIFOs and pax comment headers have no place in a build context.
		}
	}
	return checkLinks(dir, symlinks)
}

// writeFile writes a regular file from the archive, at most left+1 bytes of it: how many it wrote.
func writeFile(root *os.Root, name string, header *tar.Header, archive io.Reader, left int64) (int64, error) {
	// Keep the executable bit; drop setuid and the like.
	mode := os.FileMode(header.Mode)&0o755 | 0o600
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		return 0, writeError(name, err)
	}
	defer file.Close()
	written, err := io.Copy(file, io.LimitReader(archive, left+1))
	if err != nil {
		return written, writeError(name, err)
	}
	return written, nil
}

// checkLinks: a chain of links, each harmless alone, can still climb out, so each is resolved for
// real.
func checkLinks(dir string, symlinks map[string]bool) error {
	root, err := realPath(dir)
	if err != nil {
		return writeError(dir, err)
	}
	for link := range symlinks {
		resolved, err := realPath(filepath.Join(dir, link))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return writeError(link, err)
		}
		if !isUnder(resolved, root) {
			return leavesError(link)
		}
	}
	return nil
}

func linkTarget(header *tar.Header) (string, error) {
	if header.Linkname == "" {
		return "", sourceReadError(errors.New("a link without a target"))
	}
	return header.Linkname, nil
}

// parentDir is the directory name is in, or "" at the top.
func parentDir(name string) string {
	parent := path.Dir(name)
	if parent == "." {
		return ""
	}
	return parent
}

// stripTop is name without its first element, cleaned: "" for that top directory itself, an error
// when it climbs out or goes through a symlink the archive made.
func stripTop(name string, symlinks map[string]bool) (string, error) {
	if path.IsAbs(name) {
		return "", leavesError(name)
	}
	var parts []string
	for _, part := range strings.Split(name, "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return "", nil
	}
	if parts[0] == ".." {
		return "", leavesError(name)
	}
	rest := path.Join(parts[1:]...)
	if rest == "" || rest == "." {
		return "", nil
	}
	if !filepath.IsLocal(rest) {
		return "", leavesError(name)
	}
	for parent := parentDir(rest); parent != ""; parent = parentDir(parent) {
		if symlinks[parent] {
			return "", leavesError(name)
		}
	}
	return rest, nil
}
