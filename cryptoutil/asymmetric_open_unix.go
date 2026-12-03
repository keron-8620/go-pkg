//go:build unix

package cryptoutil

import (
	"os"
	"syscall"
)

// openKeyFile opens a key file without blocking on FIFOs. A path swapped to a
// FIFO between the Lstat/Stat checks and this call would otherwise hang the
// caller in open(2); O_NONBLOCK makes that open return immediately and the
// subsequent fstat re-validation rejects the non-regular file. O_NONBLOCK is
// harmless for regular files.
func openKeyFile(path string) (*os.File, error) {
	// #nosec G304 -- the caller validates path with Lstat/Stat and re-validates
	// the opened descriptor with fstat; opening is intentionally path-based.
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
