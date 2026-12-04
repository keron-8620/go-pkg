package archive

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOpenFileNoFollowRejectsSymlink(t *testing.T) {
	switch runtime.GOOS {
	case "windows", "js", "plan9", "wasip1":
		t.Skip("O_NOFOLLOW is Unix-only")
	}
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "real.txt"), "real", 0o600)
	if err := os.Symlink(filepath.Join(root, "real.txt"), filepath.Join(root, "link.txt")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := openFileNoFollow(filepath.Join(root, "link.txt"), os.O_CREATE|os.O_WRONLY, 0o600); !errors.Is(err, ErrSymlinkNotAllowed) {
		t.Fatalf("err = %v, want ErrSymlinkNotAllowed", err)
	}
}

func TestOpenFileNoFollowMissingParent(t *testing.T) {
	root := t.TempDir()
	if _, err := openFileNoFollow(filepath.Join(root, "missing", "f.txt"), os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		t.Fatal("expected open error for missing parent")
	}
	// 目标不存在但父目录存在时应正常创建，且不是符号链接。
	f, err := openFileNoFollow(filepath.Join(root, "new.txt"), os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if f == nil {
		t.Fatal("nil file")
	}
	_ = f.Close()
}

func TestCompressTempFileCreationFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission semantics differ on Windows")
	}
	base := t.TempDir()
	src := filepath.Join(base, "src")
	if err := os.MkdirAll(src, 0o750); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, filepath.Join(src, "a.txt"), "a", 0o600)
	out := filepath.Join(base, "out")
	if err := os.MkdirAll(out, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(out, 0o750) }()
	if err := Zip(src, filepath.Join(out, "o.zip")); err == nil {
		t.Fatal("expected temp file creation error")
	}
}

func TestWriteFileValidationBranches(t *testing.T) {
	root := t.TempDir()
	ex := newExtractor(root, DefaultOptions())
	target := filepath.Join(root, "a.txt")

	if err := ex.writeFile(target, archiveEntry{clean: "a.txt", kind: kindRegular, size: -1}); !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("negative size err = %v, want ErrSizeMismatch", err)
	}
	if err := ex.writeFile(target, archiveEntry{clean: "a.txt", kind: kindRegular, size: 1}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("missing opener err = %v, want ErrInvalidPath", err)
	}

	open := func(body string) func() (io.ReadCloser, error) {
		return func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(body)), nil }
	}
	if err := ex.writeFile(target, archiveEntry{clean: "a.txt", kind: kindRegular, size: 3, open: open("abcd")}); !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("oversized err = %v, want ErrSizeMismatch", err)
	}
	if err := ex.writeFile(target, archiveEntry{clean: "a.txt", kind: kindRegular, size: 5, open: open("ab")}); !errors.Is(err, ErrSizeMismatch) {
		t.Fatalf("truncated err = %v, want ErrSizeMismatch", err)
	}

	// 已存在的目录不能被文件覆盖。
	_ = os.Remove(target)
	if err := os.MkdirAll(target, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := ex.writeFile(target, archiveEntry{clean: "a.txt", kind: kindRegular, size: 2, open: open("ab")}); !errors.Is(err, ErrDestinationConflict) {
		t.Fatalf("directory conflict err = %v, want ErrDestinationConflict", err)
	}

	// 已存在的普通文件会被安全替换。
	_ = os.Remove(target)
	mustWrite(t, target, "old", 0o600)
	if err := ex.writeFile(target, archiveEntry{clean: "a.txt", kind: kindRegular, size: 2, open: open("ab")}); err != nil {
		t.Fatalf("replace file: %v", err)
	}
	if got := string(mustRead(t, target)); got != "ab" {
		t.Fatalf("content = %q", got)
	}
}

func TestCompressRejectsInvalidSourceNames(t *testing.T) {
	dst := filepath.Join(t.TempDir(), "o.zip")
	for _, src := range []string{"", "..", "/"} {
		if err := Zip(src, dst); err == nil {
			t.Fatalf("Zip(%q) = nil, want error", src)
		}
	}
}

func TestQueueHardlinkRejectsUnsafeTargets(t *testing.T) {
	ex := newExtractor(t.TempDir(), DefaultOptions())
	if err := ex.queueHardlink(filepath.Join(ex.root, "h"), archiveEntry{clean: "h", link: "../escape.txt"}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("escaping err = %v, want ErrInvalidPath", err)
	}
	if err := ex.queueHardlink(filepath.Join(ex.root, "a"), archiveEntry{clean: "a", link: "a"}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("self link err = %v, want ErrInvalidPath", err)
	}
	if err := ex.queueHardlink(filepath.Join(ex.root, "h"), archiveEntry{clean: "h"}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("empty err = %v, want ErrInvalidPath", err)
	}
}

func TestWithinRootRejectsOutsidePaths(t *testing.T) {
	root := t.TempDir()
	if withinRoot(root, "relative") {
		t.Fatal("relative target must not be reported inside root")
	}
	if withinRoot(root, filepath.Join(root, "..", "x")) {
		t.Fatal("escaping target must not be reported inside root")
	}
	if !withinRoot(root, root) {
		t.Fatal("root itself must be inside root")
	}
}

func TestCommitDirRejectsFileDestination(t *testing.T) {
	base := t.TempDir()
	dst := filepath.Join(base, "dst")
	mustWrite(t, dst, "file", 0o600)
	tempRoot := filepath.Join(base, "tmp")
	if err := os.MkdirAll(tempRoot, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := commitDir(tempRoot, dst); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("err = %v, want ErrInvalidPath", err)
	}
}

func TestCommitDirRenameFailure(t *testing.T) {
	base := t.TempDir()
	dst := filepath.Join(base, "dst")
	if err := os.MkdirAll(dst, 0o750); err != nil {
		t.Fatal(err)
	}
	ops := defaultCommitFSOps
	ops.rename = func(string, string) error { return errors.New("injected") }
	if err := commitDirWith(dst, dst, ops); err == nil {
		t.Fatal("expected injected rename failure")
	}
}

func TestCreateHardlinkReplacesExistingRegularFile(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "target.txt"), "target", 0o600)
	mustWrite(t, filepath.Join(root, "h.txt"), "old", 0o600)
	ex := newExtractor(root, DefaultOptions())
	done, err := ex.createHardlink(pendingHardlink{entry: "h.txt", target: "target.txt", path: filepath.Join(root, "h.txt")})
	if err != nil || !done {
		t.Fatalf("done = %v, err = %v", done, err)
	}
	info, err := os.Lstat(filepath.Join(root, "h.txt"))
	if err != nil {
		t.Fatal(err)
	}
	targetInfo, err := os.Lstat(filepath.Join(root, "target.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(info, targetInfo) {
		t.Fatal("hardlink not created")
	}
}

func TestCreateDirAllSecurePermissionDenied(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permission semantics differ on Windows")
	}
	root := t.TempDir()
	ro := filepath.Join(root, "ro")
	if err := os.MkdirAll(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(ro, 0o750) }()
	if err := createDirAllSecure(root, "ro/sub", 0o750); err == nil {
		t.Fatal("expected permission error")
	}
	if err := ensureNoSymlinkParents(root, "ro/sub"); err != nil {
		t.Fatalf("existing permissions must not look like symlinks: %v", err)
	}
}

func TestCreateHardlinkMissingTarget(t *testing.T) {
	ex := newExtractor(t.TempDir(), DefaultOptions())
	done, err := ex.createHardlink(pendingHardlink{entry: "h.txt", target: "missing.txt", path: filepath.Join(t.TempDir(), "h.txt")})
	if err != nil {
		t.Fatalf("createHardlink: %v", err)
	}
	if done {
		t.Fatal("missing target must not be resolved")
	}
}

func TestEnsureNoSymlinkParentsRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "real"), "x", 0o600)
	if err := os.Symlink(filepath.Join(root, "real"), filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if err := ensureNoSymlinkParents(root, "link/sub/file.txt"); !errors.Is(err, ErrSymlinkEscapesRoot) {
		t.Fatalf("err = %v, want ErrSymlinkEscapesRoot", err)
	}
}

func TestEmitSingleIncludeAndExtensionFilters(t *testing.T) {
	src := filepath.Join(t.TempDir(), "note.txt")
	mustWrite(t, src, "note", 0o600)
	for name, option := range map[string]ArchiveOption{
		"include":   WithIncludeOnly("*.go"),
		"extension": WithAllowedExtensions(".go"),
	} {
		t.Run(name, func(t *testing.T) {
			dst := filepath.Join(t.TempDir(), "o.zip")
			if err := Zip(src, dst, option); err != nil {
				t.Fatalf("Zip: %v", err)
			}
			if _, err := ValidateSingleDirZip(dst); !errors.Is(err, ErrEmptyArchive) {
				t.Fatalf("validate err = %v, want ErrEmptyArchive", err)
			}
		})
	}
}

func TestCountSizeWithCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	options, err := resolveOptions(WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	ex := newExtractor(t.TempDir(), options)
	if err := ex.handle(archiveEntry{clean: "a.txt", kind: kindRegular, size: 1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
