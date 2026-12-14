package main

import (
	"errors"
	"syscall"
)

// outOfFDs is whether err comes from running out of file descriptors or socket memory.
func outOfFDs(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) ||
		errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.ENOMEM)
}
