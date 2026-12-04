//go:build linux || android || darwin || ios || dragonfly || freebsd || netbsd || openbsd

package archive

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCompressFIFOSource(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "o.zip")
	if err := Zip(fifo, dst); !errors.Is(err, ErrUnsupportedEntryType) {
		t.Fatalf("err = %v, want ErrUnsupportedEntryType", err)
	}
}

func TestCompressDirectoryWithFIFO(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	mustWrite(t, filepath.Join(dir, "a.txt"), "a", 0o600)
	dst := filepath.Join(t.TempDir(), "o.zip")
	if err := Zip(dir, dst); !errors.Is(err, ErrUnsupportedEntryType) {
		t.Fatalf("err = %v, want ErrUnsupportedEntryType", err)
	}
	if _, err := os.Stat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed compression must not leave destination, err = %v", err)
	}
}

// 解压源被替换成 FIFO 时，非阻塞打开 + fstat 类型检查必须立即报错，
// 而不是像旧的 os.Open 那样永久阻塞。
func TestDecompressFIFOSourceDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	dst := filepath.Join(t.TempDir(), "out")
	done := make(chan error, 1)
	go func() {
		done <- Unzip(fifo, dst)
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("err = %v, want ErrInvalidPath", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Unzip blocked on a FIFO source")
	}
}

// 校验路径也必须使用非阻塞打开：FIFO 源在 os.Open 上会永久阻塞。
func TestValidateFIFOSourceDoesNotBlock(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := ValidateSingleDirZip(fifo)
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("err = %v, want ErrInvalidPath", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ValidateSingleDirZip blocked on a FIFO source")
	}
}
