package archive

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCompressLimits(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "0123456789", 0o644)
	mustWrite(t, filepath.Join(src, "b.txt"), "0123456789", 0o644)

	if err := Zip(src, filepath.Join(t.TempDir(), "a.zip"), WithMaxFiles(1)); !errors.Is(err, ErrEntryCountExceeded) {
		t.Fatalf("MaxFiles error = %v", err)
	}
	if err := Zip(src, filepath.Join(t.TempDir(), "b.zip"), WithMaxFileSize(2)); !errors.Is(err, ErrFileSizeExceeded) {
		t.Fatalf("MaxFileSize error = %v", err)
	}
}

func TestCompressSingleFileFilters(t *testing.T) {
	src := t.TempDir()
	file := filepath.Join(src, "a.txt")
	mustWrite(t, file, "content", 0o644)

	cases := []struct {
		name string
		opt  ArchiveOption
	}{
		{"exclude", WithExcludePatterns("*.txt")},
		{"include", WithIncludeOnly("*.go")},
		{"extension", WithAllowedExtensions(".go")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "a.zip")
			if err := Zip(file, dst, tc.opt); err != nil {
				t.Fatalf("zip: %v", err)
			}
			if _, err := ValidateSingleDirZip(dst); !errors.Is(err, ErrEmptyArchive) {
				t.Fatalf("validate = %v, want ErrEmptyArchive", err)
			}
		})
	}
}

func TestCompressExcludeDirectory(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "keep.txt"), "keep", 0o644)
	mustWrite(t, filepath.Join(src, "skipdir", "nested.txt"), "nested", 0o644)

	dst := filepath.Join(t.TempDir(), "a.zip")
	if err := Zip(src, dst, WithExcludePatterns("skipdir")); err != nil {
		t.Fatalf("zip: %v", err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := Unzip(dst, out); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	assertExists(t, filepath.Join(out, filepath.Base(src), "keep.txt"))
	assertNotExist(t, filepath.Join(out, filepath.Base(src), "skipdir"))
}

func TestDecompressInputValidation(t *testing.T) {
	archivePath := writeTempArchive(t, "a.zip", buildZip(t, []zipItem{
		{name: "top/f.txt", mode: 0o644, body: "x"},
	}))
	if err := Unzip(t.TempDir(), filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("directory as archive = %v", err)
	}
	if err := Unzip("", filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("empty archive path = %v", err)
	}
	if err := Unzip(archivePath, ""); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("empty destination = %v", err)
	}

	dstFile := filepath.Join(t.TempDir(), "file.txt")
	mustWrite(t, dstFile, "file", 0o644)
	if err := Unzip(archivePath, dstFile); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("file as destination = %v", err)
	}
	if err := Unzip(filepath.Join(t.TempDir(), "missing.zip"), filepath.Join(t.TempDir(), "out")); err == nil {
		t.Fatal("expected error for missing archive")
	}
}

func TestMergeIntoExistingTree(t *testing.T) {
	archivePath := writeTempArchive(t, "merge.zip", buildZip(t, []zipItem{
		{name: "top/a.txt", mode: 0o644, body: "new"},
		{name: "top/sub/b.txt", mode: 0o644, body: "b"},
	}))
	dst := t.TempDir()
	mustWrite(t, filepath.Join(dst, "top", "a.txt"), "old", 0o644)
	mustWrite(t, filepath.Join(dst, "top", "sub", "keep.txt"), "keep", 0o644)

	if err := Unzip(archivePath, dst); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	if data := mustRead(t, filepath.Join(dst, "top", "a.txt")); data != "new" {
		t.Fatalf("a.txt = %q, want replaced content", data)
	}
	if data := mustRead(t, filepath.Join(dst, "top", "sub", "keep.txt")); data != "keep" {
		t.Fatalf("keep.txt = %q", data)
	}
	if data := mustRead(t, filepath.Join(dst, "top", "sub", "b.txt")); data != "b" {
		t.Fatalf("b.txt = %q", data)
	}

	conflictPath := writeTempArchive(t, "conflict.zip", buildZip(t, []zipItem{
		{name: "top/x.txt", mode: 0o644, body: "file"},
	}))
	conflictDst := t.TempDir()
	if err := os.MkdirAll(filepath.Join(conflictDst, "top", "x.txt"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := Unzip(conflictPath, conflictDst); !errors.Is(err, ErrDestinationConflict) {
		t.Fatalf("conflict error = %v, want ErrDestinationConflict", err)
	}
	assertExists(t, filepath.Join(conflictDst, "top", "x.txt"))

	replacePath := writeTempArchive(t, "replace.zip", buildZip(t, []zipItem{
		{name: "top/a.txt", mode: 0o644, body: "a"},
	}))
	replaceDst := t.TempDir()
	mustWrite(t, filepath.Join(replaceDst, "top"), "file", 0o644)
	if err := Unzip(replacePath, replaceDst); err != nil {
		t.Fatalf("unzip over file: %v", err)
	}
	info, err := os.Stat(filepath.Join(replaceDst, "top"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() {
		t.Fatal("file was not replaced by directory")
	}
}

func TestSymlinkDestinationConflict(t *testing.T) {
	archivePath := writeTempArchive(t, "conflict.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/link", typ: tarTypeDir, mode: 0o755},
		{name: "top/link", typ: tarSymlink, mode: 0o777, link: "target"},
	}))
	if err := UntarGz(archivePath, filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrDestinationConflict) {
		t.Fatalf("error = %v, want ErrDestinationConflict", err)
	}
}

func TestSymlinkEmptyTarget(t *testing.T) {
	archivePath := writeTempArchive(t, "empty-link.zip", buildZip(t, []zipItem{
		{name: "top/link", mode: os.ModeSymlink | 0o777, body: ""},
	}))
	if err := Unzip(archivePath, filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("error = %v, want ErrSymlinkEscapesRoot", err)
	}
}

func TestHardlinkErrors(t *testing.T) {
	t.Run("target is directory", func(t *testing.T) {
		archivePath := writeTempArchive(t, "hard.tar.gz", buildTarGz(t, []tarItem{
			{name: "top/", typ: tarTypeDir, mode: 0o755},
			{name: "top/hard", typ: tarHardlink, mode: 0o644, link: "top"},
		}))
		if err := UntarGz(archivePath, filepath.Join(t.TempDir(), "out")); !errors.Is(err, ErrUnsupportedEntryType) {
			t.Fatalf("error = %v, want ErrUnsupportedEntryType", err)
		}
	})
	t.Run("missing target", func(t *testing.T) {
		archivePath := writeTempArchive(t, "hard.tar.gz", buildTarGz(t, []tarItem{
			{name: "top/hard", typ: tarHardlink, mode: 0o644, link: "top/missing"},
		}))
		if err := UntarGz(archivePath, filepath.Join(t.TempDir(), "out")); err == nil {
			t.Fatal("expected error for missing hardlink target")
		}
	})
	t.Run("overwrite existing path", func(t *testing.T) {
		archivePath := writeTempArchive(t, "hard.tar.gz", buildTarGz(t, []tarItem{
			{name: "top/target.txt", typ: tarTypeReg, mode: 0o644, body: "shared"},
			{name: "top/f.txt", typ: tarTypeReg, mode: 0o644, body: "old"},
			{name: "top/f.txt", typ: tarHardlink, mode: 0o644, link: "top/target.txt"},
		}))
		out := filepath.Join(t.TempDir(), "out")
		if err := UntarGz(archivePath, out); err != nil {
			t.Fatalf("untar: %v", err)
		}
		targetInfo, err := os.Stat(filepath.Join(out, "top", "target.txt"))
		if err != nil {
			t.Fatal(err)
		}
		hardInfo, err := os.Stat(filepath.Join(out, "top", "f.txt"))
		if err != nil {
			t.Fatal(err)
		}
		if !os.SameFile(targetInfo, hardInfo) {
			t.Fatal("existing file was not replaced by hardlink")
		}
	})
}

func TestArchiverAllFormats(t *testing.T) {
	for _, format := range []ArchiveFormat{FormatZip, FormatTarGz} {
		t.Run(format.String(), func(t *testing.T) {
			archiver, err := NewArchiver(format)
			if err != nil {
				t.Fatal(err)
			}
			src := t.TempDir()
			mustWrite(t, filepath.Join(src, "a.txt"), "a", 0o644)
			archivePath := filepath.Join(t.TempDir(), "a"+string(format))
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
			assertExists(t, filepath.Join(out, filepath.Base(src), "a.txt"))
		})
	}
}

func TestValidateSingleDirFileErrors(t *testing.T) {
	if _, err := ValidateSingleDirZip(t.TempDir()); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("directory error = %v", err)
	}
	if _, err := ValidateSingleDirZip(filepath.Join(t.TempDir(), "missing.zip")); err == nil {
		t.Fatal("expected error for missing archive")
	}
	if _, err := ValidateSingleDirTarGz(t.TempDir()); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("directory error = %v", err)
	}
}

func TestCreateDirAllSecureExistingEntries(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := createDirAllSecure(root, "dir", 0o750); err != nil {
		t.Fatalf("existing dir: %v", err)
	}
	mustWrite(t, filepath.Join(root, "file"), "x", 0o644)
	if err := createDirAllSecure(root, "file/sub", 0o750); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("file as directory = %v", err)
	}
}

func TestSecureJoinEmpty(t *testing.T) {
	root := t.TempDir()
	got, err := secureJoin(root, "")
	if err != nil {
		t.Fatalf("secureJoin empty: %v", err)
	}
	if got != root {
		t.Fatalf("secureJoin empty = %q, want root %q", got, root)
	}
}
