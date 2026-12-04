package archive

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// entryMeta 是校验阶段需要的条目最小信息。raw 保留归一化前的原始条目名，
// 用于区分“同名重复（按顺序覆盖）”与“不同名归一化后碰撞（必须拒绝）”。
type entryMeta struct {
	name  string
	raw   string
	isDir bool
}

// validateSingleDir 判断归档是否只有一个顶层目录，并返回该目录名。
//
// 只有一个顶层普通文件时返回 ErrSingleEntryNotDir；归档为空时返回
// ErrEmptyArchive；多个顶层条目时返回 ErrMultipleTopLevelEntries；
// 同一条目既作为文件又作为目录祖先出现时返回 ErrInconsistentArchive。
func validateSingleDir(metas []entryMeta) (string, error) {
	isDirByName := make(map[string]bool, len(metas))
	rawByName := make(map[string]string, len(metas))
	names := make([]string, 0, len(metas))
	for _, m := range metas {
		if m.name == "" {
			continue
		}
		raw := m.raw
		if raw == "" {
			raw = m.name
		}
		if prev, ok := rawByName[m.name]; ok && prev != raw {
			return "", fmt.Errorf("%w: entry %q collides with %q after normalization (%q)", ErrDestinationConflict, raw, prev, m.name)
		}
		rawByName[m.name] = raw
		if prev, ok := isDirByName[m.name]; ok && prev != m.isDir {
			return "", fmt.Errorf("%w: %q is both a file and a directory", ErrInconsistentArchive, m.name)
		}
		if _, ok := isDirByName[m.name]; !ok {
			names = append(names, m.name)
		}
		isDirByName[m.name] = m.isDir
	}

	// 同一个名字不能既是普通文件又是任何条目的父目录。这样 "a" + "a/b"
	// 这种自相矛盾的归档不会因为条目顺序不同而得到不同结论。
	sort.Strings(names)
	for _, name := range names {
		for parent := path.Dir(name); parent != "." && parent != "/"; parent = path.Dir(parent) {
			if isDir, ok := isDirByName[parent]; ok && !isDir {
				return "", fmt.Errorf("%w: %q is used as both a file and a directory", ErrInconsistentArchive, parent)
			}
		}
	}

	top := make(map[string]struct{}, 4)
	descendants := make(map[string]bool, 4)
	topIsDir := make(map[string]bool, 4)
	for _, m := range metas {
		if m.name == "" {
			continue
		}
		first, _, hasMore := strings.Cut(m.name, "/")
		if first == "" {
			return "", fmt.Errorf("%w: %q", ErrInvalidPath, m.name)
		}
		top[first] = struct{}{}
		if hasMore {
			descendants[first] = true
		}
		if m.isDir && !hasMore {
			topIsDir[first] = true
		}
	}

	if len(top) == 0 {
		return "", ErrEmptyArchive
	}
	if len(top) > 1 {
		keys := make([]string, 0, len(top))
		for key := range top {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		return "", fmt.Errorf("%w: %s", ErrMultipleTopLevelEntries, strings.Join(keys, ", "))
	}
	for name := range top {
		if descendants[name] || topIsDir[name] {
			return name, nil
		}
		return "", fmt.Errorf("%w: %q is not a directory", ErrSingleEntryNotDir, name)
	}
	return "", ErrEmptyArchive
}

// validateSingleDirFile 读取归档并校验其顶层结构。选项中的 MaxFiles、
// MaxFileSize、MaxTotalSize 与 Context 会约束校验过程，避免校验大归档时
// 无上限地消耗内存、时间或解压量。
func validateSingleDirFile(src string, read archiveFormatReader, opts ...ArchiveOption) (string, error) {
	options, err := resolveOptions(opts...)
	if err != nil {
		return "", err
	}
	if err := checkContext(options.Context); err != nil {
		return "", err
	}
	// 与解压路径共用非阻塞打开逻辑：源在检查后若被替换成 FIFO，打开
	// 不会阻塞，随后的 fstat 类型检查会拒绝它。
	f, err := openArchiveSource(src)
	if err != nil {
		return "", fmt.Errorf("archive: open archive %q: %w", src, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("archive: stat archive %q: %w", src, err)
	}
	if info.IsDir() {
		return "", fmt.Errorf("%w: archive %q is a directory", ErrInvalidPath, src)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: archive %q is not a regular file", ErrInvalidPath, src)
	}

	metas := make([]entryMeta, 0, 16)
	var total int64
	if err := read(f, info.Size(), options, func(entry archiveEntry) error {
		if err := checkContext(options.Context); err != nil {
			return err
		}
		if options.MaxFiles > 0 && len(metas) >= options.MaxFiles {
			return fmt.Errorf("%w: %d", ErrEntryCountExceeded, options.MaxFiles)
		}
		if entry.kind == kindRegular {
			if options.MaxFileSize > 0 && entry.size > options.MaxFileSize {
				return fmt.Errorf("%w: %q", ErrFileSizeExceeded, entry.clean)
			}
			if options.MaxTotalSize > 0 && total+entry.size > options.MaxTotalSize {
				return fmt.Errorf("%w: %d", ErrTotalSizeExceeded, options.MaxTotalSize)
			}
			total += entry.size
		}
		metas = append(metas, entryMeta{name: entry.clean, raw: entry.rawName, isDir: entry.kind == kindDir})
		return nil
	}); err != nil {
		return "", err
	}
	return validateSingleDir(metas)
}
