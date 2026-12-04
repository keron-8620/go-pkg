package archive

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// 目标文件在源目录内的硬链接可能使用完全不同的名字；跳过逻辑必须按
// inode 判断，而不能依赖 basename 是否相同。
func TestCompressSkipsDestinationHardlinkedUnderDifferentName(t *testing.T) {
	for _, f := range allFormats {
		t.Run(f.name, func(t *testing.T) {
			base := t.TempDir()
			src := filepath.Join(base, "src")
			mustWrite(t, filepath.Join(src, "a.txt"), "hello", 0o600)
			dst := filepath.Join(base, "out"+f.ext)
			mustWrite(t, dst, "OLDCONTENT", 0o600)
			if err := os.Link(dst, filepath.Join(src, "copy"+f.ext)); err != nil {
				t.Skipf("hardlink not supported: %v", err)
			}
			if err := f.compress(src, dst); err != nil {
				t.Fatalf("compress: %v", err)
			}
			for _, name := range archiveEntryNames(t, dst) {
				if strings.Contains(name, "copy") {
					t.Fatalf("archive entry %q must not include the destination alias", name)
				}
			}
			out := filepath.Join(base, "out")
			if err := f.decompress(dst, out); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			want := []string{"src/", "src/a.txt"}
			if got := treePaths(t, out); !reflect.DeepEqual(got, want) {
				t.Fatalf("tree = %v, want %v", got, want)
			}
		})
	}
}

// 反斜杠条目名默认拒绝，但允许显式 opt-in；解压端仍会归一化为分隔符。
func TestAllowBackslashNamesOptIn(t *testing.T) {
	for _, f := range allFormats {
		t.Run(f.name, func(t *testing.T) {
			src := t.TempDir()
			mustWrite(t, filepath.Join(src, `a\b.txt`), "payload", 0o600)
			dst := filepath.Join(t.TempDir(), "o"+f.ext)

			err := f.compress(src, dst)
			requireErrorIs(t, err, ErrInvalidPath)
			assertNotExist(t, dst)

			if err := f.compress(src, dst, WithAllowBackslashNames(true)); err != nil {
				t.Fatalf("compress with AllowBackslashNames: %v", err)
			}
			found := false
			for _, name := range archiveEntryNames(t, dst) {
				if strings.Contains(name, `a\b.txt`) {
					found = true
				}
			}
			if !found {
				t.Fatalf("entry names = %v, want one containing %q", archiveEntryNames(t, dst), `a\b.txt`)
			}

			out := filepath.Join(t.TempDir(), "out")
			if err := f.decompress(dst, out); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			payload, err := os.ReadFile(filepath.Join(out, filepath.Base(src), "a", "b.txt"))
			if err != nil {
				t.Fatalf("read normalized payload: %v", err)
			}
			if string(payload) != "payload" {
				t.Fatalf("payload = %q", payload)
			}
		})
	}
}

// 没有文件锁的平台改用 mtime 租约：静默超过宽限期的目录才会被清理。
func TestCleanupStagingLeaseOnLocklessPlatform(t *testing.T) {
	if stagingLockSupported {
		t.Skip("platform uses file locks")
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-stale")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := writeStagingMarker(dir, StagingExtract); err != nil {
		t.Fatalf("marker: %v", err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stagingMarkerPath(dir), past, past); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	removed, err := CleanupStaging(parent)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	assertNotExist(t, dir)
}

// 按 inode 跳过只应排除归档目标自身；源目录内用户自己的硬链接（与目标
// 无关）必须全部保留，不能因为共享 inode 被误删。
func TestCompressKeepsUnrelatedHardlinkedEntries(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "src")
	mustWrite(t, filepath.Join(src, "a.txt"), "hello", 0o600)
	if err := os.Link(filepath.Join(src, "a.txt"), filepath.Join(src, "b.txt")); err != nil {
		t.Skipf("hardlink not supported: %v", err)
	}
	dst := filepath.Join(base, "out.zip")
	if err := Zip(src, dst); err != nil {
		t.Fatalf("compress: %v", err)
	}
	names := archiveEntryNames(t, dst)
	for _, want := range []string{"src/a.txt", "src/b.txt"} {
		found := false
		for _, name := range names {
			if name == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("entry %q missing from %v", want, names)
		}
	}
}
