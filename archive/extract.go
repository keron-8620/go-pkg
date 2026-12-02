package archive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// archiveEntry 是解压过程中从归档读出的一个条目。open 只在 read 的回调
// 期间有效（tar 读取依赖流位置）。
type archiveEntry struct {
	name  string
	clean string
	kind  entryKind
	mode  os.FileMode
	size  int64
	link  string
	open  func() (io.ReadCloser, error)
}

// archiveFormatReader 遍历归档条目，对每个条目调用 consume。consume 返回
// 后读取器才会移动到下一条目，因此条目内容必须在此期间读完。
type archiveFormatReader func(f *os.File, size int64, ctx context.Context, consume func(archiveEntry) error) error

// decompress 是解压的统一入口：全部条目先解压到 dst 同级的临时目录，成功
// 后再 rename 或合并到 dst。
func decompress(src, dst string, read archiveFormatReader, opts ...ArchiveOption) error {
	options, err := resolveOptions(opts...)
	if err != nil {
		return err
	}
	if err := checkContext(options.Context); err != nil {
		return err
	}
	if strings.TrimSpace(src) == "" || strings.TrimSpace(dst) == "" {
		return fmt.Errorf("%w: empty source or destination path", ErrInvalidPath)
	}

	f, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("archive: open archive %q: %w", src, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("archive: stat archive %q: %w", src, err)
	}
	if info.IsDir() {
		return fmt.Errorf("%w: archive %q is a directory", ErrInvalidPath, src)
	}

	absDst, err := filepath.Abs(dst)
	if err != nil {
		return fmt.Errorf("archive: resolve destination %q: %w", dst, err)
	}
	if dstInfo, statErr := os.Lstat(absDst); statErr == nil {
		switch {
		case dstInfo.Mode()&os.ModeSymlink != 0:
			return fmt.Errorf("%w: destination is a symlink: %s", ErrUnsafeDestination, dst)
		case !dstInfo.IsDir():
			return fmt.Errorf("%w: destination is not a directory: %s", ErrInvalidPath, dst)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("archive: stat destination %q: %w", dst, statErr)
	}

	parent := filepath.Dir(absDst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("archive: create destination parent %q: %w", parent, err)
	}
	tempRoot, err := os.MkdirTemp(parent, ".extract-*")
	if err != nil {
		return fmt.Errorf("archive: create temporary directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(tempRoot) }()

	ex := newExtractor(tempRoot, options)
	if err := read(f, info.Size(), options.Context, ex.handle); err != nil {
		return err
	}
	// 硬链接可能在目标条目之前出现，统一延后到所有条目写入后再解析。
	if err := ex.resolveHardlinks(); err != nil {
		return err
	}
	if err := os.Chmod(tempRoot, options.ExtractDirMode); err != nil {
		return fmt.Errorf("archive: chmod extraction root: %w", err)
	}
	return commitDir(tempRoot, absDst)
}

type extractor struct {
	root      string
	options   ArchiveOptions
	filter    *entryFilter
	buf       []byte
	entries   int
	total     int64
	lastWrite map[string]int
	hardlinks []pendingHardlink
}

// pendingHardlink 记录待解析的硬链接。tar 允许链接先于目标出现，因此需要
// 等全部条目处理完毕后再尝试建立链接。
type pendingHardlink struct {
	entry  string // 归档内条目名
	target string // 归档内链接目标（已归一化）
	path   string // 解压后的目标路径
	seq    int    // 该硬链接条目在归档中的顺序号
}

func newExtractor(root string, options ArchiveOptions) *extractor {
	return &extractor{
		root:      root,
		options:   options,
		filter:    newEntryFilter(options),
		buf:       make([]byte, options.BufferSize),
		lastWrite: make(map[string]int),
	}
}

func (e *extractor) handle(entry archiveEntry) error {
	if err := checkContext(e.options.Context); err != nil {
		return err
	}
	e.entries++
	if e.options.MaxFiles > 0 && e.entries > e.options.MaxFiles {
		return fmt.Errorf("%w: %d", ErrEntryCountExceeded, e.options.MaxFiles)
	}
	if entry.clean == "" {
		return nil
	}
	if e.options.MaxExtractPathDepth > 0 && pathDepth(entry.clean) > e.options.MaxExtractPathDepth {
		return fmt.Errorf("%w: %q", ErrPathDepthExceeded, entry.clean)
	}
	if e.filter.skipPath(entry.clean, entry.kind == kindDir) {
		return nil
	}
	if entry.kind == kindRegular && !e.filter.extensionAllowed(entry.clean) {
		return nil
	}

	target, err := secureJoin(e.root, entry.clean)
	if err != nil {
		return err
	}
	seq := e.entries
	if entry.kind != kindHardlink {
		e.lastWrite[entry.clean] = seq
	}
	switch entry.kind {
	case kindDir:
		return createDirAllSecure(e.root, entry.clean, e.options.ExtractDirMode)
	case kindRegular:
		return e.writeFile(target, entry)
	case kindSymlink:
		return e.writeSymlink(target, entry)
	case kindHardlink:
		return e.queueHardlink(target, entry, seq)
	default:
		return fmt.Errorf("%w: %q", ErrUnsupportedEntryType, entry.clean)
	}
}

func (e *extractor) writeFile(target string, entry archiveEntry) error {
	if entry.size < 0 {
		return fmt.Errorf("%w: invalid size %d for %q", ErrSizeMismatch, entry.size, entry.clean)
	}
	if e.options.MaxFileSize > 0 && entry.size > e.options.MaxFileSize {
		return fmt.Errorf("%w: %q", ErrFileSizeExceeded, entry.clean)
	}
	if e.options.MaxTotalSize > 0 && e.total+entry.size > e.options.MaxTotalSize {
		return fmt.Errorf("%w: %d", ErrTotalSizeExceeded, e.options.MaxTotalSize)
	}
	if entry.open == nil {
		return fmt.Errorf("%w: %q has no content", ErrInvalidPath, entry.clean)
	}

	rc, err := entry.open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()

	dir := path.Dir(entry.clean)
	if dir != "." {
		if err := createDirAllSecure(e.root, dir, e.options.ExtractDirMode); err != nil {
			return err
		}
	}
	if err := ensureNoSymlinkParents(e.root, entry.clean); err != nil {
		return err
	}
	info, statErr := os.Lstat(target)
	if statErr == nil {
		if info.IsDir() {
			return fmt.Errorf("%w: target is a directory: %s", ErrDestinationConflict, target)
		}
		if err := os.Remove(target); err != nil {
			return fmt.Errorf("archive: replace %q: %w", entry.clean, err)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("archive: stat %q: %w", target, statErr)
	}

	mode := e.options.ExtractFileMode
	if e.options.PreserveExecutable && entry.mode&0o111 != 0 {
		mode |= 0o100
	}
	f, err := openFileNoFollow(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("archive: create %q: %w", entry.clean, err)
	}
	written, copyErr := copyWithLimit(e.options.Context, f, rc, e.options.MaxFileSize, e.buf, ErrFileSizeExceeded)
	closeErr := f.Close()
	if copyErr != nil {
		return fmt.Errorf("archive: extract %q: %w", entry.clean, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("archive: close %q: %w", entry.clean, closeErr)
	}
	if written != entry.size {
		return fmt.Errorf("%w: %q declared %d bytes, extracted %d", ErrSizeMismatch, entry.clean, entry.size, written)
	}
	if err := os.Chmod(target, mode); err != nil {
		return fmt.Errorf("archive: chmod %q: %w", entry.clean, err)
	}
	e.total += written
	return nil
}

func (e *extractor) writeSymlink(target string, entry archiveEntry) error {
	switch e.options.Symlinks {
	case SymlinkSkip:
		return nil
	case SymlinkError:
		return fmt.Errorf("%w: %q", ErrSymlinkNotAllowed, entry.clean)
	}
	link, err := readEntryLink(entry)
	if err != nil {
		return err
	}
	if err := validateSymlinkTarget(entry.clean, link); err != nil {
		return fmt.Errorf("archive: symlink %q: %w", entry.clean, err)
	}
	dir := path.Dir(entry.clean)
	if dir != "." {
		if err := createDirAllSecure(e.root, dir, e.options.ExtractDirMode); err != nil {
			return err
		}
	}
	if err := ensureNoSymlinkParents(e.root, entry.clean); err != nil {
		return err
	}
	info, statErr := os.Lstat(target)
	if statErr == nil {
		if info.IsDir() {
			return fmt.Errorf("%w: target is a directory: %s", ErrDestinationConflict, target)
		}
		if err := os.Remove(target); err != nil {
			return fmt.Errorf("archive: replace %q: %w", entry.clean, err)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("archive: stat %q: %w", target, statErr)
	}
	if err := os.Symlink(link, target); err != nil {
		return fmt.Errorf("archive: create symlink %q: %w", entry.clean, err)
	}
	return nil
}

// queueHardlink 校验硬链接目标并登记，等全部条目处理完后再建立链接。
func (e *extractor) queueHardlink(target string, entry archiveEntry, seq int) error {
	linkName, err := normalizeEntryName(entry.link)
	if err != nil || linkName == "" {
		return fmt.Errorf("%w: hardlink %q target %q", ErrInvalidPath, entry.clean, entry.link)
	}
	if linkName == entry.clean {
		return fmt.Errorf("%w: hardlink %q links to itself", ErrInvalidPath, entry.clean)
	}
	if _, err := secureJoin(e.root, linkName); err != nil {
		return err
	}
	e.hardlinks = append(e.hardlinks, pendingHardlink{entry: entry.clean, target: linkName, path: target, seq: seq})
	return nil
}

// resolveHardlinks 反复尝试建立尚未完成的硬链接；每轮至少成功一个才继续，
// 否则说明目标条目根本没有被解压出来。
func (e *extractor) resolveHardlinks() error {
	pending := e.hardlinks
	for len(pending) > 0 {
		if err := checkContext(e.options.Context); err != nil {
			return err
		}
		progress := false
		remaining := pending[:0]
		for _, link := range pending {
			// 后续同名条目已经覆盖了该路径时，硬链接不应再回写目标内容。
			if writeSeq, ok := e.lastWrite[link.entry]; ok && writeSeq > link.seq {
				progress = true
				continue
			}
			done, err := e.createHardlink(link)
			if err != nil {
				return err
			}
			if done {
				progress = true
				continue
			}
			remaining = append(remaining, link)
		}
		if !progress {
			link := remaining[0]
			return fmt.Errorf("%w: hardlink %q target %q", ErrMissingHardlinkTarget, link.entry, link.target)
		}
		pending = remaining
	}
	return nil
}

// createHardlink 尝试建立一个硬链接；目标尚不存在时返回 done=false 以便
// 下一轮重试，真正出错时返回 error。
func (e *extractor) createHardlink(link pendingHardlink) (done bool, err error) {
	linkTarget, err := secureJoin(e.root, link.target)
	if err != nil {
		return false, err
	}
	// 目标父目录尚未出现时说明目标条目还没解压（或根本没有被归档），
	// 交给调用方重试，而不是当成错误。
	parent := filepath.Dir(linkTarget)
	if _, err := os.Lstat(parent); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("archive: stat hardlink target directory: %w", err)
	}
	if err := ensureNoSymlinkParents(e.root, link.target); err != nil {
		return false, err
	}
	info, err := os.Lstat(linkTarget)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("archive: stat hardlink target %q: %w", link.target, err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("%w: hardlink target %q is not a regular file", ErrUnsupportedEntryType, link.target)
	}
	if existing, statErr := os.Lstat(link.path); statErr == nil {
		if existing.IsDir() {
			return false, fmt.Errorf("%w: target is a directory: %s", ErrDestinationConflict, link.path)
		}
		if err := os.Remove(link.path); err != nil {
			return false, fmt.Errorf("archive: replace %q: %w", link.entry, err)
		}
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return false, fmt.Errorf("archive: stat %q: %w", link.path, statErr)
	}
	if err := os.Link(linkTarget, link.path); err != nil {
		return false, fmt.Errorf("archive: create hardlink %q: %w", link.entry, err)
	}
	return true, nil
}

func readEntryLink(entry archiveEntry) (string, error) {
	if entry.link != "" {
		return entry.link, nil
	}
	if entry.open == nil {
		return "", fmt.Errorf("%w: symlink %q has no target", ErrInvalidPath, entry.clean)
	}
	rc, err := entry.open()
	if err != nil {
		return "", err
	}
	data, readErr := io.ReadAll(io.LimitReader(rc, maxSymlinkTarget+1))
	closeErr := rc.Close()
	if readErr != nil {
		return "", fmt.Errorf("archive: read symlink %q: %w", entry.clean, readErr)
	}
	if closeErr != nil {
		return "", fmt.Errorf("archive: close symlink %q: %w", entry.clean, closeErr)
	}
	if len(data) > maxSymlinkTarget {
		return "", fmt.Errorf("%w: symlink target too long", ErrSymlinkEscapesRoot)
	}
	return string(data), nil
}
