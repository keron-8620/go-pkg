package serializer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// ReadJSON 读取并解析 JSON 文件。
//
// 失败时仍会返回非 nil 的 ReadResult（Success=false、Error 非空），并按
// 已获知的信息填充 FilePath/Size。文件不存在时错误链中保留 fs.ErrNotExist，
// 上下文取消/超时时保留 context.Canceled/context.DeadlineExceeded。
func ReadJSON(filePath string, v any, opts ...SerializerOption) (*ReadResult, error) {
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
		err = fmt.Errorf("JSON文件为空, 文件路径=%s", filePath)

		return newResult(filePath, int64(len(data)), startTime, err), err
	}
	if err := checkContext(ctx); err != nil {
		return newResult(filePath, int64(len(data)), startTime, err), err
	}

	if err := json.Unmarshal(data, v); err != nil {
		err = fmt.Errorf("解析JSON文件失败, 文件路径=%s: %w", filePath, err)

		return newResult(filePath, int64(len(data)), startTime, err), err
	}

	return newResult(filePath, int64(len(data)), startTime, nil), nil
}

// WriteJSON 将数据序列化为 JSON 并写入文件。
//
// 数据会先完整编码到内存并检查 MaxFileSize，然后才打开目标文件，因此编码
// 失败或大小超限不会截断已有文件。失败时仍返回非 nil 的 WriteResult。
func WriteJSON(filePath string, data any, opts ...SerializerOption) (*WriteResult, error) {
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

	encoded, err := marshalJSONBytes(data, options)
	if err != nil {
		err = fmt.Errorf("序列化JSON数据失败: %w", err)

		return newResult(filePath, 0, startTime, err), err
	}
	if options.MaxFileSize > 0 && int64(len(encoded)) > options.MaxFileSize {
		err = fmt.Errorf("JSON文件大小超过限制, 文件路径=%s, 最大限制=%d, 当前大小=%d",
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

// ReadJSONWithTimeout 带超时读取 JSON 文件。
//
// timeout <= 0 时上下文会立即到期，函数返回超时错误。
func ReadJSONWithTimeout(filePath string, v any, timeout time.Duration) (*ReadResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	return ReadJSON(filePath, v, WithContext(ctx))
}

// WriteJSONWithTimeout 带超时写入 JSON 文件，indent 为缩进空格数。
//
// timeout <= 0 时上下文会立即到期，函数返回超时错误。
func WriteJSONWithTimeout(filePath string, data any, timeout time.Duration, indent int) (*WriteResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	return WriteJSON(filePath, data, WithContext(ctx), WithIndent(indent))
}

// MarshalJSON 将数据序列化为 JSON 字节数组。
//
// 返回值与 WriteJSON 写入文件的字节完全一致（不含尾部换行）。
// MaxFileSize 不作用于内存序列化。失败时返回非 nil 的 SerializeResult。
func MarshalJSON(data any, opts ...SerializerOption) ([]byte, *SerializeResult, error) {
	startTime := time.Now()
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return nil, newResult("", 0, startTime, err), err
	}

	encoded, err := marshalJSONBytes(data, options)
	if err != nil {
		err = fmt.Errorf("序列化JSON数据失败: %w", err)

		return nil, newResult("", 0, startTime, err), err
	}

	return encoded, newResult("", int64(len(encoded)), startTime, nil), nil
}

// UnmarshalJSON 将 JSON 字节数组反序列化为数据。
//
// 空数据或仅含空白字符的数据会被拒绝；nil、类型化 nil 指针和非指针目标
// 会被拒绝。失败时返回非 nil 的 SerializeResult。
func UnmarshalJSON(data []byte, v any, opts ...SerializerOption) (*SerializeResult, error) {
	startTime := time.Now()
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return newResult("", int64(len(data)), startTime, err), err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		err := errors.New("JSON数据不能为空")

		return newResult("", int64(len(data)), startTime, err), err
	}
	if err := validateReceiver(v); err != nil {
		return newResult("", int64(len(data)), startTime, err), err
	}
	if err := checkContext(ctx); err != nil {
		return newResult("", int64(len(data)), startTime, err), err
	}

	if err := json.Unmarshal(data, v); err != nil {
		err = fmt.Errorf("反序列化JSON数据失败: %w", err)

		return newResult("", int64(len(data)), startTime, err), err
	}

	return newResult("", int64(len(data)), startTime, nil), nil
}

// marshalJSONBytes 使用与 WriteJSON 相同的编码器生成 JSON 字节。
//
// encoding/json 的 Encoder 会在末尾追加换行，这里去掉该换行，使
// MarshalJSON 与 WriteJSON 的字节表示一致。
func marshalJSONBytes(data any, options SerializerOptions) ([]byte, error) {
	var buf bytes.Buffer

	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(options.EscapeHTML)
	if indent := options.indentString(); indent != "" {
		encoder.SetIndent("", indent)
	}

	if err := encoder.Encode(data); err != nil {
		return nil, err
	}

	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}
