package archive

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

// Zip 把 src 打包为 zip 归档写入 dst。
//
// 归档是先写入 dst 同目录的临时文件，成功后才替换 dst；失败时 dst 保持
// 原样（不存在则保持不存在）。
func Zip(src, dst string, opts ...ArchiveOption) error {
	return compress(src, dst, writeZip, opts...)
}

// Unzip 把 zip 归档 src 解压到 dst。
//
// 解压先在 dst 同级临时目录完成，全部条目成功后才合并到 dst；失败时 dst
// 不会出现半成品。条目路径始终被限制在 dst 之内，符号链接逃逸会被拒绝。
func Unzip(src, dst string, opts ...ArchiveOption) error {
	return decompress(src, dst, readZipArchive, opts...)
}

// ValidateSingleDirZip 校验 zip 归档是否只包含一个顶层目录。
// 可通过选项限制校验过程消耗的条目数与上下文。
func ValidateSingleDirZip(src string, opts ...ArchiveOption) (string, error) {
	return validateSingleDirFile(src, readZipArchive, opts...)
}

func writeZip(w io.Writer, src string, o ArchiveOptions, skip []string) error {
	zw := zip.NewWriter(w)
	buf := make([]byte, o.BufferSize)
	err := walkSource(src, o, skip, func(e sourceEntry) error {
		if err := checkContext(o.Context); err != nil {
			return err
		}
		return writeZipEntry(zw, e, buf, o.Context)
	})
	if err != nil {
		_ = zw.Close()
		return err
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("archive: close zip writer: %w", err)
	}
	return nil
}

func writeZipEntry(zw *zip.Writer, e sourceEntry, buf []byte, ctx context.Context) error {
	header := &zip.FileHeader{
		Name:     e.name,
		Modified: e.info.ModTime(),
	}
	switch e.kind {
	case kindDir:
		header.Name += "/"
		header.Method = zip.Store
		header.SetMode(os.ModeDir | e.info.Mode().Perm())
		if _, err := zw.CreateHeader(header); err != nil {
			return fmt.Errorf("archive: zip entry %q: %w", e.name, err)
		}
		return nil
	case kindSymlink:
		header.Method = zip.Store
		header.SetMode(e.info.Mode().Perm() | os.ModeSymlink)
		wc, err := zw.CreateHeader(header)
		if err != nil {
			return fmt.Errorf("archive: zip entry %q: %w", e.name, err)
		}
		if _, err := io.WriteString(wc, e.link); err != nil {
			return fmt.Errorf("archive: zip symlink %q: %w", e.name, err)
		}
		return nil
	case kindRegular:
		header.Method = zip.Deflate
		header.SetMode(e.info.Mode().Perm())
		wc, err := zw.CreateHeader(header)
		if err != nil {
			return fmt.Errorf("archive: zip entry %q: %w", e.name, err)
		}
		f, err := os.Open(e.abs)
		if err != nil {
			return fmt.Errorf("archive: open %q: %w", e.abs, err)
		}
		_, copyErr := io.CopyBuffer(wc, &contextReader{ctx: ctx, r: f}, buf)
		closeErr := f.Close()
		if copyErr != nil {
			return fmt.Errorf("archive: zip file %q: %w", e.name, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("archive: close %q: %w", e.abs, closeErr)
		}
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrUnsupportedEntryType, e.name)
	}
}

func readZipArchive(f *os.File, size int64, _ context.Context, consume func(archiveEntry) error) error {
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return fmt.Errorf("archive: open zip: %w", err)
	}
	for _, zf := range zr.File {
		name, err := normalizeEntryName(zf.Name)
		if err != nil {
			return fmt.Errorf("archive: invalid zip entry %q: %w", zf.Name, err)
		}
		if name == "" {
			continue
		}
		mode := zf.Mode()
		entry := archiveEntry{name: name, clean: name, mode: mode.Perm()}
		switch {
		case zf.FileInfo().IsDir():
			entry.kind = kindDir
		case mode&os.ModeSymlink != 0:
			entry.kind = kindSymlink
			entry.open = zipContentOpener(zf)
		default:
			entry.kind = kindRegular
			entry.size = int64(zf.UncompressedSize64) //nolint:gosec // 归档大小以 uint64 记录，超过 int64 上限时由后续读取校验兜底
			entry.open = zipContentOpener(zf)
		}
		if err := consume(entry); err != nil {
			return err
		}
	}
	return nil
}

func zipContentOpener(zf *zip.File) func() (io.ReadCloser, error) {
	expected := int64(zf.UncompressedSize64) //nolint:gosec // 同上
	return func() (io.ReadCloser, error) {
		rc, err := zf.Open()
		if err != nil {
			return nil, fmt.Errorf("archive: open zip entry %q: %w", zf.Name, err)
		}
		return &sizeCheckingReader{rc: rc, expected: expected, name: zf.Name}, nil
	}
}

// sizeCheckingReader 在读取时校验 zip 声明的解压大小，防止大小不实的数据
// 被静默接受。
type sizeCheckingReader struct {
	rc       io.ReadCloser
	expected int64
	read     int64
	name     string
}

func (r *sizeCheckingReader) Read(p []byte) (int, error) {
	n, err := r.rc.Read(p)
	r.read += int64(n)
	if r.read > r.expected {
		return n, fmt.Errorf("%w: zip entry %q exceeds declared size %d", ErrSizeMismatch, r.name, r.expected)
	}
	if errors.Is(err, io.EOF) && r.read < r.expected {
		return n, fmt.Errorf("%w: zip entry %q truncated (%d < %d)", ErrSizeMismatch, r.name, r.read, r.expected)
	}
	return n, err
}

func (r *sizeCheckingReader) Close() error {
	return r.rc.Close()
}
