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
	"time"
)

// validatePath 校验文件路径。
//
// 本包不提供沙箱或根目录限制：路径完全由调用方提供，允许相对路径和绝对
// 路径。调用方若将不可信输入拼进路径，必须自行校验。这里仅拒绝空路径、
// 纯空白路径和包含 NUL 字节的路径。
func validatePath(filePath string) error {
	if strings.TrimSpace(filePath) == "" {
		return errors.New("文件路径不能为空")
	}
	if strings.IndexByte(filePath, 0) >= 0 {
		return errors.New("文件路径不能包含 NUL 字节")
	}

	return nil
}

// validateReceiver 校验反序列化目标必须是非空指针。
//
// 除 nil 接口外，还会拒绝“类型化 nil 指针”和非指针值，避免把错误延迟到
// 具体的编解码器才暴露。
func validateReceiver(v any) error {
	if v == nil {
		return errors.New("接收变量不能为空")
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("接收变量必须是非空指针, 实际类型=%T", v)
	}

	return nil
}

// checkContext 检查上下文是否已结束。
func checkContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("操作已取消: %w", err)
	}

	return nil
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

// readFile 读取文件内容，并在打开文件后重新校验大小，避免 Stat 与
// ReadFile 之间的 TOCTOU 问题。
func readFile(ctx context.Context, filePath string, options SerializerOptions) ([]byte, error) {
	file, err := os.Open(filePath) // #nosec G304 -- 路径由调用方提供，见 validatePath 说明
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("文件不存在, 文件路径=%s: %w", filePath, fs.ErrNotExist)
		}

		return nil, fmt.Errorf("打开文件失败, 文件路径=%s: %w", filePath, err)
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("获取文件信息失败, 文件路径=%s: %w", filePath, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("路径是目录而不是文件, 文件路径=%s", filePath)
	}
	if options.MaxFileSize > 0 && info.Size() > options.MaxFileSize {
		return nil, fileSizeError(filePath, options.MaxFileSize, info.Size())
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
			return nil, fmt.Errorf("读取文件已取消, 文件路径=%s: %w", filePath, ctxErr)
		}

		return nil, fmt.Errorf("读取文件失败, 文件路径=%s: %w", filePath, err)
	}
	if options.MaxFileSize > 0 && int64(len(data)) > options.MaxFileSize {
		return nil, fileSizeError(filePath, options.MaxFileSize, int64(len(data)))
	}

	return data, nil
}

// fileSizeError 构造统一的大小超限错误。
func fileSizeError(filePath string, maxSize, actual int64) error {
	return fmt.Errorf("文件大小超过限制, 文件路径=%s, 最大限制=%d, 当前大小=%d", filePath, maxSize, actual)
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

		return "", fmt.Errorf("检查文件路径失败, 文件路径=%s: %w", filePath, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return filePath, nil
	}

	resolved, err := filepath.EvalSymlinks(filePath)
	if err != nil {
		return "", fmt.Errorf("解析符号链接失败, 文件路径=%s: %w", filePath, err)
	}

	return resolved, nil
}

// writeFileDirect 非原子写入：截断并直接写入目标文件。
//
// 数据在调用前已完整序列化到内存，因此编码失败不会破坏目标文件；但磁盘
// 写入失败仍可能留下部分内容。需要完整性保证时请使用 WithAtomic(true)。
func writeFileDirect(ctx context.Context, target string, data []byte, options SerializerOptions) (int64, error) {
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, options.DirMode); err != nil {
		return 0, fmt.Errorf("创建目录失败, 目录路径=%s: %w", dir, err)
	}
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	file, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, options.FileMode) // #nosec G304
	if err != nil {
		return 0, fmt.Errorf("打开文件失败, 文件路径=%s: %w", target, err)
	}

	written, writeErr := file.Write(data)
	if writeErr == nil && written != len(data) {
		writeErr = io.ErrShortWrite
	}
	closeErr := file.Close()

	if writeErr != nil {
		return int64(written), fmt.Errorf("写入文件失败, 文件路径=%s: %w", target, writeErr)
	}
	if closeErr != nil {
		return int64(written), fmt.Errorf("关闭文件失败, 文件路径=%s: %w", target, closeErr)
	}

	return int64(written), nil
}

// writeFileAtomic 原子写入：同目录唯一临时文件 -> fsync -> rename。
//
// 覆盖已有文件时保留其权限位；新文件使用 options.FileMode。rename 成功后
// 尽力同步父目录，以降低断电后目录项丢失的概率（Windows 上为 no-op）。
func writeFileAtomic(ctx context.Context, target string, data []byte, options SerializerOptions) (int64, error) {
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	mode := options.FileMode
	info, statErr := os.Stat(target)
	switch {
	case statErr == nil:
		if info.IsDir() {
			return 0, fmt.Errorf("目标路径是目录, 文件路径=%s", target)
		}
		mode = info.Mode().Perm()
	case !errors.Is(statErr, fs.ErrNotExist):
		return 0, fmt.Errorf("获取文件信息失败, 文件路径=%s: %w", target, statErr)
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, options.DirMode); err != nil {
		return 0, fmt.Errorf("创建目录失败, 目录路径=%s: %w", dir, err)
	}
	if err := checkContext(ctx); err != nil {
		return 0, err
	}

	tmpPath, err := writeTempFile(dir, filepath.Base(target), data, mode)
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
		return 0, fmt.Errorf("原子重命名失败, 临时文件=%s, 文件路径=%s: %w", tmpPath, target, err)
	}
	committed = true

	_ = syncDir(dir)

	return int64(len(data)), nil
}

// writeTempFile 在 dir 下创建唯一临时文件，写入数据、同步并关闭。
//
// 任何失败路径都会删除临时文件；调用方负责在 rename 失败时清理。
func writeTempFile(dir, base string, data []byte, mode os.FileMode) (string, error) {
	file, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("创建临时文件失败, 目录路径=%s: %w", dir, err)
	}
	name := file.Name()

	fail := func(err error) (string, error) {
		_ = file.Close()
		_ = os.Remove(name)

		return "", err
	}

	if err := file.Chmod(mode); err != nil {
		return fail(fmt.Errorf("设置临时文件权限失败, 临时文件=%s: %w", name, err))
	}

	written, writeErr := file.Write(data)
	if writeErr == nil && written != len(data) {
		writeErr = io.ErrShortWrite
	}
	if writeErr != nil {
		return fail(fmt.Errorf("写入临时文件失败, 临时文件=%s: %w", name, writeErr))
	}
	if err := file.Sync(); err != nil {
		return fail(fmt.Errorf("同步临时文件失败, 临时文件=%s: %w", name, err))
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(name)

		return "", fmt.Errorf("关闭临时文件失败, 临时文件=%s: %w", name, err)
	}

	return name, nil
}

// newResult 构造操作结果；err 为 nil 表示成功。
func newResult(filePath string, size int64, startTime time.Time, err error) *Result {
	result := &Result{
		FilePath: filePath,
		Size:     size,
		Duration: time.Since(startTime),
		Success:  err == nil,
	}
	if err != nil {
		result.Error = err.Error()
	}

	return result
}
