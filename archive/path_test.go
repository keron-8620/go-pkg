package archive

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNormalizeEntryName(t *testing.T) {
	valid := map[string]string{
		"a.txt":       "a.txt",
		"./a.txt":     "a.txt",
		"a/./b":       "a/b",
		"a//b":        "a/b",
		"a/b/":        "a/b",
		".":           "",
		"./":          "",
		`a\b`:         "a/b",
		"a..b.txt":    "a..b.txt",
		"目录/文件.txt":   "目录/文件.txt",
		"a b/c-d.txt": "a b/c-d.txt",
	}
	for input, want := range valid {
		got, err := normalizeEntryName(input)
		if err != nil {
			t.Fatalf("normalizeEntryName(%q) error: %v", input, err)
		}
		if got != want {
			t.Fatalf("normalizeEntryName(%q) = %q, want %q", input, got, want)
		}
	}

	invalid := []string{
		"",
		"../evil.txt",
		"a/../../evil.txt",
		"..",
		"/abs.txt",
		`..\evil.txt`,
		"C:/evil.txt",
		"C:\\evil.txt",
		"a\x00b",
	}
	for _, input := range invalid {
		if _, err := normalizeEntryName(input); err == nil {
			t.Fatalf("normalizeEntryName(%q) accepted invalid name", input)
		}
	}
}

func TestPathDepth(t *testing.T) {
	cases := map[string]int{
		"":          0,
		"a":         1,
		"a/b":       2,
		"a/b/c.txt": 3,
	}
	for input, want := range cases {
		if got := pathDepth(input); got != want {
			t.Fatalf("pathDepth(%q) = %d, want %d", input, got, want)
		}
	}
}

func TestWithinRootAndSecureJoin(t *testing.T) {
	root := t.TempDir()
	if !withinRoot(root, filepath.Join(root, "a", "b")) {
		t.Fatal("child should be within root")
	}
	if withinRoot(root, filepath.Join(filepath.Dir(root), "sibling")) {
		t.Fatal("sibling should not be within root")
	}
	if _, err := secureJoin(root, "a/b"); err != nil {
		t.Fatalf("secureJoin: %v", err)
	}
	if _, err := secureJoin(root, "../escape"); err == nil {
		t.Fatal("secureJoin accepted escaping path")
	}
}

func TestValidateSymlinkTarget(t *testing.T) {
	valid := []string{"hello.txt", "a/b", "../sibling.txt", "."}
	for _, link := range valid {
		if err := validateSymlinkTarget("top/dir/link", link); err != nil {
			t.Fatalf("validateSymlinkTarget(%q) error: %v", link, err)
		}
	}
	invalid := []string{
		"",
		"/etc/passwd",
		"../../outside.txt",
		"a/../../../outside.txt",
		"C:/windows/system32",
	}
	for _, link := range invalid {
		if err := validateSymlinkTarget("top/link", link); err == nil {
			t.Fatalf("validateSymlinkTarget(%q) accepted escaping target", link)
		}
	}
}

func TestEntryFilter(t *testing.T) {
	filter := newEntryFilter(ArchiveOptions{
		ExcludePatterns:   []string{"*.log", "skip"},
		AllowedExtensions: []string{".go"},
	})
	if !filter.excluded("top/a.log") || !filter.excluded("skip") || filter.excluded("top/a.go") {
		t.Fatal("excluded() mismatch")
	}
	if !filter.extensionAllowed("top/a.GO") || filter.extensionAllowed("top/a.txt") {
		t.Fatal("extensionAllowed() mismatch")
	}
	if !filter.skipPath("skip/deep/f.txt", false) {
		t.Fatal("descendant of excluded dir should be skipped")
	}
	if filter.skipPath("top/a.go", false) {
		t.Fatal("allowed file was skipped")
	}

	include := newEntryFilter(ArchiveOptions{IncludeOnly: []string{"*.go"}})
	if include.skipPath("top/a.go", false) || !include.skipPath("top/a.txt", false) {
		t.Fatal("IncludeOnly mismatch")
	}
	if include.skipPath("top", true) {
		t.Fatal("directories should still be processed with IncludeOnly")
	}
}

func TestCreateDirAllSecureRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	if err := createDirAllSecure(root, "escape/sub", 0o750); err == nil {
		t.Fatal("createDirAllSecure followed a symlink")
	}
	if _, err := os.Lstat(filepath.Join(outside, "sub")); !os.IsNotExist(err) {
		t.Fatal("directory was created outside the root")
	}
}
