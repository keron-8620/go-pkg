package archive

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilteredEntriesQuotaSemantics(t *testing.T) {
	const bigSize = 2048
	big := strings.Repeat("x", bigSize)
	archivePaths := map[string]string{
		"zip": writeTempArchive(t, "limits.zip", buildZip(t, []zipItem{
			{name: "top/big.bin", mode: 0o644, body: big},
			{name: "top/keep.txt", mode: 0o644, body: "keep"},
		})),
		"tar.gz": writeTempArchive(t, "limits.tar.gz", buildTarGz(t, []tarItem{
			{name: "top/big.bin", typ: tarTypeReg, mode: 0o644, body: big},
			{name: "top/keep.txt", typ: tarTypeReg, mode: 0o644, body: "keep"},
		})),
	}
	decompress := map[string]func(string, string, ...ArchiveOption) error{
		"zip":    Unzip,
		"tar.gz": UntarGz,
	}
	for name, archivePath := range archivePaths {
		t.Run(name, func(t *testing.T) {
			decompressFn := decompress[name]

			// tar.gz 中被过滤器跳过的条目仍会被读取，因此必须计入配额；
			// zip 中被跳过的条目不会被解压，也不应占用配额。
			err := decompressFn(archivePath, filepath.Join(t.TempDir(), "out"),
				WithExcludePatterns("top/big.bin"), WithMaxFileSize(1024))
			if name == "tar.gz" {
				if !errors.Is(err, ErrFileSizeExceeded) {
					t.Fatalf("file limit error = %v, want ErrFileSizeExceeded", err)
				}
			} else if err != nil {
				t.Fatalf("zip filtered entry should not count towards file limit: %v", err)
			}

			// 总量口径与单文件一致：tar.gz 计入被跳过的 2048 字节，zip 不计入。
			err = decompressFn(archivePath, filepath.Join(t.TempDir(), "out"),
				WithExcludePatterns("top/big.bin"),
				WithMaxFileSize(0), WithMaxTotalSize(2048))
			if name == "tar.gz" {
				if !errors.Is(err, ErrTotalSizeExceeded) {
					t.Fatalf("total limit error = %v, want ErrTotalSizeExceeded", err)
				}
			} else if err != nil {
				t.Fatalf("zip filtered entry should not count towards total limit: %v", err)
			}

			// 无论配额口径如何，过滤器都必须真正跳过大文件、保留小文件。
			out := filepath.Join(t.TempDir(), "out")
			if err := decompressFn(archivePath, out,
				WithExcludePatterns("top/big.bin"),
				WithMaxFileSize(0), WithMaxTotalSize(0)); err != nil {
				t.Fatalf("extract with filters: %v", err)
			}
			assertNotExist(t, filepath.Join(out, "top", "big.bin"))
			assertExists(t, filepath.Join(out, "top", "keep.txt"))
		})
	}
}
