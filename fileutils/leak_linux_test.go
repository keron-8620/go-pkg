//go:build linux

package fileutils

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func countFDs(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatalf("read /proc/self/fd: %v", err)
	}
	return len(entries)
}

func TestNoFileDescriptorLeak(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	src := filepath.Join(root, "src.txt")
	if err := os.WriteFile(src, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := countFDs(t)
	for i := 0; i < 100; i++ {
		dst := filepath.Join(root, "dst", "f-"+strconv.Itoa(i))
		if err := os.MkdirAll(filepath.Join(root, "dst"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := CopyFile(ctx, src, dst); err != nil {
			t.Fatal(err)
		}
		if err := WriteReaderToFile(ctx, errReader{}, dst+"2", 0o600, true); err == nil {
			t.Fatal("expected copy error")
		}
		if _, err := GetFileInfo(dst); err != nil {
			t.Fatal(err)
		}
		if _, err := ListFileInfo(ctx, filepath.Dir(dst)); err != nil {
			t.Fatal(err)
		}
		if err := RemoveAll(ctx, dst); err != nil {
			t.Fatal(err)
		}
	}
	after := countFDs(t)
	if after > before {
		t.Fatalf("fd leak: before=%d after=%d", before, after)
	}
}
