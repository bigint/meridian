//go:build !linux

package agent

import "errors"

func rootDiskUsed(string) (uint64, error) {
	return 0, errors.ErrUnsupported
}

func rootDiskSpace(string) (uint64, uint64, error) {
	return 0, 0, errors.ErrUnsupported
}
