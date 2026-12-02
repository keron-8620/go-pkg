package archive

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestArchiveTraversalRejected(t *testing.T) {
	names := []string{
		"../evil.txt",
		"a/../../evil.txt",
		`..\evil.txt`,
		"/abs.txt",
		"C:/evil.txt",
	}
	for _, format := range allFormats {
		for _, name := range names {
			t.Run(format.name+"/"+sanitizeTestName(name), func(t *testing.T) {
				parent := t.TempDir()
				dst := filepath.Join(parent, "out")
				var archivePath string
				if format.name == "zip" {
					archivePath = writeTempArchive(t, "evil.zip", buildZip(t, []zipItem{
						{name: name, mode: 0o644, body: "evil"},
					}))
				} else {
					archivePath = writeTempArchive(t, "evil.tar.gz", buildTarGz(t, []tarItem{
						{name: name, typ: tarTypeReg, mode: 0o644, body: "evil"},
					}))
				}
				if err := format.decompress(archivePath, dst); err == nil {
					t.Fatalf("decompress accepted malicious name %q", name)
				}
				assertNotExist(t, filepath.Join(parent, "evil.txt"))
				assertNotExist(t, dst)
			})
		}
	}
}

func sanitizeTestName(name string) string {
	replacer := strings.NewReplacer("/", "_", "\\", "_", "..", "dotdot", ":", "colon")
	return replacer.Replace(name)
}

func TestExtractRejectsDestinationSymlink(t *testing.T) {
	outside := t.TempDir()
	parent := t.TempDir()
	dst := filepath.Join(parent, "linked")
	mustSymlink(t, outside, dst)

	archivePath := writeTempArchive(t, "a.zip", buildZip(t, []zipItem{
		{name: "top/f.txt", mode: 0o644, body: "payload"},
	}))
	err := Unzip(archivePath, dst)
	requireErrorIs(t, err, ErrUnsafeDestination)
	assertNotExist(t, filepath.Join(outside, "top"))
}

func TestExtractReplacesPreexistingSymlink(t *testing.T) {
	outside := t.TempDir()
	dst := t.TempDir()
	mustSymlink(t, outside, filepath.Join(dst, "top"))

	archivePath := writeTempArchive(t, "a.zip", buildZip(t, []zipItem{
		{name: "top/f.txt", mode: 0o644, body: "payload"},
	}))
	if err := Unzip(archivePath, dst); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	assertNotExist(t, filepath.Join(outside, "f.txt"))
	info, err := os.Lstat(filepath.Join(dst, "top"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatal("preexisting symlink was not replaced")
	}
	if data := mustRead(t, filepath.Join(dst, "top", "f.txt")); data != "payload" {
		t.Fatalf("f.txt = %q", data)
	}
}

func TestExtractRejectsEscapingSymlink(t *testing.T) {
	t.Run("tar.gz", func(t *testing.T) {
		parent := t.TempDir()
		dst := filepath.Join(parent, "out")
		archivePath := writeTempArchive(t, "e.tar.gz", buildTarGz(t, []tarItem{
			{name: "top/", typ: tarTypeDir, mode: 0o755},
			{name: "top/escape", typ: tarSymlink, mode: 0o777, link: "../../outside.txt"},
		}))
		err := UntarGz(archivePath, dst)
		requireErrorIs(t, err, ErrSymlinkEscapesRoot)
		assertNotExist(t, filepath.Join(parent, "outside.txt"))
		assertNotExist(t, dst)
	})
	t.Run("zip", func(t *testing.T) {
		parent := t.TempDir()
		dst := filepath.Join(parent, "out")
		archivePath := writeTempArchive(t, "e.zip", buildZip(t, []zipItem{
			{name: "top/", mode: os.ModeDir | 0o755},
			{name: "top/escape", mode: os.ModeSymlink | 0o777, body: "../../outside.txt"},
		}))
		err := Unzip(archivePath, dst)
		requireErrorIs(t, err, ErrSymlinkEscapesRoot)
		assertNotExist(t, filepath.Join(parent, "outside.txt"))
		assertNotExist(t, dst)
	})
}

func TestSymlinkInsideRootIsPreserved(t *testing.T) {
	requireSymlinkSupport(t)
	archivePath := writeTempArchive(t, "link.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/", typ: tarTypeDir, mode: 0o755},
		{name: "top/hello.txt", typ: tarTypeReg, mode: 0o644, body: "hello"},
		{name: "top/link.txt", typ: tarSymlink, mode: 0o777, link: "hello.txt"},
	}))
	out := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(archivePath, out); err != nil {
		t.Fatalf("untar: %v", err)
	}
	linkPath := filepath.Join(out, "top", "link.txt")
	target, err := os.Readlink(linkPath)
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	if target != "hello.txt" {
		t.Fatalf("link target = %q", target)
	}
	if data := mustRead(t, linkPath); data != "hello" {
		t.Fatalf("link content = %q", data)
	}
}

func TestSymlinkPoliciesOnExtract(t *testing.T) {
	requireSymlinkSupport(t)
	archivePath := writeTempArchive(t, "link.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/hello.txt", typ: tarTypeReg, mode: 0o644, body: "hello"},
		{name: "top/link.txt", typ: tarSymlink, mode: 0o777, link: "hello.txt"},
	}))

	outSkip := filepath.Join(t.TempDir(), "skip")
	if err := UntarGz(archivePath, outSkip, WithSymlinks(SymlinkSkip)); err != nil {
		t.Fatalf("untar skip: %v", err)
	}
	assertNotExist(t, filepath.Join(outSkip, "top", "link.txt"))
	assertExists(t, filepath.Join(outSkip, "top", "hello.txt"))

	outError := filepath.Join(t.TempDir(), "error")
	err := UntarGz(archivePath, outError, WithSymlinks(SymlinkError))
	requireErrorIs(t, err, ErrSymlinkNotAllowed)
}

func TestCompressSymlinks(t *testing.T) {
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			src := t.TempDir()
			mustWrite(t, filepath.Join(src, "hello.txt"), "hello", 0o644)
			mustSymlink(t, "hello.txt", filepath.Join(src, "link.txt"))

			archivePath := filepath.Join(t.TempDir(), "links"+format.ext)
			if err := format.compress(src, archivePath); err != nil {
				t.Fatalf("compress: %v", err)
			}
			out := filepath.Join(t.TempDir(), "out")
			if err := format.decompress(archivePath, out); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			top := filepath.Base(src)
			target, err := os.Readlink(filepath.Join(out, top, "link.txt"))
			if err != nil {
				t.Fatalf("readlink: %v", err)
			}
			if target != "hello.txt" {
				t.Fatalf("link target = %q", target)
			}

			skipped := filepath.Join(t.TempDir(), "skipped"+format.ext)
			if err := format.compress(src, skipped, WithSymlinks(SymlinkSkip)); err != nil {
				t.Fatalf("compress skip: %v", err)
			}
			outSkip := filepath.Join(t.TempDir(), "outskip")
			if err := format.decompress(skipped, outSkip); err != nil {
				t.Fatalf("decompress skip: %v", err)
			}
			assertNotExist(t, filepath.Join(outSkip, top, "link.txt"))

			if err := format.compress(src, filepath.Join(t.TempDir(), "err"+format.ext), WithSymlinks(SymlinkError)); !errors.Is(err, ErrSymlinkNotAllowed) {
				t.Fatalf("compress error policy = %v, want ErrSymlinkNotAllowed", err)
			}
		})
	}
}

func TestCompressSymlinkAsSource(t *testing.T) {
	realDir := t.TempDir()
	mustWrite(t, filepath.Join(realDir, "f.txt"), "content", 0o644)
	link := filepath.Join(t.TempDir(), "linkdir")
	mustSymlink(t, realDir, link)

	archivePath := filepath.Join(t.TempDir(), "link.zip")
	if err := Zip(link, archivePath); err != nil {
		t.Fatalf("zip symlink source: %v", err)
	}
	if top, err := ValidateSingleDirZip(archivePath); err != nil || top != "linkdir" {
		t.Fatalf("top = %q, err = %v", top, err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := Unzip(archivePath, out); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	if data := mustRead(t, filepath.Join(out, "linkdir", "f.txt")); data != "content" {
		t.Fatalf("f.txt = %q", data)
	}
}

func TestHardlinkExtracted(t *testing.T) {
	archivePath := writeTempArchive(t, "hard.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/", typ: tarTypeDir, mode: 0o755},
		{name: "top/target.txt", typ: tarTypeReg, mode: 0o644, body: "shared"},
		{name: "top/hard.txt", typ: tarHardlink, mode: 0o644, link: "top/target.txt"},
	}))
	out := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(archivePath, out); err != nil {
		t.Fatalf("untar: %v", err)
	}
	targetInfo, err := os.Stat(filepath.Join(out, "top", "target.txt"))
	if err != nil {
		t.Fatal(err)
	}
	hardInfo, err := os.Stat(filepath.Join(out, "top", "hard.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(targetInfo, hardInfo) {
		t.Fatal("hardlink does not share inode with target")
	}
}

func TestHardlinkEscapeRejected(t *testing.T) {
	archivePath := writeTempArchive(t, "hard.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/hard.txt", typ: tarHardlink, mode: 0o644, link: "../outside.txt"},
	}))
	err := UntarGz(archivePath, filepath.Join(t.TempDir(), "out"))
	requireErrorIs(t, err, ErrInvalidPath)
}

func TestUnsupportedEntryType(t *testing.T) {
	archivePath := writeTempArchive(t, "fifo.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/fifo", typ: tarFifo, mode: 0o644},
	}))
	err := UntarGz(archivePath, filepath.Join(t.TempDir(), "out"))
	requireErrorIs(t, err, ErrUnsupportedEntryType)
}

func TestChecksumValidation(t *testing.T) {
	t.Run("zip", func(t *testing.T) {
		raw := buildZip(t, []zipItem{
			{name: "top/data.bin", mode: 0o644, body: "MARKER-CONTENT", store: true},
		})
		index := bytes.Index(raw, []byte("MARKER-CONTENT"))
		if index < 0 {
			t.Fatal("marker not found in zip")
		}
		raw[index] ^= 0xff
		archivePath := writeTempArchive(t, "bad.zip", raw)
		dst := filepath.Join(t.TempDir(), "out")
		if err := Unzip(archivePath, dst); err == nil {
			t.Fatal("expected checksum error")
		}
		assertNotExist(t, dst)
	})
	t.Run("tar.gz", func(t *testing.T) {
		raw := buildTarGz(t, []tarItem{
			{name: "top/data.bin", typ: tarTypeReg, mode: 0o644, body: "MARKER-CONTENT"},
		})
		raw[len(raw)-8] ^= 0xff
		archivePath := writeTempArchive(t, "bad.tar.gz", raw)
		dst := filepath.Join(t.TempDir(), "out")
		if err := UntarGz(archivePath, dst); err == nil {
			t.Fatal("expected gzip checksum error")
		}
		assertNotExist(t, dst)
	})
}

func TestTruncatedArchive(t *testing.T) {
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			var raw []byte
			if format.name == "zip" {
				raw = buildZip(t, []zipItem{{name: "top/f.txt", mode: 0o644, body: "content"}})
			} else {
				raw = buildTarGz(t, []tarItem{{name: "top/f.txt", typ: tarTypeReg, mode: 0o644, body: "content"}})
			}
			archivePath := writeTempArchive(t, "truncated"+format.ext, raw[:len(raw)/2])
			dst := filepath.Join(t.TempDir(), "out")
			if err := format.decompress(archivePath, dst); err == nil {
				t.Fatal("expected error for truncated archive")
			}
			assertNotExist(t, dst)
		})
	}
}

func TestExtractSizeLimits(t *testing.T) {
	zipPath := writeTempArchive(t, "limits.zip", buildZip(t, []zipItem{
		{name: "top/a.txt", mode: 0o644, body: strings.Repeat("a", 10)},
		{name: "top/b.txt", mode: 0o644, body: strings.Repeat("b", 10)},
	}))
	cases := []struct {
		name string
		opt  ArchiveOption
		want error
	}{
		{"max files", WithMaxFiles(1), ErrEntryCountExceeded},
		{"max file size", WithMaxFileSize(3), ErrFileSizeExceeded},
		{"max total size", WithMaxTotalSize(15), ErrTotalSizeExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "out")
			err := Unzip(zipPath, dst, tc.opt)
			requireErrorIs(t, err, tc.want)
			assertNotExist(t, dst)
		})
	}

	depthPath := writeTempArchive(t, "depth.zip", buildZip(t, []zipItem{
		{name: "top/a/b/c.txt", mode: 0o644, body: "deep"},
	}))
	err := Unzip(depthPath, filepath.Join(t.TempDir(), "out"), WithMaxExtractPathDepth(3))
	requireErrorIs(t, err, ErrPathDepthExceeded)
}

func TestFiltersOnExtract(t *testing.T) {
	archivePath := writeTempArchive(t, "filter.zip", buildZip(t, []zipItem{
		{name: "top/keep.txt", mode: 0o644, body: "keep"},
		{name: "top/drop.log", mode: 0o644, body: "log"},
		{name: "top/sub/secret.env", mode: 0o644, body: "secret"},
	}))
	out := filepath.Join(t.TempDir(), "out")
	if err := Unzip(archivePath, out, WithExcludePatterns("*.log", "secret.env")); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	assertExists(t, filepath.Join(out, "top", "keep.txt"))
	assertNotExist(t, filepath.Join(out, "top", "drop.log"))
	assertNotExist(t, filepath.Join(out, "top", "sub", "secret.env"))

	outInclude := filepath.Join(t.TempDir(), "include")
	if err := Unzip(archivePath, outInclude, WithIncludeOnly("*.txt")); err != nil {
		t.Fatalf("unzip include: %v", err)
	}
	assertExists(t, filepath.Join(outInclude, "top", "keep.txt"))
	assertNotExist(t, filepath.Join(outInclude, "top", "drop.log"))
	assertNotExist(t, filepath.Join(outInclude, "top", "sub", "secret.env"))
}

func TestFiltersOnCompress(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "keep.go"), "package x", 0o644)
	mustWrite(t, filepath.Join(src, "notes.txt"), "notes", 0o644)
	mustWrite(t, filepath.Join(src, "sub", "drop.log"), "log", 0o644)

	archivePath := filepath.Join(t.TempDir(), "filtered.zip")
	if err := Zip(src, archivePath, WithExcludePatterns("*.log")); err != nil {
		t.Fatalf("zip: %v", err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := Unzip(archivePath, out); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	top := filepath.Base(src)
	assertExists(t, filepath.Join(out, top, "keep.go"))
	assertExists(t, filepath.Join(out, top, "notes.txt"))
	assertNotExist(t, filepath.Join(out, top, "sub", "drop.log"))

	includePath := filepath.Join(t.TempDir(), "included.zip")
	if err := Zip(src, includePath, WithIncludeOnly("*.go")); err != nil {
		t.Fatalf("zip include: %v", err)
	}
	includeOut := filepath.Join(t.TempDir(), "include")
	if err := Unzip(includePath, includeOut); err != nil {
		t.Fatalf("unzip include: %v", err)
	}
	assertExists(t, filepath.Join(includeOut, top, "keep.go"))
	assertNotExist(t, filepath.Join(includeOut, top, "notes.txt"))
}

func TestAllowedExtensions(t *testing.T) {
	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.go"), "package x", 0o644)
	mustWrite(t, filepath.Join(src, "b.txt"), "text", 0o644)

	archivePath := filepath.Join(t.TempDir(), "ext.zip")
	if err := Zip(src, archivePath, WithAllowedExtensions("GO")); err != nil {
		t.Fatalf("zip: %v", err)
	}
	out := filepath.Join(t.TempDir(), "out")
	if err := Unzip(archivePath, out); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	top := filepath.Base(src)
	assertExists(t, filepath.Join(out, top, "a.go"))
	assertNotExist(t, filepath.Join(out, top, "b.txt"))

	outExt := filepath.Join(t.TempDir(), "extout")
	if err := Unzip(archivePath, outExt, WithAllowedExtensions(".go")); err != nil {
		t.Fatalf("unzip with extension filter: %v", err)
	}
	assertExists(t, filepath.Join(outExt, top, "a.go"))
}
