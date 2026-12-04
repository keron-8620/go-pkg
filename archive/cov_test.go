package archive

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWithinRootDirect(t *testing.T) {
	root := t.TempDir()
	if !withinRoot(root, filepath.Join(root, "a", "b")) {
		t.Fatal("child should be within root")
	}
	if !withinRoot(root, root) {
		t.Fatal("root should be within itself")
	}
	if withinRoot(root, filepath.Join(root, "..", "outside")) {
		t.Fatal("parent should be outside root")
	}
}

func TestCheckContextDirect(t *testing.T) {
	if err := checkContext(nil); err != nil { //nolint:staticcheck // 验证 nil context 的兼容性
		t.Fatalf("nil context: %v", err)
	}
	if err := checkContext(context.Background()); err != nil {
		t.Fatalf("background: %v", err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := checkContext(canceled); err == nil {
		t.Fatal("expected context error")
	}
}

func TestCopyWithLimitDirect(t *testing.T) {
	var buf bytes.Buffer
	if _, err := copyWithLimit(context.Background(), &buf, strings.NewReader("abcdef"), 3, make([]byte, 4), ErrFileSizeExceeded); err != ErrFileSizeExceeded { //nolint:errorlint // 直接比较哨兵
		t.Fatalf("limit error = %v", err)
	}
	buf.Reset()
	if _, err := copyWithLimit(context.Background(), &buf, strings.NewReader("hello"), 0, make([]byte, 3), ErrFileSizeExceeded); err != nil {
		t.Fatalf("unlimited copy: %v", err)
	}
	if buf.String() != "hello" {
		t.Fatalf("copy = %q", buf.String())
	}

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := copyWithLimit(canceled, io.Discard, strings.NewReader("x"), 0, make([]byte, 2), ErrFileSizeExceeded); err == nil {
		t.Fatal("expected canceled context error")
	}

	// failingReader 在第一次读取时返回错误。
	if _, err := copyWithLimit(context.Background(), io.Discard, failingReader{}, 0, make([]byte, 2), ErrFileSizeExceeded); err == nil {
		t.Fatal("expected reader error")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, io.ErrUnexpectedEOF
}

func TestSizeCheckingReaderDirect(t *testing.T) {
	reader := &sizeCheckingReader{rc: io.NopCloser(strings.NewReader("abcdef")), expected: 3, name: "a"}
	if _, err := io.ReadAll(reader); err == nil {
		t.Fatal("expected size mismatch for oversized content")
	}
	truncated := &sizeCheckingReader{rc: io.NopCloser(strings.NewReader("ab")), expected: 5, name: "b"}
	if _, err := io.ReadAll(truncated); err == nil {
		t.Fatal("expected size mismatch for truncated content")
	}
	ok := &sizeCheckingReader{rc: io.NopCloser(strings.NewReader("ab")), expected: 2, name: "c"}
	if got, err := io.ReadAll(ok); err != nil || string(got) != "ab" {
		t.Fatalf("read = %q, %v", got, err)
	}
}

func TestTarEntryReaderDirect(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	body := []byte("content")
	if err := tw.WriteHeader(&tar.Header{Name: "f", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(bytes.NewReader(buf.Bytes()))
	if _, err := tr.Next(); err != nil {
		t.Fatal(err)
	}
	reader := &tarEntryReader{tr: tr, name: "f"}
	if _, err := io.ReadAll(reader); err != nil {
		t.Fatalf("read entry: %v", err)
	}
	if _, err := reader.Read(make([]byte, 1)); err == nil {
		t.Fatal("expected read-past-end error")
	}
}

func TestCommitDirect(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "tmp")
	mustWrite(t, tmp, "data", 0o600)

	dstDir := t.TempDir()
	mustWrite(t, filepath.Join(dstDir, "occupied"), "x", 0o644)
	if err := commitFile(tmp, dstDir); err == nil {
		t.Fatal("expected commitFile failure over non-empty directory")
	}

	file := filepath.Join(t.TempDir(), "file")
	mustWrite(t, file, "x", 0o644)
	tempRoot := t.TempDir()
	if err := commitDir(tempRoot, filepath.Join(file, "child")); err == nil {
		t.Fatal("expected commitDir failure when parent is a file")
	}
	var moves []mergeMove
	if err := mergeMissing(filepath.Join(t.TempDir(), "missing"), t.TempDir(), &moves, os.Rename); err == nil {
		t.Fatal("expected mergeMissing failure for missing source")
	}
}

func TestExtractorDirectBranches(t *testing.T) {
	root := t.TempDir()
	options := DefaultOptions()
	extractor := newExtractor(root, options)

	negative := archiveEntry{name: "a", clean: "a", kind: kindRegular, size: -1}
	if err := extractor.writeFile(filepath.Join(root, "a"), negative); err == nil {
		t.Fatal("expected invalid size error")
	}
	noContent := archiveEntry{name: "a", clean: "a", kind: kindRegular, size: 1}
	if err := extractor.writeFile(filepath.Join(root, "a"), noContent); err == nil {
		t.Fatal("expected missing content error")
	}
}

func TestExtractDestinationUnderFile(t *testing.T) {
	archivePath := writeTempArchive(t, "a.zip", buildZip(t, []zipItem{
		{name: "top/f.txt", mode: 0o644, body: "x"},
	}))
	file := filepath.Join(t.TempDir(), "regular")
	mustWrite(t, file, "x", 0o644)
	if err := Unzip(archivePath, filepath.Join(file, "out")); err == nil {
		t.Fatal("expected error for destination under a regular file")
	}
}

func TestCompressInvalidSources(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "a.zip")
	for _, src := range []string{"", "\x00", ".."} {
		if err := Zip(src, dst); err == nil {
			t.Fatalf("expected error for source %q", src)
		}
	}

	file := filepath.Join(t.TempDir(), "regular")
	mustWrite(t, file, "x", 0o644)
	if err := Zip(t.TempDir(), filepath.Join(file, "out.zip")); err == nil {
		t.Fatal("expected error when destination parent is a file")
	}
}

func TestSymlinkParentIsSymlink(t *testing.T) {
	requireSymlinkSupport(t)
	archivePath := writeTempArchive(t, "parent.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/d", typ: tarSymlink, mode: 0o777, link: "target"},
		{name: "top/d/sub", typ: tarSymlink, mode: 0o777, link: "x"},
	}))
	if err := UntarGz(archivePath, filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("expected error when parent is a symlink")
	}
}

func TestHardlinkToDirectory(t *testing.T) {
	archivePath := writeTempArchive(t, "dir-hard.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/d", typ: tarTypeDir, mode: 0o755},
		{name: "top/d/hard", typ: tarHardlink, mode: 0o644, link: "top/d"},
	}))
	if err := UntarGz(archivePath, filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("expected error for hardlink over directory")
	}
}

func TestUnreadableSourceFile(t *testing.T) {
	unixOnly(t)
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	src := t.TempDir()
	path := filepath.Join(src, "secret.txt")
	mustWrite(t, path, "secret", 0o600)
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	if err := Zip(src, filepath.Join(t.TempDir(), "a.zip")); err == nil {
		t.Fatal("expected open error for unreadable source")
	}
}

func TestUnreadableSourceDirectory(t *testing.T) {
	unixOnly(t)
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	src := t.TempDir()
	dir := filepath.Join(src, "locked")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := TarGz(src, filepath.Join(t.TempDir(), "a.tar.gz")); err == nil {
		t.Fatal("expected walk error for unreadable directory")
	}
}

func TestCommitFileRejectsDirectoryDestination(t *testing.T) {
	tmp := filepath.Join(t.TempDir(), "tmp")
	mustWrite(t, tmp, "data", 0o600)
	dst := filepath.Join(t.TempDir(), "emptydir")
	if err := os.Mkdir(dst, 0o750); err != nil {
		t.Fatal(err)
	}
	err := commitFile(tmp, dst)
	if !errors.Is(err, ErrUnsafeDestination) {
		t.Fatalf("commitFile over directory = %v, want ErrUnsafeDestination", err)
	}
	info, statErr := os.Stat(dst)
	if statErr != nil || !info.IsDir() {
		t.Fatalf("destination directory was disturbed: %v, %v", info, statErr)
	}
}

func TestCreateDirAllSecureErrorBranches(t *testing.T) {
	if err := createDirAllSecure(filepath.Join(t.TempDir(), "missing"), "a", 0o750); err == nil {
		t.Fatal("expected mkdir failure under missing root")
	}
	file := filepath.Join(t.TempDir(), "file")
	mustWrite(t, file, "x", 0o644)
	if err := createDirAllSecure(file, "a", 0o750); err == nil {
		t.Fatal("expected lstat failure when root is a file")
	}
}

func TestWriteSymlinkAndLinkDirect(t *testing.T) {
	root := t.TempDir()
	options := DefaultOptions()
	extractor := newExtractor(root, options)

	missingTarget := archiveEntry{name: "link", clean: "link", kind: kindSymlink}
	if err := extractor.writeSymlink(filepath.Join(root, "link"), missingTarget); err == nil {
		t.Fatal("expected error for symlink without target")
	}

	openErr := archiveEntry{name: "link", clean: "link", kind: kindSymlink, open: func() (io.ReadCloser, error) {
		return nil, io.ErrUnexpectedEOF
	}}
	if _, err := readEntryLink(openErr); err == nil {
		t.Fatal("expected opener error")
	}

	emptyLink := archiveEntry{name: "hard", clean: "hard", kind: kindHardlink, link: ""}
	if err := extractor.queueHardlink(filepath.Join(root, "hard"), emptyLink); err == nil {
		t.Fatal("expected invalid hardlink target error")
	}
}

func TestWriteFileTargetIsDirectory(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "a"), 0o750); err != nil {
		t.Fatal(err)
	}
	extractor := newExtractor(root, DefaultOptions())
	entry := archiveEntry{name: "a", clean: "a", kind: kindRegular, size: 1, open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("x")), nil
	}}
	if err := extractor.writeFile(filepath.Join(root, "a"), entry); err == nil {
		t.Fatal("expected destination conflict for directory target")
	}
}

func TestCompressDanglingSymlinkSource(t *testing.T) {
	requireSymlinkSupport(t)
	dir := t.TempDir()
	link := filepath.Join(dir, "dangling")
	if err := os.Symlink(filepath.Join(dir, "missing"), link); err != nil {
		t.Fatal(err)
	}
	if err := Zip(link, filepath.Join(t.TempDir(), "a.zip")); err == nil {
		t.Fatal("expected error for dangling symlink source")
	}
}

func TestCompressUnreadableDirectoryZip(t *testing.T) {
	unixOnly(t)
	if os.Geteuid() == 0 {
		t.Skip("permissions are not enforced for root")
	}
	src := t.TempDir()
	dir := filepath.Join(src, "locked")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if err := Zip(src, filepath.Join(t.TempDir(), "a.zip")); err == nil {
		t.Fatal("expected walk error for unreadable directory")
	}
}

type errorReader struct{}

func (errorReader) Read([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestHandleEmptyCleanName(t *testing.T) {
	extractor := newExtractor(t.TempDir(), DefaultOptions())
	if err := extractor.handle(archiveEntry{kind: kindRegular, clean: "", name: "."}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("empty entry name err = %v, want ErrInvalidPath", err)
	}
	if extractor.entries != 1 {
		t.Fatalf("entries = %d, want 1", extractor.entries)
	}
	// 归档根目录条目（"." 目录）仍应被静默跳过，供 GNU tar 的点根归档使用。
	if err := extractor.handle(archiveEntry{kind: kindDir, clean: "", name: "."}); err != nil {
		t.Fatalf("root directory entry must be skipped: %v", err)
	}
	if extractor.entries != 2 {
		t.Fatalf("entries = %d, want 2", extractor.entries)
	}
}

func TestWriteFileStatError(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	mustWrite(t, file, "x", 0o644)
	extractor := newExtractor(root, DefaultOptions())
	entry := archiveEntry{name: "file/x", clean: "file/x", kind: kindRegular, size: 1, open: func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader("x")), nil
	}}
	if err := extractor.writeFile(filepath.Join(root, "file", "x"), entry); err == nil {
		t.Fatal("expected stat error when parent is a file")
	}
}

func TestReadEntryLinkReadError(t *testing.T) {
	entry := archiveEntry{name: "link", clean: "link", kind: kindSymlink, open: func() (io.ReadCloser, error) {
		return io.NopCloser(errorReader{}), nil
	}}
	if _, err := readEntryLink(entry); err == nil {
		t.Fatal("expected read error")
	}
}
