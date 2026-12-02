package archive

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDefaultOptions(t *testing.T) {
	options := DefaultOptions()
	if options.Context == nil {
		t.Fatal("Context is nil")
	}
	if options.MaxFileSize != 100<<20 {
		t.Fatalf("MaxFileSize = %d", options.MaxFileSize)
	}
	if options.MaxFiles != 10000 {
		t.Fatalf("MaxFiles = %d", options.MaxFiles)
	}
	if options.MaxTotalSize != 1<<30 {
		t.Fatalf("MaxTotalSize = %d", options.MaxTotalSize)
	}
	if options.MaxExtractPathDepth != 100 {
		t.Fatalf("MaxExtractPathDepth = %d", options.MaxExtractPathDepth)
	}
	if options.BufferSize != 32*1024 {
		t.Fatalf("BufferSize = %d", options.BufferSize)
	}
	if options.ExtractDirMode != 0o750 || options.ExtractFileMode != 0o600 || options.ArchiveFileMode != 0o600 {
		t.Fatalf("modes = %o %o %o", options.ExtractDirMode, options.ExtractFileMode, options.ArchiveFileMode)
	}
	if options.Symlinks != SymlinkPreserve {
		t.Fatalf("Symlinks = %v", options.Symlinks)
	}

	other := DefaultOptions()
	other.MaxFiles = 1
	if got := DefaultOptions(); got.MaxFiles != 10000 {
		t.Fatalf("DefaultOptions returned shared state: %d", got.MaxFiles)
	}
}

func TestResolveOptionsValidation(t *testing.T) {
	tests := []struct {
		name string
		opt  ArchiveOption
	}{
		{"negative max file size", WithMaxFileSize(-1)},
		{"negative max files", WithMaxFiles(-1)},
		{"negative max total size", WithMaxTotalSize(-1)},
		{"negative max path depth", WithMaxExtractPathDepth(-1)},
		{"negative buffer size", WithBufferSize(-1)},
		{"zero dir mode", WithExtractDirMode(0)},
		{"zero file mode", WithExtractFileMode(0)},
		{"zero archive mode", WithArchiveFileMode(0)},
		{"bad symlink policy", WithSymlinks(SymlinkHandling(99))},
		{"bad exclude pattern", WithExcludePatterns("[")},
		{"empty exclude pattern", WithExcludePatterns("")},
		{"empty include pattern", WithIncludeOnly("")},
		{"empty extension", WithAllowedExtensions("  ")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := resolveOptions(tc.opt); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("error = %v, want ErrInvalidOption", err)
			}
		})
	}
}

func TestResolveOptionsNormalization(t *testing.T) {
	options, err := resolveOptions(
		WithBufferSize(0),
		WithExtractDirMode(0o777|os.ModeSetuid),
		WithAllowedExtensions("GO", ".Tar.GZ"),
		WithExcludePatterns("*.tmp"),
	)
	if err != nil {
		t.Fatalf("resolveOptions: %v", err)
	}
	if options.BufferSize != 32*1024 {
		t.Fatalf("BufferSize = %d, want default", options.BufferSize)
	}
	if options.ExtractDirMode != 0o777 {
		t.Fatalf("ExtractDirMode = %o, want 777", options.ExtractDirMode)
	}
	if len(options.AllowedExtensions) != 2 || options.AllowedExtensions[0] != ".go" || options.AllowedExtensions[1] != ".tar.gz" {
		t.Fatalf("AllowedExtensions = %v", options.AllowedExtensions)
	}
	if options.ExcludePatterns[0] != "*.tmp" {
		t.Fatalf("ExcludePatterns = %v", options.ExcludePatterns)
	}
}

func TestOptionSettersCopySlices(t *testing.T) {
	excludes := []string{"*.tmp"}
	includes := []string{"*.go"}
	exts := []string{"GO"}

	excludeOption := WithExcludePatterns(excludes...)
	includeOption := WithIncludeOnly(includes...)
	extOption := WithAllowedExtensions(exts...)
	excludes[0] = "*.log"
	includes[0] = "*.txt"
	exts[0] = "TXT"

	options, err := resolveOptions(excludeOption, includeOption, extOption)
	if err != nil {
		t.Fatal(err)
	}
	if options.ExcludePatterns[0] != "*.tmp" || options.IncludeOnly[0] != "*.go" {
		t.Fatalf("setter did not copy: %v %v", options.ExcludePatterns, options.IncludeOnly)
	}
	if options.AllowedExtensions[0] != ".go" {
		t.Fatalf("extension setter mutated caller slice: %v", options.AllowedExtensions)
	}
	if exts[0] != "TXT" {
		t.Fatalf("caller slice mutated: %v", exts)
	}
}

func TestSymlinkHandlingString(t *testing.T) {
	cases := map[SymlinkHandling]string{
		SymlinkPreserve:     "preserve",
		SymlinkSkip:         "skip",
		SymlinkError:        "error",
		SymlinkHandling(42): "SymlinkHandling(42)",
	}
	for handling, want := range cases {
		if got := handling.String(); got != want {
			t.Fatalf("%d.String() = %q, want %q", handling, got, want)
		}
	}
}

func TestExtractModesApplied(t *testing.T) {
	unixOnly(t)
	path := writeTempArchive(t, "modes.zip", buildZip(t, []zipItem{
		{name: "top/", mode: os.ModeDir | 0o755},
		{name: "top/sub/", mode: os.ModeDir | 0o755},
		{name: "top/a.txt", mode: 0o644, body: "a"},
	}))

	out := filepath.Join(t.TempDir(), "out")
	if err := Unzip(path, out, WithExtractDirMode(0o700), WithExtractFileMode(0o640)); err != nil {
		t.Fatalf("unzip: %v", err)
	}
	checks := map[string]os.FileMode{
		out:                                0o700,
		filepath.Join(out, "top"):          0o700,
		filepath.Join(out, "top", "sub"):   0o700,
		filepath.Join(out, "top", "a.txt"): 0o640,
	}
	for path, want := range checks {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat %q: %v", path, err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%q mode = %o, want %o", path, info.Mode().Perm(), want)
		}
	}
}

func TestResolveOptionsUsesBackgroundContext(t *testing.T) {
	options, err := resolveOptions(WithContext(nil)) //nolint:staticcheck // 验证 nil context 的兼容性
	if err != nil {
		t.Fatal(err)
	}
	if options.Context == nil {
		t.Fatal("nil context was not replaced")
	}
	if err := checkContext(context.Background()); err != nil {
		t.Fatalf("checkContext(background) = %v", err)
	}
}
