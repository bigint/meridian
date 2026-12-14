// Past the soft RLIMIT_NOFILE every accept and connect fails, so raise it.

package main

import (
	"errors"
	"log/slog"
	"syscall"

	"golang.org/x/sys/unix"
)

// maxNofile is Linux's default `nr_open`; an unlimited hard limit can't be a soft one.
const maxNofile uint64 = 1 << 20

// raiseNofile never fails: a limit that can't be raised is used as it is.
func raiseNofile() {
	var limit unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &limit); err != nil {
		slog.Warn("read the file descriptor limit", "error", err)
		return
	}
	soft, hard := uint64(limit.Cur), uint64(limit.Max)
	wanted := min(hard, maxNofile)
	if soft >= wanted {
		slog.Info("file descriptor limit", "nofile", soft)
		return
	}
	raised := unix.Rlimit{Cur: wanted, Max: limit.Max}
	if err := unix.Setrlimit(unix.RLIMIT_NOFILE, &raised); err != nil {
		slog.Warn("could not raise the file descriptor limit", "error", err, "nofile", soft, "hard", hard)
		return
	}
	slog.Info("raised the file descriptor limit", "nofile", wanted, "was", soft)
}

// outOfFDs is whether err comes from running out of file descriptors or socket memory.
func outOfFDs(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) ||
		errors.Is(err, syscall.ENOBUFS) || errors.Is(err, syscall.ENOMEM)
}
