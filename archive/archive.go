package archive

import (
	"fmt"
	"strings"
)

// ArchiveFormat 标识归档格式。
type ArchiveFormat string

const (
	// FormatZip 表示 zip 格式。
	FormatZip ArchiveFormat = "zip"
	// FormatTarGz 表示 tar.gz 格式。
	FormatTarGz ArchiveFormat = "tar.gz"
)

// String 返回格式名。
func (f ArchiveFormat) String() string { return string(f) }

// Archiver 是归档格式无关的统一入口。
type Archiver interface {
	// Compress 把 src 打包写入 dst。
	Compress(src, dst string, opts ...ArchiveOption) error
	// Decompress 把归档 src 解压到 dst。
	Decompress(src, dst string, opts ...ArchiveOption) error
	// ValidateSingleDir 校验归档是否只包含一个顶层目录。
	ValidateSingleDir(src string, opts ...ArchiveOption) (string, error)
}

type zipArchiver struct{}

func (zipArchiver) Compress(src, dst string, opts ...ArchiveOption) error {
	return Zip(src, dst, opts...)
}

func (zipArchiver) Decompress(src, dst string, opts ...ArchiveOption) error {
	return Unzip(src, dst, opts...)
}

func (zipArchiver) ValidateSingleDir(src string, opts ...ArchiveOption) (string, error) {
	return ValidateSingleDirZip(src, opts...)
}

type tarGzArchiver struct{}

func (tarGzArchiver) Compress(src, dst string, opts ...ArchiveOption) error {
	return TarGz(src, dst, opts...)
}

func (tarGzArchiver) Decompress(src, dst string, opts ...ArchiveOption) error {
	return UntarGz(src, dst, opts...)
}

func (tarGzArchiver) ValidateSingleDir(src string, opts ...ArchiveOption) (string, error) {
	return ValidateSingleDirTarGz(src, opts...)
}

// NewArchiver 按格式创建 Archiver；格式名大小写不敏感，tar.gz 也接受 tgz。
func NewArchiver(format ArchiveFormat) (Archiver, error) {
	switch normalizeFormat(format) {
	case FormatZip:
		return zipArchiver{}, nil
	case FormatTarGz:
		return tarGzArchiver{}, nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnsupportedFormat, format)
	}
}

func normalizeFormat(format ArchiveFormat) ArchiveFormat {
	switch strings.ToLower(strings.TrimSpace(string(format))) {
	case "zip":
		return FormatZip
	case "tar.gz", "tgz", "targz":
		return FormatTarGz
	default:
		return format
	}
}
