package archive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

func buildHugeTarGz(t *testing.T, size int64) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "top/big.bin", Typeflag: tar.TypeReg, Size: size, Mode: 0o644}); err != nil {
		t.Fatalf("write header: %v", err)
	}
	if _, err := io.CopyN(tw, zeroReader{}, size); err != nil {
		t.Fatalf("write body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func TestValidationEnforcesSizeLimits(t *testing.T) {
	validators := []struct {
		name     string
		ext      string
		data     []byte
		validate func(string, ...ArchiveOption) (string, error)
	}{
		{
			name: "zip", ext: ".zip",
			data: buildZip(t, []zipItem{
				{name: "top/a.txt", mode: 0o644, body: strings.Repeat("a", 10)},
				{name: "top/b.txt", mode: 0o644, body: strings.Repeat("b", 10)},
			}),
			validate: ValidateSingleDirZip,
		},
		{
			name: "tar.gz", ext: ".tar.gz",
			data: buildTarGz(t, []tarItem{
				{name: "top/a.txt", typ: tarTypeReg, body: strings.Repeat("a", 10)},
				{name: "top/b.txt", typ: tarTypeReg, body: strings.Repeat("b", 10)},
			}),
			validate: ValidateSingleDirTarGz,
		},
	}
	for _, tc := range validators {
		t.Run(tc.name+"/file-limit", func(t *testing.T) {
			ar := writeTempArchive(t, "limit"+tc.ext, tc.data)
			if _, err := tc.validate(ar, WithMaxFileSize(5)); !errors.Is(err, ErrFileSizeExceeded) {
				t.Fatalf("error = %v, want ErrFileSizeExceeded", err)
			}
		})
		t.Run(tc.name+"/total-limit", func(t *testing.T) {
			ar := writeTempArchive(t, "total"+tc.ext, tc.data)
			if _, err := tc.validate(ar, WithMaxFileSize(0), WithMaxTotalSize(15)); !errors.Is(err, ErrTotalSizeExceeded) {
				t.Fatalf("error = %v, want ErrTotalSizeExceeded", err)
			}
		})
	}
}

func TestValidationContextCancelledDuringLargeEntry(t *testing.T) {
	const size = 256 << 20
	ar := writeTempArchive(t, "big.tar.gz", buildHugeTarGz(t, size))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := ValidateSingleDirTarGz(ar, WithContext(ctx), WithMaxFileSize(0), WithMaxTotalSize(0))
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Fatalf("validation did not stop promptly: %v", elapsed)
	}
}

func TestHardlinkObsoleteAfterLaterWrite(t *testing.T) {
	ar := writeTempArchive(t, "order.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/target.txt", typ: tarTypeReg, body: "ORIG"},
		{name: "top/h.txt", typ: tarHardlink, link: "top/target.txt"},
		{name: "top/h.txt", typ: tarTypeReg, body: "LATER"},
	}))
	out := t.TempDir()
	if err := UntarGz(ar, out); err != nil {
		t.Fatalf("untar: %v", err)
	}
	target := filepath.Join(out, "top", "target.txt")
	link := filepath.Join(out, "top", "h.txt")
	if got := mustRead(t, target); got != "ORIG" {
		t.Fatalf("target = %q, want ORIG", got)
	}
	if got := mustRead(t, link); got != "LATER" {
		t.Fatalf("hardlink path = %q, want LATER (later archive entry wins)", got)
	}
	ti, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	li, err := os.Stat(link)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(ti, li) {
		t.Fatal("obsolete hardlink should not be created after a later write of the same path")
	}
}

func TestHardlinkFilteredTargetFails(t *testing.T) {
	ar := writeTempArchive(t, "filtered.tar.gz", buildTarGz(t, []tarItem{
		{name: "top/x.txt", typ: tarTypeReg, body: "X"},
		{name: "top/h.txt", typ: tarHardlink, link: "top/x.txt"},
	}))
	err := UntarGz(ar, t.TempDir(), WithExcludePatterns("top/x.txt"))
	if !errors.Is(err, ErrMissingHardlinkTarget) {
		t.Fatalf("error = %v, want ErrMissingHardlinkTarget", err)
	}
}

func TestArchiveDirReplacesExistingFile(t *testing.T) {
	dst := t.TempDir()
	mustWrite(t, filepath.Join(dst, "b"), "FILE", 0o600)
	ar := writeTempArchive(t, "replace.zip", buildZip(t, []zipItem{
		{name: "b/", mode: os.ModeDir | 0o750},
		{name: "b/new.txt", mode: 0o644, body: "NEW"},
	}))
	if err := Unzip(ar, dst); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	info, err := os.Stat(filepath.Join(dst, "b"))
	if err != nil || !info.IsDir() {
		t.Fatalf("expected directory replacement, stat err = %v", err)
	}
	if got := mustRead(t, filepath.Join(dst, "b", "new.txt")); got != "NEW" {
		t.Fatalf("new.txt = %q", got)
	}
}

func TestSymlinkParentErrorMentionsSymlink(t *testing.T) {
	requireSymlinkSupport(t)
	ar := writeTempArchive(t, "parent.tar.gz", buildTarGz(t, []tarItem{
		{name: "top", typ: tarTypeDir, mode: 0o750},
		{name: "top/dir", typ: tarSymlink, link: "."},
		{name: "top/dir/x.txt", typ: tarTypeReg, body: "X"},
	}))
	err := UntarGz(ar, t.TempDir())
	if !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("error = %v, want ErrSymlinkEscapesRoot", err)
	}
	if !strings.Contains(err.Error(), "contains a symlink") {
		t.Fatalf("error %q should mention a symlink in the path", err)
	}
}
