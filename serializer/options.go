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
	// 因此新文件权限精确等于该值。覆盖已有文件时，原子写入（Unix）保留
	// 原文件的权限位；Windows 的权限语义不同，只读属性可能导致替换失败
	// （见 Atomic）。
	FileMode os.FileMode

	// DirMode 创建父目录时使用的权限（默认 0755），受 umask 影响。
	DirMode os.FileMode

	// Indent 是 JSON/YAML 缩进的空格数，0 表示使用编码器默认值（JSON
	// 紧凑输出，YAML 为 2 个空格），负数会被忽略。YAML 只支持空格缩进。
	Indent int

	// IndentString 是 JSON 的自定义缩进字符串（例如 "\t"），非空时优先于
	// Indent。YAML 仅支持纯空格缩进：传给 YAML 的缩进字符串包含制表符
	// 或其他非空格字符时，编码会返回包装了 ErrUnsupportedIndent 的错误。
	IndentString string

	// Atomic 为 true 时使用“同目录临时文件 + fsync + rename”写入，
	// 避免目标文件出现半写状态，并保证并发写入同一路径时不会互相破坏。
	//
	// rename 会创建新的 inode：覆盖已有文件时（Unix）只保留普通权限位
	// （os.ModePerm），不保留 setuid/setgid/sticky；属主和组会变为当前
	// 进程用户/组，扩展属性与 ACL 不会保留，已有硬链接会指向旧 inode。
	// 在 Unix 上写入只需要父
	// 目录权限，目标文件只读也能被替换；Windows 上 MoveFileEx 替换只读
	// 目标会失败（错误链保留底层 *fs.PathError），需要调用方先清除只读
	// 属性。依赖这些属性的调用方应在写入后自行恢复；原子写新文件会精确
	// 应用 FileMode，不受 umask 影响。
	Atomic bool

	// MaxFileSize 是读写文件的大小上限（字节），0 表示不限制。
	// 读取时通过 io.LimitReader 实际限制读取量，写入时在打开目标文件前检查。
	MaxFileSize int64

	// MaxYAMLExpansion 限制 YAML 锚点/别名展开后的估算节点数，默认
	// 1,000,000。它用于防止别名嵌套导致的指数级内存放大（billion
	// laughs）；0 或负数在归一化时回退到默认值。普通文档（无别名）不受
	// 该限制影响；需要处理超大别名结构时可显式调高。
	MaxYAMLExpansion int

	// MaxYAMLExpansionBytes 限制 YAML 别名展开后累计的标量字节数，默认
	// 8 MiB。节点数限制无法约束“少量别名引用超大标量”的放大，本字段按
	// 每次别名引用其锚点内容的字节数累计；0 或负数回退默认值。普通文档
	// （无别名）不受该限制影响。
	MaxYAMLExpansionBytes int64

	// Timeout 是单次操作的超时时间，<= 0 表示不设置额外超时。
	//
	// 超时通过派生 context 实现，属于协作式取消：序列化/反序列化本身
	// 不可中断，文件 I/O 会在关键边界检查上下文；超过 deadline 的调用
	// 尽量返回超时，但无法保证所有竞态下都失败。
	Timeout time.Duration

	// EscapeHTML 控制 JSON 编码是否转义 <、>、&（默认 true，与
	// encoding/json 的默认行为一致）。
	EscapeHTML bool
}

// defaultMaxYAMLExpansion 是 YAML 锚点/别名展开节点数的默认上限。
const defaultMaxYAMLExpansion = 1_000_000

// defaultMaxYAMLExpansionBytes 是 YAML 别名展开标量字节数的默认上限（8 MiB）。
const defaultMaxYAMLExpansionBytes int64 = 8 << 20

// DefaultOptions 返回一份默认选项的副本。
//
// 返回值可以安全修改，不会影响其他调用。
func DefaultOptions() SerializerOptions {
	return SerializerOptions{
		Context:               context.Background(),
		FileMode:              0o644,
		DirMode:               0o755,
		Indent:                0,
		IndentString:          "",
		Atomic:                false,
		MaxFileSize:           0,
		MaxYAMLExpansion:      defaultMaxYAMLExpansion,
		MaxYAMLExpansionBytes: defaultMaxYAMLExpansionBytes,
		Timeout:               0,
		EscapeHTML:            true,
	}
}

// indentString 返回实际使用的缩进字符串（JSON 与 YAML 共用）。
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

// WithMaxYAMLExpansion 设置 YAML 锚点/别名展开节点数上限。
//
// 0 或负数会被忽略（保留当前值，默认 1,000,000）。该限制只作用于含别名的
// 文档，普通文档不受影响。
func WithMaxYAMLExpansion(limit int) SerializerOption {
	return func(opts *SerializerOptions) {
		if limit > 0 {
			opts.MaxYAMLExpansion = limit
		}
	}
}

// WithMaxYAMLExpansionBytes 设置 YAML 别名展开后累计的标量字节数上限。
//
// 0 或负数会被忽略（保留当前值，默认 8 MiB）。该限制只作用于含别名的
// 文档，普通文档不受影响。
func WithMaxYAMLExpansionBytes(limit int64) SerializerOption {
	return func(opts *SerializerOptions) {
		if limit > 0 {
			opts.MaxYAMLExpansionBytes = limit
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
// FileMode 或 DirMode 为 0 时会回退到默认值（0644/0755），Context 为 nil
// 时使用 context.Background()，避免零值配置创建出 0000 权限的目录或文件。
// Indent/MaxFileSize/Timeout 为负数时归一化为 0，MaxYAMLExpansion 为 0 或
// 负数时回退默认上限，MaxYAMLExpansionBytes 为 0 或负数时回退默认值。其他
// 字段按传入值生效——特别注意 EscapeHTML 的零值是 false；希望保持默认
// HTML 转义时必须显式写 EscapeHTML: true。该选项之后传入的其他选项仍会
// 覆盖对应字段。
func WithOptions(options SerializerOptions) SerializerOption {
	return func(opts *SerializerOptions) {
		*opts = options
	}
}

// applyOptions 应用选项到默认值副本，并归一化零值配置。
func applyOptions(opts ...SerializerOption) SerializerOptions {
	options := DefaultOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	if options.FileMode == 0 {
		options.FileMode = 0o644
	}
	if options.DirMode == 0 {
		options.DirMode = 0o755
	}
	if options.Context == nil {
		options.Context = context.Background()
	}
	// 负值没有合理语义，统一归一化，避免绕过各 Option 的校验。
	if options.Indent < 0 {
		options.Indent = 0
	}
	if options.MaxFileSize < 0 {
		options.MaxFileSize = 0
	}
	if options.Timeout < 0 {
		options.Timeout = 0
	}
	if options.MaxYAMLExpansion <= 0 {
		options.MaxYAMLExpansion = defaultMaxYAMLExpansion
	}
	if options.MaxYAMLExpansionBytes <= 0 {
		options.MaxYAMLExpansionBytes = defaultMaxYAMLExpansionBytes
	}

	return options
}

// appendTimeoutOption 在 opts 副本末尾追加 WithTimeout(timeout)。
//
// timeout <= 0 时原样返回，不设置额外超时；复制切片避免修改调用方传入的
// 底层数组。追加在最后，使显式 timeout 参数优先于 opts 中的 WithTimeout。
func appendTimeoutOption(opts []SerializerOption, timeout time.Duration) []SerializerOption {
	if timeout <= 0 {
		return opts
	}

	merged := make([]SerializerOption, len(opts), len(opts)+1)
	copy(merged, opts)

	return append(merged, WithTimeout(timeout))
}
