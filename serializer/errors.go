package serializer

import "errors"

// 本包导出的业务错误哨兵。
//
// 这些错误通过 fmt.Errorf 的 %w 包装保留在错误链中，调用方可以用
// errors.Is(err, ErrXXX) 判断失败类别，而不必匹配错误文本。
// 与仓库内其他模块保持一致，公共错误文本使用英文；跨语言调用仍应以
// 哨兵分类，不要匹配文案。
var (
	// ErrEmptyFile 表示读取到的文件内容为空或仅含空白字符。
	ErrEmptyFile = errors.New("empty file content")
	// ErrEmptyData 表示内存反序列化的输入为空或仅含空白字符。
	ErrEmptyData = errors.New("empty input data")
	// ErrFileTooLarge 表示文件或编码结果超过 MaxFileSize。
	ErrFileTooLarge = errors.New("file size exceeds limit")
	// ErrInvalidPath 表示文件路径为空、仅含空白、包含 NUL 字节，或目标
	// 不存在但以路径分隔符结尾。
	ErrInvalidPath = errors.New("invalid file path")
	// ErrInvalidReceiver 表示反序列化目标不是非空指针。
	ErrInvalidReceiver = errors.New("invalid unmarshal target")
	// ErrNonRegularFile 表示目标不是普通文件（例如目录、FIFO 或设备文件）。
	ErrNonRegularFile = errors.New("target is not a regular file")
	// ErrMultipleDocuments 表示 YAML 输入包含多个非空数据文档；尾随空文档不触发。
	ErrMultipleDocuments = errors.New("YAML input contains multiple data documents")
	// ErrYAMLExpansionTooLarge 表示 YAML 锚点/别名展开后的节点数或标量
	// 字节数超过 MaxYAMLExpansion/MaxYAMLExpansionBytes，用于防止
	// “billion laughs”式的内存放大。
	ErrYAMLExpansionTooLarge = errors.New("YAML alias expansion exceeds limit")
	// ErrUnsupportedIndent 表示 YAML 输出使用了不受支持的缩进字符串。
	// goccy/go-yaml 只支持空格缩进，制表符等自定义缩进会返回该错误。
	ErrUnsupportedIndent = errors.New("unsupported indentation")
)
