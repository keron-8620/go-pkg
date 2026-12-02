package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	unixOnly(t)
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			src := t.TempDir()
			mustWrite(t, filepath.Join(src, "hello.txt"), "hello", 0o644)
			mustWrite(t, filepath.Join(src, "empty.txt"), "", 0o644)
			mustWrite(t, filepath.Join(src, "sub", "nested.txt"), "nested", 0o644)
			mustWrite(t, filepath.Join(src, "sub", "exec.sh"), "#!/bin/sh\necho hi\n", 0o755)
			mustWrite(t, filepath.Join(src, "目录", "文件.txt"), "unicode", 0o644)
			if err := os.MkdirAll(filepath.Join(src, "emptydir"), 0o750); err != nil {
				t.Fatal(err)
			}

			archivePath := filepath.Join(t.TempDir(), "sample"+format.ext)
			if err := format.compress(src, archivePath); err != nil {
				t.Fatalf("compress: %v", err)
			}
			top, err := format.validate(archivePath)
			if err != nil {
				t.Fatalf("validate: %v", err)
			}
			if want := filepath.Base(src); top != want {
				t.Fatalf("top dir = %q, want %q", top, want)
			}

			out := filepath.Join(t.TempDir(), "out")
			if err := format.decompress(archivePath, out); err != nil {
				t.Fatalf("decompress: %v", err)
			}

			got := treePaths(t, filepath.Join(out, top))
			want := treePaths(t, src)
			if len(got) != len(want) {
				t.Fatalf("tree mismatch:\n got %v\nwant %v", got, want)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Fatalf("tree mismatch at %d:\n got %v\nwant %v", i, got, want)
				}
			}
			if data := mustRead(t, filepath.Join(out, top, "hello.txt")); data != "hello" {
				t.Fatalf("hello.txt = %q", data)
			}
			if data := mustRead(t, filepath.Join(out, top, "目录", "文件.txt")); data != "unicode" {
				t.Fatalf("unicode file = %q", data)
			}

			info, err := os.Stat(filepath.Join(out, top, "hello.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("default file mode = %o, want 600", info.Mode().Perm())
			}

			outExec := filepath.Join(t.TempDir(), "exec")
			if err := format.decompress(archivePath, outExec, WithPreserveExecutable(true)); err != nil {
				t.Fatalf("decompress with exec: %v", err)
			}
			execInfo, err := os.Stat(filepath.Join(outExec, top, "sub", "exec.sh"))
			if err != nil {
				t.Fatal(err)
			}
			if execInfo.Mode().Perm() != 0o700 {
				t.Fatalf("exec mode = %o, want 700", execInfo.Mode().Perm())
			}
			nonExecInfo, err := os.Stat(filepath.Join(outExec, top, "hello.txt"))
			if err != nil {
				t.Fatal(err)
			}
			if nonExecInfo.Mode().Perm() != 0o600 {
				t.Fatalf("non-exec mode = %o, want 600", nonExecInfo.Mode().Perm())
			}
		})
	}
}

func TestCompressSingleFile(t *testing.T) {
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "single.txt")
			mustWrite(t, src, "payload", 0o644)
			archivePath := filepath.Join(t.TempDir(), "single"+format.ext)
			if err := format.compress(src, archivePath); err != nil {
				t.Fatalf("compress: %v", err)
			}
			if _, err := format.validate(archivePath); !errors.Is(err, ErrSingleEntryNotDir) {
				t.Fatalf("validate single file = %v, want ErrSingleEntryNotDir", err)
			}
			out := filepath.Join(t.TempDir(), "out")
			if err := format.decompress(archivePath, out); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			if data := mustRead(t, filepath.Join(out, "single.txt")); data != "payload" {
				t.Fatalf("single.txt = %q", data)
			}
		})
	}
}

func TestRelativeDestination(t *testing.T) {
	format := allFormats[0]
	work := t.TempDir()
	t.Chdir(work)
	mustWrite(t, "src/a.txt", "a", 0o644)

	if err := format.compress("src", "sub/o.zip"); err != nil {
		t.Fatalf("compress to relative subdir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(work, "sub", "o.zip")); err != nil {
		t.Fatalf("archive not created: %v", err)
	}
	if err := format.decompress("sub/o.zip", "out"); err != nil {
		t.Fatalf("decompress to relative dst: %v", err)
	}
	if data := mustRead(t, filepath.Join(work, "out", "src", "a.txt")); data != "a" {
		t.Fatalf("a.txt = %q", data)
	}
}

func TestCompressIsAtomic(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "f.txt"), "x", 0o644)
	dst := filepath.Join(t.TempDir(), "out.zip")
	mustWrite(t, dst, "sentinel", 0o600)

	err := Zip(filepath.Join(src, "missing"), dst)
	if err == nil {
		t.Fatal("expected error for missing source")
	}
	if data := mustRead(t, dst); data != "sentinel" {
		t.Fatalf("destination was modified: %q", data)
	}

	dirDst := t.TempDir()
	if err := Zip(src, dirDst); err == nil {
		t.Fatal("expected error when destination is a directory")
	}
	if err := Zip(src, src); err == nil {
		t.Fatal("expected error when destination equals source")
	}
}

func TestCompressSkipsDestinationInsideSource(t *testing.T) {
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			src := t.TempDir()
			mustWrite(t, filepath.Join(src, "keep.txt"), "keep", 0o644)
			dst := filepath.Join(src, "self"+format.ext)

			if err := format.compress(src, dst); err != nil {
				t.Fatalf("compress into source: %v", err)
			}
			out := filepath.Join(t.TempDir(), "out")
			if err := format.decompress(dst, out); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			top, err := format.validate(dst)
			if err != nil {
				t.Fatal(err)
			}
			paths := treePaths(t, filepath.Join(out, top))
			if len(paths) != 1 || paths[0] != "keep.txt" {
				t.Fatalf("archive should only contain keep.txt, got %v", paths)
			}
			assertNotExist(t, filepath.Join(out, top, "self"+format.ext))
		})
	}
}

func TestEmptyArchiveValidation(t *testing.T) {
	cases := []struct {
		name     string
		path     string
		validate func(string, ...ArchiveOption) (string, error)
	}{
		{"zip", writeTempArchive(t, "empty.zip", buildZip(t, nil)), ValidateSingleDirZip},
		{"tar.gz", writeTempArchive(t, "empty.tar.gz", buildTarGz(t, nil)), ValidateSingleDirTarGz},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.validate(tc.path); !errors.Is(err, ErrEmptyArchive) {
				t.Fatalf("validate empty = %v, want ErrEmptyArchive", err)
			}
		})
	}
}

func TestValidateSingleDir(t *testing.T) {
	dirZip := []zipItem{
		{name: "top/", mode: os.ModeDir | 0o755},
		{name: "top/f.txt", mode: 0o644, body: "x"},
	}
	implicitZip := []zipItem{
		{name: "top/f.txt", mode: 0o644, body: "x"},
	}
	multiZip := []zipItem{
		{name: "a/f.txt", mode: 0o644, body: "x"},
		{name: "b/g.txt", mode: 0o644, body: "y"},
	}
	singleZip := []zipItem{
		{name: "only.txt", mode: 0o644, body: "x"},
	}
	tarDir := []tarItem{
		{name: "top/", typ: tarTypeDir, mode: 0o755},
		{name: "top/f.txt", typ: tarTypeReg, body: "x"},
	}
	tarImplicit := []tarItem{
		{name: "top/f.txt", typ: tarTypeReg, body: "x"},
	}
	tarMulti := []tarItem{
		{name: "a/f.txt", typ: tarTypeReg, body: "x"},
		{name: "b/g.txt", typ: tarTypeReg, body: "y"},
	}
	tarSingle := []tarItem{
		{name: "only.txt", typ: tarTypeReg, body: "x"},
	}

	tests := []struct {
		name     string
		path     string
		validate func(string, ...ArchiveOption) (string, error)
		want     string
		wantErr  error
	}{
		{"zip explicit dir", writeTempArchive(t, "d.zip", buildZip(t, dirZip)), ValidateSingleDirZip, "top", nil},
		{"zip implicit dir", writeTempArchive(t, "i.zip", buildZip(t, implicitZip)), ValidateSingleDirZip, "top", nil},
		{"zip multiple", writeTempArchive(t, "m.zip", buildZip(t, multiZip)), ValidateSingleDirZip, "", ErrMultipleTopLevelEntries},
		{"zip single file", writeTempArchive(t, "s.zip", buildZip(t, singleZip)), ValidateSingleDirZip, "", ErrSingleEntryNotDir},
		{"tar explicit dir", writeTempArchive(t, "d.tar.gz", buildTarGz(t, tarDir)), ValidateSingleDirTarGz, "top", nil},
		{"tar implicit dir", writeTempArchive(t, "i.tar.gz", buildTarGz(t, tarImplicit)), ValidateSingleDirTarGz, "top", nil},
		{"tar multiple", writeTempArchive(t, "m.tar.gz", buildTarGz(t, tarMulti)), ValidateSingleDirTarGz, "", ErrMultipleTopLevelEntries},
		{"tar single file", writeTempArchive(t, "s.tar.gz", buildTarGz(t, tarSingle)), ValidateSingleDirTarGz, "", ErrSingleEntryNotDir},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.validate(tc.path)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("validate: %v", err)
			}
			if got != tc.want {
				t.Fatalf("top = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNewArchiver(t *testing.T) {
	for _, format := range []ArchiveFormat{FormatZip, FormatTarGz, "ZIP", "tgz"} {
		archiver, err := NewArchiver(format)
		if err != nil {
			t.Fatalf("NewArchiver(%q): %v", format, err)
		}
		if archiver == nil {
			t.Fatalf("NewArchiver(%q) returned nil", format)
		}
	}
	if _, err := NewArchiver("rar"); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("unsupported format error = %v", err)
	}
	if FormatZip.String() != "zip" || FormatTarGz.String() != "tar.gz" {
		t.Fatalf("format strings: %q %q", FormatZip, FormatTarGz)
	}
}

func TestArchiverAdapter(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "a", 0o644)
	archiver, err := NewArchiver(FormatZip)
	if err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(t.TempDir(), "a.zip")
	if err := archiver.Compress(src, archivePath); err != nil {
		t.Fatalf("Compress: %v", err)
	}
	if top, err := archiver.ValidateSingleDir(archivePath); err != nil || top != filepath.Base(src) {
		t.Fatalf("ValidateSingleDir = %q, %v", top, err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := archiver.Decompress(archivePath, out); err != nil {
		t.Fatalf("Decompress: %v", err)
	}
	if data := mustRead(t, filepath.Join(out, filepath.Base(src), "a.txt")); data != "a" {
		t.Fatalf("a.txt = %q", data)
	}
}

func TestArchiveFileMode(t *testing.T) {
	unixOnly(t)
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "a", 0o644)
	dst := filepath.Join(t.TempDir(), "mode.zip")
	if err := Zip(src, dst, WithArchiveFileMode(0o640)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Fatalf("archive mode = %o, want 640", info.Mode().Perm())
	}
}

func TestContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "a", 0o644)
	if err := Zip(src, filepath.Join(t.TempDir(), "a.zip"), WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("compress canceled = %v, want context.Canceled", err)
	}

	archivePath := filepath.Join(t.TempDir(), "a.zip")
	if err := Zip(src, archivePath); err != nil {
		t.Fatal(err)
	}
	if err := Unzip(archivePath, filepath.Join(t.TempDir(), "out"), WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("decompress canceled = %v, want context.Canceled", err)
	}
}

func TestExtractIntoExistingDirectory(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "a", 0o644)
	archivePath := filepath.Join(t.TempDir(), "a.zip")
	if err := Zip(src, archivePath); err != nil {
		t.Fatal(err)
	}

	dst := t.TempDir()
	mustWrite(t, filepath.Join(dst, "keep.txt"), "keep", 0o644)
	if err := Unzip(archivePath, dst); err != nil {
		t.Fatalf("decompress into existing: %v", err)
	}
	if data := mustRead(t, filepath.Join(dst, "keep.txt")); data != "keep" {
		t.Fatalf("existing file was modified: %q", data)
	}
	assertExists(t, filepath.Join(dst, filepath.Base(src), "a.txt"))
}

func TestSortedMultipleTopLevelError(t *testing.T) {
	path := writeTempArchive(t, "multi.zip", buildZip(t, []zipItem{
		{name: "b/f.txt", mode: 0o644, body: "x"},
		{name: "a/f.txt", mode: 0o644, body: "x"},
	}))
	_, err := ValidateSingleDirZip(path)
	if err == nil {
		t.Fatal("expected error")
	}
	message := err.Error()
	if !strings.Contains(message, "a, b") {
		t.Fatalf("top-level names not sorted in %q", message)
	}
}
