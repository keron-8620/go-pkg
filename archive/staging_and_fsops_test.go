package archive

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// P3-1：硬链接在目标还存在时立即建立，之后目标被替换成符号链接不应再
// 影响已建立的链接（与 GNU tar 的按序语义一致）。
func TestImmediateHardlinkSurvivesTargetReplacement(t *testing.T) {
	data := buildTarGz(t, []tarItem{
		{name: "top/t", typ: tarTypeReg, body: "ORIG"},
		{name: "top/h", typ: tarHardlink, link: "top/t"},
		{name: "top/t", typ: tarSymlink, link: "target2"},
	})
	dst := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(writeTempArchive(t, "a.tar.gz", data), dst); err != nil {
		t.Fatalf("UntarGz: %v", err)
	}
	h := filepath.Join(dst, "top", "h")
	info, err := os.Lstat(h)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() {
		t.Fatalf("h mode = %v, want regular file", info.Mode())
	}
	if got := mustRead(t, h); got != "ORIG" {
		t.Fatalf("h content = %q, want ORIG", got)
	}
	target := filepath.Join(dst, "top", "t")
	tinfo, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}
	if tinfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("t mode = %v, want symlink", tinfo.Mode())
	}
	if link, _ := os.Readlink(target); link != "target2" {
		t.Fatalf("t link = %q, want target2", link)
	}
}

// P3-2：普通条目名归一化后为空（"."）必须报错，不能静默丢弃内容。
func TestDotRegularEntryRejected(t *testing.T) {
	tarPath := writeTempArchive(t, "dot.tar.gz", buildTarGz(t, []tarItem{
		{name: ".", typ: tarTypeReg, body: "junk"},
	}))
	if err := UntarGz(tarPath, filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("tar err = %v, want ErrInvalidPath", err)
	}

	zipPath := writeTempArchive(t, "dot.zip", buildZip(t, []zipItem{
		{name: ".", mode: 0o600, body: "junk"},
	}))
	if err := Unzip(zipPath, filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("zip err = %v, want ErrInvalidPath", err)
	}
}

// P3-3：允许以当前目录 "." 作为压缩源，归档顶层名取目录实际名称。
func TestCompressCurrentDirectory(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "hello", 0o600)
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(src, "sub", "b.txt"), "world", 0o600)

	t.Chdir(src)
	dst := filepath.Join(t.TempDir(), "o.zip")
	if err := Zip(".", dst); err != nil {
		t.Fatalf("Zip(\".\"): %v", err)
	}
	top, err := ValidateSingleDirZip(dst)
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	if want := filepath.Base(src); top != want {
		t.Fatalf("top = %q, want %q", top, want)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := Unzip(dst, out); err != nil {
		t.Fatalf("Unzip: %v", err)
	}
	if got := mustRead(t, filepath.Join(out, top, "sub", "b.txt")); got != "world" {
		t.Fatalf("content = %q, want world", got)
	}
}

// P3-4：遗留暂存目录的查找与清理工具。
func TestStagingDirsAndCleanup(t *testing.T) {
	parent := t.TempDir()
	for _, name := range []string{".extract-a", ".archive-backup-b", "keep", ".extract-userdata"} {
		if err := os.Mkdir(filepath.Join(parent, name), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(parent, ".extract-userdata", "keep.txt"), "K", 0o600)
	mustWrite(t, filepath.Join(parent, ".extract-file"), "x", 0o600)
	if err := writeStagingMarker(filepath.Join(parent, ".extract-a"), StagingExtract); err != nil {
		t.Fatal(err)
	}
	if err := writeStagingMarker(filepath.Join(parent, ".archive-backup-b"), StagingBackup); err != nil {
		t.Fatal(err)
	}

	dirs, err := StagingDirs(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 2 {
		t.Fatalf("dirs = %v, want 2 entries", dirs)
	}
	if filepath.Base(dirs[0].Path) != ".archive-backup-b" || filepath.Base(dirs[1].Path) != ".extract-a" {
		t.Fatalf("unexpected order: %v", dirs)
	}
	if dirs[0].Kind != StagingBackup || dirs[0].SafeToDelete {
		t.Fatalf("backup entry = %+v, want unsafe backup", dirs[0])
	}
	if dirs[1].Kind != StagingExtract || !dirs[1].SafeToDelete {
		t.Fatalf("extract entry = %+v, want safe extract", dirs[1])
	}
	for _, dir := range dirs {
		if dir.Reason == "" {
			t.Fatalf("entry %+v has no reason", dir)
		}
	}

	if !stagingLockSupported {
		// 无文件锁平台按 mtime 租约清理：回拨标记时间后才可删除。
		past := time.Now().Add(-DefaultStagingLeaseGrace - time.Minute)
		if err := os.Chtimes(stagingMarkerPath(filepath.Join(parent, ".extract-a")), past, past); err != nil {
			t.Fatal(err)
		}
	}
	removed, err := CleanupStaging(parent)
	if err != nil {
		t.Fatalf("CleanupStaging: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1 (only safe extract dir)", removed)
	}
	assertExists(t, filepath.Join(parent, "keep"))
	assertExists(t, filepath.Join(parent, ".extract-file"))
	assertExists(t, filepath.Join(parent, ".extract-userdata", "keep.txt"))
	assertNotExist(t, filepath.Join(parent, ".extract-a"))
	assertNotExist(t, filepath.Join(parent, ".extract-a.marker"))
	assertExists(t, filepath.Join(parent, ".archive-backup-b"))
	assertExists(t, filepath.Join(parent, ".archive-backup-b.marker"))

	removed, err = CleanupStaging(parent)
	if err != nil || removed != 0 {
		t.Fatalf("second cleanup = %d, %v; want 0, nil", removed, err)
	}

	if _, err := StagingDirs(filepath.Join(parent, "missing")); err == nil {
		t.Fatal("expected error for missing parent")
	}
}

func TestStagingMarkerRequiredAndValidated(t *testing.T) {
	parent := t.TempDir()
	unmarked := filepath.Join(parent, ".extract-unmarked")
	if err := os.Mkdir(unmarked, 0o750); err != nil {
		t.Fatal(err)
	}
	spoofed := filepath.Join(parent, ".extract-spoofed")
	if err := os.Mkdir(spoofed, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagingMarkerPath(spoofed), []byte("not-our-marker\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// 标记是符号链接时也不应信任。
	linkTarget := filepath.Join(parent, "marker-target")
	mustWrite(t, linkTarget, stagingMarkerContent(StagingExtract), 0o600)
	linked := filepath.Join(parent, ".extract-linked")
	if err := os.Mkdir(linked, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(linkTarget, stagingMarkerPath(linked)); err != nil {
		t.Skip("symlinks unsupported")
	}

	dirs, err := StagingDirs(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 0 {
		t.Fatalf("dirs = %v, want none", dirs)
	}
}

func TestExtractLeavesNoStagingBehind(t *testing.T) {
	arc := writeTempArchive(t, "a.zip", buildZip(t, []zipItem{{name: "top/a.txt", mode: 0o644, body: "A"}}))
	parent := t.TempDir()
	if err := Unzip(arc, filepath.Join(parent, "out")); err != nil {
		t.Fatal(err)
	}
	assertNoStaging(t, parent)
}

func TestMergeCommitLeavesNoBackupBehind(t *testing.T) {
	arc := writeTempArchive(t, "a.zip", buildZip(t, []zipItem{{name: "top/a.txt", mode: 0o644, body: "A"}}))
	parent := t.TempDir()
	out := filepath.Join(parent, "out")
	mustWrite(t, filepath.Join(out, "keep.txt"), "K", 0o600)
	if err := Unzip(arc, out); err != nil {
		t.Fatal(err)
	}
	assertExists(t, filepath.Join(out, "keep.txt"))
	assertNoStaging(t, parent)
}

func assertNoStaging(t *testing.T, parent string) {
	t.Helper()
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, stagingExtractPrefix) || strings.HasPrefix(name, stagingBackupPrefix) {
			t.Fatalf("leftover staging entry %q", name)
		}
	}
}

// P4：补充 createDirAllSecure / ensureNoSymlinkParents 的边界分支。
func TestCreateDirAllSecureNoops(t *testing.T) {
	root := t.TempDir()
	if err := createDirAllSecure(root, "", 0o750); err != nil {
		t.Fatalf("empty rel: %v", err)
	}
	if err := createDirAllSecure(root, ".", 0o750); err != nil {
		t.Fatalf("dot rel: %v", err)
	}
}

func TestEnsureNoSymlinkParentsBranches(t *testing.T) {
	root := t.TempDir()
	if err := ensureNoSymlinkParents(root, "file"); err != nil {
		t.Fatalf("single segment: %v", err)
	}
	if err := ensureNoSymlinkParents(root, "missing/sub/file"); err == nil {
		t.Fatal("expected error for missing parent segment")
	}
	mustWrite(t, filepath.Join(root, "file"), "x", 0o600)
	if err := ensureNoSymlinkParents(root, "file/sub/file"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("err = %v, want ErrInvalidPath", err)
	}
}

func TestCreateHardlinkLinkFailure(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "target.txt"), "x", 0o600)
	ex := newExtractor(root, DefaultOptions())
	// 链接所在父目录不存在：Lstat 目标成功，最终 os.Link 失败。
	done, err := ex.createHardlink(pendingHardlink{
		entry:  "missing/h.txt",
		target: "target.txt",
		path:   filepath.Join(root, "missing", "h.txt"),
	})
	if err == nil {
		t.Fatalf("done = %v, want link error", done)
	}
}

func TestCreateDirAllSecureLstatError(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("permission semantics differ on this platform")
	}
	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(blocked, 0o750) }()
	if err := createDirAllSecure(root, "blocked/sub", 0o750); err == nil {
		t.Fatal("expected lstat error")
	}
}

func TestCleanupStagingRemoveError(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("permission semantics differ on this platform")
	}
	parent := t.TempDir()
	leftover := filepath.Join(parent, ".extract-x", "inner")
	if err := os.MkdirAll(leftover, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeStagingMarker(filepath.Join(parent, ".extract-x"), StagingExtract); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(parent, ".extract-x"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(parent, ".extract-x", "inner"), 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = os.Chmod(parent, 0o750)
		_ = os.Chmod(filepath.Join(parent, ".extract-x"), 0o750)
		_ = os.Chmod(filepath.Join(parent, ".extract-x", "inner"), 0o750)
	}()
	if _, err := CleanupStaging(parent); err == nil {
		t.Fatal("expected remove error")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestTarGzWriterError(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "x", 0o600)
	// 直接调用写实现，确保写入错误会向上传播。
	if err := writeTarGz(failWriter{}, src, DefaultOptions(), nil); err == nil {
		t.Fatal("expected write error")
	}
}

func TestZipWriterError(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "x", 0o600)
	opts := DefaultOptions()
	if err := writeZip(failWriter{}, src, opts, nil); err == nil {
		t.Fatal("expected write error")
	}
}

func TestCreateDirAllSecureMkdirError(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("permission semantics differ on this platform")
	}
	root := t.TempDir()
	blocked := filepath.Join(root, "blocked")
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(blocked, 0o750) }()
	if err := createDirAllSecure(root, "blocked/new", 0o750); err == nil {
		t.Fatal("expected mkdir error")
	}
}

func TestCreateDirAllSecureRootAndDot(t *testing.T) {
	root := t.TempDir()
	if err := createDirAllSecure(root, "", 0o750); err != nil {
		t.Fatalf("empty rel: %v", err)
	}
	if err := createDirAllSecure(root, ".", 0o750); err != nil {
		t.Fatalf("dot rel: %v", err)
	}
}

func TestCompressDestinationLstatError(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "x", 0o600)
	file := filepath.Join(t.TempDir(), "regular")
	mustWrite(t, file, "x", 0o600)
	if err := Zip(src, filepath.Join(file, "o.zip")); err == nil {
		t.Fatal("expected lstat destination error")
	}
}

func TestStagingMarkerErrorBranches(t *testing.T) {
	base := t.TempDir()
	missing := filepath.Join(base, "missing", ".extract-x")
	if err := writeStagingMarker(missing, StagingExtract); err == nil {
		t.Fatal("expected write error for missing parent")
	}

	dir := filepath.Join(base, ".extract-y")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	// 标记路径被目录占用时，os.Remove 会失败（目录非空）。
	if err := os.Mkdir(filepath.Join(base, ".extract-y.marker"), 0o750); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(base, ".extract-y.marker", "x"), "x", 0o600)
	if err := removeStagingMarker(dir); err == nil {
		t.Fatal("expected marker removal error")
	}
}

func TestHasStagingMarkerUnreadable(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("permission semantics differ on this platform")
	}
	base := t.TempDir()
	dir := filepath.Join(base, ".extract-z")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeStagingMarker(dir, StagingExtract); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stagingMarkerPath(dir), 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(stagingMarkerPath(dir), 0o600) }()
	if hasStagingMarker(dir, StagingExtract) {
		t.Fatal("unreadable marker must not be trusted")
	}
}

type limitWriter struct {
	n int
}

func (w *limitWriter) Write(p []byte) (int, error) {
	if w.n <= 0 {
		return 0, io.ErrClosedPipe
	}
	if len(p) > w.n {
		w.n = 0
		return 0, io.ErrClosedPipe
	}
	w.n -= len(p)
	return len(p), nil
}

func TestTarGzGzipCloseError(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt", "x"), "x", 0o600)
	if err := os.MkdirAll(filepath.Join(src, "a.txt"), 0o750); err != nil {
		if err := os.RemoveAll(filepath.Join(src, "a.txt")); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite(t, filepath.Join(src, "a.txt", "data.txt"), "payload", 0o600)
	// 允许 gzip 头写入，但后续压缩数据在 Close 时写不进去。
	if err := writeTarGz(&limitWriter{n: 20}, src, DefaultOptions(), nil); err == nil {
		t.Fatal("expected gzip close error")
	}
}

func TestFailedExtractLeavesNoStaging(t *testing.T) {
	parent := t.TempDir()
	bad := filepath.Join(t.TempDir(), "bad.zip")
	mustWrite(t, bad, "not a zip", 0o600)
	if err := Unzip(bad, filepath.Join(parent, "out")); err == nil {
		t.Fatal("expected error")
	}
	assertNoStaging(t, parent)
}

func TestCreateHardlinkStatErrors(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("permission semantics differ on this platform")
	}
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "target.txt"), "T", 0o600)
	blocked := filepath.Join(root, "blocked")
	if err := os.Mkdir(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(blocked, 0o750) }()
	ex := newExtractor(root, DefaultOptions())
	if _, err := ex.createHardlink(pendingHardlink{
		entry:  "blocked/h",
		target: "blocked/sub/target.txt",
		path:   filepath.Join(root, "blocked", "h"),
	}); err == nil {
		t.Fatal("expected stat error under unreadable parent")
	}
	if _, err := ex.createHardlink(pendingHardlink{
		entry:  "blocked/h2",
		target: "target.txt",
		path:   filepath.Join(root, "blocked", "sub", "h2"),
	}); err == nil {
		t.Fatal("expected stat error for unreadable link path")
	}
}

func TestCreateHardlinkReplaceRemoveError(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("permission semantics differ on this platform")
	}
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "target.txt"), "T", 0o600)
	mustWrite(t, filepath.Join(root, "h"), "old", 0o600)
	if err := os.Chmod(root, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(root, 0o750) }()
	ex := newExtractor(root, DefaultOptions())
	if _, err := ex.createHardlink(pendingHardlink{
		entry:  "h",
		target: "target.txt",
		path:   filepath.Join(root, "h"),
	}); err == nil {
		t.Fatal("expected replace error in read-only directory")
	}
}

func TestCleanupStagingSweepsOrphanMarkers(t *testing.T) {
	parent := t.TempDir()
	// 有效孤儿标记：没有对应目录，应被清理；先做旧以满足 mtime 宽限期。
	orphanDir := filepath.Join(parent, ".extract-gone")
	if err := os.WriteFile(stagingMarkerPath(orphanDir), []byte(stagingMarkerContent(StagingExtract)), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-DefaultStagingLeaseGrace - time.Second)
	if err := os.Chtimes(stagingMarkerPath(orphanDir), old, old); err != nil {
		t.Fatal(err)
	}
	// 内容不符的标记不应被删除。
	fakeDir := filepath.Join(parent, ".archive-backup-fake")
	if err := os.WriteFile(stagingMarkerPath(fakeDir), []byte("not-ours\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	removed, err := CleanupStaging(parent)
	if err != nil {
		t.Fatalf("CleanupStaging: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
	assertNotExist(t, stagingMarkerPath(orphanDir))
	assertExists(t, stagingMarkerPath(fakeDir))
}

func TestStagingDirsRejectsOversizedMarker(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-big")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	content := stagingMarkerContent(StagingExtract) + strings.Repeat("x", 1<<20)
	if err := os.WriteFile(stagingMarkerPath(dir), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	dirs, err := StagingDirs(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) != 0 {
		t.Fatalf("oversized marker listed: %v", dirs)
	}
}

func TestCleanupStagingBestEffort(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("permission semantics differ on this platform")
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-x")
	if err := os.Mkdir(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := writeStagingMarker(dir, StagingExtract); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(parent, ".extract-gone")
	if err := os.WriteFile(stagingMarkerPath(orphan), []byte(stagingMarkerContent(StagingExtract)), 0o600); err != nil {
		t.Fatal(err)
	}
	// 只读父目录：目录与孤儿标记都无法删除，但清理应继续并汇总错误。
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(parent, 0o750) }()
	removed, err := CleanupStaging(parent)
	if err == nil {
		t.Fatal("expected cleanup error in read-only parent")
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0", removed)
	}
	assertExists(t, dir)
	assertExists(t, filepath.Join(parent, ".extract-gone.marker"))
}

func TestCleanupStagingSweepsReplacedPathMarkers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires privileges on Windows")
	}
	parent := t.TempDir()
	dirTarget := t.TempDir()
	link := filepath.Join(parent, ".extract-link")
	if err := os.Symlink(dirTarget, link); err != nil {
		t.Skip("symlinks unsupported")
	}
	if err := os.WriteFile(stagingMarkerPath(link), []byte(stagingMarkerContent(StagingExtract)), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(parent, ".archive-backup-file")
	mustWrite(t, file, "user data", 0o600)
	if err := os.WriteFile(stagingMarkerPath(file), []byte(stagingMarkerContent(StagingBackup)), 0o600); err != nil {
		t.Fatal(err)
	}
	// 两个孤儿标记都做旧，绕过 mtime 宽限期。
	old := time.Now().Add(-DefaultStagingLeaseGrace - time.Second)
	for _, marker := range []string{stagingMarkerPath(link), stagingMarkerPath(file)} {
		if err := os.Chtimes(marker, old, old); err != nil {
			t.Fatal(err)
		}
	}

	removed, err := CleanupStaging(parent)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 2 {
		t.Fatalf("removed = %d, want 2", removed)
	}
	assertNotExist(t, stagingMarkerPath(link))
	assertNotExist(t, stagingMarkerPath(file))
	// 只删除标记，不碰用户路径本身。
	if _, err := os.Lstat(link); err != nil {
		t.Fatalf("symlink removed: %v", err)
	}
	if got := mustRead(t, file); got != "user data" {
		t.Fatalf("file replaced: %q", got)
	}
}

func TestOrphanStagingMarkersReadError(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("permission semantics differ on this platform")
	}
	parent := t.TempDir()
	if err := os.Chmod(parent, 0o000); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(parent, 0o750) }()
	if _, err := orphanStagingMarkers(parent, DefaultStagingLeaseGrace); err == nil {
		t.Fatal("expected read error for unreadable parent")
	}
}
