package archive

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 无文件锁平台上的租约清理：标记静默超过宽限期才删除目录。
func TestCleanupStagingByLeaseRemovesOnlyStale(t *testing.T) {
	parent := t.TempDir()
	stale := filepath.Join(parent, ".extract-stale")
	fresh := filepath.Join(parent, ".extract-fresh")
	for _, dir := range []string{stale, fresh} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := writeStagingMarker(dir, StagingExtract); err != nil {
			t.Fatalf("marker: %v", err)
		}
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stagingMarkerPath(stale), past, past); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	removed, err := cleanupStaging(parent, false, false, DefaultStagingLeaseGrace)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	assertNotExist(t, stale)
	assertExists(t, fresh)
}

// 备份目录（SafeToDelete=false）在任何清理路径下都必须保留。
func TestCleanupStagingByLeaseKeepsBackups(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, ".archive-backup-1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := writeStagingMarker(dir, StagingBackup); err != nil {
		t.Fatalf("marker: %v", err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(stagingMarkerPath(dir), past, past); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	removed, err := cleanupStaging(parent, false, false, DefaultStagingLeaseGrace)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
	assertExists(t, dir)
}

// 心跳必须刷新标记 mtime，否则活动解压目录会被误判为超时。
func TestStagingLeaseRefreshesMarker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lease.marker")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = f.Close() }()
	content := []byte("archive-staging v1 kind=extract\n")
	if _, err := f.Write(content); err != nil {
		t.Fatalf("write: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	stop := startStagingLease(f, content, 5*time.Millisecond)
	defer stop()
	deadline := time.Now().Add(2 * time.Second)
	var after os.FileInfo
	for time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
		after, err = os.Stat(path)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if after.ModTime().After(before.ModTime()) {
			break
		}
	}
	if !after.ModTime().After(before.ModTime()) {
		t.Fatalf("mtime not refreshed: before=%v after=%v", before.ModTime(), after.ModTime())
	}
	if after.Size() != int64(len(content)) {
		t.Fatalf("size = %d, want %d", after.Size(), len(content))
	}
}

// 心跳间隔可通过选项配置；0 取默认值，负数在选项校验阶段被拒绝。
func TestStagingLeaseHeartbeatConfigurable(t *testing.T) {
	opts, err := resolveOptions(WithStagingLeaseHeartbeat(50 * time.Millisecond))
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if opts.StagingLeaseHeartbeat != 50*time.Millisecond {
		t.Fatalf("heartbeat = %v", opts.StagingLeaseHeartbeat)
	}
	opts, err = resolveOptions(WithStagingLeaseHeartbeat(0))
	if err != nil {
		t.Fatalf("resolve default: %v", err)
	}
	if opts.StagingLeaseHeartbeat != DefaultStagingLeaseHeartbeat {
		t.Fatalf("default heartbeat = %v", opts.StagingLeaseHeartbeat)
	}
	if _, err := resolveOptions(WithStagingLeaseHeartbeat(-time.Second)); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("negative heartbeat error = %v, want ErrInvalidOption", err)
	}
}

// 清理宽限期可配置，非法值返回 ErrInvalidOption。
func TestCleanupStagingWithGrace(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-g")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := writeStagingMarker(dir, StagingExtract); err != nil {
		t.Fatalf("marker: %v", err)
	}
	past := time.Now().Add(-time.Minute)
	if err := os.Chtimes(stagingMarkerPath(dir), past, past); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	removed, err := cleanupStaging(parent, false, false, time.Hour)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if removed != 0 {
		t.Fatalf("wide grace removed = %d, want 0", removed)
	}
	assertExists(t, dir)
	removed, err = cleanupStaging(parent, false, false, time.Second)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if removed != 1 {
		t.Fatalf("short grace removed = %d, want 1", removed)
	}
	assertNotExist(t, dir)
	if _, err := CleanupStagingWithGrace(parent, 0); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("zero grace error = %v, want ErrInvalidOption", err)
	}
}

// 强制无锁路径，端到端验证“心跳期间跳过、释放并静默后删除”。
func TestLeaseLifecycleWhenLocksUnavailable(t *testing.T) {
	oldSupported := stagingLockSupported
	stagingLockSupported = false
	defer func() { stagingLockSupported = oldSupported }()

	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-live")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	release, err := createStagingMarkerWithHeartbeat(dir, StagingExtract, 10*time.Millisecond)
	if err != nil {
		t.Fatalf("create marker: %v", err)
	}
	removed, err := CleanupStaging(parent)
	if err != nil {
		t.Fatalf("cleanup live: %v", err)
	}
	if removed != 0 {
		t.Fatalf("live removed = %d, want 0", removed)
	}
	time.Sleep(50 * time.Millisecond)
	removed, err = CleanupStaging(parent)
	if err != nil || removed != 0 {
		t.Fatalf("live cleanup after heartbeat = (%d, %v), want (0, nil)", removed, err)
	}
	release()
	past := time.Now().Add(-DefaultStagingLeaseGrace - time.Minute)
	if err := os.Chtimes(stagingMarkerPath(dir), past, past); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	removed, err = CleanupStaging(parent)
	if err != nil {
		t.Fatalf("cleanup stale: %v", err)
	}
	if removed != 1 {
		t.Fatalf("stale removed = %d, want 1", removed)
	}
	assertNotExist(t, dir)
	assertNotExist(t, stagingMarkerPath(dir))
}

// 租约路径同样清扫孤儿标记。
func TestCleanupStagingByLeaseSweepsOrphans(t *testing.T) {
	parent := t.TempDir()
	orphan := filepath.Join(parent, ".extract-orphan")
	if err := writeStagingMarker(orphan, StagingExtract); err != nil {
		t.Fatalf("marker: %v", err)
	}
	old := time.Now().Add(-DefaultStagingLeaseGrace - time.Second)
	if err := os.Chtimes(stagingMarkerPath(orphan), old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	removed, err := cleanupStaging(parent, false, false, DefaultStagingLeaseGrace)
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	assertNotExist(t, stagingMarkerPath(orphan))
}

// 停止心跳必须是幂等的，且停止后不再写入。
func TestStartStagingLeaseStopIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lease.marker")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	stop := startStagingLease(f, []byte("content"), time.Hour)
	stop()
	stop()
	if err := f.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
}
