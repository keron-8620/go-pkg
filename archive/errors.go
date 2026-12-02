package archive

import "errors"

// 归档操作返回的哨兵错误。调用方可用 errors.Is 判断具体原因。
var (
	// ErrInvalidOption 表示选项取值非法（例如负数上限或空权限位）。
	ErrInvalidOption = errors.New("archive: invalid option")

	// ErrInvalidPath 表示归档条目名或目标路径非法。
	ErrInvalidPath = errors.New("archive: invalid path")

	// ErrFileSizeExceeded 表示单个文件超过 MaxFileSize。
	ErrFileSizeExceeded = errors.New("archive: file size exceeds limit")

	// ErrEntryCountExceeded 表示归档条目数超过 MaxFiles。
	ErrEntryCountExceeded = errors.New("archive: entry count exceeds limit")

	// ErrFileCountExceeded 是 ErrEntryCountExceeded 的别名，保留以兼容旧代码。
	//
	// Deprecated: 使用 ErrEntryCountExceeded。MaxFiles 统计的是全部条目，
	// 而不仅是常规文件。
	ErrFileCountExceeded = ErrEntryCountExceeded

	// ErrTotalSizeExceeded 表示解压写出的总字节数超过 MaxTotalSize。
	ErrTotalSizeExceeded = errors.New("archive: total size exceeds limit")

	// ErrPathDepthExceeded 表示条目路径层级超过 MaxExtractPathDepth。
	ErrPathDepthExceeded = errors.New("archive: path depth exceeds limit")

	// ErrEmptyArchive 表示归档中没有任何条目。
	ErrEmptyArchive = errors.New("archive: archive is empty")

	// ErrMultipleTopLevelEntries 表示归档包含多个顶层条目。
	ErrMultipleTopLevelEntries = errors.New("archive: archive contains multiple top-level entries")

	// ErrSingleEntryNotDir 表示归档只有一个顶层条目，但它不是目录。
	ErrSingleEntryNotDir = errors.New("archive: single top-level entry is not a directory")

	// ErrUnsupportedEntryType 表示归档包含无法安全处理的条目类型
	// （FIFO、设备文件、稀疏文件等）。
	ErrUnsupportedEntryType = errors.New("archive: unsupported entry type")

	// ErrSymlinkNotAllowed 表示当前策略禁止符号链接，或目标位置已被符号链接占用。
	ErrSymlinkNotAllowed = errors.New("archive: symlink not allowed")

	// ErrSymlinkEscapesRoot 表示符号链接目标会逃逸出解压根目录。
	ErrSymlinkEscapesRoot = errors.New("archive: symlink target escapes the destination root")

	// ErrUnsafeDestination 表示解压目标本身是符号链接等不安全路径。
	ErrUnsafeDestination = errors.New("archive: unsafe destination")

	// ErrDestinationConflict 表示解压目标中已存在与归档条目类型冲突的文件。
	ErrDestinationConflict = errors.New("archive: destination conflict")

	// ErrUnsupportedFormat 表示 NewArchiver 收到未知格式。
	ErrUnsupportedFormat = errors.New("archive: unsupported format")

	// ErrSizeMismatch 表示写的字节数与归档声明的大小不一致。
	ErrSizeMismatch = errors.New("archive: entry size does not match declared size")

	// ErrInconsistentArchive 表示归档内部结构自相矛盾，例如同一个名字
	// 既作为普通文件又作为目录的祖先出现。
	ErrInconsistentArchive = errors.New("archive: inconsistent entry structure")

	// ErrTrailingData 表示 tar.gz 在 tar 结束标记之后仍有超过允许量的数据。
	ErrTrailingData = errors.New("archive: unexpected trailing data")

	// ErrMissingHardlinkTarget 表示硬链接的目标最终没有被解压出来。
	ErrMissingHardlinkTarget = errors.New("archive: hardlink target was not extracted")
)
