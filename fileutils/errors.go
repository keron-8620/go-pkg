//go:build unix

package fileutils

import "errors"

// 本文件集中定义包级哨兵错误。调用方可通过 errors.Is 对失败原因做程序化
// 分类，不必解析英文错误文案。返回值仍会用 %w 包装具体原因（例如底层
// *os.PathError），因此 errors.Is(err, os.ErrNotExist) 等标准判断继续有效。
var (
	// ErrPathExist 表示目标路径已存在（且调用不允许覆盖）。
	ErrPathExist = errors.New("path already exists")

	// ErrDestinationInsideSource 表示目标路径位于源路径内部，继续操作会造成
	// 无限递归；Move 在目标符号链接解析后与源指向同一文件时也返回该错误，
	// 因为此时目标只是源的别名，跨文件系统移动会删除源并留下悬空链接。
	ErrDestinationInsideSource = errors.New("destination is inside the source")

	// ErrIsDirectory 表示路径是目录，但操作要求文件或目录的另一种形态。
	ErrIsDirectory = errors.New("path is a directory")

	// ErrNotRegular 表示路径不是普通文件（设备、FIFO、socket 等）。
	ErrNotRegular = errors.New("path is not a regular file")

	// ErrSymlink 表示路径是符号链接，但该操作要求真实文件/目录。
	ErrSymlink = errors.New("path is a symbolic link")

	// ErrTypeConflict 表示源与目标同名条目的类型不同（目录 vs 非目录）。
	ErrTypeConflict = errors.New("conflicting entry types")

	// ErrDirectoryNotEmpty 表示目录非空，无法按空目录删除。
	ErrDirectoryNotEmpty = errors.New("directory is not empty")

	// ErrProtectedPath 表示 SafeRemoveAll 因路径属于受保护的系统目录、调用
	// 方追加的保护路径、当前工作目录或其父目录、包含挂载点，或 Linux 上无法
	// 读取挂载表（fail-closed）而拒绝删除。这是“防误删”判定，不是抵御并发
	// 符号链接替换的安全保证。
	ErrProtectedPath = errors.New("path is protected from removal")

	// ErrPartialMove 表示跨文件系统移动已经写入了目标，但删除源失败；此时
	// 源与目标同时存在，调用方需要自行决定是否重试或清理。
	ErrPartialMove = errors.New("move partially completed: destination written but source not removed")
)

// joinedError 同时携带多个底层错误，但保持单行 Error() 文案。
//
// 与 errors.Join 不同，它不会在消息中插入换行，便于日志与命令行输出；
// Unwrap() []error 保证 errors.Is/As 能匹配任意一个底层错误（例如
// ErrTypeConflict 与 ErrPathExist 同时成立）。
type joinedError struct {
	message string
	errs    []error
}

func (e *joinedError) Error() string { return e.message }

func (e *joinedError) Unwrap() []error { return e.errs }

// newJoinedError 构造单行的多错误包装；nil 错误会被忽略。
func newJoinedError(message string, errs ...error) error {
	kept := make([]error, 0, len(errs))
	for _, err := range errs {
		if err != nil {
			kept = append(kept, err)
		}
	}
	return &joinedError{message: message, errs: kept}
}
