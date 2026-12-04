package archive

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 模拟 Windows 上替换旧档的路径：备份删除失败时返回 ErrBackupLeftover，
// 但新归档必须已经可用，且备份文件保留在磁盘上。
func TestCommitFileBackupLeftover(t *testing.T) {
	dir := t.TempDir()
	dst := filepath.Join(dir, "out.zip")
	mustWrite(t, dst, "old", 0o600)
	tmp := filepath.Join(dir, ".archive-tmp")
	mustWrite(t, tmp, "new", 0o600)

	renameCalls := 0
	ops := commitFileOps{
		rename: func(oldpath, newpath string) error {
			renameCalls++
			if renameCalls == 1 {
				// 模拟 rename 不能覆盖已存在文件（Windows 语义）。
				return errors.New("inject: replace failed")
			}
			return os.Rename(oldpath, newpath)
		},
		remove: func(path string) error {
			if strings.Contains(filepath.Base(path), ".archive-old-") {
				return errors.New("inject: remove backup failed")
			}
			return os.Remove(path)
		},
	}
	err := commitFileWith(tmp, dst, ops)
	requireErrorIs(t, err, ErrBackupLeftover)

	if got := mustRead(t, dst); got != "new" {
		t.Fatalf("committed archive = %q, want new", got)
	}
	entries, readErr := os.ReadDir(dir)
	if readErr != nil {
		t.Fatalf("read dir: %v", readErr)
	}
	leftover := false
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".archive-old-") {
			leftover = true
		}
	}
	if !leftover {
		t.Fatalf("expected backup leftover in %v", entries)
	}
}

func TestCleanupStagingUnsafe(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-old")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := writeStagingMarker(dir, StagingExtract); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	removed, err := CleanupStagingUnsafe(parent)
	if err != nil {
		t.Fatalf("CleanupStagingUnsafe: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	assertNotExist(t, dir)
	assertNotExist(t, stagingMarkerPath(dir))
}

// 直接验证租约分支：新建标记尚未静默，清理必须跳过；Unsafe 仍然可强制
// 删除（Linux 上 stagingLockSupported 为 true，公开入口不会走到租约分支）。
func TestCleanupStagingLeaseSkipsFresh(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-old")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := writeStagingMarker(dir, StagingExtract); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	removed, err := cleanupStaging(parent, false, false, DefaultStagingLeaseGrace)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
	assertExists(t, dir)
	assertExists(t, stagingMarkerPath(dir))

	removed, err = cleanupStaging(parent, true, true, 0)
	if err != nil {
		t.Fatalf("unsafe cleanup: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	assertNotExist(t, dir)
}
