package archive

import (
	"path"
	"strings"
	"testing"
)

func FuzzNormalizeEntryName(f *testing.F) {
	seeds := []string{
		"a.txt",
		"a/b/c",
		"../escape",
		"a/../../escape",
		"/absolute",
		`..\escape`,
		`a\b\c`,
		"C:/windows",
		"目录/文件.txt",
		"a..b.txt",
		".",
		"./",
		"",
	}
	for _, seed := range seeds {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		clean, err := normalizeEntryName(name)
		if err != nil {
			return
		}
		if clean == "" {
			return
		}
		if path.IsAbs(clean) {
			t.Fatalf("normalizeEntryName(%q) returned absolute path %q", name, clean)
		}
		for _, segment := range strings.Split(clean, "/") {
			if segment == ".." {
				t.Fatalf("normalizeEntryName(%q) returned %q with .. segment", name, clean)
			}
		}
		if strings.ContainsAny(clean, "\\\x00") {
			t.Fatalf("normalizeEntryName(%q) returned %q with separator or NUL", name, clean)
		}
	})
}
