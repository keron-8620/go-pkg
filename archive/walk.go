package archive

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// entryKind 是压缩与解压共用的条目类型。
type entryKind int

const (
	kindRegular entryKind = iota
	kindDir
	kindSymlink
	kindHardlink
)

// sourceEntry 描述待写入归档的一个源文件系统条目。
type sourceEntry struct {
	abs  string // 源文件系统路径
	name string // 归档内名称（"top/..."）
	info os.FileInfo
	kind entryKind
	link string // 符号链接目标
}

// entryFilter 实现 ExcludePatterns / IncludeOnly / AllowedExtensions。
type entryFilter struct {
	exclude []string
	include []string
	exts    []string
}

func newEntryFilter(o ArchiveOptions) *entryFilter {
	return &entryFilter{
		exclude: o.ExcludePatterns,
		include: o.IncludeOnly,
		exts:    o.AllowedExtensions,
	}
}

func (f *entryFilter) excluded(name string) bool {
	return matchAny(f.exclude, name)
}

func (f *entryFilter) included(name string) bool {
	return len(f.include) == 0 || matchAny(f.include, name)
}

// extensionAllowed 只对常规文件生效；exts 已在选项校验时归一化为小写后缀。
func (f *entryFilter) extensionAllowed(name string) bool {
	if len(f.exts) == 0 {
		return true
	}
	lower := strings.ToLower(name)
	for _, ext := range f.exts {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

// skipPath 判断解压时是否跳过该条目。解压是线性遍历，因此还需要检查祖先
// 目录是否已被排除。
func (f *entryFilter) skipPath(name string, isDir bool) bool {
	if f.excluded(name) {
		return true
	}
	for parent := path.Dir(name); parent != "." && parent != "/"; parent = path.Dir(parent) {
		if f.excluded(parent) {
			return true
		}
	}
	return !isDir && !f.included(name)
}

func matchAny(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if matchPattern(pattern, name) {
			return true
		}
	}
	return false
}

// matchPattern 让不含 "/" 的模式匹配基本名，含 "/" 的模式匹配完整归档路径。
func matchPattern(pattern, name string) bool {
	target := name
	if !strings.Contains(pattern, "/") {
		target = path.Base(name)
	}
	matched, err := path.Match(pattern, target)
	return err == nil && matched
}

// walkSource 遍历 src，把每个需要写入归档的条目交给 emit。
//
// skip 中的绝对路径会被忽略（用于排除位于源目录内部的归档目标与临时文件）。
// 除了比较词法路径，还会按文件身份（os.SameFile）排除同一文件的不同别名，
// 避免 src/dst 经符号链接或 bind mount 指向同一目录时把归档自身写进归档。
func walkSource(src string, o ArchiveOptions, skip []string, emit func(sourceEntry) error) error {
	root, base, err := resolveSource(src)
	if err != nil {
		return err
	}
	w := &sourceWalker{
		options: o,
		root:    root,
		base:    base,
		filter:  newEntryFilter(o),
		skip:    make(map[string]struct{}, len(skip)),
		emit:    emit,
	}
	for _, p := range skip {
		if p == "" {
			continue
		}
		abs, absErr := filepath.Abs(p)
		if absErr != nil {
			return fmt.Errorf("archive: resolve skipped path %q: %w", p, absErr)
		}
		clean := filepath.Clean(abs)
		w.skip[clean] = struct{}{}
		if info, statErr := os.Lstat(clean); statErr == nil {
			w.skipInfos = append(w.skipInfos, info)
		}
	}

	info, err := os.Lstat(root)
	if err != nil {
		return fmt.Errorf("archive: stat source %q: %w", src, err)
	}
	if !info.IsDir() {
		return w.emitSingle(info)
	}
	return filepath.WalkDir(root, w.visit)
}

// resolveSource 解析源路径：顶层符号链接会被跟随（保证 "link-to-dir" 能
// 按目录内容打包），返回值是绝对路径与归档顶层名称。
func resolveSource(src string) (root, base string, err error) {
	if strings.TrimSpace(src) == "" {
		return "", "", fmt.Errorf("%w: empty source path", ErrInvalidPath)
	}
	if strings.IndexByte(src, 0) >= 0 {
		return "", "", fmt.Errorf("%w: source path contains NUL", ErrInvalidPath)
	}
	info, err := os.Lstat(src)
	if err != nil {
		return "", "", fmt.Errorf("archive: stat source %q: %w", src, err)
	}
	resolved := src
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, err = filepath.EvalSymlinks(src)
		if err != nil {
			return "", "", fmt.Errorf("archive: resolve source symlink %q: %w", src, err)
		}
	}
	abs, err := filepath.Abs(resolved)
	if err != nil {
		return "", "", fmt.Errorf("archive: resolve source path %q: %w", src, err)
	}
	base = filepath.Base(filepath.Clean(src))
	if base == "." {
		// 允许 Zip(".", ...) 之类的当前目录写法：归档顶层名取解析后的
		// 目录名，避免条目名变成 "." 或空串。
		base = filepath.Base(abs)
	}
	if base == "" || base == "." || base == string(filepath.Separator) || base == ".." {
		return "", "", fmt.Errorf("%w: cannot derive an archive entry name from %q", ErrInvalidPath, src)
	}
	return abs, base, nil
}

type sourceWalker struct {
	options   ArchiveOptions
	root      string
	base      string
	filter    *entryFilter
	skip      map[string]struct{}
	skipInfos []os.FileInfo
	emit      func(sourceEntry) error
	count     int
	total     int64
}

// isSkipped 报告 cleanPath 是否就是需要排除的目标/临时文件/补建目录；
// 该检查只比较词法路径，不触碰文件系统。
func (w *sourceWalker) isSkipped(cleanPath string) bool {
	_, ok := w.skip[cleanPath]
	return ok
}

// sameFileSkip 按文件身份排除归档自身：目标文件、临时文件或补建目录可能
// 通过符号链接、硬链接、bind mount 或大小写/Unicode 归一化后的路径出现，
// 其词法路径与目录项名称都可能不同，因此只比较 inode，不再依赖 basename。
func (w *sourceWalker) sameFileSkip(info os.FileInfo) bool {
	for _, skipInfo := range w.skipInfos {
		if os.SameFile(skipInfo, info) {
			return true
		}
	}
	return false
}

func (w *sourceWalker) visit(p string, d fs.DirEntry, walkErr error) error {
	if walkErr != nil {
		return fmt.Errorf("archive: walk %q: %w", p, walkErr)
	}
	if err := checkContext(w.options.Context); err != nil {
		return err
	}
	cleanPath := filepath.Clean(p)
	if w.isSkipped(cleanPath) {
		if d.IsDir() {
			return filepath.SkipDir
		}
		return nil
	}
	info, err := d.Info()
	if err != nil {
		return fmt.Errorf("archive: stat %q: %w", p, err)
	}
	if w.sameFileSkip(info) {
		if info.IsDir() {
			return filepath.SkipDir
		}
		return nil
	}

	rel, err := filepath.Rel(w.root, cleanPath)
	if err != nil {
		return fmt.Errorf("archive: resolve path %q: %w", p, err)
	}
	rel = filepath.ToSlash(rel)
	name := w.base
	if rel != "." {
		name = w.base + "/" + rel
	}
	kind, link, skip, err := classifySource(info, cleanPath, w.options.Symlinks)
	if err != nil {
		return err
	}
	if skip {
		return nil
	}
	if kind == kindSymlink && w.options.RejectEscapingSymlinks {
		if err := validateSymlinkTarget(name, link); err != nil {
			return fmt.Errorf("archive: symlink %q: %w", name, err)
		}
	}

	if w.filter.excluded(name) {
		if kind == kindDir {
			return filepath.SkipDir
		}
		return nil
	}
	if kind == kindDir {
		// IncludeOnly 模式下目录仍要遍历，以生成匹配文件的父目录；
		// 不匹配的目录条目不写入归档。
		if len(w.filter.include) > 0 && !w.filter.included(name) {
			return nil
		}
	} else if !w.filter.included(name) {
		return nil
	}
	if kind == kindRegular && !w.filter.extensionAllowed(name) {
		return nil
	}

	return w.append(sourceEntry{abs: cleanPath, name: name, info: info, kind: kind, link: link})
}

func (w *sourceWalker) emitSingle(info os.FileInfo) error {
	kind, link, skip, err := classifySource(info, w.root, w.options.Symlinks)
	if err != nil {
		return err
	}
	if skip {
		return nil
	}
	if kind == kindSymlink && w.options.RejectEscapingSymlinks {
		if err := validateSymlinkTarget(w.base, link); err != nil {
			return fmt.Errorf("archive: symlink %q: %w", w.base, err)
		}
	}
	if kind == kindDir {
		return fmt.Errorf("%w: %q is not a regular file", ErrInvalidPath, w.root)
	}
	if w.filter.excluded(w.base) {
		return nil
	}
	if !w.filter.included(w.base) {
		return nil
	}
	if kind == kindRegular && !w.filter.extensionAllowed(w.base) {
		return nil
	}
	return w.append(sourceEntry{abs: w.root, name: w.base, info: info, kind: kind, link: link})
}

func (w *sourceWalker) append(entry sourceEntry) error {
	if !w.options.AllowBackslashNames && strings.ContainsRune(entry.name, '\\') {
		// zip 条目名是纯字符串，解压端会统一把反斜杠转成分隔符，落盘后
		// 名字会改变；tar 端虽然按字面量还原，两格式行为不一致。直接拒绝，
		// 保证压缩产物在任何平台解压都保持同一棵树。
		return fmt.Errorf("%w: entry name %q contains a backslash; refusing to create an archive that would not round-trip", ErrInvalidPath, entry.name)
	}
	w.count++
	if w.options.MaxFiles > 0 && w.count > w.options.MaxFiles {
		return fmt.Errorf("%w: %d", ErrEntryCountExceeded, w.options.MaxFiles)
	}
	if entry.kind == kindRegular && w.options.MaxFileSize > 0 && entry.info.Size() > w.options.MaxFileSize {
		return fmt.Errorf("%w: %s size %d > limit %d", ErrFileSizeExceeded, entry.abs, entry.info.Size(), w.options.MaxFileSize)
	}
	if entry.kind == kindRegular && w.options.MaxTotalSize > 0 && w.total+entry.info.Size() > w.options.MaxTotalSize {
		return fmt.Errorf("%w: %d", ErrTotalSizeExceeded, w.options.MaxTotalSize)
	}
	if entry.kind == kindRegular {
		w.total += entry.info.Size()
	}
	return w.emit(entry)
}

// classifySource 把 os.FileInfo 映射为条目类型；符号链接按策略跳过或报错。
func classifySource(info os.FileInfo, p string, handling SymlinkHandling) (kind entryKind, link string, skip bool, err error) {
	switch {
	case info.IsDir():
		return kindDir, "", false, nil
	case info.Mode().IsRegular():
		return kindRegular, "", false, nil
	case info.Mode()&os.ModeSymlink != 0:
		switch handling {
		case SymlinkSkip:
			return 0, "", true, nil
		case SymlinkError:
			return 0, "", false, fmt.Errorf("%w: %s", ErrSymlinkNotAllowed, p)
		case SymlinkPreserve:
			target, readErr := os.Readlink(p)
			if readErr != nil {
				return 0, "", false, fmt.Errorf("archive: read symlink %q: %w", p, readErr)
			}
			return kindSymlink, target, false, nil
		}
		return 0, "", false, fmt.Errorf("%w: unsupported symlink policy %d", ErrInvalidOption, int(handling))
	default:
		return 0, "", false, fmt.Errorf("%w: %s (%s)", ErrUnsupportedEntryType, p, info.Mode().Type())
	}
}
