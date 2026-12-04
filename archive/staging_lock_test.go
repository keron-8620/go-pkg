//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd || illumos

package archive

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func TestCleanupStagingUnsafeBypassesLease(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-live")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	release, err := createStagingMarker(dir, StagingExtract)
	if err != nil {
		t.Fatalf("create marker: %v", err)
	}
	defer release()

	removed, err := CleanupStaging(parent)
	if err != nil {
		t.Fatalf("CleanupStaging: %v", err)
	}
	if removed != 0 {
		t.Fatalf("safe cleanup removed %d in-use dirs, want 0", removed)
	}
	assertExists(t, dir)

	removed, err = CleanupStagingUnsafe(parent)
	if err != nil {
		t.Fatalf("CleanupStagingUnsafe: %v", err)
	}
	if removed != 1 {
		t.Fatalf("unsafe cleanup removed %d, want 1", removed)
	}
	assertNotExist(t, dir)
}

// 文件系统不提供 flock（ENOLCK）时：解压仍可用，活动租约由登记表识别并
// 跳过（不 open/close 标记，避免在 POSIX 记录锁平台释放进程级锁）；没有
// 登记信息的遗留标记则无法判定，清理必须拒绝，直到显式 Unsafe。
func TestCleanupStagingRefusesWhenLockUnavailable(t *testing.T) {
	oldFlock := flockFn
	defer func() { flockFn = oldFlock }()
	flockFn = func(int, int) error { return syscall.ENOLCK }

	parent := t.TempDir()
	live := filepath.Join(parent, ".extract-live")
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	release, err := createStagingMarker(live, StagingExtract)
	if err != nil {
		t.Fatalf("create marker on lock-less fs: %v", err)
	}
	removed, err := CleanupStaging(parent)
	if err != nil || removed != 0 {
		t.Fatalf("cleanup with active lease = (%d, %v), want (0, nil)", removed, err)
	}
	assertExists(t, live)
	release()

	stale := filepath.Join(parent, ".extract-stale")
	if err := os.MkdirAll(stale, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := writeStagingMarker(stale, StagingExtract); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	removed, err = CleanupStaging(parent)
	requireErrorIs(t, err, ErrStagingCleanupUnsupported)
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
	assertExists(t, stale)

	removed, err = CleanupStagingUnsafe(parent)
	if err != nil {
		t.Fatalf("CleanupStagingUnsafe: %v", err)
	}
	if removed != 2 {
		t.Fatalf("unsafe cleanup removed %d, want 2", removed)
	}
	assertNotExist(t, live)
	assertNotExist(t, stale)
}

// 加锁失败（如只读文件系统）必须作为普通错误返回，而不是静默降级。
func TestCreateStagingMarkerLockError(t *testing.T) {
	old := flockFn
	flockFn = func(int, int) error { return syscall.EACCES }
	defer func() { flockFn = old }()
	if _, err := createStagingMarker(t.TempDir(), StagingExtract); err == nil || !strings.Contains(err.Error(), "lock staging marker") {
		t.Fatalf("expected lock error, got %v", err)
	}
}
