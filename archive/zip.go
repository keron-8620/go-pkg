package archive

import (
	"archive/zip"
	"encoding/binary"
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
// dst 不能是当前工作目录（也不能包含当前工作目录），否则返回
// ErrUnsafeDestination：提交阶段需要 rename 目标目录，重命名正在使用的
// cwd 会让进程的相对路径失效。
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
	var total int64
	err := walkSource(src, o, skip, func(e sourceEntry) error {
		if err := checkContext(o.Context); err != nil {
			return err
		}
		return writeZipEntry(zw, e, buf, &total, o)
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

func writeZipEntry(zw *zip.Writer, e sourceEntry, buf []byte, total *int64, o ArchiveOptions) error {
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
		qw := &quotaReader{r: &contextReader{ctx: o.Context, r: f}, total: total, maxFile: o.MaxFileSize, maxTotal: o.MaxTotalSize}
		_, copyErr := io.CopyBuffer(wc, qw, buf)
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

const (
	zipEOCDSignature      = 0x06054b50
	zip64EOCDSignature    = 0x06064b50
	zip64LocatorSignature = 0x07064b50
	zipEOCDLen            = 22
	zip64EOCDLen          = 56
	zip64LocatorLen       = 20
	zipMaxCommentLen      = 65535
	// zipEOCDTailWindow 覆盖 EOCD 及其允许的最大注释长度。
	zipEOCDTailWindow = zipEOCDLen + zipMaxCommentLen
)

// zipDeclaredEntryCount 从 zip 尾部目录（EOCD，必要时 zip64 EOCD）读取声明
// 的条目数，不解析中央目录本身，从而让 MaxFiles 在 archive/zip 分配中央
// 目录内存之前生效。known 为 false 表示声明值不可靠（例如 0xFFFF 却没有
// 对应的 zip64 记录），此时交给 archive/zip 解析后再兜底检查。
func zipDeclaredEntryCount(f *os.File, size int64) (count int64, known bool, err error) {
	if size < zipEOCDLen {
		return 0, false, fmt.Errorf("%w: file is too small to be a zip archive", ErrUnsupportedFormat)
	}
	window := int64(zipEOCDTailWindow)
	offset := size - window
	if offset < 0 {
		offset = 0
		window = size
	}
	tail := make([]byte, window)
	if _, err := f.ReadAt(tail, offset); err != nil {
		return 0, false, fmt.Errorf("%w: read zip trailer: %v", ErrUnsupportedFormat, err)
	}
	pos := int64(-1)
	for i := int64(len(tail)) - zipEOCDLen; i >= 0; i-- {
		if binary.LittleEndian.Uint32(tail[i:]) == zipEOCDSignature {
			pos = i
			break
		}
	}
	if pos < 0 {
		return 0, false, fmt.Errorf("%w: zip end of central directory not found", ErrUnsupportedFormat)
	}
	eocd := tail[pos:]
	commentLen := int64(binary.LittleEndian.Uint16(eocd[20:22]))
	if pos+zipEOCDLen+commentLen > int64(len(tail)) {
		return 0, false, fmt.Errorf("%w: zip comment exceeds archive size", ErrUnsupportedFormat)
	}
	declared := int64(binary.LittleEndian.Uint16(eocd[10:12]))
	eocdAbs := offset + pos
	// EOCD 之后必须正好是文件结尾。archive/zip 本身允许末尾存在被忽略的数据，
	// 但本模块把"归档后追加内容"统一视为尾随数据（与 tar.gz 的行为一致），
	// 避免把拼接/夹带文件当作合法归档。zip64 记录与 locator 都在 EOCD 之前。
	if end := eocdAbs + zipEOCDLen + commentLen; end != size {
		return 0, false, fmt.Errorf("%w: %d trailing byte(s) after zip end of central directory", ErrTrailingData, size-end)
	}
	cdSize := int64(binary.LittleEndian.Uint32(eocd[12:16]))
	cdOffset := int64(binary.LittleEndian.Uint32(eocd[16:20]))
	if declared != 0xFFFF && cdSize != 0xFFFFFFFF && cdOffset != 0xFFFFFFFF {
		// 中央目录必须正好结束在 EOCD 起点：SFX 前缀或夹在中央目录与 EOCD
		// 之间的数据会被 archive/zip 的 baseOffset 静默吸收，这里主动拒绝，
		// 避免把"合法 zip + 任意前后缀"当作合法归档。
		if cdOffset+cdSize != eocdAbs {
			return 0, false, fmt.Errorf("%w: zip central directory ends at %d, EOCD starts at %d (prepended or intervening data is not supported)", ErrUnsupportedFormat, cdOffset+cdSize, eocdAbs)
		}
		return declared, true, nil
	}
	// zip64：定位记录紧挨在 EOCD 之前，指向 zip64 EOCD 记录；该记录又必须
	// 紧挨在 locator 之前。前缀数据会让 locator 中的相对偏移小于记录的实际
	// 位置，据此识别并拒绝。
	locatorPos := pos - zip64LocatorLen
	if locatorPos < 0 || binary.LittleEndian.Uint32(tail[locatorPos:]) != zip64LocatorSignature {
		return 0, false, nil
	}
	z64Offset := binary.LittleEndian.Uint64(tail[locatorPos+8:])
	if expected := eocdAbs - zip64LocatorLen - zip64EOCDLen; expected < 0 || z64Offset != uint64(expected) {
		return 0, false, fmt.Errorf("%w: zip64 end of central directory is not adjacent to its locator (prepended or intervening data is not supported)", ErrUnsupportedFormat)
	}
	var record [zip64EOCDLen]byte
	if _, err := f.ReadAt(record[:], int64(z64Offset)); err != nil { //nolint:gosec // 上面的等式保证 z64Offset 等于文件内的绝对偏移
		return 0, false, nil
	}
	if binary.LittleEndian.Uint32(record[:]) != zip64EOCDSignature {
		return 0, false, nil
	}
	return int64(binary.LittleEndian.Uint64(record[32:40])), true, nil
}

func readZipArchive(f *os.File, size int64, o ArchiveOptions, consume func(archiveEntry) error) error {
	// 先用 EOCD 预检声明条目数，避免超大中央目录在 MaxFiles 生效前被解析。
	if declared, known, err := zipDeclaredEntryCount(f, size); err != nil {
		return err
	} else if known && o.MaxFiles > 0 && declared > int64(o.MaxFiles) {
		return fmt.Errorf("%w: zip declares %d entries > limit %d", ErrEntryCountExceeded, declared, o.MaxFiles)
	}
	zr, err := zip.NewReader(f, size)
	if err != nil {
		return fmt.Errorf("archive: open zip: %w", err)
	}
	if o.MaxFiles > 0 && len(zr.File) > o.MaxFiles {
		return fmt.Errorf("%w: %d", ErrEntryCountExceeded, o.MaxFiles)
	}
	for _, zf := range zr.File {
		name, err := normalizeEntryName(zf.Name)
		if err != nil {
			return fmt.Errorf("archive: invalid zip entry %q: %w", zf.Name, err)
		}
		mode := zf.Mode()
		entry := archiveEntry{name: name, rawName: zf.Name, clean: name, mode: mode.Perm()}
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
