//go:build unix

package cryptoutil

import (
	"errors"
	"syscall"
)

// isDirSyncUnsupported reports whether err means the filesystem cannot fsync a
// directory (EINVAL/ENOTSUP/ENOSYS on some FUSE and network mounts). The rename
// has already succeeded when this is consulted, so such errors are best-effort:
// the data is in place, only crash-durability of the directory entry is weaker.
func isDirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.ENOSYS)
}
