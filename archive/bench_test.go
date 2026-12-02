package archive

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func BenchmarkZipTree(b *testing.B) {
	src := b.TempDir()
	content := make([]byte, 4096)
	for i := 0; i < 50; i++ {
		path := filepath.Join(src, "dir"+strconv.Itoa(i%5), "file"+strconv.Itoa(i)+".txt")
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			b.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	dst := filepath.Join(b.TempDir(), "bench.zip")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := Zip(src, dst); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnzipTree(b *testing.B) {
	src := b.TempDir()
	for i := 0; i < 50; i++ {
		path := filepath.Join(src, "file"+strconv.Itoa(i)+".txt")
		if err := os.WriteFile(path, []byte("benchmark content"), 0o600); err != nil {
			b.Fatal(err)
		}
	}
	archivePath := filepath.Join(b.TempDir(), "bench.zip")
	if err := Zip(src, archivePath); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := filepath.Join(b.TempDir(), "out")
		if err := Unzip(archivePath, out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNormalizeEntryName(b *testing.B) {
	for i := 0; i < b.N; i++ {
		if _, err := normalizeEntryName("dir/sub/../file.txt"); err == nil {
			b.Fatal("expected error")
		}
	}
}
