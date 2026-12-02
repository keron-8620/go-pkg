package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNormalizeEntryNameRejectsDotDot(t *testing.T) {
	for _, name := range []string{"../x", "a/../b", "a/..", "./../a", "a/b/../../c", "a//../b"} {
		if _, err := normalizeEntryName(name); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("normalizeEntryName(%q) error = %v, want ErrInvalidPath", name, err)
		}
	}
	if got, err := normalizeEntryName("./a/b"); err != nil || got != "a/b" {
		t.Fatalf("normalizeEntryName(\"./a/b\") = %q, %v", got, err)
	}
}

func TestInsecureWindowsName(t *testing.T) {
	unsafe := []string{"a:b", "CON", "con.txt", "dir/COM1", "trail.", "trail ", "dir/nul", "LPT9.log"}
	for _, name := range unsafe {
		if !insecureWindowsName(name) {
			t.Errorf("insecureWindowsName(%q) = false, want true", name)
		}
	}
	safe := []string{"normal.txt", "a/b/c", "CONS", "auxiliary", "file..name", "x/y"}
	for _, name := range safe {
		if insecureWindowsName(name) {
			t.Errorf("insecureWindowsName(%q) = true, want false", name)
		}
	}
}

func TestWithOptionsSetter(t *testing.T) {
	opts := DefaultOptions()
	opts.MaxFiles = 7
	opts.ExcludePatterns = []string{"*.log"}
	opts.IncludeOnly = []string{"*.txt"}
	option := WithOptions(opts)
	opts.ExcludePatterns[0] = "*.tmp"
	opts.IncludeOnly[0] = "*.md"

	resolved, err := resolveOptions(option)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.MaxFiles != 7 {
		t.Fatalf("MaxFiles = %d", resolved.MaxFiles)
	}
	if resolved.ExcludePatterns[0] != "*.log" || resolved.IncludeOnly[0] != "*.txt" {
		t.Fatalf("选项切片未被复制: %v %v", resolved.ExcludePatterns, resolved.IncludeOnly)
	}
	if resolved.Context == nil || resolved.BufferSize == 0 {
		t.Fatal("默认值未保留")
	}
}

func TestValidateSingleDirInconsistent(t *testing.T) {
	zipPath := writeTempArchive(t, "inconsistent.zip", buildZip(t, []zipItem{
		{name: "a", mode: 0o644, body: "file"},
		{name: "a/b.txt", mode: 0o644, body: "child"},
	}))
	if _, err := ValidateSingleDirZip(zipPath); !errors.Is(err, ErrInconsistentArchive) {
		t.Fatalf("zip error = %v, want ErrInconsistentArchive", err)
	}
	tarPath := writeTempArchive(t, "inconsistent.tar.gz", buildTarGz(t, []tarItem{
		{name: "a/b.txt", typ: tarTypeReg, body: "child"},
		{name: "a", typ: tarTypeReg, body: "file"},
	}))
	if _, err := ValidateSingleDirTarGz(tarPath); !errors.Is(err, ErrInconsistentArchive) {
		t.Fatalf("tar error = %v, want ErrInconsistentArchive", err)
	}

	dupPath := writeTempArchive(t, "dup.zip", buildZip(t, []zipItem{
		{name: "a", mode: os.ModeDir | 0o755},
		{name: "a", mode: 0o644, body: "file"},
	}))
	if _, err := ValidateSingleDirZip(dupPath); !errors.Is(err, ErrInconsistentArchive) {
		t.Fatalf("duplicate error = %v, want ErrInconsistentArchive", err)
	}
}

func TestValidateSingleDirLimits(t *testing.T) {
	archivePath := writeTempArchive(t, "many.zip", buildZip(t, []zipItem{
		{name: "top/a.txt", mode: 0o644, body: "a"},
		{name: "top/b.txt", mode: 0o644, body: "b"},
		{name: "top/c.txt", mode: 0o644, body: "c"},
	}))
	if _, err := ValidateSingleDirZip(archivePath, WithMaxFiles(2)); !errors.Is(err, ErrEntryCountExceeded) {
		t.Fatalf("MaxFiles error = %v, want ErrEntryCountExceeded", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ValidateSingleDirZip(archivePath, WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("context error = %v, want context.Canceled", err)
	}
}

func TestMergeRollbackOnConflict(t *testing.T) {
	dst := t.TempDir()
	mustWrite(t, filepath.Join(dst, "keep.txt"), "keep", 0o600)
	mustWrite(t, filepath.Join(dst, "top", "keep.txt"), "keep-inner", 0o600)
	if err := os.MkdirAll(filepath.Join(dst, "top", "x.txt"), 0o750); err != nil {
		t.Fatal(err)
	}

	archivePath := writeTempArchive(t, "rollback.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/a.txt", typ: tarTypeReg, body: "new"},
		{name: "top/x.txt", typ: tarTypeReg, body: "conflicting-file"},
	}))
	if err := UntarGz(archivePath, dst); !errors.Is(err, ErrDestinationConflict) {
		t.Fatalf("error = %v, want ErrDestinationConflict", err)
	}

	info, err := os.Stat(filepath.Join(dst, "top", "x.txt"))
	if err != nil || !info.IsDir() {
		t.Fatalf("原目录未恢复: info=%v err=%v", info, err)
	}
	if _, err := os.Stat(filepath.Join(dst, "top", "a.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("失败后仍写入了 a.txt: %v", err)
	}
	if data := mustRead(t, filepath.Join(dst, "keep.txt")); data != "keep" {
		t.Fatalf("keep.txt = %q", data)
	}
	if data := mustRead(t, filepath.Join(dst, "top", "keep.txt")); data != "keep-inner" {
		t.Fatalf("top/keep.txt = %q", data)
	}
}

func TestExtractionErrorLeavesExistingDstUntouched(t *testing.T) {
	dst := t.TempDir()
	mustWrite(t, filepath.Join(dst, "sentinel.txt"), "sentinel", 0o600)

	archivePath := writeTempArchive(t, "invalid.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/ok.txt", typ: tarTypeReg, body: "ok"},
		{name: "../evil.txt", typ: tarTypeReg, body: "evil"},
	}))
	if err := UntarGz(archivePath, dst); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("error = %v, want ErrInvalidPath", err)
	}
	if _, err := os.Stat(filepath.Join(dst, "top")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("失败解压留下了条目: %v", err)
	}
	if data := mustRead(t, filepath.Join(dst, "sentinel.txt")); data != "sentinel" {
		t.Fatalf("sentinel.txt = %q", data)
	}
}

func gzipMember(t *testing.T, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTarGzTrailingMemberIgnored(t *testing.T) {
	base := writeTempArchive(t, "base.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/a.txt", typ: tarTypeReg, body: "a"},
	}))
	raw, err := os.ReadFile(base)
	if err != nil {
		t.Fatal(err)
	}
	combined := append(append([]byte(nil), raw...), gzipMember(t, []byte("trailing member"))...)
	path := filepath.Join(t.TempDir(), "extra.tar.gz")
	if err := os.WriteFile(path, combined, 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(path, out); err != nil {
		t.Fatalf("untar: %v", err)
	}
	if data := mustRead(t, filepath.Join(out, "top", "a.txt")); data != "a" {
		t.Fatalf("a.txt = %q", data)
	}
}

func TestTarGzTrailingDataRejected(t *testing.T) {
	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	if err := tw.WriteHeader(&tar.Header{Name: "top/a.txt", Mode: 0o600, Size: 1, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte("a")); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	makeArchive := func(trailer []byte) string {
		raw := append(append([]byte(nil), tarBuf.Bytes()...), trailer...)
		path := filepath.Join(t.TempDir(), "trailer.tar.gz")
		if err := os.WriteFile(path, gzipMember(t, raw), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	if err := UntarGz(makeArchive(make([]byte, 512)), filepath.Join(t.TempDir(), "small")); err != nil {
		t.Fatalf("small trailer should be accepted: %v", err)
	}
	if err := UntarGz(makeArchive(make([]byte, 2<<20)), filepath.Join(t.TempDir(), "big")); !errors.Is(err, ErrTrailingData) {
		t.Fatalf("error = %v, want ErrTrailingData", err)
	}
}

func TestHardlinkForwardReference(t *testing.T) {
	archivePath := writeTempArchive(t, "forward.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/hard.txt", typ: tarHardlink, link: "top/target.txt"},
		{name: "top/target.txt", typ: tarTypeReg, body: "target"},
	}))
	out := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(archivePath, out); err != nil {
		t.Fatalf("untar: %v", err)
	}
	target, err := os.Stat(filepath.Join(out, "top", "target.txt"))
	if err != nil {
		t.Fatal(err)
	}
	hard, err := os.Stat(filepath.Join(out, "top", "hard.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(target, hard) {
		t.Fatal("hard link was not created")
	}
}

func TestHardlinkMissingTarget(t *testing.T) {
	archivePath := writeTempArchive(t, "missing.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/hard.txt", typ: tarHardlink, link: "top/absent.txt"},
	}))
	if err := UntarGz(archivePath, filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrMissingHardlinkTarget) {
		t.Fatalf("error = %v, want ErrMissingHardlinkTarget", err)
	}
}

func TestRejectEscapingSymlinks(t *testing.T) {
	parent := t.TempDir()
	src := filepath.Join(parent, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(parent, "outside.txt"), "outside", 0o600)
	mustSymlink(t, "../outside.txt", filepath.Join(src, "escape"))
	mustSymlink(t, "/etc/passwd", filepath.Join(src, "absolute"))

	defaultArchive := filepath.Join(t.TempDir(), "default.zip")
	if err := Zip(src, defaultArchive); err != nil {
		t.Fatalf("default zip: %v", err)
	}

	rejected := filepath.Join(t.TempDir(), "rejected.zip")
	err := Zip(src, rejected, WithRejectEscapingSymlinks(true))
	if !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("error = %v, want ErrSymlinkEscapesRoot", err)
	}

	onlyAbsolute := filepath.Join(parent, "only-absolute")
	if err := os.MkdirAll(onlyAbsolute, 0o755); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, "/etc/passwd", filepath.Join(onlyAbsolute, "absolute"))
	if err := Zip(onlyAbsolute, filepath.Join(t.TempDir(), "abs.zip"), WithRejectEscapingSymlinks(true)); !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("absolute error = %v, want ErrSymlinkEscapesRoot", err)
	}
}

func TestCompressIntoSubdirectorySkipsCreatedDirs(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "a", 0o600)
	if err := Zip(src, filepath.Join(src, "out", "o.zip")); err != nil {
		t.Fatalf("zip: %v", err)
	}
	zr, err := os.Open(filepath.Join(src, "out", "o.zip"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = zr.Close() }()
	info, err := zr.Stat()
	if err != nil {
		t.Fatal(err)
	}
	zrc, err := zip.NewReader(zr, info.Size())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zrc.File {
		names = append(names, f.Name)
	}
	joined := strings.Join(names, ",")
	if strings.Contains(joined, "out") {
		t.Fatalf("归档包含了为写入而新建的目录: %v", names)
	}
	if !strings.Contains(joined, "a.txt") {
		t.Fatalf("归档缺少 a.txt: %v", names)
	}
}
