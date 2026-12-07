package archive

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
)

// TarGz 把 src 打包为 tar.gz 归档写入 dst。
func TarGz(src, dst string, opts ...ArchiveOption) error {
	return compress(src, dst, writeTarGz, opts...)
}

// UntarGz 把 tar.gz 归档 src 解压到 dst。
//
// dst 不能是当前工作目录（也不能包含当前工作目录），否则返回
// ErrUnsafeDestination，原因同 Unzip。
func UntarGz(src, dst string, opts ...ArchiveOption) error {
	return decompress(src, dst, readTarGzArchive, opts...)
}

// ValidateSingleDirTarGz 校验 tar.gz 归档是否只包含一个顶层目录。
// 可通过选项限制校验过程消耗的条目数与上下文。
func ValidateSingleDirTarGz(src string, opts ...ArchiveOption) (string, error) {
	return validateSingleDirFile(src, readTarGzArchive, opts...)
}

func writeTarGz(w io.Writer, src string, o ArchiveOptions, skip []string) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	var total int64
	err := walkSource(src, o, skip, func(e sourceEntry) error {
		if err := checkContext(o.Context); err != nil {
			return err
		}
		return writeTarEntry(tw, e, &total, o)
	})
	if err != nil {
		_ = tw.Close()
		_ = gz.Close()
		return err
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return fmt.Errorf("archive: close tar writer: %w", err)
	}
	if err := gz.Close(); err != nil {
		return fmt.Errorf("archive: close gzip writer: %w", err)
	}
	return nil
}

func writeTarEntry(tw *tar.Writer, e sourceEntry, total *int64, o ArchiveOptions) error {
	header, err := tar.FileInfoHeader(e.info, e.link)
	if err != nil {
		return fmt.Errorf("archive: tar header %q: %w", e.name, err)
	}
	header.Name = e.name
	header.Mode = int64(e.info.Mode().Perm())
	if e.kind == kindDir {
		header.Name += "/"
		header.Linkname = ""
	}
	if e.kind == kindSymlink {
		header.Typeflag = tar.TypeSymlink
		header.Linkname = e.link
		header.Size = 0
	}
	if err := tw.WriteHeader(header); err != nil {
		return fmt.Errorf("archive: tar entry %q: %w", e.name, err)
	}
	if e.kind != kindRegular {
		return nil
	}
	f, err := os.Open(e.abs)
	if err != nil {
		return fmt.Errorf("archive: open %q: %w", e.abs, err)
	}
	qw := &quotaReader{r: &contextReader{ctx: o.Context, r: f}, total: total, maxFile: o.MaxFileSize, maxTotal: o.MaxTotalSize}
	_, copyErr := io.Copy(tw, qw)
	closeErr := f.Close()
	if copyErr != nil {
		return fmt.Errorf("archive: tar file %q: %w", e.name, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("archive: close %q: %w", e.abs, closeErr)
	}
	return nil
}

func readTarGzArchive(f *os.File, _ int64, o ArchiveOptions, consume func(archiveEntry) error) error {
	ctx := o.Context
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("archive: open gzip: %w", err)
	}
	defer func() { _ = gz.Close() }()
	// 只消费第一个 gzip member：追加在合法归档之后的 member 不应被解压，
	// 否则一个极小的文件就能触发无上限的 CPU 消耗。
	gz.Multistream(false)

	tr := tar.NewReader(gz)
	headers := 0
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("archive: read tar: %w", err)
		}
		// 每个 tar 头都计入 MaxFiles，包括不产生条目的 pax 全局头。
		// 只在 consume 中计数会漏掉 `TypeXGlobalHeader`（它在 consume 前
		// 被 continue），一个极小的归档即可用大量全局头耗尽 CPU/内存。
		headers++
		if o.MaxFiles > 0 && headers > o.MaxFiles {
			return fmt.Errorf("%w: %d", ErrEntryCountExceeded, o.MaxFiles)
		}
		name, err := normalizeEntryName(header.Name)
		if err != nil {
			return fmt.Errorf("archive: invalid tar entry %q: %w", header.Name, err)
		}
		entry := archiveEntry{name: name, rawName: header.Name, clean: name, mode: os.FileMode(header.Mode).Perm(), streamed: true} //nolint:gosec // tar 头 Mode 为 int64 权限位
		switch header.Typeflag {
		case tar.TypeDir:
			entry.kind = kindDir
		case tar.TypeReg:
			entry.kind = kindRegular
			entry.size = header.Size
			entry.open = tarContentOpener(tr, header.Name)
		case tar.TypeSymlink:
			entry.kind = kindSymlink
			entry.link = header.Linkname
		case tar.TypeLink:
			entry.kind = kindHardlink
			entry.link = header.Linkname
		case tar.TypeXGlobalHeader:
			// pax 全局头不携带文件内容，直接跳过。
			continue
		default:
			return fmt.Errorf("%w: tar entry %q type %q", ErrUnsupportedEntryType, name, header.Typeflag)
		}
		if err := consume(entry); err != nil {
			return err
		}
		// 消费方可能不读取条目内容（例如只做结构校验）：主动读尽当前
		// 条目，使跳过过程也能响应取消，而不是在 Next 中一次性解压。
		if entry.kind == kindRegular {
			if _, err := io.Copy(io.Discard, &contextReader{ctx: ctx, r: tr}); err != nil {
				return fmt.Errorf("archive: read tar entry %q: %w", name, err)
			}
		}
	}
	// 读尽第一个 member 以触发 CRC32/长度校验（tar 的 EOF 标记早于成员
	// 尾部）。tar 结束标记之后只允许零字节填充，且总量设上限，避免“tar
	// 提前结束 + 大量填充”在同一个 member 内制造解压炸弹；任何非零字节
	// 都视为第二个数据流，直接拒绝。
	trailer, readErr := io.ReadAll(io.LimitReader(gz, maxTarTrailer+1))
	if readErr != nil {
		return fmt.Errorf("archive: verify gzip stream: %w", readErr)
	}
	if len(trailer) > maxTarTrailer {
		return fmt.Errorf("%w: more than %d bytes after the tar end marker", ErrTrailingData, maxTarTrailer)
	}
	for i, b := range trailer {
		if b != 0 {
			return fmt.Errorf("%w: non-zero byte at offset %d after the tar end marker", ErrTrailingData, i)
		}
	}
	return nil
}

// maxTarTrailer 是允许出现在 tar 结束标记之后的解压字节数上限。容得下
// 常见 tar 实现的块填充（如 GNU tar 的 10 KiB 记录），但不足以构成炸弹。
const maxTarTrailer = 1 << 20

func tarContentOpener(tr *tar.Reader, name string) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) {
		return io.NopCloser(&tarEntryReader{tr: tr, name: name}), nil
	}
}

// tarEntryReader 把 tar.Reader 绑定到单个条目：读到条目末尾后继续读会得到
// 错误，避免越界读到下一个条目的内容。
type tarEntryReader struct {
	tr   *tar.Reader
	name string
	done bool
}

func (r *tarEntryReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, fmt.Errorf("%w: tar entry %q read past end", ErrSizeMismatch, r.name)
	}
	n, err := r.tr.Read(p)
	if errors.Is(err, io.EOF) {
		r.done = true
	}
	return n, err
}
