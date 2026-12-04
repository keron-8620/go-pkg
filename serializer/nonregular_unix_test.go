//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package serializer

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadFileRejectsNonRegular(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")

	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("当前环境不支持 Mkfifo: %v", err)
	}

	_, _, err := readFile(context.Background(), fifo, DefaultOptions())
	require.ErrorIs(t, err, ErrNonRegularFile)
	require.ErrorContains(t, err, "target is not a regular file")

	if _, err := os.Stat("/dev/null"); err == nil {
		_, _, err = readFile(context.Background(), "/dev/null", DefaultOptions())
		require.ErrorIs(t, err, ErrNonRegularFile)
	}
}

func TestWriteJSONRejectsNonRegular(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")

	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("当前环境不支持 Mkfifo: %v", err)
	}

	for _, atomic := range []bool{false, true} {
		name := "direct"
		if atomic {
			name = "atomic"
		}

		t.Run(name, func(t *testing.T) {
			_, err := WriteJSON(fifo, map[string]int{"a": 1}, WithAtomic(atomic))
			require.ErrorIs(t, err, ErrNonRegularFile)
		})
	}
}
