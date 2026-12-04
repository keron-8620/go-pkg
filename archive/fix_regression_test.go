package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// pax 全局头不产生归档条目，但仍是 CPU/内存放大器：MaxFiles 必须把它们
// 计入，否则 WithMaxFiles 对 tar.gz 形同虚设。
func TestUntarGzPaxGlobalHeadersRespectMaxFiles(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for i := 0; i < 5; i++ {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader}); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "top/f.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1, ModTime: time.Unix(0, 0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	src := writeTempArchive(t, "pax.tar.gz", buf.Bytes())
	dst := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(src, dst, WithMaxFiles(3)); !errors.Is(err, ErrEntryCountExceeded) {
		t.Fatalf("UntarGz err = %v, want ErrEntryCountExceeded", err)
	}
	if _, err := ValidateSingleDirTarGz(src, WithMaxFiles(3)); !errors.Is(err, ErrEntryCountExceeded) {
		t.Fatalf("ValidateSingleDirTarGz err = %v, want ErrEntryCountExceeded", err)
	}

	// 留出足够配额时归档仍可正常解压，确认计数没有误伤正常路径。
	if err := UntarGz(src, dst, WithMaxFiles(10)); err != nil {
		t.Fatalf("UntarGz with sufficient MaxFiles: %v", err)
	}
	if got := mustRead(t, filepath.Join(dst, "top", "f.txt")); got != "x" {
		t.Fatalf("content = %q, want %q", got, "x")
	}
}

// 提交阶段会 rename 目标目录，把当前工作目录换走会让进程的相对路径失效。
func TestDecompressRejectsWorkingDirectoryDestination(t *testing.T) {
	srcDir := t.TempDir()
	mustWrite(t, filepath.Join(srcDir, "top", "f.txt"), "x", 0o600)
	zipPath := filepath.Join(t.TempDir(), "a.zip")
	if err := Zip(filepath.Join(srcDir, "top"), zipPath); err != nil {
		t.Fatal(err)
	}

	dst := t.TempDir()
	t.Chdir(dst)
	if err := Unzip(zipPath, "."); !errors.Is(err, ErrUnsafeDestination) {
		t.Fatalf("Unzip err = %v, want ErrUnsafeDestination", err)
	}
}

// cleanupStagingArtifacts 必须"先删目录、后删标记"：目录删不掉时保留标记，
// 否则会留下一个 CleanupStaging 无法识别的 .extract-* 目录（Windows 上目录
// 被占用时最容易触发）。
func TestCleanupStagingArtifactsKeepsMarkerOnRemoveAllFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 上只读目录不阻止删除其中的子项")
	}
	root := filepath.Join(t.TempDir(), ".extract-fix")
	blocked := filepath.Join(root, "blocked")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(blocked, "f"), "x", 0o600)
	if err := writeStagingMarker(root, StagingExtract); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(blocked, 0o755)
		_ = os.RemoveAll(root)
		_ = removeStagingMarker(root)
	})
	if err := os.Chmod(blocked, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(root); err == nil {
		t.Skip("文件系统允许删除只读目录中的内容，无法构造失败")
	}

	cleanupStagingArtifacts(root)
	if !hasStagingMarker(root, StagingExtract) {
		t.Fatal("marker removed although the staging directory still exists")
	}

	// 恢复权限后清理成功，目录与标记都必须消失。
	if err := os.Chmod(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	cleanupStagingArtifacts(root)
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("staging directory still exists: %v", err)
	}
	if hasStagingMarker(root, StagingExtract) {
		t.Fatal("marker survived a successful cleanup")
	}
}

// 备份标记必须在 rename(dst, backup) 之前写好，否则两者之间崩溃会留下一个
// 没有标记的 .archive-backup-* 孤儿目录。
func TestCommitDirWritesBackupMarkerBeforeRename(t *testing.T) {
	base := t.TempDir()
	dst := filepath.Join(base, "out")
	mustWrite(t, filepath.Join(dst, "old.txt"), "old", 0o600)
	tempRoot := filepath.Join(base, ".extract-fix")
	mustWrite(t, filepath.Join(tempRoot, "new.txt"), "new", 0o600)

	ops := defaultCommitFSOps
	var backup string
	calls := 0
	ops.rename = func(oldpath, newpath string) error {
		calls++
		if calls == 1 {
			backup = newpath
			if !hasStagingMarker(backup, StagingBackup) {
				t.Errorf("backup marker missing before dst→backup rename")
			}
		}
		return os.Rename(oldpath, newpath)
	}
	if err := commitDirWith(tempRoot, dst, ops); err != nil {
		t.Fatal(err)
	}
	if calls != 3 {
		t.Fatalf("rename calls = %d, want 3 (backup, commit, merge)", calls)
	}
	if hasStagingMarker(backup, StagingBackup) {
		t.Fatal("backup marker left behind after a successful commit")
	}
	if got := mustRead(t, filepath.Join(dst, "new.txt")); got != "new" {
		t.Fatalf("new content = %q, want %q", got, "new")
	}
	if got := mustRead(t, filepath.Join(dst, "old.txt")); got != "old" {
		t.Fatalf("merged old content = %q, want %q", got, "old")
	}
}

// zip 的 EOCD 之后不允许出现被忽略的尾随数据（与 tar.gz 的行为一致），
// 否则拼接文件会被当作合法归档接受。
func TestUnzipRejectsTrailingData(t *testing.T) {
	valid := buildZip(t, []zipItem{{name: "top/f.txt", mode: 0o644, body: "hello"}})
	src := writeTempArchive(t, "trailing.zip", append(append([]byte(nil), valid...), []byte("trailing-bytes")...))
	dst := filepath.Join(t.TempDir(), "out")
	if err := Unzip(src, dst); !errors.Is(err, ErrTrailingData) {
		t.Fatalf("Unzip err = %v, want ErrTrailingData", err)
	}
	if _, err := ValidateSingleDirZip(src); !errors.Is(err, ErrTrailingData) {
		t.Fatalf("ValidateSingleDirZip err = %v, want ErrTrailingData", err)
	}
	assertNotExist(t, dst)
}

// 收紧尾随数据检查后，合法的 EOCD 注释仍必须被接受。
func TestUnzipAcceptsZipComment(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("top/f.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := zw.SetComment("archive comment"); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	src := writeTempArchive(t, "comment.zip", buf.Bytes())
	dst := filepath.Join(t.TempDir(), "out")
	if err := Unzip(src, dst); err != nil {
		t.Fatalf("Unzip: %v", err)
	}
	if got := mustRead(t, filepath.Join(dst, "top", "f.txt")); got != "hello" {
		t.Fatalf("content = %q, want %q", got, "hello")
	}
}

// archive/zip 通过 baseOffset 接受 SFX 前缀：中央目录结束位置会早于 EOCD
// 起点。本模块主动拒绝，避免把任意前缀拼接的 zip 当作合法归档。
func TestUnzipRejectsPrependedData(t *testing.T) {
	valid := buildZip(t, []zipItem{{name: "top/f.txt", mode: 0o644, body: "hello"}})
	src := writeTempArchive(t, "prefixed.zip", append([]byte("MZ-prefix"), valid...))
	dst := filepath.Join(t.TempDir(), "out")
	if err := Unzip(src, dst); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("Unzip err = %v, want ErrUnsupportedFormat", err)
	}
	if _, err := ValidateSingleDirZip(src); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("ValidateSingleDirZip err = %v, want ErrUnsupportedFormat", err)
	}
	assertNotExist(t, dst)
}

// 提交窗口内并发的 CleanupStaging 可能把预留的备份标记当孤儿删掉。提交在
// rename 成功后必须补写标记，保证合并/清理阶段备份目录始终可被识别。
func TestCommitDirRewritesBackupMarkerDeletedByCleanup(t *testing.T) {
	base := t.TempDir()
	dst := filepath.Join(base, "out")
	mustWrite(t, filepath.Join(dst, "old.txt"), "old", 0o600)
	tempRoot := filepath.Join(base, ".extract-new")
	mustWrite(t, filepath.Join(tempRoot, "new.txt"), "new", 0o600)
	var backup string
	calls := 0
	ops := defaultCommitFSOps
	ops.rename = func(oldpath, newpath string) error {
		calls++
		switch calls {
		case 1:
			backup = newpath
			// 模拟并发清理：rename 之前备份目录还不存在，预写标记此时
			// 看起来像孤儿。
			if err := os.Remove(stagingMarkerPath(newpath)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		case 3:
			if !hasStagingMarker(backup, StagingBackup) {
				t.Errorf("backup marker was not rewritten before merge")
			}
		}
		return os.Rename(oldpath, newpath)
	}
	if err := commitDirWith(tempRoot, dst, ops); err != nil {
		t.Fatalf("commitDirWith: %v", err)
	}
	if calls != 3 {
		t.Fatalf("rename calls = %d, want 3", calls)
	}
	assertNotExist(t, tempRoot)
	if got := mustRead(t, filepath.Join(dst, "new.txt")); got != "new" {
		t.Fatalf("new.txt = %q", got)
	}
	if got := mustRead(t, filepath.Join(dst, "old.txt")); got != "old" {
		t.Fatalf("old.txt = %q", got)
	}
	if dirs := backupDirs(t, base); len(dirs) != 0 {
		t.Fatalf("backup dirs left: %v", dirs)
	}
	assertNotExist(t, stagingMarkerPath(backup))
}

// 新鲜孤儿标记可能是并发提交流程预留的（目录尚未 rename 到位），宽限期内
// 不得删除；做旧之后才可清理。
func TestCleanupStagingSkipsFreshOrphanMarker(t *testing.T) {
	parent := t.TempDir()
	orphan := filepath.Join(parent, ".archive-backup-pending")
	if err := writeStagingMarker(orphan, StagingBackup); err != nil {
		t.Fatalf("marker: %v", err)
	}
	removed, err := CleanupStaging(parent)
	if err != nil {
		t.Fatalf("CleanupStaging: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
	assertExists(t, stagingMarkerPath(orphan))

	old := time.Now().Add(-DefaultStagingLeaseGrace - time.Second)
	if err := os.Chtimes(stagingMarkerPath(orphan), old, old); err != nil {
		t.Fatal(err)
	}
	removed, err = CleanupStaging(parent)
	if err != nil {
		t.Fatalf("CleanupStaging after aging: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	assertNotExist(t, stagingMarkerPath(orphan))
}
