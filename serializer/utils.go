package serializer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
)

// validatePath 校验文件路径。
//
// 本包不提供沙箱或根目录限制：路径完全由调用方提供，允许相对路径和绝对
// 路径。调用方若将不可信输入拼进路径，必须自行校验。这里仅拒绝空路径、
// 纯空白路径和包含 NUL 字节的路径。
func validatePath(filePath string) error {
	if strings.TrimSpace(filePath) == "" {
		return newDetailError("file path must not be empty", ErrInvalidPath)
	}
	if strings.IndexByte(filePath, 0) >= 0 {
		return newDetailError("file path must not contain NUL bytes", ErrInvalidPath)
	}

	return nil
}

// validateReceiver 校验反序列化目标必须是非空指针。
//
// 除 nil 接口外，还会拒绝“类型化 nil 指针”和非指针值，避免把错误延迟到
// 具体的编解码器才暴露。
func validateReceiver(v any) error {
	if v == nil {
		return newDetailError("unmarshal target must not be nil", ErrInvalidReceiver)
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return newDetailError(fmt.Sprintf("unmarshal target must be a non-nil pointer, got %T", v), ErrInvalidReceiver)
	}

	return nil
}

// detailError 提供更具体的错误描述，同时保留 errors.Is 可识别的哨兵。
//
// 直接使用 fmt.Errorf("细节: %w", sentinel) 会让错误文本重复哨兵描述
// （例如 “file path must not be empty: invalid file path”）；这里让
// Error() 只返回细节，Unwrap() 单独暴露哨兵。
type detailError struct {
	message string
	err     error
}

func (e *detailError) Error() string { return e.message }

func (e *detailError) Unwrap() error { return e.err }

func newDetailError(message string, err error) error {
	return &detailError{message: message, err: err}
}

// checkContext 检查上下文是否已结束，并区分取消与超时。
func checkContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}

	err := ctx.Err()
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("operation timed out: %w", err)
	}

	return fmt.Errorf("operation canceled: %w", err)
}

// contextReader 在每次读取前检查上下文，使大文件读取可以被取消/超时中断。
type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}

	return r.reader.Read(p)
}

// readFile 读取文件内容，并在打开文件前后校验目标类型，
// 避免把 FIFO 或设备文件当成普通文件读取。
//
// 打开使用平台相关的 openReadFile：Unix 下带 O_NONBLOCK，即使路径在 Stat
// 与 Open 之间被替换为 FIFO 也不会阻塞。
// 返回值中的 size 是已获知的文件/数据大小：成功时为实际读取字节数；失败时
// 尽可能返回 Stat 大小或已读取的字节数，使调用方在错误路径也能记录 I/O 规模。
func readFile(ctx context.Context, filePath string, options SerializerOptions) ([]byte, int64, error) {
	info, err := os.Stat(filePath) // os.Stat 跟随符号链接，且不会因 FIFO 阻塞
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, 0, fmt.Errorf("file does not exist, path=%s: %w", filePath, err)
		}

		return nil, 0, fmt.Errorf("stat file, path=%s: %w", filePath, err)
	}
	knownSize := info.Size()
	if info.IsDir() {
		return nil, 0, fmt.Errorf("path is a directory, path=%s: %w", filePath, ErrNonRegularFile)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("path=%s, mode=%s: %w",
			filePath, info.Mode(), ErrNonRegularFile)
	}

	file, err := openReadFile(filePath) // #nosec G304 -- 路径由调用方提供，见 validatePath 说明
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, knownSize, fmt.Errorf("file does not exist, path=%s: %w", filePath, err)
		}

		return nil, knownSize, fmt.Errorf("open file, path=%s: %w", filePath, err)
	}
	defer func() { _ = file.Close() }()

	info, err = file.Stat()
	if err != nil {
		return nil, knownSize, fmt.Errorf("stat file, path=%s: %w", filePath, err)
	}
	if info.IsDir() {
		return nil, 0, fmt.Errorf("path is a directory, path=%s: %w", filePath, ErrNonRegularFile)
	}
	if !info.Mode().IsRegular() {
		return nil, 0, fmt.Errorf("path=%s, mode=%s: %w",
			filePath, info.Mode(), ErrNonRegularFile)
	}
	knownSize = info.Size()
	if options.MaxFileSize > 0 && knownSize > options.MaxFileSize {
		return nil, knownSize, fileSizeError(filePath, options.MaxFileSize, knownSize)
	}

	var reader io.Reader = file
	if options.MaxFileSize > 0 {
		limit := options.MaxFileSize
		if limit < math.MaxInt64 {
			limit++
		}
		reader = io.LimitReader(file, limit)
	}
	reader = contextReader{ctx: ctx, reader: reader}

	data, err := io.ReadAll(reader)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, int64(len(data)), fmt.Errorf("read file canceled, path=%s: %w", filePath, ctxErr)
		}

		return nil, int64(len(data)), fmt.Errorf("read file, path=%s: %w", filePath, err)
	}
	if options.MaxFileSize > 0 && int64(len(data)) > options.MaxFileSize {
		actual := int64(len(data))
		// Stat 之后文件可能被并发追加。LimitReader 只读到 max+1 字节，
		// 这里再用仍打开的 fd 取一次大小，尽量报告真实值而不是下界。
		if latest, statErr := file.Stat(); statErr == nil && latest.Size() > actual {
			actual = latest.Size()
		}

		return nil, actual, fileSizeError(filePath, options.MaxFileSize, actual)
	}

	return data, int64(len(data)), nil
}

// fileSizeError 构造统一的大小超限错误。
//
// 哨兵本身已包含“文件大小超过限制”的语义，这里只补充路径与数值，避免错误
// 文本重复同一描述。
func fileSizeError(filePath string, maxSize, actual int64) error {
	return fmt.Errorf("path=%s, limit=%d, actual=%d: %w",
		filePath, maxSize, actual, ErrFileTooLarge)
}

// resolveWriteTarget 解析写入目标。
//
// 如果 filePath 本身是符号链接，则解析到最终目标并在目标上写入，保持与
// 非原子写入（os.OpenFile 跟随符号链接）一致的行为。悬空符号链接会返回
// 错误，而不是在链接所在目录新建文件。
func resolveWriteTarget(filePath string) (string, error) {
	info, err := os.Lstat(filePath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return filePath, nil
		}

		return "", fmt.Errorf("lstat write target, path=%s: %w", filePath, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return filePath, nil
	}

	resolved, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		return "", fmt.Errorf("resolve symlink, path=%s: %w", filePath, err)
	}

	return resolved, nil
}

// validateWriteTarget 检查写入目标并返回是否需要创建新文件。
//
// 目标已存在且不是普通文件时返回 ErrNonRegularFile；目标不存在、但路径以
// 路径分隔符结尾时返回 ErrInvalidPath，避免把目录路径当成文件、先创建父
// 目录再失败。其他 Stat 错误交给后续 open/rename 报告，以保留原始错误链。
func validateWriteTarget(target string) (bool, error) {
	info, err := os.Stat(target)
	switch {
	case err == nil:
		if !info.Mode().IsRegular() {
			return false, fmt.Errorf("target is not a regular file, path=%s, mode=%s: %w",
				target, info.Mode(), ErrNonRegularFile)
		}

		return false, nil
	case errors.Is(err, fs.ErrNotExist):
		if hasTrailingSeparator(target) {
			return false, fmt.Errorf("target path ends with a separator, path=%s: %w",
				target, ErrInvalidPath)
		}

		return true, nil
	default:
		return false, nil
	}
}

// hasTrailingSeparator 判断路径是否以当前平台的路径分隔符结尾。
func hasTrailingSeparator(path string) bool {
	return path != "" && os.IsPathSeparator(path[len(path)-1])
}

// writeFileDirect 非原子写入：先打开（不截断）、复查 context，再写入并
// 截断到实际长度。
//
// 数据在调用前已完整序列化到内存，因此编码失败不会破坏目标文件。首块写入
// 之前取消不会改动原文件；目标原本不存在时会尽力删除本次创建的空文件。
// 开始写入后取消或失败时，会尽量截断到实际写入长度，避免旧尾部残留；若
// 截断本身失败，仍可能留下新旧混合内容。需要完整性保证时请使用
// WithAtomic(true)。
func writeFileDirect(ctx context.Context, target string, data []byte, options SerializerOptions) (int64, error) {
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	// 在创建父目录之前先检查目标。否则像 "dir/sub/" 这样以分隔符结尾的
	// 路径会先建出 dir/sub/，再因为目标不是普通文件而失败，留下空目录。
	// 拒绝目录、FIFO 和设备文件，避免 open 在 FIFO 上阻塞或无意中写入设备。
	// 只有明确不存在时才允许创建；已存在（或状态未知）时打开不带 O_CREATE，
	// 避免在判断后被删除的路径上意外创建新文件。
	create, err := validateWriteTarget(target)
	if err != nil {
		return 0, err
	}
	if create {
		// 目标确实不存在时才归一化路径：避免 "nonexistent/../file" 这类
		// 词法路径让 os.MkdirAll 在创建后仍不存在的目录上多建目录。符号链接
		// 参与时 filepath.Clean 会改变内核的解析结果，cleanCreateTarget 会
		// 保留原路径。
		target = cleanCreateTarget(target)
	}
	createdByUs := create

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, options.DirMode); err != nil {
		return 0, fmt.Errorf("create parent directory, dir=%s: %w", dir, err)
	}
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	// 打开时不截断：先复查 context、确认仍是普通文件，写入成功后再截断。
	// 新建文件使用 O_EXCL；若目标在 Stat 与 Open 之间被并发创建，则退化为
	// 普通打开，且不把文件视为本次调用创建。
	// Unix 下带 O_NONBLOCK，避免 Stat 与 Open 之间被替换成 FIFO 时阻塞。
	file, err := openWriteFile(target, options.FileMode, create, create)
	if err != nil && create && errors.Is(err, fs.ErrExist) {
		createdByUs = false
		file, err = openWriteFile(target, options.FileMode, false, false)
	}
	if err != nil {
		return 0, fmt.Errorf("open file, path=%s: %w", target, err)
	}

	// 记录本次创建文件的身份；清理时用 os.SameFile 确认路径仍指向同一
	// inode，避免误删并发替换上来的文件。
	var createdInfo os.FileInfo
	if createdByUs {
		if statInfo, statErr := file.Stat(); statErr == nil {
			createdInfo = statInfo
		}
	}

	// 仅删除仍为空的、本次调用创建的文件，避免误删并发写入或替换的文件。
	cleanupCreated := func() {
		if !createdByUs || createdInfo == nil {
			return
		}
		if info, statErr := os.Stat(target); statErr == nil &&
			os.SameFile(info, createdInfo) && info.Mode().IsRegular() && info.Size() == 0 {
			_ = os.Remove(target)
		}
	}

	if err := checkContext(ctx); err != nil {
		_ = file.Close()
		cleanupCreated()

		return 0, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()
		cleanupCreated()

		return 0, fmt.Errorf("stat file, path=%s: %w", target, err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()
		cleanupCreated()

		return 0, fmt.Errorf("target is not a regular file, path=%s, mode=%s: %w",
			target, info.Mode(), ErrNonRegularFile)
	}

	written, writeErr := writeAll(ctx, file, data)
	if writeErr != nil {
		// 已经写入一部分时，截断到实际写入长度，避免旧文件的尾部残留
		// 与新前缀混合。截断失败时只能报告混合风险。
		if written > 0 {
			if truncErr := file.Truncate(written); truncErr != nil {
				_ = file.Close()

				return written, fmt.Errorf("write file, path=%s: %w (truncate rollback failed: %v)",
					target, writeErr, truncErr)
			}
		}
		_ = file.Close()
		if written == 0 {
			cleanupCreated()
		}

		return written, fmt.Errorf("write file, path=%s: %w", target, writeErr)
	}
	if err := file.Truncate(written); err != nil {
		_ = file.Close()
		if written == 0 {
			cleanupCreated()
		}

		return written, fmt.Errorf("truncate file, path=%s: %w", target, err)
	}
	// 截断完成后复查，避免 deadline 在写入/截断期间到期仍返回成功。
	if err := checkContext(ctx); err != nil {
		_ = file.Close()

		return written, err
	}
	if err := file.Close(); err != nil {
		return written, fmt.Errorf("close file, path=%s: %w", target, err)
	}

	return written, nil
}

// cleanCreateTarget 归一化待创建的目标路径，同时不改变内核的解析结果。
//
// filepath.Clean 是纯词法操作：被 ".." 抵消的组件若实际是符号链接，清理后
// 会指向与内核不同的位置。例如 dir/sub/link 指向 dir/other 时，
// dir/sub/link/../out.json 按内核解析为 dir/out.json，Clean 却得到
// dir/sub/out.json。检测到这种组合时保留原路径，让内核决定写入位置；只有
// 纯词法路径才做 Clean，以避免为 "nonexistent/../file" 创建多余目录。
func cleanCreateTarget(target string) string {
	if dotDotCrossesSymlink(target) {
		return target
	}

	return filepath.Clean(target)
}

// dotDotCrossesSymlink 判断路径中是否有被 ".." 抵消、却经由符号链接解析的
// 组件。遍历到 ".." 时解析当前前缀：若解析结果与词法绝对路径不一致，说明
// 前缀中含符号链接，不能安全地做词法归一化。
func dotDotCrossesSymlink(path string) bool {
	sep := string(filepath.Separator)
	// Windows 的 Clean 同时接受 '/'；保守起见，含 '/' 时按跨链接处理。
	if sep != "/" && strings.Contains(path, "/") {
		return true
	}

	volume := filepath.VolumeName(path)
	if volume != "" && !filepath.IsAbs(path) {
		// Windows 的盘符相对路径（如 "C:dir"）语义特殊，不做词法归一化。
		return true
	}

	base := ""
	rest := path
	if volume != "" {
		base = volume + sep
		rest = strings.TrimPrefix(path, base)
	}
	if filepath.IsAbs(path) {
		if volume == "" {
			base = sep
		}
		rest = strings.TrimPrefix(rest, sep)
	}

	cur := base
	for _, part := range strings.Split(rest, sep) {
		switch part {
		case "", ".":
			continue
		case "..":
			if cur == base {
				// ".." 已越过根目录（或相对路径起点），交给内核与 Clean 处理。
				continue
			}
			abs, err := filepath.Abs(cur)
			if err != nil {
				return true
			}
			if resolved, err := filepath.EvalSymlinks(abs); err == nil &&
				filepath.Clean(resolved) != abs {
				return true
			}
			cur = filepath.Dir(cur)
		default:
			cur = filepath.Join(cur, part)
		}
	}

	return false
}

// writeFileAtomic 原子写入：同目录唯一临时文件 -> fsync -> rename。
//
// 注意：fileutils 的 WriteReaderToFile/CopyFile 使用同样的临时文件 + Chmod +
// Sync + Rename 模式（fileutils/reader.go 与 fileutils/copy.go）。两者互为
// 独立模块，serializer 不能反向依赖 fileutils，因此实现是重复的；修改其中
// 一处时请同步检查另一处，并分别运行各自的测试。
//
// 在 Unix 上覆盖已有文件时保留其普通权限位（os.ModePerm）；新文件使用
// options.FileMode。覆盖已有文件时 setuid/setgid/sticky 不会保留：rename 生成
// 的是新 inode，内容已完全替换，让特权位静默延续到新内容上没有合理语义
// （fileutils 的 CopyFile 同样只保留普通权限位）。rename 成功后同步父目录；
// 文件系统不支持目录 fsync（EINVAL）时视为成功，其余同步错误仍返回，但此时
// rename 已提交、目标内容已是新数据，因此返回实际写入字节数而不是 0
// （Windows 上目录同步为 no-op）。
func writeFileAtomic(ctx context.Context, target string, data []byte, options SerializerOptions) (int64, error) {
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	mode := options.FileMode
	info, statErr := os.Stat(target)
	switch {
	case statErr == nil:
		if info.IsDir() {
			return 0, fmt.Errorf("target path is a directory, path=%s: %w", target, ErrNonRegularFile)
		}
		if !info.Mode().IsRegular() {
			return 0, fmt.Errorf("target is not a regular file, path=%s, mode=%s: %w",
				target, info.Mode(), ErrNonRegularFile)
		}
		mode = info.Mode() & os.ModePerm
	case errors.Is(statErr, fs.ErrNotExist):
		if hasTrailingSeparator(target) {
			return 0, fmt.Errorf("target path ends with a separator, path=%s: %w",
				target, ErrInvalidPath)
		}
		// 与直接写入一致：目标不存在时才归一化路径，避免 MkdirAll 创建
		// "nonexistent" 这类词法上多余、清理后已不存在的目录；含符号链接时
		// 保留原路径，交给内核解析。
		target = cleanCreateTarget(target)
	default:
		return 0, fmt.Errorf("stat write target, path=%s: %w", target, statErr)
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, options.DirMode); err != nil {
		return 0, fmt.Errorf("create parent directory, dir=%s: %w", dir, err)
	}
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	tmpPath, err := writeTempFile(ctx, dir, filepath.Base(target), data, mode)
	if err != nil {
		return 0, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := checkContext(ctx); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return 0, fmt.Errorf("atomic rename, temp=%s, path=%s: %w", tmpPath, target, err)
	}
	committed = true

	if err := syncDir(dir); err != nil {
		// rename 已提交，目标内容已是新数据；错误只表示目录项尚未确认落盘。
		// 返回 len(data) 让调用方知道文件可能已经更新，避免把部分成功当失败。
		return int64(len(data)), fmt.Errorf("sync directory after rename, dir=%s: %w", dir, err)
	}

	return int64(len(data)), nil
}

// writeTempFile 在 dir 下创建唯一临时文件，写入数据、同步并关闭。
//
// 任何失败路径都会删除临时文件；调用方负责在 rename 失败时清理。
func writeTempFile(ctx context.Context, dir, base string, data []byte, mode os.FileMode) (string, error) {
	file, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("create temp file, dir=%s: %w", dir, err)
	}
	name := file.Name()

	fail := func(err error) (string, error) {
		_ = file.Close()
		_ = os.Remove(name)

		return "", err
	}

	if _, writeErr := writeAll(ctx, file, data); writeErr != nil {
		return fail(fmt.Errorf("write temp file, temp=%s: %w", name, writeErr))
	}
	// 写入完成后才放宽权限：CreateTemp 创建的文件是 0600，避免半写内容
	// 在写入期间对其他用户可读。
	if err := file.Chmod(mode); err != nil {
		return fail(fmt.Errorf("chmod temp file, temp=%s: %w", name, err))
	}
	if err := file.Sync(); err != nil {
		return fail(fmt.Errorf("sync temp file, temp=%s: %w", name, err))
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)

		return "", fmt.Errorf("close temp file, temp=%s: %w", name, err)
	}

	return name, nil
}

// writeAll 分块写入数据，并在每块之间检查上下文。
//
// 非原子写入在首块写入前取消不会截断原文件；开始写入后取消可能留下部分
// 内容。原子写入的临时文件会在失败路径被删除，因此不会影响目标文件。
func writeAll(ctx context.Context, writer io.Writer, data []byte) (int64, error) {
	const chunkSize = 32 * 1024

	var total int64
	for len(data) > 0 {
		if err := checkContext(ctx); err != nil {
			return total, err
		}
		chunk := len(data)
		if chunk > chunkSize {
			chunk = chunkSize
		}
		written, err := writer.Write(data[:chunk])
		total += int64(written)
		if err != nil {
			return total, err
		}
		if written != chunk {
			return total, io.ErrShortWrite
		}
		data = data[chunk:]
	}

	return total, nil
}
