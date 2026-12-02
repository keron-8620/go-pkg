package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"testing"
	"time"
)

func mustWrite(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatalf("create parent of %q: %v", path, err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatalf("chmod %q: %v", path, err)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %q: %v", path, err)
	}
	return string(data)
}

// treePaths 返回 root 下所有条目的相对路径，目录带 "/" 后缀、符号链接带
// "->target" 后缀，便于整体比较。
func treePaths(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		suffix := ""
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			target, linkErr := os.Readlink(p)
			if linkErr != nil {
				return linkErr
			}
			suffix = "->" + target
		case info.IsDir():
			suffix = "/"
		}
		paths = append(paths, filepath.ToSlash(rel)+suffix)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %q: %v", root, err)
	}
	sort.Strings(paths)
	return paths
}

func assertNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected %q not to exist, stat err = %v", path, err)
	}
}

func assertExists(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); err != nil {
		t.Fatalf("expected %q to exist: %v", path, err)
	}
}

func requireErrorIs(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Fatalf("expected error %v, got %v", target, err)
	}
}

type zipItem struct {
	name  string
	mode  os.FileMode
	body  string
	store bool
}

func buildZip(t *testing.T, items []zipItem) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, item := range items {
		header := &zip.FileHeader{
			Name:     item.name,
			Modified: time.Unix(0, 0).UTC(),
		}
		if item.store {
			header.Method = zip.Store
		}
		header.SetMode(item.mode)
		writer, err := zw.CreateHeader(header)
		if err != nil {
			t.Fatalf("create zip header %q: %v", item.name, err)
		}
		if _, err := writer.Write([]byte(item.body)); err != nil {
			t.Fatalf("write zip entry %q: %v", item.name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

type tarItem struct {
	name string
	typ  byte
	mode int64
	body string
	link string
}

const (
	tarTypeDir  = tar.TypeDir
	tarTypeReg  = tar.TypeReg
	tarSymlink  = tar.TypeSymlink
	tarHardlink = tar.TypeLink
	tarFifo     = tar.TypeFifo
)

func buildTarGz(t *testing.T, items []tarItem) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, item := range items {
		mode := item.mode
		if mode == 0 {
			mode = 0o644
		}
		header := &tar.Header{
			Name:     item.name,
			Typeflag: item.typ,
			Mode:     mode,
			Size:     int64(len(item.body)),
			Linkname: item.link,
			ModTime:  time.Unix(0, 0).UTC(),
		}
		if item.typ == tar.TypeDir || item.typ == tar.TypeSymlink || item.typ == tar.TypeLink {
			header.Size = 0
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatalf("write tar header %q: %v", item.name, err)
		}
		if len(item.body) > 0 {
			if _, err := io.WriteString(tw, item.body); err != nil {
				t.Fatalf("write tar entry %q: %v", item.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
	return buf.Bytes()
}

func writeTempArchive(t *testing.T, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write archive %q: %v", path, err)
	}
	return path
}

// extractFormats 收集两种格式的压缩/解压/校验函数，供表驱动测试使用。
type formatFuncs struct {
	name       string
	ext        string
	compress   func(src, dst string, opts ...ArchiveOption) error
	decompress func(src, dst string, opts ...ArchiveOption) error
	validate   func(src string, opts ...ArchiveOption) (string, error)
}

var allFormats = []formatFuncs{
	{name: "zip", ext: ".zip", compress: Zip, decompress: Unzip, validate: ValidateSingleDirZip},
	{name: "tar.gz", ext: ".tar.gz", compress: TarGz, decompress: UntarGz, validate: ValidateSingleDirTarGz},
}

func unixOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("test relies on Unix permission semantics")
	}
}

func requireSymlinkSupport(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(dir, "target"), filepath.Join(dir, "link")); err != nil {
		t.Skipf("symbolic links are not supported: %v", err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
}
