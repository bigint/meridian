package main

import "path/filepath"

// realPath is path made absolute with every link followed.
func realPath(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

// isUnder says whether path is base or under it, by whole names. Both are clean and absolute.
func isUnder(path, base string) bool {
	relative, err := filepath.Rel(base, path)
	return err == nil && filepath.IsLocal(relative)
}
