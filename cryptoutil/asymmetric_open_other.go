//go:build !unix

package cryptoutil

import "os"

// openKeyFile is the portable fallback; non-Unix platforms have no FIFO special
// files, so a plain open cannot block on one.
func openKeyFile(path string) (*os.File, error) {
	return os.Open(path)
}
