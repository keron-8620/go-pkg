package archive

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 反斜杠与斜杠混用（或 "dir/./a" 等写法）会在解压时归一化到同一路径。
// 原始条目名不同却落到同一目标时必须显式报错，而不是后者静默覆盖前者。
func TestDecompressRejectsNormalizedNameCollision(t *testing.T) {
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			var data []byte
			if format.name == "zip" {
				data = buildZip(t, []zipItem{
					{name: `dir\a.txt`, mode: 0o644, body: "backslash"},
					{name: "dir/a.txt", mode: 0o644, body: "slash"},
				})
			} else {
				data = buildTarGz(t, []tarItem{
					{name: `dir\a.txt`, typ: tarTypeReg, mode: 0o644, body: "backslash"},
					{name: "dir/a.txt", typ: tarTypeReg, mode: 0o644, body: "slash"},
				})
			}
			src := writeTempArchive(t, "in"+format.ext, data)
			dst := filepath.Join(t.TempDir(), "out")
			err := format.decompress(src, dst)
			requireErrorIs(t, err, ErrDestinationConflict)
			assertNotExist(t, dst)
		})
	}
}

// 结构校验也必须识别归一化碰撞，避免“校验通过、解压却失败”。
func TestValidateRejectsNormalizedNameCollision(t *testing.T) {
	zipSrc := writeTempArchive(t, "collide.zip", buildZip(t, []zipItem{
		{name: `dir\a.txt`, mode: 0o644, body: "backslash"},
		{name: "dir/a.txt", mode: 0o644, body: "slash"},
	}))
	if _, err := ValidateSingleDirZip(zipSrc); !errors.Is(err, ErrDestinationConflict) {
		t.Fatalf("zip validate error = %v, want ErrDestinationConflict", err)
	}

	tarSrc := writeTempArchive(t, "collide.tar.gz", buildTarGz(t, []tarItem{
		{name: `dir\a.txt`, typ: tarTypeReg, mode: 0o644, body: "backslash"},
		{name: "dir/a.txt", typ: tarTypeReg, mode: 0o644, body: "slash"},
	}))
	if _, err := ValidateSingleDirTarGz(tarSrc); !errors.Is(err, ErrDestinationConflict) {
		t.Fatalf("tar.gz validate error = %v, want ErrDestinationConflict", err)
	}
}

// 同名条目按归档顺序覆盖是既有语义（硬链接替换测试依赖它），不能被碰撞
// 检查误伤。
func TestDecompressAllowsSameNameOverwrite(t *testing.T) {
	for _, format := range allFormats {
		t.Run(format.name, func(t *testing.T) {
			var data []byte
			if format.name == "zip" {
				data = buildZip(t, []zipItem{
					{name: "a.txt", mode: 0o644, body: "one"},
					{name: "a.txt", mode: 0o644, body: "two"},
				})
			} else {
				data = buildTarGz(t, []tarItem{
					{name: "a.txt", typ: tarTypeReg, mode: 0o644, body: "one"},
					{name: "a.txt", typ: tarTypeReg, mode: 0o644, body: "two"},
				})
			}
			src := writeTempArchive(t, "in"+format.ext, data)
			dst := filepath.Join(t.TempDir(), "out")
			if err := format.decompress(src, dst); err != nil {
				t.Fatalf("decompress: %v", err)
			}
			if got := mustRead(t, filepath.Join(dst, "a.txt")); got != "two" {
				t.Fatalf("content = %q, want two", got)
			}
		})
	}
}

// 声明大小被伪造时，实际写入必须在超过总量预算的瞬间停止，而不是等读完
// 整个条目后再报 ErrSizeMismatch（那之前可能已经写满磁盘）。
func TestExtractionTotalBudgetStopsDuringCopy(t *testing.T) {
	root := t.TempDir()
	ex := newExtractor(root, ArchiveOptions{
		MaxTotalSize:    8,
		BufferSize:      4,
		ExtractFileMode: 0o600,
		Context:         context.Background(),
	})
	entry := archiveEntry{
		name:  "big.bin",
		clean: "big.bin",
		kind:  kindRegular,
		size:  64,
		open: func() (io.ReadCloser, error) {
			return io.NopCloser(strings.NewReader(strings.Repeat("x", 64))), nil
		},
	}
	err := ex.writeFile(filepath.Join(root, "big.bin"), entry)
	requireErrorIs(t, err, ErrTotalSizeExceeded)
	if _, statErr := os.Stat(filepath.Join(root, "big.bin")); statErr != nil {
		t.Fatalf("partial file should exist before cleanup: %v", statErr)
	}
}
