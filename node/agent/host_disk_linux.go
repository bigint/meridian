package agent

import "golang.org/x/sys/unix"

// rootDiskSpace is the used bytes, and the bytes free to use (not those kept for root), as
// `df` counts them.
func rootDiskSpace(path string) (uint64, uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	block := uint64(stat.Bsize)
	return (stat.Blocks - stat.Bfree) * block, stat.Bavail * block, nil
}
