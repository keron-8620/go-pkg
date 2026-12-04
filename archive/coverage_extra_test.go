package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// ---------------------------------------------------------------------------
// compress / write.go
// ---------------------------------------------------------------------------

func TestCompressRejectsInvalidDestination(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src")
	mustWrite(t, filepath.Join(src, "f.txt"), "hello", 0o600)
	base := t.TempDir()

	tests := []struct {
		name string
		dst  string
		opts []ArchiveOption
	}{
		{"negative option", filepath.Join(base, "a.zip"), []ArchiveOption{WithMaxFileSize(-1)}},
		{"empty destination", "  ", nil},
		{"NUL destination", "a\x00b.zip", nil},
		{"destination equals source", src, nil},
		{"destination is directory", base, nil},
		{"destination parent is a file", filepath.Join(base, "file", "a.zip"), nil},
	}
	if err := os.WriteFile(filepath.Join(base, "file"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := compress(src, tc.dst, writeZip, tc.opts...); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestCommitFileWithInjectedFailures(t *testing.T) {
	dir := t.TempDir()
	newContent := "new"

	newTemp := func() string {
		p := filepath.Join(dir, "tmp-"+time.Now().Format("150405.000000000"))
		if err := os.WriteFile(p, []byte(newContent), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}

	t.Run("destination does not exist and rename fails", func(t *testing.T) {
		tmp := newTemp()
		dst := filepath.Join(dir, "missing.zip")
		ops := commitFileOps{rename: func(string, string) error { return errors.New("injected") }, remove: os.Remove}
		err := commitFileWith(tmp, dst, ops)
		if err == nil || errors.Is(err, ErrUnsafeDestination) {
			t.Fatalf("expected plain rename error, got %v", err)
		}
	})

	t.Run("backup rename fails", func(t *testing.T) {
		tmp := newTemp()
		dst := filepath.Join(dir, "old.zip")
		if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		ops := commitFileOps{rename: func(string, string) error { return errors.New("injected") }, remove: os.Remove}
		err := commitFileWith(tmp, dst, ops)
		if err == nil || !strings.Contains(err.Error(), "back up") {
			t.Fatalf("expected backup error, got %v", err)
		}
	})

	t.Run("rollback restores backup", func(t *testing.T) {
		tmp := newTemp()
		dst := filepath.Join(dir, "rollback.zip")
		if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		calls := 0
		rename := func(oldpath, newpath string) error {
			calls++
			if calls == 1 || calls == 3 {
				return errors.New("injected")
			}
			return os.Rename(oldpath, newpath)
		}
		err := commitFileWith(tmp, dst, commitFileOps{rename: rename, remove: os.Remove})
		if err == nil {
			t.Fatal("expected commit error")
		}
		if got := mustRead(t, dst); got != "old" {
			t.Fatalf("destination not restored: %q", got)
		}
	})

	t.Run("rollback failure joins both errors", func(t *testing.T) {
		tmp := newTemp()
		dst := filepath.Join(dir, "rollback2.zip")
		if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		calls := 0
		rename := func(oldpath, newpath string) error {
			calls++
			if calls == 1 || calls == 3 || calls == 4 {
				return errors.New("injected")
			}
			return os.Rename(oldpath, newpath)
		}
		err := commitFileWith(tmp, dst, commitFileOps{rename: rename, remove: os.Remove})
		if err == nil || !strings.Contains(err.Error(), "restore") {
			t.Fatalf("expected restore error, got %v", err)
		}
	})

	t.Run("backup removal failure reports leftover", func(t *testing.T) {
		tmp := newTemp()
		dst := filepath.Join(dir, "leftover.zip")
		if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		calls := 0
		rename := func(oldpath, newpath string) error {
			calls++
			if calls == 1 {
				return errors.New("injected")
			}
			return os.Rename(oldpath, newpath)
		}
		remove := func(string) error { return errors.New("injected") }
		err := commitFileWith(tmp, dst, commitFileOps{rename: rename, remove: remove})
		if !errors.Is(err, ErrBackupLeftover) {
			t.Fatalf("expected ErrBackupLeftover, got %v", err)
		}
		if got := mustRead(t, dst); got != newContent {
			t.Fatalf("destination = %q", got)
		}
	})

	t.Run("successful fallback", func(t *testing.T) {
		tmp := newTemp()
		dst := filepath.Join(dir, "ok.zip")
		if err := os.WriteFile(dst, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		calls := 0
		rename := func(oldpath, newpath string) error {
			calls++
			if calls == 1 {
				return errors.New("injected")
			}
			return os.Rename(oldpath, newpath)
		}
		if err := commitFileWith(tmp, dst, commitFileOps{rename: rename, remove: os.Remove}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := mustRead(t, dst); got != newContent {
			t.Fatalf("destination = %q", got)
		}
	})
}

func TestMergeMissingReadError(t *testing.T) {
	var moves []mergeMove
	err := mergeMissing(filepath.Join(t.TempDir(), "missing"), t.TempDir(), &moves, os.Rename)
	if err == nil {
		t.Fatal("expected read directory error")
	}
}

func TestCommitDirWithInjectedFailures(t *testing.T) {
	realOps := commitFSOps{rename: os.Rename, removeAll: os.RemoveAll}

	t.Run("rename fails when destination absent", func(t *testing.T) {
		parent := t.TempDir()
		temp := filepath.Join(parent, "temp")
		if err := os.Mkdir(temp, 0o700); err != nil {
			t.Fatal(err)
		}
		ops := commitFSOps{rename: func(string, string) error { return errors.New("injected") }, removeAll: os.RemoveAll}
		err := commitDirWith(temp, filepath.Join(parent, "dst"), ops)
		if err == nil || !strings.Contains(err.Error(), "commit extraction") {
			t.Fatalf("expected commit error, got %v", err)
		}
	})

	t.Run("destination is a file", func(t *testing.T) {
		parent := t.TempDir()
		temp := filepath.Join(parent, "temp")
		if err := os.Mkdir(temp, 0o700); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(parent, "dst")
		if err := os.WriteFile(dst, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := commitDirWith(temp, dst, realOps); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("expected ErrInvalidPath, got %v", err)
		}
	})

	t.Run("backup rename fails", func(t *testing.T) {
		parent := t.TempDir()
		temp := filepath.Join(parent, "temp")
		if err := os.Mkdir(temp, 0o700); err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(parent, "dst")
		if err := os.Mkdir(dst, 0o700); err != nil {
			t.Fatal(err)
		}
		ops := commitFSOps{rename: func(string, string) error { return errors.New("injected") }, removeAll: os.RemoveAll}
		err := commitDirWith(temp, dst, ops)
		if err == nil || !strings.Contains(err.Error(), "backup destination") {
			t.Fatalf("expected backup error, got %v", err)
		}
	})

	t.Run("commit rename fails and rollback succeeds", func(t *testing.T) {
		parent := t.TempDir()
		temp := filepath.Join(parent, "temp")
		mustWrite(t, filepath.Join(temp, "new.txt"), "new", 0o600)
		dst := filepath.Join(parent, "dst")
		mustWrite(t, filepath.Join(dst, "old.txt"), "old", 0o600)
		calls := 0
		ops := commitFSOps{
			rename: func(oldpath, newpath string) error {
				calls++
				if calls == 2 {
					return errors.New("injected")
				}
				return os.Rename(oldpath, newpath)
			},
			removeAll: os.RemoveAll,
		}
		err := commitDirWith(temp, dst, ops)
		if err == nil || !strings.Contains(err.Error(), "commit extraction") {
			t.Fatalf("expected commit error, got %v", err)
		}
		if got := mustRead(t, filepath.Join(dst, "old.txt")); got != "old" {
			t.Fatalf("rollback restored old content = %q", got)
		}
	})

	t.Run("rollback removeAll failure is joined", func(t *testing.T) {
		parent := t.TempDir()
		temp := filepath.Join(parent, "temp")
		mustWrite(t, filepath.Join(temp, "new.txt"), "new", 0o600)
		dst := filepath.Join(parent, "dst")
		mustWrite(t, filepath.Join(dst, "old.txt"), "old", 0o600)
		calls := 0
		ops := commitFSOps{
			rename: func(oldpath, newpath string) error {
				calls++
				if calls == 2 {
					return errors.New("injected")
				}
				return os.Rename(oldpath, newpath)
			},
			removeAll: func(string) error { return errors.New("injected remove") },
		}
		err := commitDirWith(temp, dst, ops)
		if err == nil || !strings.Contains(err.Error(), "rollback destination") {
			t.Fatalf("expected rollback error, got %v", err)
		}
	})

	t.Run("merge conflict restores old directory", func(t *testing.T) {
		parent := t.TempDir()
		temp := filepath.Join(parent, "temp")
		if err := os.Mkdir(temp, 0o700); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(temp, "b"), "new file", 0o600)
		dst := filepath.Join(parent, "dst")
		mustWrite(t, filepath.Join(dst, "b", "old.txt"), "old", 0o600)
		err := commitDirWith(temp, dst, realOps)
		if !errors.Is(err, ErrDestinationConflict) {
			t.Fatalf("expected ErrDestinationConflict, got %v", err)
		}
		if got := mustRead(t, filepath.Join(dst, "b", "old.txt")); got != "old" {
			t.Fatalf("old directory not restored: %q", got)
		}
	})

	t.Run("merge undo failure preserves backup", func(t *testing.T) {
		parent := t.TempDir()
		temp := filepath.Join(parent, "temp")
		if err := os.Mkdir(temp, 0o700); err != nil {
			t.Fatal(err)
		}
		mustWrite(t, filepath.Join(temp, "b"), "new file", 0o600)
		dst := filepath.Join(parent, "dst")
		mustWrite(t, filepath.Join(dst, "a"), "old a", 0o600)
		mustWrite(t, filepath.Join(dst, "b", "old.txt"), "old b", 0o600)
		calls := 0
		ops := commitFSOps{
			rename: func(oldpath, newpath string) error {
				calls++
				if calls >= 4 {
					return errors.New("injected undo")
				}
				return os.Rename(oldpath, newpath)
			},
			removeAll: os.RemoveAll,
		}
		err := commitDirWith(temp, dst, ops)
		if err == nil || !strings.Contains(err.Error(), "merge rollback failed") {
			t.Fatalf("expected merge rollback error, got %v", err)
		}
	})

	t.Run("backup removal failure is best effort", func(t *testing.T) {
		parent := t.TempDir()
		temp := filepath.Join(parent, "temp")
		mustWrite(t, filepath.Join(temp, "new.txt"), "new", 0o600)
		dst := filepath.Join(parent, "dst")
		mustWrite(t, filepath.Join(dst, "old.txt"), "old", 0o600)
		ops := commitFSOps{rename: os.Rename, removeAll: func(string) error { return errors.New("injected") }}
		if err := commitDirWith(temp, dst, ops); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := mustRead(t, filepath.Join(dst, "new.txt")); got != "new" {
			t.Fatalf("new content = %q", got)
		}
	})
}

// ---------------------------------------------------------------------------
// staging
// ---------------------------------------------------------------------------

func TestStagingCleanupWithInvalidGrace(t *testing.T) {
	if _, err := CleanupStagingWithGrace(t.TempDir(), -time.Second); err == nil {
		t.Fatal("expected error for negative grace")
	}
}

func TestCreateStagingMarkerExistingMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(stagingMarkerPath(dir), []byte("busy"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := createStagingMarker(dir, StagingExtract); err == nil {
		t.Fatal("expected O_EXCL error for existing marker")
	}
}

func TestCreateStagingMarkerLockError(t *testing.T) {
	if !stagingLockSupported {
		t.Skip("platform has no staging lock")
	}
	old := flockFn
	flockFn = func(int, int) error { return syscall.EACCES }
	defer func() { flockFn = old }()
	if _, err := createStagingMarker(t.TempDir(), StagingExtract); err == nil || !strings.Contains(err.Error(), "lock staging marker") {
		t.Fatalf("expected lock error, got %v", err)
	}
}

func TestCleanupStagingDirWithoutMarker(t *testing.T) {
	if !stagingLockSupported {
		t.Skip("platform has no staging lock")
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-abc")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	removed, err := cleanupStagingDir(dir, false)
	if err != nil || removed {
		t.Fatalf("cleanupStagingDir = %v, %v", removed, err)
	}
}

func TestCleanupStagingByLeaseDefaultGrace(t *testing.T) {
	if !stagingLockSupported {
		t.Skip("platform has no staging lock")
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-lease")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeStagingMarker(dir, StagingExtract); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * DefaultStagingLeaseGrace)
	if err := os.Chtimes(stagingMarkerPath(dir), old, old); err != nil {
		t.Fatal(err)
	}
	removed, err := cleanupStagingByLease(parent, 0)
	if err != nil || removed != 1 {
		t.Fatalf("cleanupStagingByLease = %d, %v", removed, err)
	}
	assertNotExist(t, dir)
}

func TestHasStagingMarkerMismatch(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, ".backup-mismatch")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeStagingMarker(dir, StagingBackup); err != nil {
		t.Fatal(err)
	}
	if hasStagingMarker(dir, StagingExtract) {
		t.Fatal("marker content mismatch must not match")
	}
	if !hasStagingMarker(dir, StagingBackup) {
		t.Fatal("matching marker must be reported")
	}

	link := filepath.Join(parent, ".extract-link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if hasStagingMarker(link, StagingExtract) {
		t.Fatal("symlinked staging dir must not match")
	}
}

func TestWriteStagingMarkerExisting(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(stagingMarkerPath(dir), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeStagingMarker(dir, StagingExtract); err == nil {
		t.Fatal("expected O_EXCL error")
	}
}

// ---------------------------------------------------------------------------
// walk
// ---------------------------------------------------------------------------

type modeInfo struct {
	os.FileInfo
	mode os.FileMode
}

func (m modeInfo) Mode() os.FileMode { return m.mode }

func TestClassifySourceInvalidPolicy(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f.txt")
	mustWrite(t, file, "x", 0o600)
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := classifySource(modeInfo{FileInfo: info, mode: os.ModeSymlink | 0o777}, "p", SymlinkHandling(9)); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("expected ErrInvalidOption, got %v", err)
	}
	if _, _, _, err := classifySource(modeInfo{FileInfo: info, mode: os.ModeDevice}, "p", SymlinkPreserve); !errors.Is(err, ErrUnsupportedEntryType) {
		t.Fatalf("expected ErrUnsupportedEntryType, got %v", err)
	}
}

func TestWalkSourceResolveErrors(t *testing.T) {
	options := DefaultOptions()
	if err := walkSource("", options, nil, func(sourceEntry) error { return nil }); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath, got %v", err)
	}
	if err := walkSource("a\x00b", options, nil, func(sourceEntry) error { return nil }); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// extract
// ---------------------------------------------------------------------------

func TestExtractorHandleErrors(t *testing.T) {
	root := t.TempDir()

	ex := newExtractor(root, DefaultOptions())
	if err := ex.handle(archiveEntry{clean: "", kind: kindRegular}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for empty name, got %v", err)
	}

	depthOpts := DefaultOptions()
	depthOpts.MaxExtractPathDepth = 1
	ex = newExtractor(root, depthOpts)
	if err := ex.handle(archiveEntry{clean: "a/b", kind: kindRegular}); !errors.Is(err, ErrPathDepthExceeded) {
		t.Fatalf("expected ErrPathDepthExceeded, got %v", err)
	}

	ex = newExtractor(root, DefaultOptions())
	if err := ex.handle(archiveEntry{clean: "x", kind: entryKind(99)}); !errors.Is(err, ErrUnsupportedEntryType) {
		t.Fatalf("expected ErrUnsupportedEntryType, got %v", err)
	}
}

func TestWriteFileMissingContent(t *testing.T) {
	ex := newExtractor(t.TempDir(), DefaultOptions())
	err := ex.handle(archiveEntry{clean: "f.txt", kind: kindRegular, size: 1})
	if !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath, got %v", err)
	}
}

func TestWriteFileOpenError(t *testing.T) {
	ex := newExtractor(t.TempDir(), DefaultOptions())
	err := ex.handle(archiveEntry{
		clean: "f.txt",
		kind:  kindRegular,
		size:  1,
		open:  func() (io.ReadCloser, error) { return nil, errors.New("open boom") },
	})
	if err == nil || !strings.Contains(err.Error(), "open boom") {
		t.Fatalf("expected open error, got %v", err)
	}
}

type closeErrReader struct{}

func (closeErrReader) Read([]byte) (int, error) { return 0, io.EOF }
func (closeErrReader) Close() error             { return errors.New("close boom") }

type openErrReader struct{}

func (openErrReader) Read([]byte) (int, error) { return 0, io.EOF }
func (openErrReader) Close() error             { return nil }

func TestReadEntryLinkErrors(t *testing.T) {
	if _, err := readEntryLink(archiveEntry{}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath, got %v", err)
	}
	tooLong := strings.Repeat("a", maxSymlinkTarget+100)
	if _, err := readEntryLink(archiveEntry{clean: "l", open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(tooLong)), nil
	}}); !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("expected ErrSymlinkEscapesRoot, got %v", err)
	}
	if _, err := readEntryLink(archiveEntry{clean: "l", open: func() (io.ReadCloser, error) {
		return closeErrReader{}, nil
	}}); err == nil || !strings.Contains(err.Error(), "close sym") {
		t.Fatalf("expected close error, got %v", err)
	}
	if _, err := readEntryLink(archiveEntry{clean: "l", open: func() (io.ReadCloser, error) {
		return nil, errors.New("open boom")
	}}); err == nil {
		t.Fatal("expected open error")
	}
}

func TestHardlinkBranchErrors(t *testing.T) {
	root := t.TempDir()
	ex := newExtractor(root, DefaultOptions())

	if err := ex.handle(archiveEntry{clean: "a", kind: kindHardlink, link: "a"}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected self-link error, got %v", err)
	}

	if err := os.Mkdir(filepath.Join(root, "target"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ex.createHardlink(pendingHardlink{entry: "link", target: "target", path: filepath.Join(root, "link")}); !errors.Is(err, ErrUnsupportedEntryType) {
		t.Fatalf("expected ErrUnsupportedEntryType, got %v", err)
	}

	mustWrite(t, filepath.Join(root, "file"), "data", 0o600)
	if err := os.Mkdir(filepath.Join(root, "existing"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := ex.createHardlink(pendingHardlink{entry: "existing", target: "file", path: filepath.Join(root, "existing")}); !errors.Is(err, ErrDestinationConflict) {
		t.Fatalf("expected ErrDestinationConflict, got %v", err)
	}
}

// ---------------------------------------------------------------------------
// zip/tar writers
// ---------------------------------------------------------------------------

func TestWriteZipEntryUnsupportedKind(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	info, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	entry := sourceEntry{abs: "/nonexistent", name: "x", info: info, kind: entryKind(99)}
	if err := writeZipEntry(zw, entry, nil, &total, DefaultOptions()); !errors.Is(err, ErrUnsupportedEntryType) {
		t.Fatalf("expected ErrUnsupportedEntryType, got %v", err)
	}
	entry = sourceEntry{abs: "/nonexistent", name: "x", info: info, kind: kindRegular}
	if err := writeZipEntry(zw, entry, make([]byte, 16), &total, DefaultOptions()); err == nil {
		t.Fatal("expected open error for missing source")
	}
	_ = zw.Close()
}

func TestWriteTarEntryMissingSource(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	info, err := os.Stat(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	total := int64(0)
	entry := sourceEntry{abs: "/nonexistent", name: "x", info: info, kind: kindRegular}
	if err := writeTarEntry(tw, entry, &total, DefaultOptions()); err == nil {
		t.Fatal("expected open error for missing source")
	}
	_ = tw.Close()
}

func TestUntarGzTrailingData(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "top/f.txt", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1, ModTime: time.Unix(0, 0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := gz.Write(make([]byte, maxTarTrailer+1024)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	src := writeTempArchive(t, "trailing.tar.gz", buf.Bytes())
	if err := UntarGz(src, filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrTrailingData) {
		t.Fatalf("expected ErrTrailingData, got %v", err)
	}
}

func TestUntarGzGlobalHeaderSkipped(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	// TypeXGlobalHeader 只允许 PAXRecords，不能带 Name/ModTime 等字段。
	if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader}); err != nil {
		t.Fatal(err)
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
	src := writeTempArchive(t, "global.tar.gz", buf.Bytes())
	dst := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(src, dst); err != nil {
		t.Fatalf("untar: %v", err)
	}
	if got := mustRead(t, filepath.Join(dst, "top", "f.txt")); got != "x" {
		t.Fatalf("content = %q", got)
	}
}

func TestReadArchiveFormatErrors(t *testing.T) {
	garbage := writeTempArchive(t, "garbage.zip", []byte("not an archive"))
	if err := Unzip(garbage, filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("expected error for garbage zip")
	}
	if _, err := ValidateSingleDirZip(garbage); err == nil {
		t.Fatal("expected error for garbage zip validation")
	}

	garbageTar := writeTempArchive(t, "garbage.tar.gz", []byte("not gzip"))
	if err := UntarGz(garbageTar, filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("expected error for garbage tar.gz")
	}
	if _, err := ValidateSingleDirTarGz(garbageTar); err == nil {
		t.Fatal("expected error for garbage tar.gz validation")
	}
}

func TestValidateReaderError(t *testing.T) {
	src := writeTempArchive(t, "x.zip", []byte("data"))
	boom := errors.New("read boom")
	_, err := validateSingleDirFile(src, func(*os.File, int64, ArchiveOptions, func(archiveEntry) error) error {
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatalf("expected boom, got %v", err)
	}
}

func TestUnzipRejectsInvalidEntryName(t *testing.T) {
	src := writeTempArchive(t, "evil.zip", buildZip(t, []zipItem{{name: "../evil.txt", mode: 0o644, body: "x"}}))
	err := Unzip(src, filepath.Join(t.TempDir(), "out"))
	if !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath, got %v", err)
	}
}

func TestUnzipTrailingDataPrefix(t *testing.T) {
	// 校验压缩输入损坏时不会在目标目录留下内容。
	src := writeTempArchive(t, "truncated.zip", buildZip(t, []zipItem{{name: "top/f.txt", mode: 0o644, body: "hello"}}))
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, data[:len(data)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out")
	if err := Unzip(src, dst); err == nil {
		t.Fatal("expected error for truncated zip")
	}
	assertNotExist(t, dst)
}

// ---------------------------------------------------------------------------
// 路径/校验/遍历的补充分支
// ---------------------------------------------------------------------------

func TestNormalizeEntryNameBranches(t *testing.T) {
	cases := []struct {
		name    string
		want    string
		wantErr bool
	}{
		{"", "", true},
		{"a\x00b", "", true},
		{"C:/evil", "", true},
		{"../evil", "", true},
		{"ok/./a", "ok/a", false},
		{".", "", false},
	}
	for _, tc := range cases {
		got, err := normalizeEntryName(tc.name)
		if tc.wantErr != (err != nil) {
			t.Fatalf("normalizeEntryName(%q) err = %v, wantErr %v", tc.name, err, tc.wantErr)
		}
		if !tc.wantErr && got != tc.want {
			t.Fatalf("normalizeEntryName(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestValidateSymlinkTargetBranches(t *testing.T) {
	if err := validateSymlinkTarget("entry", ""); !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("expected ErrSymlinkEscapesRoot for empty target, got %v", err)
	}
	if err := validateSymlinkTarget("entry", "a\x00b"); !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("expected ErrSymlinkEscapesRoot for NUL target, got %v", err)
	}
	if depth := pathDepth(""); depth != 0 {
		t.Fatalf("pathDepth(\"\") = %d", depth)
	}
	if withinRoot("/root", "relative") {
		t.Fatal("relative target must not be within root")
	}
}

func TestWalkSourceBranchCoverage(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "tree")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(dir, "a.txt"), "a", 0o600)

	// 空的 skip 条目被忽略。
	if err := walkSource(dir, DefaultOptions(), []string{""}, func(sourceEntry) error { return nil }); err != nil {
		t.Fatalf("walk with empty skip: %v", err)
	}

	// 顶层悬空符号链接在 EvalSymlinks 阶段报错。
	link := filepath.Join(parent, "dangling")
	if err := os.Symlink("missing-target", link); err != nil {
		t.Skip("symlinks unavailable")
	}
	if err := walkSource(link, DefaultOptions(), nil, func(sourceEntry) error { return nil }); err == nil {
		t.Fatal("expected error for dangling symlink source")
	}

	// SymlinkSkip 策略跳过符号链接条目。
	if err := os.Symlink("a.txt", filepath.Join(dir, "b.link")); err == nil {
		opts := DefaultOptions()
		opts.Symlinks = SymlinkSkip
		var names []string
		if err := walkSource(dir, opts, nil, func(entry sourceEntry) error {
			names = append(names, entry.name)
			return nil
		}); err != nil {
			t.Fatalf("walk with symlink skip: %v", err)
		}
		for _, name := range names {
			if strings.HasSuffix(name, "b.link") {
				t.Fatalf("symlink should be skipped, got %v", names)
			}
		}
	}
}

func TestValidateOptionsAndContextBranches(t *testing.T) {
	src := writeTempArchive(t, "x.zip", buildZip(t, []zipItem{{name: "top/f.txt", mode: 0o644, body: "x"}}))
	if _, err := ValidateSingleDirZip(src, WithMaxFileSize(-1)); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("expected ErrInvalidOption, got %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	read := func(_ *os.File, _ int64, _ ArchiveOptions, consume func(archiveEntry) error) error {
		cancel()
		return consume(archiveEntry{clean: "top", kind: kindDir})
	}
	if _, err := validateSingleDirFile(src, read, WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}

	src2 := writeTempArchive(t, "two.zip", buildZip(t, []zipItem{
		{name: "top/a.txt", mode: 0o644, body: "a"},
		{name: "top/b.txt", mode: 0o644, body: "b"},
	}))
	if _, err := ValidateSingleDirZip(src2, WithMaxFiles(1)); !errors.Is(err, ErrEntryCountExceeded) {
		t.Fatalf("expected ErrEntryCountExceeded, got %v", err)
	}
}

func TestExtractorQuotaAndFilterBranches(t *testing.T) {
	opts := DefaultOptions()
	opts.MaxFiles = 1
	ex := newExtractor(t.TempDir(), opts)
	if err := ex.handle(archiveEntry{clean: "a", kind: kindDir}); err != nil {
		t.Fatalf("first entry: %v", err)
	}
	if err := ex.handle(archiveEntry{clean: "b", kind: kindDir}); !errors.Is(err, ErrEntryCountExceeded) {
		t.Fatalf("expected ErrEntryCountExceeded, got %v", err)
	}

	filterOpts := DefaultOptions()
	filterOpts.AllowedExtensions = []string{".txt"}
	ex = newExtractor(t.TempDir(), filterOpts)
	if err := ex.handle(archiveEntry{
		clean: "a.bin",
		kind:  kindRegular,
		size:  1,
		open:  func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("x")), nil },
	}); err != nil {
		t.Fatalf("filtered entry should be skipped: %v", err)
	}
}

func TestWriteFileMaxFileSizeDirect(t *testing.T) {
	opts := DefaultOptions()
	opts.MaxFileSize = 1
	ex := newExtractor(t.TempDir(), opts)
	err := ex.writeFile(filepath.Join(ex.root, "f"), archiveEntry{
		clean: "f",
		size:  2,
		open:  func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("xx")), nil },
	})
	if !errors.Is(err, ErrFileSizeExceeded) {
		t.Fatalf("expected ErrFileSizeExceeded, got %v", err)
	}
}

func TestCompressDanglingSymlinkSourceWalks(t *testing.T) {
	parent := t.TempDir()
	link := filepath.Join(parent, "dangling")
	if err := os.Symlink("missing-target", link); err != nil {
		t.Skip("symlinks unavailable")
	}
	for _, write := range []archiveWriter{writeZip, writeTarGz} {
		dst := filepath.Join(t.TempDir(), "out")
		if err := compress(link, dst, write); err == nil {
			t.Fatalf("expected walk error for dangling symlink with %T", write)
		}
	}
}

func TestPathBranchStragglers(t *testing.T) {
	// validateSymlinkTarget: too-long target.
	if err := validateSymlinkTarget("a", strings.Repeat("a", maxSymlinkTarget+1)); !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("expected ErrSymlinkEscapesRoot for too-long target, got %v", err)
	}
	// copyWithLimit: short write.
	if _, err := copyWithLimit(context.Background(), shortWriter{}, strings.NewReader("hello"), 0, make([]byte, 8), nil); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("expected io.ErrShortWrite, got %v", err)
	}
	// walkSource: mixed skip entries (valid path with info, then nonexistent).
	tmp := t.TempDir()
	file := filepath.Join(tmp, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := walkSource(file, DefaultOptions(), []string{file, filepath.Join(tmp, "missing")}, func(sourceEntry) error { return nil }); err != nil {
		t.Fatalf("unexpected walkSource error: %v", err)
	}
	// walkSource: resolveSource failure for a nonexistent source.
	if err := walkSource(filepath.Join(tmp, "nope"), DefaultOptions(), nil, func(sourceEntry) error { return nil }); err == nil {
		t.Fatal("expected resolveSource error")
	}
}

func TestWalkSourceMissingSource(t *testing.T) {
	if err := walkSource(filepath.Join(t.TempDir(), "missing"), DefaultOptions(), nil, func(sourceEntry) error { return nil }); err == nil {
		t.Fatal("expected error for missing source")
	}
	if _, err := normalizeEntryName("a\x00b"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath for NUL name, got %v", err)
	}
	// withinRoot with relative parent.
	if withinRoot("rel", "abs") {
		t.Fatal("expected withinRoot to fail for relative parent")
	}
}

type shortWriter struct{}

func (shortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }
