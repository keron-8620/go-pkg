package fileutils

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func BenchmarkCopyFile(b *testing.B) {
	root := b.TempDir()
	src := filepath.Join(root, "src.bin")
	data := make([]byte, 8<<10)
	if err := os.WriteFile(src, data, 0o644); err != nil {
		b.Fatal(err)
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		opts CopyOptions
	}{
		{name: "durable", opts: CopyOptions{}},
		{name: "nosync", opts: CopyOptions{NoSync: true}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				i++
				dst := filepath.Join(root, fmt.Sprintf("dst-%d.bin", i))
				if err := CopyFileWithOptions(ctx, src, dst, tc.opts); err != nil {
					b.Fatal(err)
				}
				if err := os.Remove(dst); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkCopyDir(b *testing.B) {
	root := b.TempDir()
	src := filepath.Join(root, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		b.Fatal(err)
	}
	data := make([]byte, 4<<10)
	for i := range 200 {
		if err := os.WriteFile(filepath.Join(src, fmt.Sprintf("f-%03d.bin", i)), data, 0o644); err != nil {
			b.Fatal(err)
		}
	}
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		opts CopyOptions
	}{
		{name: "durable", opts: CopyOptions{}},
		{name: "nosync", opts: CopyOptions{NoSync: true}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.SetBytes(int64(len(data) * 200))
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				i++
				dst := filepath.Join(root, fmt.Sprintf("out-%d", i))
				if err := CopyDirWithOptions(ctx, src, dst, true, tc.opts); err != nil {
					b.Fatal(err)
				}
				if err := os.RemoveAll(dst); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
