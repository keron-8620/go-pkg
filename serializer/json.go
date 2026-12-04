package serializer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

// ReadJSON 读取并解析 JSON 文件。
//
// 第一个返回值是已获知的数据字节数：成功时为文件实际读取长度；失败时可能
// 为 0，或 Stat/已读取到的部分大小，便于调用方记录 I/O 规模。文件不存在时
// 错误链中保留 fs.ErrNotExist，上下文取消/超时时保留
// context.Canceled/context.DeadlineExceeded；空文件返回 ErrEmptyFile，
// 超过 MaxFileSize 返回 ErrFileTooLarge。
func ReadJSON(filePath string, v any, opts ...SerializerOption) (int64, error) {
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return 0, err
	}
	if err := validatePath(filePath); err != nil {
		return 0, err
	}
	if err := validateReceiver(v); err != nil {
		return 0, err
	}

	data, size, err := readFile(ctx, filePath, options)
	if err != nil {
		return size, err
	}
	if err := checkContext(ctx); err != nil {
		return size, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return size, fmt.Errorf("path=%s: %w", filePath, ErrEmptyFile)
	}

	if err := json.Unmarshal(data, v); err != nil {
		return size, fmt.Errorf("unmarshal JSON, path=%s: %w", filePath, err)
	}
	if err := checkContext(ctx); err != nil {
		return size, err
	}

	return size, nil
}

// WriteJSON 将数据序列化为 JSON 并写入文件。
//
// 第一个返回值是已写入/已编码的字节数，失败时可能为 0 或已写入的部分大小。
// 数据会先完整编码到内存并检查 MaxFileSize，然后才打开目标文件，因此编码
// 失败或大小超限不会截断已有文件。
func WriteJSON(filePath string, data any, opts ...SerializerOption) (int64, error) {
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return 0, err
	}
	if err := validatePath(filePath); err != nil {
		return 0, err
	}

	encoded, err := marshalJSONBytes(data, options)
	if err != nil {
		return 0, fmt.Errorf("marshal JSON: %w", err)
	}
	if options.MaxFileSize > 0 && int64(len(encoded)) > options.MaxFileSize {
		return int64(len(encoded)), fmt.Errorf("path=%s, limit=%d, actual=%d: %w",
			filePath, options.MaxFileSize, len(encoded), ErrFileTooLarge)
	}
	if err := checkContext(ctx); err != nil {
		return int64(len(encoded)), err
	}

	target, err := resolveWriteTarget(filePath)
	if err != nil {
		return 0, err
	}

	var written int64
	if options.Atomic {
		written, err = writeFileAtomic(ctx, target, encoded, options)
	} else {
		written, err = writeFileDirect(ctx, target, encoded, options)
	}
	if err != nil {
		return written, err
	}

	return written, nil
}

// ReadJSONWithTimeout 带超时读取 JSON 文件。
//
// opts 先应用；timeout > 0 时再追加 WithTimeout(timeout)，因此显式 timeout
// 参数优先于 opts 中的 WithTimeout。timeout <= 0 表示不设置额外超时，此时
// opts 完全按传入值生效（包括其中的 WithTimeout/WithContext）。
func ReadJSONWithTimeout(filePath string, v any, timeout time.Duration, opts ...SerializerOption) (int64, error) {
	return ReadJSON(filePath, v, appendTimeoutOption(opts, timeout)...)
}

// WriteJSONWithTimeout 带超时写入 JSON 文件。
//
// opts 先应用；timeout > 0 时再追加 WithTimeout(timeout)。缩进通过
// WithIndent/WithIndentString 传入。timeout <= 0 表示不设置额外超时，此时
// opts 完全按传入值生效。
func WriteJSONWithTimeout(filePath string, data any, timeout time.Duration, opts ...SerializerOption) (int64, error) {
	return WriteJSON(filePath, data, appendTimeoutOption(opts, timeout)...)
}

// MarshalJSON 将数据序列化为 JSON 字节数组。
//
// 返回值与 WriteJSON 写入文件的字节完全一致（不含尾部换行）。
// MaxFileSize 不作用于内存序列化。
func MarshalJSON(data any, opts ...SerializerOption) ([]byte, error) {
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return nil, err
	}

	encoded, err := marshalJSONBytes(data, options)
	if err != nil {
		return nil, fmt.Errorf("marshal JSON: %w", err)
	}
	if err := checkContext(ctx); err != nil {
		return nil, err
	}

	return encoded, nil
}

// UnmarshalJSON 将 JSON 字节数组反序列化为数据。
//
// 空数据或仅含空白字符的数据会被拒绝；nil、类型化 nil 指针和非指针目标
// 会被拒绝。
func UnmarshalJSON(data []byte, v any, opts ...SerializerOption) error {
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return fmt.Errorf("input: %w", ErrEmptyData)
	}
	if err := validateReceiver(v); err != nil {
		return err
	}
	if err := checkContext(ctx); err != nil {
		return err
	}

	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("unmarshal JSON: %w", err)
	}
	if err := checkContext(ctx); err != nil {
		return err
	}

	return nil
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
