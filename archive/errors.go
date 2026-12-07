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

	// ErrTotalSizeExceeded 表示被读取（解压）或写入（压缩）的常规条目
	// 总字节数超过 MaxTotalSize。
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

	// ErrDestinationConflict 表示解压目标中已存在与归档条目类型冲突的文件，
	// 或提交期间目标被另一个进程的并发解压替换（此时备份会保留）。
	ErrDestinationConflict = errors.New("archive: destination conflict")

	// ErrUnsupportedFormat 表示 NewArchiver 收到未知格式。
	ErrUnsupportedFormat = errors.New("archive: unsupported format")

	// ErrSizeMismatch 表示写的字节数与归档声明的大小不一致。
	ErrSizeMismatch = errors.New("archive: entry size does not match declared size")

	// ErrInconsistentArchive 表示归档内部结构自相矛盾，例如同一个名字
	// 既作为普通文件又作为目录的祖先出现。
	ErrInconsistentArchive = errors.New("archive: inconsistent entry structure")

	// ErrTrailingData 表示 tar.gz 在 tar 结束标记之后出现非零字节，或填充
	// 超过 1 MiB 允许量；zip 中 EOCD 之后的多余数据也用它表示。
	ErrTrailingData = errors.New("archive: unexpected trailing data")

	// ErrMissingHardlinkTarget 表示硬链接的目标最终没有被解压出来，或者
	// 硬链接形成环（自链或环形链）。
	ErrMissingHardlinkTarget = errors.New("archive: hardlink target was not extracted")

	// ErrBackupLeftover 表示新归档已经提交成功，但旧归档的备份副本未能删除。
	// 归档本身可用，旧数据可能残留在错误信息给出的备份路径中。
	ErrBackupLeftover = errors.New("archive: archive committed but its backup was not removed")

	// ErrStagingCleanupUnsupported 表示当前平台没有 flock，或文件系统不提供
	// 锁能力，CleanupStaging 无法判断暂存目录是否正被使用，因此拒绝删除；
	// 确认没有并发操作时可改用 CleanupStagingUnsafe。
	ErrStagingCleanupUnsupported = errors.New("archive: staging cleanup requires flock support")
)
