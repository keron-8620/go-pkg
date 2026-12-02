package serializer

import (
	"context"
	"os"
	"strings"
	"time"
)

// SerializerOptions 控制序列化与文件读写行为。
//
// 零值不是有效配置；请使用 DefaultOptions 获取默认值，或通过
// SerializerOption 修改默认值。所有公开 API 都会复制一份选项，
// 因此调用方可以安全地复用 SerializerOptions 值。
type SerializerOptions struct {
	// Context 用于协作式取消。为 nil 时使用 context.Background()。
	Context context.Context

	// FileMode 新建文件时使用的权限（默认 0644）。
	//
	// 非原子写入由 os.OpenFile 按 umask 生效；原子写入会显式 Chmod，
	// 因此新文件权限精确等于该值。覆盖已有文件时，原子写入保留原文件
	// 的权限位（非原子写入由操作系统保留）。
	FileMode os.FileMode

	// DirMode 创建父目录时使用的权限（默认 0755），受 umask 影响。
	DirMode os.FileMode

	// Indent 是 JSON 缩进的空格数，0 表示紧凑输出，负数被忽略。
	// YAML 输出不受该字段影响。
	Indent int

	// IndentString 是 JSON 的自定义缩进字符串（例如 "\t"）。
	// 非空时优先于 Indent。YAML 输出不受该字段影响。
	IndentString string

	// Atomic 为 true 时使用“同目录临时文件 + fsync + rename”写入，
	// 避免目标文件出现半写状态，并保证并发写入同一路径时不会互相破坏。
	Atomic bool

	// MaxFileSize 是读写文件的大小上限（字节），0 表示不限制。
	// 读取时通过 io.LimitReader 实际限制读取量，写入时在打开目标文件前检查。
	MaxFileSize int64

	// Timeout 是单次操作的超时时间，<= 0 表示不设置额外超时。
	//
	// 超时通过派生 context 实现，属于协作式取消：序列化/反序列化本身
	// 不可中断，文件 I/O 会在每次读写调用前检查上下文。
	Timeout time.Duration

	// EscapeHTML 控制 JSON 编码是否转义 <、>、&（默认 true，与
	// encoding/json 的默认行为一致）。
	EscapeHTML bool
}

// DefaultOptions 返回一份默认选项的副本。
//
// 返回值可以安全修改，不会影响其他调用。
func DefaultOptions() SerializerOptions {
	return SerializerOptions{
		Context:      context.Background(),
		FileMode:     0o644,
		DirMode:      0o755,
		Indent:       0,
		IndentString: "",
		Atomic:       false,
		MaxFileSize:  0,
		Timeout:      0,
		EscapeHTML:   true,
	}
}

// indentString 返回实际使用的 JSON 缩进字符串。
func (o SerializerOptions) indentString() string {
	if o.IndentString != "" {
		return o.IndentString
	}
	if o.Indent > 0 {
		return strings.Repeat(" ", o.Indent)
	}

	return ""
}

// withContext 根据 Context 与 Timeout 派生本次操作使用的 context。
func (o SerializerOptions) withContext() (context.Context, context.CancelFunc) {
	ctx := o.Context
	if ctx == nil {
		ctx = context.Background()
	}
	if o.Timeout > 0 {
		return context.WithTimeout(ctx, o.Timeout)
	}

	return ctx, func() {}
}

// SerializerOption 是对 SerializerOptions 的函数式选项。
type SerializerOption func(*SerializerOptions)

// WithContext 设置上下文；nil 会被忽略。
func WithContext(ctx context.Context) SerializerOption {
	return func(opts *SerializerOptions) {
		if ctx != nil {
			opts.Context = ctx
		}
	}
}

// WithFileMode 设置新建文件权限；0 会被忽略。
func WithFileMode(mode os.FileMode) SerializerOption {
	return func(opts *SerializerOptions) {
		if mode != 0 {
			opts.FileMode = mode
		}
	}
}

// WithDirMode 设置新建目录权限；0 会被忽略。
func WithDirMode(mode os.FileMode) SerializerOption {
	return func(opts *SerializerOptions) {
		if mode != 0 {
			opts.DirMode = mode
		}
	}
}

// WithIndent 设置 JSON 缩进空格数；负数会被忽略。
//
// 该选项会清除之前通过 WithIndentString 设置的自定义缩进。
func WithIndent(indent int) SerializerOption {
	return func(opts *SerializerOptions) {
		if indent < 0 {
			return
		}
		opts.Indent = indent
		opts.IndentString = ""
	}
}

// WithIndentString 设置 JSON 自定义缩进字符串（例如 "\t"）。
//
// 该选项会清除之前通过 WithIndent 设置的空格数。
func WithIndentString(indent string) SerializerOption {
	return func(opts *SerializerOptions) {
		opts.IndentString = indent
		opts.Indent = 0
	}
}

// WithAtomic 设置是否使用原子写入。
func WithAtomic(atomic bool) SerializerOption {
	return func(opts *SerializerOptions) {
		opts.Atomic = atomic
	}
}

// WithMaxFileSize 设置文件读写大小上限；0 表示不限制，负数会被忽略。
func WithMaxFileSize(size int64) SerializerOption {
	return func(opts *SerializerOptions) {
		if size >= 0 {
			opts.MaxFileSize = size
		}
	}
}

// WithTimeout 设置单次操作超时；0 表示不设置额外超时，负数会被忽略。
func WithTimeout(timeout time.Duration) SerializerOption {
	return func(opts *SerializerOptions) {
		if timeout >= 0 {
			opts.Timeout = timeout
		}
	}
}

// WithEscapeHTML 设置 JSON 编码是否转义 HTML 特殊字符。
func WithEscapeHTML(escape bool) SerializerOption {
	return func(opts *SerializerOptions) {
		opts.EscapeHTML = escape
	}
}

// WithOptions 用给定选项整体替换当前配置。
//
// 请始终以 DefaultOptions 的返回值为基础修改后传入；SerializerOptions 的
// 零值不是有效配置。该选项之后传入的其他选项仍会覆盖对应字段。
func WithOptions(options SerializerOptions) SerializerOption {
	return func(opts *SerializerOptions) {
		*opts = options
	}
}

// applyOptions 应用选项到默认值副本。
func applyOptions(opts ...SerializerOption) SerializerOptions {
	options := DefaultOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}

	return options
}

// Result 描述一次序列化或文件操作的结果。
//
// Duration 使用 time.Duration：JSON 编码为纳秒整数，YAML 由 goccy/go-yaml
// 编码为可读的时长字符串（例如 "1ms"）。
// 即使操作失败，公开 API 也会返回非 nil 的 Result（尽量填充已获知的
// 文件路径与大小），同时返回非 nil 的 error。
type Result struct {
	FilePath string        `json:"file_path,omitempty" yaml:"file_path,omitempty"` // 文件路径；内存序列化时为空
	Size     int64         `json:"size" yaml:"size"`                               // 数据大小（字节）
	Duration time.Duration `json:"duration" yaml:"duration"`                       // 操作耗时（纳秒）
	Success  bool          `json:"success" yaml:"success"`                         // 是否成功
	Error    string        `json:"error,omitempty" yaml:"error,omitempty"`         // 失败时的错误信息
}

// ReadResult 是读取操作的结果。
type ReadResult = Result

// WriteResult 是写入操作的结果。
type WriteResult = Result

// SerializeResult 是内存序列化/反序列化操作的结果。
type SerializeResult = Result
