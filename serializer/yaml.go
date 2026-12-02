package serializer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/goccy/go-yaml"
)

// ReadYAML 读取并解析 YAML 文件。
//
// 错误语义与 ReadJSON 一致：始终返回非 nil 的 ReadResult，并保留
// fs.ErrNotExist、context.Canceled、context.DeadlineExceeded 等错误链。
func ReadYAML(filePath string, v any, opts ...SerializerOption) (*ReadResult, error) {
	startTime := time.Now()
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return newResult(filePath, 0, startTime, err), err
	}
	if err := validatePath(filePath); err != nil {
		return newResult(filePath, 0, startTime, err), err
	}
	if err := validateReceiver(v); err != nil {
		return newResult(filePath, 0, startTime, err), err
	}

	data, err := readFile(ctx, filePath, options)
	if err != nil {
		return newResult(filePath, 0, startTime, err), err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		err = fmt.Errorf("YAML文件为空, 文件路径=%s", filePath)

		return newResult(filePath, int64(len(data)), startTime, err), err
	}
	if err := checkContext(ctx); err != nil {
		return newResult(filePath, int64(len(data)), startTime, err), err
	}

	if err := yaml.Unmarshal(data, v); err != nil {
		err = fmt.Errorf("解析YAML文件失败, 文件路径=%s: %w", filePath, err)

		return newResult(filePath, int64(len(data)), startTime, err), err
	}

	return newResult(filePath, int64(len(data)), startTime, nil), nil
}

// WriteYAML 将数据序列化为 YAML 并写入文件。
//
// 数据会先完整编码到内存并检查 MaxFileSize，然后才打开目标文件；失败时
// 仍返回非 nil 的 WriteResult。YAML 输出不接受缩进选项。
func WriteYAML(filePath string, data any, opts ...SerializerOption) (*WriteResult, error) {
	startTime := time.Now()
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return newResult(filePath, 0, startTime, err), err
	}
	if err := validatePath(filePath); err != nil {
		return newResult(filePath, 0, startTime, err), err
	}

	encoded, err := marshalYAMLBytes(data)
	if err != nil {
		err = fmt.Errorf("序列化YAML数据失败: %w", err)

		return newResult(filePath, 0, startTime, err), err
	}
	if options.MaxFileSize > 0 && int64(len(encoded)) > options.MaxFileSize {
		err = fmt.Errorf("YAML文件大小超过限制, 文件路径=%s, 最大限制=%d, 当前大小=%d",
			filePath, options.MaxFileSize, len(encoded))

		return newResult(filePath, int64(len(encoded)), startTime, err), err
	}
	if err := checkContext(ctx); err != nil {
		return newResult(filePath, int64(len(encoded)), startTime, err), err
	}

	target, err := resolveWriteTarget(filePath)
	if err != nil {
		return newResult(filePath, 0, startTime, err), err
	}

	var written int64
	if options.Atomic {
		written, err = writeFileAtomic(ctx, target, encoded, options)
	} else {
		written, err = writeFileDirect(ctx, target, encoded, options)
	}
	if err != nil {
		return newResult(filePath, written, startTime, err), err
	}

	return newResult(filePath, written, startTime, nil), nil
}

// MarshalYAML 将数据序列化为 YAML 字节。
//
// YAML 输出不受 Indent/IndentString 影响；失败时返回 nil 数据和非 nil
// 的 SerializeResult。
func MarshalYAML(data any, opts ...SerializerOption) ([]byte, *SerializeResult, error) {
	startTime := time.Now()
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return nil, newResult("", 0, startTime, err), err
	}

	encoded, err := marshalYAMLBytes(data)
	if err != nil {
		err = fmt.Errorf("序列化YAML数据失败: %w", err)

		return nil, newResult("", 0, startTime, err), err
	}

	return encoded, newResult("", int64(len(encoded)), startTime, nil), nil
}

// UnmarshalYAML 将 YAML 字节反序列化到 v。
//
// 空数据或纯空白数据会返回错误；失败时仍返回非 nil 的 SerializeResult。
func UnmarshalYAML(data []byte, v any, opts ...SerializerOption) (*SerializeResult, error) {
	startTime := time.Now()
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return newResult("", int64(len(data)), startTime, err), err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		err := errors.New("YAML数据不能为空")
		return newResult("", int64(len(data)), startTime, err), err
	}
	if err := validateReceiver(v); err != nil {
		return newResult("", int64(len(data)), startTime, err), err
	}
	if err := checkContext(ctx); err != nil {
		return newResult("", int64(len(data)), startTime, err), err
	}
	if err := yaml.Unmarshal(data, v); err != nil {
		err = fmt.Errorf("反序列化YAML数据失败: %w", err)

		return newResult("", int64(len(data)), startTime, err), err
	}

	return newResult("", int64(len(data)), startTime, nil), nil
}

// marshalYAMLBytes 将数据编码为 YAML 字节。
func marshalYAMLBytes(data any) ([]byte, error) {
	return yaml.Marshal(data)
}

// ReadYAMLWithTimeout 带超时读取 YAML 文件。
//
// timeout <= 0 时上下文会立即到期，函数返回超时错误。
func ReadYAMLWithTimeout(filePath string, v any, timeout time.Duration) (*ReadResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	return ReadYAML(filePath, v, WithContext(ctx))
}

// WriteYAMLWithTimeout 带超时写入 YAML 文件。
//
// timeout <= 0 时上下文会立即到期，函数返回超时错误。
func WriteYAMLWithTimeout(filePath string, data any, timeout time.Duration) (*WriteResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	return WriteYAML(filePath, data, WithContext(ctx))
}
