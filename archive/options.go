package archive

import (
	"context"
	"fmt"
	"os"
	"path"
	"strings"
)

// SymlinkHandling 定义压缩与解压时处理符号链接的策略。
type SymlinkHandling int

const (
	// SymlinkPreserve 保留符号链接：压缩时记录链接目标，解压时在目标
	// 目录内重建相对链接。解压要求链接目标解析后仍位于解压根目录内部，
	// 否则返回 ErrSymlinkEscapesRoot。
	SymlinkPreserve SymlinkHandling = iota

	// SymlinkSkip 跳过符号链接：压缩时不写入，解压时不创建。
	SymlinkSkip

	// SymlinkError 遇到符号链接立即返回 ErrSymlinkNotAllowed。
	SymlinkError
)

// String 返回符号链接策略的可读名称。
func (h SymlinkHandling) String() string {
	switch h {
	case SymlinkPreserve:
		return "preserve"
	case SymlinkSkip:
		return "skip"
	case SymlinkError:
		return "error"
	default:
		return fmt.Sprintf("SymlinkHandling(%d)", int(h))
	}
}

const (
	defaultMaxFileSize  = int64(100 << 20)
	defaultMaxFiles     = 10000
	defaultMaxTotalSize = int64(1 << 30)
	defaultBufferSize   = 32 * 1024
	defaultMaxPathDepth = 100
	defaultDirMode      = os.FileMode(0o750)
	defaultFileMode     = os.FileMode(0o600)
	defaultArchiveMode  = os.FileMode(0o600)
)

// ArchiveOptions 控制压缩、解压和归档校验的行为。
//
// 零值 ArchiveOptions 的上限字段表示“不限制”，负值会在解析选项时返回
// ErrInvalidOption，不会被静默当作“不限制”。如需默认配额，请先取
// DefaultOptions()，修改后用 WithOptions 整体应用：
//
//	opts := archive.DefaultOptions()
//	opts.MaxFiles = 100
//	err := archive.Zip("src", "dst.zip", archive.WithOptions(opts))
type ArchiveOptions struct {
	// Context 用于取消耗时操作；nil 等价于 context.Background。
	Context context.Context

	// MaxFileSize 限制单个常规文件的字节数，0 表示不限制。
	// 压缩时超限返回 ErrFileSizeExceeded；解压时用于防御压缩炸弹。
	MaxFileSize int64

	// MaxFiles 限制归档条目数量（含目录、符号链接、硬链接），0 表示不限制。
	MaxFiles int

	// MaxTotalSize 限制一次解压写出的常规文件总字节数，0 表示不限制。
	MaxTotalSize int64

	// MaxExtractPathDepth 限制解压条目路径的最大层级（"a/b/c" 为 3 层），
	// 0 表示不限制。只作用于解压。
	MaxExtractPathDepth int

	// ExcludePatterns 按归档内路径排除条目；命中目录时整棵子树都会被跳过。
	// 模式使用 path.Match 语法：包含 "/" 时匹配完整归档路径，否则只匹配
	// 基本名。压缩与解压都会应用该过滤。
	ExcludePatterns []string

	// IncludeOnly 非空时，只处理匹配的常规文件和符号链接；目录仍会被遍历，
	// 以生成父目录。匹配规则与 ExcludePatterns 相同。
	IncludeOnly []string

	// AllowedExtensions 非空时，只处理名称以下列后缀（不区分大小写）结尾的
	// 常规文件，例如 ".go" 或 ".tar.gz"；目录与符号链接不受影响。
	AllowedExtensions []string

	// Symlinks 控制符号链接处理策略，默认 SymlinkPreserve。
	Symlinks SymlinkHandling

	// RejectEscapingSymlinks 为 true 时，压缩阶段会拒绝记录目标为绝对路径
	// 或解析后会逃逸归档根目录的符号链接，避免把危险的链接分发给其他
	// 解压工具。默认 false，保留原始链接目标。
	RejectEscapingSymlinks bool

	// BufferSize 是压缩/解压时复用拷贝缓冲区的大小，0 表示使用默认值。
	BufferSize int

	// ExtractDirMode 是解压时新建目录的权限，默认 0750。
	// 归档自带的目录权限永远不会被信任。
	ExtractDirMode os.FileMode

	// ExtractFileMode 是解压时新建常规文件的权限，默认 0600。
	// 归档自带的文件权限永远不会被信任。
	ExtractFileMode os.FileMode

	// PreserveExecutable 为 true 时，归档中带任一执行位的常规文件会额外
	// 获得属主执行位（ExtractFileMode | 0100），便于恢复脚本。
	PreserveExecutable bool

	// ArchiveFileMode 是压缩完成后归档文件的权限，默认 0600。
	ArchiveFileMode os.FileMode
}

// DefaultOptions 返回一份可以安全修改的默认选项副本。
func DefaultOptions() ArchiveOptions {
	return ArchiveOptions{
		Context:             context.Background(),
		MaxFileSize:         defaultMaxFileSize,
		MaxFiles:            defaultMaxFiles,
		MaxTotalSize:        defaultMaxTotalSize,
		MaxExtractPathDepth: defaultMaxPathDepth,
		Symlinks:            SymlinkPreserve,
		BufferSize:          defaultBufferSize,
		ExtractDirMode:      defaultDirMode,
		ExtractFileMode:     defaultFileMode,
		ArchiveFileMode:     defaultArchiveMode,
	}
}

// ArchiveOption 覆盖一项或多项归档选项。
type ArchiveOption func(*ArchiveOptions)

// WithOptions 用给定的完整选项替换当前选项，常用于从 DefaultOptions 出发
// 构造一组配额。切片字段在应用时会复制，避免调用方后续修改影响内部状态。
func WithOptions(options ArchiveOptions) ArchiveOption {
	copied := options
	copied.ExcludePatterns = append([]string(nil), options.ExcludePatterns...)
	copied.IncludeOnly = append([]string(nil), options.IncludeOnly...)
	copied.AllowedExtensions = append([]string(nil), options.AllowedExtensions...)
	return func(o *ArchiveOptions) {
		*o = copied
	}
}

// WithContext 设置用于取消压缩/解压的上下文。
func WithContext(ctx context.Context) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.Context = ctx
	}
}

// WithMaxFileSize 设置单个文件的最大字节数，0 表示不限制。
func WithMaxFileSize(size int64) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.MaxFileSize = size
	}
}

// WithMaxFiles 设置归档条目的最大数量，0 表示不限制。
func WithMaxFiles(count int) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.MaxFiles = count
	}
}

// WithMaxTotalSize 设置一次解压写出的总字节数上限，0 表示不限制。
func WithMaxTotalSize(size int64) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.MaxTotalSize = size
	}
}

// WithMaxExtractPathDepth 设置解压条目路径的最大层级，0 表示不限制。
func WithMaxExtractPathDepth(depth int) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.MaxExtractPathDepth = depth
	}
}

// WithExcludePatterns 设置排除模式，语法见 ArchiveOptions.ExcludePatterns。
func WithExcludePatterns(patterns ...string) ArchiveOption {
	copied := append([]string(nil), patterns...)
	return func(o *ArchiveOptions) {
		o.ExcludePatterns = append([]string(nil), copied...)
	}
}

// WithIncludeOnly 设置包含白名单，语法见 ArchiveOptions.IncludeOnly。
func WithIncludeOnly(patterns ...string) ArchiveOption {
	copied := append([]string(nil), patterns...)
	return func(o *ArchiveOptions) {
		o.IncludeOnly = append([]string(nil), copied...)
	}
}

// WithAllowedExtensions 设置常规文件扩展名白名单，语法见
// ArchiveOptions.AllowedExtensions。
func WithAllowedExtensions(exts ...string) ArchiveOption {
	copied := append([]string(nil), exts...)
	return func(o *ArchiveOptions) {
		o.AllowedExtensions = append([]string(nil), copied...)
	}
}

// WithSymlinks 设置符号链接处理策略。
func WithSymlinks(handling SymlinkHandling) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.Symlinks = handling
	}
}

// WithRejectEscapingSymlinks 控制压缩阶段是否拒绝绝对路径或逃逸归档根
// 目录的符号链接目标。
func WithRejectEscapingSymlinks(reject bool) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.RejectEscapingSymlinks = reject
	}
}

// WithBufferSize 设置拷贝缓冲区大小，0 表示使用默认值。
func WithBufferSize(size int) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.BufferSize = size
	}
}

// WithExtractDirMode 设置解压时新建目录的权限。
func WithExtractDirMode(mode os.FileMode) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.ExtractDirMode = mode
	}
}

// WithExtractFileMode 设置解压时新建常规文件的权限。
func WithExtractFileMode(mode os.FileMode) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.ExtractFileMode = mode
	}
}

// WithPreserveExecutable 控制是否把归档中的执行位映射为属主执行位。
func WithPreserveExecutable(enabled bool) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.PreserveExecutable = enabled
	}
}

// WithArchiveFileMode 设置压缩产物归档文件的权限。
func WithArchiveFileMode(mode os.FileMode) ArchiveOption {
	return func(o *ArchiveOptions) {
		o.ArchiveFileMode = mode
	}
}

// resolveOptions 应用全部选项并做统一校验。
func resolveOptions(opts ...ArchiveOption) (ArchiveOptions, error) {
	options := DefaultOptions()
	for _, opt := range opts {
		if opt != nil {
			opt(&options)
		}
	}
	if options.Context == nil {
		options.Context = context.Background()
	}
	if err := validateOptions(&options); err != nil {
		return ArchiveOptions{}, err
	}
	return options, nil
}

func validateOptions(o *ArchiveOptions) error {
	switch {
	case o.MaxFileSize < 0:
		return fmt.Errorf("%w: MaxFileSize must not be negative", ErrInvalidOption)
	case o.MaxFiles < 0:
		return fmt.Errorf("%w: MaxFiles must not be negative", ErrInvalidOption)
	case o.MaxTotalSize < 0:
		return fmt.Errorf("%w: MaxTotalSize must not be negative", ErrInvalidOption)
	case o.MaxExtractPathDepth < 0:
		return fmt.Errorf("%w: MaxExtractPathDepth must not be negative", ErrInvalidOption)
	case o.BufferSize < 0:
		return fmt.Errorf("%w: BufferSize must not be negative", ErrInvalidOption)
	}
	if o.BufferSize == 0 {
		o.BufferSize = defaultBufferSize
	}

	modes := []struct {
		name  string
		value *os.FileMode
	}{
		{"ExtractDirMode", &o.ExtractDirMode},
		{"ExtractFileMode", &o.ExtractFileMode},
		{"ArchiveFileMode", &o.ArchiveFileMode},
	}
	for _, mode := range modes {
		*mode.value = mode.value.Perm()
		if *mode.value == 0 {
			return fmt.Errorf("%w: %s must grant at least one permission bit", ErrInvalidOption, mode.name)
		}
	}

	if o.Symlinks < SymlinkPreserve || o.Symlinks > SymlinkError {
		return fmt.Errorf("%w: Symlinks = %d", ErrInvalidOption, int(o.Symlinks))
	}

	patterns := append(append([]string(nil), o.ExcludePatterns...), o.IncludeOnly...)
	for _, pattern := range patterns {
		if pattern == "" {
			return fmt.Errorf("%w: empty glob pattern", ErrInvalidOption)
		}
		if _, err := path.Match(pattern, "probe"); err != nil {
			return fmt.Errorf("%w: bad glob pattern %q: %v", ErrInvalidOption, pattern, err)
		}
	}

	for i, ext := range o.AllowedExtensions {
		ext = strings.ToLower(strings.TrimSpace(ext))
		if ext == "" {
			return fmt.Errorf("%w: empty extension", ErrInvalidOption)
		}
		if !strings.HasPrefix(ext, ".") {
			ext = "." + ext
		}
		o.AllowedExtensions[i] = ext
	}
	return nil
}

// checkContext 返回上下文取消原因，未取消时返回 nil。
func checkContext(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
		return nil
	}
}
