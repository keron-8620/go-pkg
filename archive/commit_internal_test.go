package archive

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCommitDirUndoFailure 验证合并回滚本身失败时的行为：不删除新目标
// （避免未还原的旧条目丢失），保留备份目录，并在错误中给出路径。
func TestCommitDirUndoFailure(t *testing.T) {
	base := t.TempDir()
	dst := filepath.Join(base, "dst")
	mustWrite(t, filepath.Join(dst, "top", "keep.txt"), "keep", 0o600)
	if err := os.MkdirAll(filepath.Join(dst, "top", "x.txt"), 0o750); err != nil {
		t.Fatal(err)
	}
	tempRoot := filepath.Join(base, "tmp")
	mustWrite(t, filepath.Join(tempRoot, "top", "a.txt"), "new-a", 0o600)
	mustWrite(t, filepath.Join(tempRoot, "top", "x.txt"), "new-x", 0o600)

	ops := defaultCommitFSOps
	calls := 0
	ops.rename = func(oldpath, newpath string) error {
		calls++
		// 前三次依次是 dst→backup、tempRoot→dst、backup/top/a.txt→dst/top/a.txt；
		// 第四次是冲突后的 undo，注入失败。
		if calls == 4 {
			return errors.New("injected rename failure")
		}
		return os.Rename(oldpath, newpath)
	}
	err := commitDirWith(tempRoot, dst, ops)
	if err == nil || !strings.Contains(err.Error(), "merge rollback failed") {
		t.Fatalf("err = %v, want merge rollback failure", err)
	}
	if calls != 4 {
		t.Fatalf("rename calls = %d, want 4", calls)
	}
	// 已移动的条目不会被删除，说明未继续执行 RemoveAll(dst)。
	assertExists(t, filepath.Join(dst, "top", "a.txt"))
	backups := backupDirs(t, base)
	if len(backups) != 1 {
		t.Fatalf("backup dirs = %v, want exactly one", backups)
	}
}

// TestCommitDirCleanupBestEffort 验证合并成功但备份清理失败时仍返回成功，
// 并保留备份目录（文档中声明的尽力而为语义）。
func TestCommitDirCleanupBestEffort(t *testing.T) {
	base := t.TempDir()
	dst := filepath.Join(base, "dst")
	mustWrite(t, filepath.Join(dst, "keep.txt"), "keep", 0o600)
	tempRoot := filepath.Join(base, "tmp")
	mustWrite(t, filepath.Join(tempRoot, "top", "a.txt"), "a", 0o600)

	ops := defaultCommitFSOps
	ops.removeAll = func(path string) error {
		if strings.Contains(path, ".archive-backup-") {
			return errors.New("injected remove failure")
		}
		return os.RemoveAll(path)
	}
	if err := commitDirWith(tempRoot, dst, ops); err != nil {
		t.Fatalf("commitDirWith: %v", err)
	}
	assertExists(t, filepath.Join(dst, "keep.txt"))
	assertExists(t, filepath.Join(dst, "top", "a.txt"))
	backups := backupDirs(t, base)
	if len(backups) != 1 {
		t.Fatalf("backup dirs = %v, want the best-effort leftover", backups)
	}
}

func backupDirs(t *testing.T, parent string) []string {
	t.Helper()
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() && strings.HasPrefix(entry.Name(), stagingBackupPrefix) {
			dirs = append(dirs, filepath.Join(parent, entry.Name()))
		}
	}
	return dirs
}

// TestHandleRejectsNegativeSize 覆盖 zip 头部声明大小超过 int64 上限时
// 转成负数后的拒绝路径。
func TestHandleRejectsNegativeSize(t *testing.T) {
	ex := newExtractor(t.TempDir(), DefaultOptions())
	err := ex.handle(archiveEntry{clean: "a.txt", kind: kindRegular, size: -1, streamed: true})
	if !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("err = %v, want ErrSizeMismatch", err)
	}
}

func TestCreateDirAllSecureRejectsExistingFile(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "a"), "file", 0o600)
	err := createDirAllSecure(root, "a/b", 0o750)
	if !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("err = %v, want ErrInvalidPath", err)
	}
}

func TestCreateHardlinkRejectsNonRegularTarget(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	ex := newExtractor(root, DefaultOptions())
	done, err := ex.createHardlink(pendingHardlink{entry: "h", target: "dir"})
	if !errors.Is(err, ErrUnsupportedEntryType) {
		t.Fatalf("err = %v, want ErrUnsupportedEntryType", err)
	}
	if done {
		t.Fatal("directory target must not be treated as a resolved hardlink")
	}
}

func TestCompressSingleFileFilteredOut(t *testing.T) {
	src := filepath.Join(t.TempDir(), "drop.log")
	mustWrite(t, src, "log", 0o600)
	dst := filepath.Join(t.TempDir(), "o.zip")
	if err := Zip(src, dst, WithExcludePatterns("*.log")); err != nil {
		t.Fatalf("Zip: %v", err)
	}
	if _, err := ValidateSingleDirZip(dst); !errors.Is(err, ErrEmptyArchive) {
		t.Fatalf("validate err = %v, want ErrEmptyArchive", err)
	}
}
