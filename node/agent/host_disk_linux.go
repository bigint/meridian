package agent

import (
	"errors"

	"golang.org/x/sys/unix"
)

var errNegativeSize = errors.New("statfs reported a negative size")

func rootDiskUsed(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	// The field types differ between architectures.
	if stat.Bsize < 0 {
		return 0, errNegativeSize
	}
	return (stat.Blocks - stat.Bfree) * uint64(stat.Bsize), nil
}

// rootDiskSpace is the used bytes, and the bytes free to use (not those kept for root), as
// `df` counts them.
func rootDiskSpace(path string) (uint64, uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	if stat.Bsize < 0 {
		return 0, 0, errNegativeSize
	}
	block := uint64(stat.Bsize)
	return (stat.Blocks - stat.Bfree) * block, stat.Bavail * block, nil
}
