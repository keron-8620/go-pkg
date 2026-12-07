package archive

import (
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
	name    string
	rawName string
	clean   string
	kind    entryKind
	mode    os.FileMode
	size    int64
	link    string
	open    func() (io.ReadCloser, error)
	// streamed 表示读取器在 consume 之后仍会继续读取该条目内容（tar.gz
	// 必须如此才能推进到下一条目）；zip 中被跳过的条目不会被解压。
	streamed bool
}

// archiveFormatReader 遍历归档条目，对每个条目调用 consume。consume 返回
// 后读取器才会移动到下一条目，因此条目内容必须在此期间读完。
type archiveFormatReader func(f *os.File, size int64, o ArchiveOptions, consume func(archiveEntry) error) error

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

	// 解压源必须是常规文件。Unix 上用 O_NONBLOCK 打开：即使源在检查后
	// 被替换成 FIFO，打开也不会阻塞，随后的 fstat 类型检查会拒绝它。
	f, err := openArchiveSource(src)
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
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: archive %q is not a regular file", ErrInvalidPath, src)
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

	// commitDir 会先 rename 目标目录。若目标等于当前工作目录或包含它，
	// rename 会让进程 cwd 失效：解压本身“成功”，后续 open(".") 才报
	// ENOENT。这里提前拒绝，给出可诊断的错误。
	if cwd, cwdErr := os.Getwd(); cwdErr == nil && withinRoot(absDst, cwd) {
		return fmt.Errorf("%w: destination %q is (or contains) the process working directory; change directory first", ErrUnsafeDestination, dst)
	}

	parent := filepath.Dir(absDst)
	// #nosec G301 -- 0755 is intentional for user-facing destination directories;
	// extracted entries keep their own recorded permissions.
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("archive: create destination parent %q: %w", parent, err)
	}
	tempRoot, err := os.MkdirTemp(parent, ".extract-*")
	if err != nil {
		return fmt.Errorf("archive: create temporary directory: %w", err)
	}
	release, err := createStagingMarkerWithHeartbeat(tempRoot, StagingExtract, options.StagingLeaseHeartbeat)
	if err != nil {
		// 标记可能已创建（或截断），一并清理。
		cleanupStagingArtifacts(tempRoot)
		return err
	}
	// release 必须最后执行：先删除标记与目录，再释放租约，避免清理流程在
	// 收尾期间取得锁并重复删除。
	defer release()
	defer cleanupStagingArtifacts(tempRoot)

	ex := newExtractor(tempRoot, options)
	if err := read(f, info.Size(), options, ex.handle); err != nil {
		return err
	}
	// 硬链接可能在目标条目之前出现，统一延后到所有条目写入后再解析。
	if err := ex.resolveHardlinks(); err != nil {
		return err
	}
	if err := os.Chmod(tempRoot, options.ExtractDirMode); err != nil {
		return fmt.Errorf("archive: chmod extraction root: %w", err)
	}
	// 同一进程内并发解压到同一目标时，提交阶段必须串行化：两个 commitDir
	// 交错执行会把对方刚 rename 到位的结果当成旧目标备份走，失败回滚还会
	// 删除胜者的整棵树。跨进程的并发由 commitDirWith 的目标身份校验兜底。
	lock := destinationCommitLock(absDst)
	lock.Lock()
	defer lock.Unlock()
	return commitDir(tempRoot, absDst)
}

// cleanupStagingArtifacts 删除暂存目录，并且只在目录确实删除后才移除标记。
// 若先删标记再删目录，RemoveAll 失败会留下一个没有标记的 .extract-* 目录，
// 清理流程无法识别它，只能永久残留（Windows 上目录被占用时最容易触发）。
func cleanupStagingArtifacts(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		return
	}
	_ = removeStagingMarker(dir)
}

type extractor struct {
	root        string
	options     ArchiveOptions
	filter      *entryFilter
	buf         []byte
	entries     int
	total       int64
	actualTotal int64
	seen        map[string]string // clean 路径 → 首次出现的原始条目名
	hardlinks   []pendingHardlink
}

// pendingHardlink 记录待解析的硬链接。tar 允许链接先于目标出现，因此需要
// 等全部条目处理完毕后再尝试建立链接。
type pendingHardlink struct {
	entry  string // 归档内条目名
	target string // 归档内链接目标（已归一化）
	path   string // 解压后的目标路径
}

func newExtractor(root string, options ArchiveOptions) *extractor {
	return &extractor{
		root:    root,
		options: options,
		filter:  newEntryFilter(options),
		buf:     make([]byte, options.BufferSize),
		seen:    make(map[string]string),
	}
}

// countSize 按条目声明大小执行单文件/总量配额检查并累计解压总量。调用方
// 必须保证同一常规条目只会调用一次。
func (e *extractor) countSize(entry archiveEntry) error {
	if entry.size < 0 {
		return fmt.Errorf("%w: invalid size %d for %q", ErrSizeMismatch, entry.size, entry.clean)
	}
	if e.options.MaxFileSize > 0 && entry.size > e.options.MaxFileSize {
		return fmt.Errorf("%w: %q", ErrFileSizeExceeded, entry.clean)
	}
	if e.options.MaxTotalSize > 0 && e.total+entry.size > e.options.MaxTotalSize {
		return fmt.Errorf("%w: %d", ErrTotalSizeExceeded, e.options.MaxTotalSize)
	}
	e.total += entry.size
	return nil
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
		// "." 或 "./" 是 tar 中表示归档根目录的目录条目，直接跳过；其他
		// 类型解析到根意味着文件名信息丢失，必须报错而不是静默丢弃内容。
		if entry.kind == kindDir {
			return nil
		}
		return fmt.Errorf("%w: entry name %q resolves to the archive root", ErrInvalidPath, entry.name)
	}
	if e.options.MaxExtractPathDepth > 0 && pathDepth(entry.clean) > e.options.MaxExtractPathDepth {
		return fmt.Errorf("%w: %q", ErrPathDepthExceeded, entry.clean)
	}
	isDir := entry.kind == kindDir
	skip := e.filter.skipPath(entry.clean, isDir)
	if entry.kind == kindRegular && !e.filter.extensionAllowed(entry.clean) {
		skip = true
	}
	// 大小配额按归档中的声明大小统计。只有“会被读取”的常规条目才计数：
	// tar.gz 中被跳过的条目仍会被读取器读尽，必须计入；zip 中被跳过的条目
	// 不会被解压，因此不计入。
	if entry.kind == kindRegular && (!skip || entry.streamed) {
		if err := e.countSize(entry); err != nil {
			return err
		}
	}
	if skip {
		return nil
	}
	// 不同原始名归一化后落入同一路径（反斜杠/斜杠混用等）会在解压时
	// 互相覆盖，必须拒绝。同名条目仍按归档顺序覆盖，保持既有 tar 语义。
	raw := entry.rawName
	if raw == "" {
		raw = entry.name
	}
	if prev, dup := e.seen[entry.clean]; dup && prev != raw {
		return fmt.Errorf("%w: entry %q collides with %q after normalization (%q)", ErrDestinationConflict, raw, prev, entry.clean)
	}
	e.seen[entry.clean] = raw

	target, err := secureJoin(e.root, entry.clean)
	if err != nil {
		return err
	}
	switch entry.kind {
	case kindDir:
		return createDirAllSecure(e.root, entry.clean, e.options.ExtractDirMode)
	case kindRegular:
		return e.writeFile(target, entry)
	case kindSymlink:
		return e.writeSymlink(target, entry)
	case kindHardlink:
		return e.queueHardlink(target, entry)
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
	// 总量按实际写入字节强制约束：声明大小可能被伪造，等读完再检查会
	// 允许在失败前写入远超配额的数据。
	dst := io.Writer(f)
	if e.options.MaxTotalSize > 0 {
		dst = &totalBudgetWriter{
			w:         f,
			remaining: e.options.MaxTotalSize - e.actualTotal,
			limit:     e.options.MaxTotalSize,
		}
	}
	written, copyErr := copyWithLimit(e.options.Context, dst, rc, e.options.MaxFileSize, e.buf, ErrFileSizeExceeded)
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
	e.actualTotal += written
	if err := os.Chmod(target, mode); err != nil {
		return fmt.Errorf("archive: chmod %q: %w", entry.clean, err)
	}
	return nil
}

// totalBudgetWriter 在写入超过剩余总量预算时立即返回错误，避免伪造声明
// 大小的条目在触发 ErrSizeMismatch 之前写满磁盘。
type totalBudgetWriter struct {
	w         io.Writer
	remaining int64
	limit     int64
}

func (b *totalBudgetWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > b.remaining {
		return 0, fmt.Errorf("%w: extracted content exceeds %d bytes", ErrTotalSizeExceeded, b.limit)
	}
	n, err := b.w.Write(p)
	b.remaining -= int64(n)
	return n, err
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
	// 校验按“反斜杠即分隔符”的语义进行，创建时必须使用同一形式；否则会
	// 创建出指向字面反斜杠文件名的链接（Unix）或路径分隔符未转换的链接。
	link = normalizeLinkTarget(link)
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

// queueHardlink 校验硬链接并尽量立即建立链接，使后续对目标名的覆盖不会
// 改变已经建立的链接（与 GNU tar 的按序语义一致）。目标尚未出现时登记，
// 等全部条目处理完后再解析前向引用。
func (e *extractor) queueHardlink(target string, entry archiveEntry) error {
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
	link := pendingHardlink{entry: entry.clean, target: linkName, path: target}
	done, err := e.createHardlink(link)
	if err != nil {
		return err
	}
	if !done {
		e.hardlinks = append(e.hardlinks, link)
	}
	return nil
}

// resolveHardlinks 解析尚未建立的硬链接。先尝试立即建立（目标已存在），
// 失败则沿目标链找到链尾——一个已经建立的链接或实际存在的普通文件——
// 再逆序逐级建立，避免每轮全表重扫的 O(N²) 行为，并显式报告环形链。
func (e *extractor) resolveHardlinks() error {
	pending := e.hardlinks
	if len(pending) == 0 {
		return nil
	}
	byName := make(map[string]int, len(pending))
	for i, link := range pending {
		// 同名条目只把第一个作为链路节点，后出现的重复条目独立处理。
		if _, ok := byName[link.entry]; !ok {
			byName[link.entry] = i
		}
	}
	resolved := make([]bool, len(pending))
	for i := range pending {
		if resolved[i] {
			continue
		}
		if err := checkContext(e.options.Context); err != nil {
			return err
		}
		if done, err := e.createHardlink(pending[i]); err != nil {
			return err
		} else if done {
			resolved[i] = true
			continue
		}
		// 沿 pending[i].target 追踪链路，直到目标不是待建立链接（说明它
		// 是已存在的文件，或根本不存在）或发现环。
		chain := make([]int, 0, 4)
		seen := make(map[int]int, 4)
		cur := i
		for {
			if resolved[cur] {
				break
			}
			if pos, ok := seen[cur]; ok {
				return hardlinkCycleError(pending, chain[pos:])
			}
			seen[cur] = len(chain)
			chain = append(chain, cur)
			next, ok := byName[pending[cur].target]
			if !ok {
				break
			}
			cur = next
		}
		// 逆序建立：链尾的目标已经存在，逐级向前才能保证每一环的目标
		// 在建立时已经就绪。
		for k := len(chain) - 1; k >= 0; k-- {
			if err := checkContext(e.options.Context); err != nil {
				return err
			}
			idx := chain[k]
			if resolved[idx] {
				continue
			}
			done, err := e.createHardlink(pending[idx])
			if err != nil {
				return err
			}
			if !done {
				link := pending[idx]
				return fmt.Errorf("%w: hardlink %q target %q", ErrMissingHardlinkTarget, link.entry, link.target)
			}
			resolved[idx] = true
		}
	}
	return nil
}

// hardlinkCycleError 构造环形硬链接链的错误：给出环上各节点并回到起点。
func hardlinkCycleError(pending []pendingHardlink, cycle []int) error {
	path := make([]string, 0, len(cycle)+1)
	for _, idx := range cycle {
		path = append(path, pending[idx].entry)
	}
	path = append(path, pending[cycle[0]].entry)
	return fmt.Errorf("%w: hardlink cycle detected: %s", ErrMissingHardlinkTarget, strings.Join(path, " -> "))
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
	// 链接自身的路径也必须经过符号链接父目录检查：否则 s -> d 这样的
	// 目录符号链接会让链接被写到解压根之外。与普通文件条目保持一致。
	if err := ensureNoSymlinkParents(e.root, link.entry); err != nil {
		return false, err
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
