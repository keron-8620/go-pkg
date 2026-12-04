package archive

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// archiveEntryNames 返回归档内的全部条目名，用于断言压缩产物内容。
func archiveEntryNames(t *testing.T, path string) []string {
	t.Helper()
	var names []string
	if strings.HasSuffix(path, ".zip") {
		reader, err := zip.OpenReader(path)
		if err != nil {
			t.Fatalf("open zip %q: %v", path, err)
		}
		defer func() { _ = reader.Close() }()
		for _, file := range reader.File {
			names = append(names, file.Name)
		}
	} else {
		f, err := os.Open(path)
		if err != nil {
			t.Fatalf("open %q: %v", path, err)
		}
		defer func() { _ = f.Close() }()
		gz, err := gzip.NewReader(f)
		if err != nil {
			t.Fatalf("gzip reader %q: %v", path, err)
		}
		defer func() { _ = gz.Close() }()
		tr := tar.NewReader(gz)
		for {
			header, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("read tar %q: %v", path, err)
			}
			names = append(names, header.Name)
		}
	}
	sort.Strings(names)
	return names
}

// TestCompressSkipsArchiveThroughSymlinkedAlias 覆盖“src 与 dst 经不同符号
// 链接别名指向同一目录”时归档把自身写进归档的问题。第一次 dst 不存在，
// 第二次 dst 已存在，两次都不得出现 out.zip 条目。
func TestCompressSkipsArchiveThroughSymlinkedAlias(t *testing.T) {
	unixOnly(t)
	requireSymlinkSupport(t)

	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			base := t.TempDir()
			real := filepath.Join(base, "real")
			src := filepath.Join(real, "src")
			mustWrite(t, filepath.Join(src, "a.txt"), "hello", 0o644)
			alias := filepath.Join(base, "alias")
			mustSymlink(t, real, alias)

			dst := filepath.Join(alias, "src", "out"+format.ext)
			if err := format.compress(src, dst); err != nil {
				t.Fatalf("first compress: %v", err)
			}
			if names := archiveEntryNames(t, dst); containsEntry(names, "out"+format.ext) {
				t.Fatalf("archive contains itself: %v", names)
			}

			if err := format.compress(src, dst); err != nil {
				t.Fatalf("second compress over existing archive: %v", err)
			}
			names := archiveEntryNames(t, dst)
			if containsEntry(names, "out"+format.ext) {
				t.Fatalf("archive contains itself on re-compress: %v", names)
			}
			if containsEntry(names, ".archive-") {
				t.Fatalf("archive contains its temporary file: %v", names)
			}

			out := filepath.Join(t.TempDir(), "out")
			if err := format.decompress(dst, out); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			got := treePaths(t, out)
			want := []string{"src/", "src/a.txt"}
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Fatalf("extracted tree = %v, want %v", got, want)
			}
		})
	}
}

func containsEntry(names []string, fragment string) bool {
	for _, name := range names {
		if strings.Contains(name, fragment) {
			return true
		}
	}
	return false
}

// TestCompressRejectsBackslashEntryNames 覆盖反斜杠条目名无法跨格式
// round-trip 的问题：压缩必须直接拒绝，而不是生成一个解压后名字改变的归档。
func TestCompressRejectsBackslashEntryNames(t *testing.T) {
	unixOnly(t)

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, `a\b.txt`), "x", 0o644)

	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "out"+format.ext)
			err := format.compress(src, dst)
			requireErrorIs(t, err, ErrInvalidPath)
			assertNotExist(t, dst)
		})
	}

	t.Run("single-file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), `a\b.txt`)
		mustWrite(t, file, "x", 0o644)
		dst := filepath.Join(t.TempDir(), "out.zip")
		requireErrorIs(t, Zip(file, dst), ErrInvalidPath)
		assertNotExist(t, dst)
	})
}

// TestCompressEnforcesMaxTotalSize 覆盖压缩阶段不执行 MaxTotalSize 的问题。
func TestCompressEnforcesMaxTotalSize(t *testing.T) {
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			src := t.TempDir()
			// 6+6 字节：上限 10 必须失败，上限 12 必须成功。
			mustWrite(t, filepath.Join(src, "a.txt"), "aaaaaa", 0o644)
			mustWrite(t, filepath.Join(src, "b.txt"), "bbbbbb", 0o644)

			dst := filepath.Join(t.TempDir(), "out"+format.ext)
			opts := DefaultOptions()
			opts.MaxTotalSize = 10
			err := format.compress(src, dst, WithOptions(opts))
			requireErrorIs(t, err, ErrTotalSizeExceeded)
			assertNotExist(t, dst)

			opts.MaxTotalSize = 12
			if err := format.compress(src, dst, WithOptions(opts)); err != nil {
				t.Fatalf("compress at exact limit: %v", err)
			}
			assertExists(t, dst)
		})
	}
}

// TestWithOptionsZeroModesUseDefaults 覆盖 WithOptions 传零值 mode 时报
// “must grant at least one permission bit”的问题。
func TestWithOptionsZeroModesUseDefaults(t *testing.T) {
	unixOnly(t)

	src := t.TempDir()
	mustWrite(t, filepath.Join(src, "a.txt"), "hello", 0o644)
	dst := filepath.Join(t.TempDir(), "out.zip")

	opts := ArchiveOptions{MaxFiles: 1000}
	if err := Zip(src, dst, WithOptions(opts)); err != nil {
		t.Fatalf("compress with zero modes: %v", err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatalf("stat archive: %v", err)
	}
	if got := info.Mode().Perm(); got != defaultArchiveMode {
		t.Fatalf("archive mode = %o, want %o", got, defaultArchiveMode)
	}

	out := filepath.Join(t.TempDir(), "out")
	if err := Unzip(dst, out, WithOptions(opts)); err != nil {
		t.Fatalf("decompress with zero modes: %v", err)
	}
	top := filepath.Base(src)
	if got := mustRead(t, filepath.Join(out, top, "a.txt")); got != "hello" {
		t.Fatalf("extracted content = %q", got)
	}
	fileInfo, err := os.Stat(filepath.Join(out, top, "a.txt"))
	if err != nil {
		t.Fatalf("stat extracted file: %v", err)
	}
	if got := fileInfo.Mode().Perm(); got != defaultFileMode {
		t.Fatalf("extracted file mode = %o, want %o", got, defaultFileMode)
	}
}

// TestDecompressRejectsNonRegularSource 覆盖解压源为特殊文件时要求返回
// ErrInvalidPath（而不是先打开、再报解析错误或阻塞）。
func TestDecompressRejectsNonRegularSource(t *testing.T) {
	if _, err := os.Stat("/dev/null"); err != nil {
		t.Skip("/dev/null not available")
	}
	dst := filepath.Join(t.TempDir(), "out")
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			requireErrorIs(t, format.decompress("/dev/null", dst), ErrInvalidPath)
			assertNotExist(t, dst)
		})
	}
}

// TestDecompressSymlinkTargetBackslashNormalized 覆盖链接目标校验按分隔符
// 语义、创建却按字面反斜杠的问题。
func TestDecompressSymlinkTargetBackslashNormalized(t *testing.T) {
	unixOnly(t)
	requireSymlinkSupport(t)

	data := buildTarGz(t, []tarItem{
		{name: "top/", typ: tarTypeDir, mode: 0o755},
		{name: "top/link", typ: tarSymlink, link: `sub\file.txt`},
		{name: "top/sub/file.txt", typ: tarTypeReg, body: "payload"},
	})
	src := writeTempArchive(t, "a.tar.gz", data)
	out := filepath.Join(t.TempDir(), "out")
	if err := UntarGz(src, out); err != nil {
		t.Fatalf("untar: %v", err)
	}
	link := filepath.Join(out, "top", "link")
	target, err := os.Readlink(link)
	if err != nil {
		t.Fatalf("readlink: %v", err)
	}
	if target != "sub/file.txt" {
		t.Fatalf("link target = %q, want %q", target, "sub/file.txt")
	}
	if got := mustRead(t, filepath.Join(out, "top", "sub", "file.txt")); got != "payload" {
		t.Fatalf("payload = %q", got)
	}
}

// flockSupported 报告当前平台是否使用 flock 租约实现（与 staging_lock_*.go
// 的 build tag 保持一致）。
func flockSupported() bool {
	switch runtime.GOOS {
	case "linux", "darwin", "dragonfly", "freebsd", "netbsd", "openbsd", "illumos":
		return true
	default:
		return false
	}
}

// TestCleanupStagingSkipsInUseDirectory 覆盖 CleanupStaging 删除正在使用的
// 解压暂存目录的问题。
func TestCleanupStagingSkipsInUseDirectory(t *testing.T) {
	if !flockSupported() {
		t.Skip("flock-based staging leases are not available on this platform")
	}

	parent := t.TempDir()
	dir, err := os.MkdirTemp(parent, ".extract-*")
	if err != nil {
		t.Fatalf("mkdir temp: %v", err)
	}
	release, err := createStagingMarker(dir, StagingExtract)
	if err != nil {
		t.Fatalf("create staging marker: %v", err)
	}

	removed, err := CleanupStaging(parent)
	if err != nil {
		t.Fatalf("cleanup while in use: %v", err)
	}
	if removed != 0 {
		t.Fatalf("removed = %d, want 0 while staging is in use", removed)
	}
	assertExists(t, dir)

	release()
	removed, err = CleanupStaging(parent)
	if err != nil {
		t.Fatalf("cleanup after release: %v", err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1 after release", removed)
	}
	assertNotExist(t, dir)
	assertNotExist(t, stagingMarkerPath(dir))
}

// TestWriteStagingMarkerRefusesSymlink 覆盖标记写入跟随符号链接的问题。
func TestWriteStagingMarkerRefusesSymlink(t *testing.T) {
	unixOnly(t)
	requireSymlinkSupport(t)

	parent := t.TempDir()
	dir := filepath.Join(parent, ".extract-x")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir staging dir: %v", err)
	}
	victim := filepath.Join(parent, "victim")
	mustWrite(t, victim, "keep", 0o600)
	mustSymlink(t, victim, stagingMarkerPath(dir))

	err := writeStagingMarker(dir, StagingExtract)
	if err == nil {
		t.Fatal("expected writeStagingMarker to refuse a symlinked marker")
	}
	if got := mustRead(t, victim); got != "keep" {
		t.Fatalf("symlink target was modified: %q", got)
	}
}
