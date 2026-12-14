package proto

import (
	"os"
	"path/filepath"
)

// WriteAtomic writes a temp file, fsyncs it, renames it over path and fsyncs the directory: a crash
// leaves the old file or the new one. One writer per path.
func WriteAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := writeAndRename(tmp, path, data); err != nil {
		// Best effort: the error that matters is the one being returned.
		_ = os.Remove(tmp)
		return err
	}
	folder, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer folder.Close()
	return folder.Sync()
}

func writeAndRename(tmp, path string, data []byte) error {
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
