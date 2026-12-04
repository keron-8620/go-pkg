package serializer

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

// ReadYAML 读取并解析 YAML 文件。
//
// 第一个返回值是已获知的数据字节数（成功时为实际读取长度，失败时可能为 0
// 或部分大小）。YAML 文件必须是单个文档：多个非空数据文档返回
// ErrMultipleDocuments，尾随空文档按单文档处理；仅注释或仅文档分隔符的
// 内容返回 ErrEmptyFile。错误链中保留 fs.ErrNotExist、context.Canceled、
// context.DeadlineExceeded 等系统/上下文错误。
func ReadYAML(filePath string, v any, opts ...SerializerOption) (int64, error) {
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

	node, err := parseYAMLDocument(data)
	switch {
	case errors.Is(err, ErrEmptyData):
		err = fmt.Errorf("path=%s: %w", filePath, ErrEmptyFile)
	case errors.Is(err, ErrMultipleDocuments):
		err = fmt.Errorf("path=%s: %w", filePath, ErrMultipleDocuments)
	case err != nil:
		err = fmt.Errorf("parse YAML, path=%s: %w", filePath, err)
	}
	if err != nil {
		return size, err
	}
	if yamlMayContainAlias(data) {
		if err := validateYAMLExpansion(node, options.MaxYAMLExpansion, options.MaxYAMLExpansionBytes); err != nil {
			return size, fmt.Errorf("parse YAML, path=%s: %w", filePath, err)
		}
	}

	if err := yaml.NodeToValue(node, v); err != nil {
		return size, fmt.Errorf("parse YAML, path=%s: %w", filePath, err)
	}
	if err := checkContext(ctx); err != nil {
		return size, err
	}

	return size, nil
}

// WriteYAML 将数据序列化为 YAML 并写入文件。
//
// 第一个返回值是已写入/已编码的字节数，失败时可能为 0 或已写入的部分大小。
// 数据会先完整编码到内存并检查 MaxFileSize，然后才打开目标文件。YAML 输出
// 支持空格缩进（WithIndent 或纯空格的 WithIndentString）；制表符等非空格
// 缩进返回 ErrUnsupportedIndent。
func WriteYAML(filePath string, data any, opts ...SerializerOption) (int64, error) {
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return 0, err
	}
	if err := validatePath(filePath); err != nil {
		return 0, err
	}

	encoded, err := marshalYAMLBytes(data, options)
	if err != nil {
		return 0, fmt.Errorf("marshal YAML: %w", err)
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

// MarshalYAML 将数据序列化为 YAML 字节。
//
// YAML 输出支持空格缩进；IndentString 非空且包含非空格字符时返回包装了
// ErrUnsupportedIndent 的错误。
func MarshalYAML(data any, opts ...SerializerOption) ([]byte, error) {
	options := applyOptions(opts...)
	ctx, cancel := options.withContext()
	defer cancel()

	if err := checkContext(ctx); err != nil {
		return nil, err
	}

	encoded, err := marshalYAMLBytes(data, options)
	if err != nil {
		return nil, fmt.Errorf("marshal YAML: %w", err)
	}
	if err := checkContext(ctx); err != nil {
		return nil, err
	}

	return encoded, nil
}

// UnmarshalYAML 将 YAML 字节反序列化到 v。
//
// 输入必须是单个文档：空/纯空白/仅注释返回 ErrEmptyData，多个非空数据
// 文档返回 ErrMultipleDocuments，尾随空文档按单文档处理。
func UnmarshalYAML(data []byte, v any, opts ...SerializerOption) error {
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

	node, err := parseYAMLDocument(data)
	switch {
	case errors.Is(err, ErrEmptyData):
		err = fmt.Errorf("input: %w", ErrEmptyData)
	case errors.Is(err, ErrMultipleDocuments):
		err = fmt.Errorf("input: %w", ErrMultipleDocuments)
	case err != nil:
		err = fmt.Errorf("unmarshal YAML: %w", err)
	}
	if err != nil {
		return err
	}
	if yamlMayContainAlias(data) {
		if err := validateYAMLExpansion(node, options.MaxYAMLExpansion, options.MaxYAMLExpansionBytes); err != nil {
			return fmt.Errorf("unmarshal YAML: %w", err)
		}
	}

	if err := checkContext(ctx); err != nil {
		return err
	}
	if err := yaml.NodeToValue(node, v); err != nil {
		return fmt.Errorf("unmarshal YAML: %w", err)
	}
	if err := checkContext(ctx); err != nil {
		return err
	}

	return nil
}

// marshalYAMLBytes 将数据编码为 YAML 字节。
//
// goccy/go-yaml 只支持空格缩进；Indent/IndentString 都为空时使用编码器
// 默认值（2 个空格）。非空格的自定义缩进会明确报错，而不是被静默忽略。
func marshalYAMLBytes(data any, options SerializerOptions) ([]byte, error) {
	indent := options.indentString()
	if indent == "" {
		return yaml.Marshal(data)
	}
	if strings.Trim(indent, " ") != "" {
		return nil, newDetailError(
			fmt.Sprintf("YAML indentation must consist of spaces, indent=%q", indent),
			ErrUnsupportedIndent,
		)
	}

	return yaml.MarshalWithOptions(data, yaml.Indent(len(indent)))
}

// parseYAMLDocument 解析 YAML 并返回唯一的数据文档节点。
//
// goccy 的 parser 在遇到空文档（例如只有注释或只有 "---" 的文档）后会
// 丢弃其后的数据文档：输入 "key: value\n---\n# comment\n---\nother: x"
// 只返回两个文档，且第二个为空，other 被静默丢失。为此本函数先按顶层
// "---" 标记把输入切成独立片段，再逐段解析：空文档只影响自身片段，后续
// 数据文档仍会被统计。这样既能取到首个数据文档，也能在出现多个数据文档
// 时可靠地返回 ErrMultipleDocuments，而不是静默解码错误内容。
// yamlSegment 是一个文档片段及其在原始输入中的起始行（1 起）。
type yamlSegment struct {
	data []byte
	line int
}

func parseYAMLDocument(data []byte) (ast.Node, error) {
	segments := splitYAMLDocuments(data)

	var first ast.Node
	documents := 0
	for _, segment := range segments {
		if !yamlSegmentNeedsParse(segment.data) {
			continue
		}
		node, err := parseYAMLSegment(segment)
		if err != nil {
			return nil, err
		}
		if node == nil {
			continue
		}
		documents++
		if documents > 1 {
			return nil, ErrMultipleDocuments
		}
		first = node
	}
	if documents == 0 {
		return nil, ErrEmptyData
	}

	return first, nil
}

// splitYAMLDocuments 按顶层文档头标记切分输入。
//
// 只有词法分析器识别为 DocumentHeaderType 的 "---" 才会成为边界，因此
// 块标量、引号字符串中的 "---" 不会被误切。第一段如果只包含注释、空白
// 或指令，会并入第一个带 "---" 的片段，保证指令/注释仍与文档一起解析。
// 后续文档前的 %YAML/%TAG 指令也会归入该文档片段，避免指令落在前一段末尾
// 被解析器当成“文档结束后出现指令”的语法错误。
func splitYAMLDocuments(data []byte) []yamlSegment {
	headers, directives, ends, lineOffsets := yamlDocumentMarkers(data)
	if len(headers) == 0 {
		return []yamlSegment{{data: data, line: 1}}
	}

	prefixHasData := false
	if headers[0] > 0 {
		prefix := yamlSegment{data: data[:headers[0]], line: 1}
		if len(bytes.TrimSpace(prefix.data)) > 0 {
			// 解析失败或只有指令/注释时把前缀并入首段，让完整解析报告
			// 真实错误；只有确实解析出数据节点时才把前缀视为独立文档。
			if node, err := parseYAMLSegment(prefix); err == nil && node != nil {
				prefixHasData = true
			}
		}
	}

	starts := make([]int, len(headers))
	copy(starts, headers)
	directiveIndex := 0
	for i := 1; i < len(headers); i++ {
		for directiveIndex < len(directives) && directives[directiveIndex] <= headers[i-1] {
			directiveIndex++
		}
		if directiveIndex < len(directives) &&
			directives[directiveIndex] < headers[i] &&
			yamlDirectiveCanStartDocument(data, headers[i-1], directives[directiveIndex], ends) {
			starts[i] = directives[directiveIndex]
		}
	}

	segments := make([]yamlSegment, 0, len(headers)+1)
	if prefixHasData {
		segments = append(segments, yamlSegment{data: data[:headers[0]], line: 1})
	}
	for i := range headers {
		start := starts[i]
		if i == 0 && !prefixHasData {
			start = 0
		}
		end := len(data)
		if i+1 < len(headers) {
			end = starts[i+1]
		}
		if end > start {
			segments = append(segments, yamlSegment{
				data: data[start:end],
				line: yamlLineAt(lineOffsets, start),
			})
		}
	}

	return segments
}

// yamlSegmentNeedsParse 判断片段是否可能包含数据。
//
// 纯 "---"、注释、空白和 "..." 组成的片段必然没有数据；批量空文档时跳过
// 这些片段的解析，避免每个分隔符都进入一次 goccy parser。只要出现非标记
// 内容（包括指令、块标量指示符）就返回 true，保证语法错误仍由解析器报告。
func yamlSegmentNeedsParse(data []byte) bool {
	hasHeader := false
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		trimmed := strings.TrimSpace(string(line))
		switch {
		case trimmed == "", trimmed == "...":
			continue
		case trimmed == "---":
			hasHeader = true
		case strings.HasPrefix(trimmed, "#"):
			continue
		default:
			return true
		}
	}

	return !hasHeader
}

// parseYAMLSegment 解析单个片段，返回其中的数据文档节点（没有则 nil）。
func parseYAMLSegment(segment yamlSegment) (ast.Node, error) {
	data := segment.data
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	file, err := parser.ParseBytes(data, 0)
	if err != nil {
		return nil, wrapYAMLSegmentError(err, segment.line)
	}

	var first ast.Node
	documents := 0
	for _, doc := range file.Docs {
		if doc.Body == nil {
			continue
		}
		switch doc.Body.(type) {
		case *ast.DirectiveNode, *ast.CommentGroupNode:
			continue
		}
		documents++
		if documents > 1 {
			return nil, ErrMultipleDocuments
		}
		first = doc.Body
	}

	return first, nil
}

// wrapYAMLSegmentError 把片段内的解析错误转换为原始输入中的绝对位置。
//
// goccy 的 *yaml.SyntaxError 只包含片段内的行号；逐段解析后直接返回会让
// 调用方看到错误的行号。这里根据片段起始行重写为 “line N, column M”
// 形式的英文位置。
func wrapYAMLSegmentError(err error, startLine int) error {
	var syntaxErr *yaml.SyntaxError
	if errors.As(err, &syntaxErr) &&
		syntaxErr.Token != nil && syntaxErr.Token.Position != nil {
		line := startLine + syntaxErr.Token.Position.Line - 1
		if line < 1 {
			line = startLine
		}

		return &yamlSyntaxError{
			line:    line,
			column:  syntaxErr.Token.Position.Column,
			message: syntaxErr.Message,
			err:     err,
		}
	}
	if startLine > 1 {
		return fmt.Errorf("YAML segment start line=%d: %w", startLine, err)
	}

	return err
}

// yamlSyntaxError 是带原始文件绝对位置的 YAML 语法错误。
type yamlSyntaxError struct {
	line    int
	column  int
	message string
	err     error
}

func (e *yamlSyntaxError) Error() string {
	if e.column > 0 {
		return fmt.Sprintf("line %d, column %d: %s", e.line, e.column, e.message)
	}

	return fmt.Sprintf("line %d: %s", e.line, e.message)
}

func (e *yamlSyntaxError) Unwrap() error { return e.err }

// yamlDocumentMarkers 返回顶层文档头、指令、显式结束标记所在行的字节偏移，
// 以及每行起始偏移。lineOffsets 用于把任意标记偏移 O(log n) 换算为行号，
// 避免逐段从文件头重新计数造成大量空文档时的二次复杂度。
func yamlDocumentMarkers(data []byte) (headers, directives, ends, lineOffsets []int) {
	lineOffsets = yamlLineOffsets(data)
	tokens := lexer.Tokenize(string(data))
	headers = make([]int, 0, 4)
	directives = make([]int, 0, 2)
	ends = make([]int, 0, 2)
	for _, tk := range tokens {
		if tk.Position == nil {
			continue
		}
		line := tk.Position.Line
		if line < 1 || line > len(lineOffsets) {
			continue
		}
		switch tk.Type {
		case token.DocumentHeaderType:
			headers = append(headers, lineOffsets[line-1])
		case token.DirectiveType:
			directives = append(directives, lineOffsets[line-1])
		case token.DocumentEndType:
			ends = append(ends, lineOffsets[line-1])
		}
	}

	return headers, directives, ends, lineOffsets
}

// yamlDirectiveCanStartDocument 判断 headerStart 与 directiveStart 之间的内容
// 是否只含空白/注释/指令/文档标记。
//
// YAML 指令只能出现在文档开头（首个 "---" 前，或显式 "..." 结束后）。如果
// 指令前已有数据（例如第二文档写了一半又出现 %YAML），就不能把该指令前移
// 到下一个文档，否则会把语法错误误判成“输入包含多个数据文档”。这里用词法
// 分析器给出的显式结束标记定位最后一个文档边界，再检查其后的行。
func yamlDirectiveCanStartDocument(data []byte, headerStart, directiveStart int, ends []int) bool {
	from := headerStart
	for _, end := range ends {
		if end >= from && end < directiveStart {
			from = end
		}
	}

	for _, line := range bytes.Split(data[from:directiveStart], []byte{'\n'}) {
		trimmed := strings.TrimSpace(string(line))
		if trimmed == "" ||
			trimmed == "---" ||
			trimmed == "..." ||
			strings.HasPrefix(trimmed, "#") ||
			strings.HasPrefix(trimmed, "%") {
			continue
		}

		return false
	}

	return true
}

// yamlLineAt 返回行起始偏移对应的 1 起行号。
//
// lineOffsets 由 yamlLineOffsets 生成且按升序排列；offset 必须是一个行起始
// 偏移（文档头/指令/结束标记均由行长换算而来）。
func yamlLineAt(lineOffsets []int, offset int) int {
	return sort.SearchInts(lineOffsets, offset) + 1
}

// yamlLineOffsets 返回每行起始字节的偏移；行号从 1 开始。
func yamlLineOffsets(data []byte) []int {
	offsets := []int{0}
	for i, b := range data {
		if b == '\n' {
			offsets = append(offsets, i+1)
		}
	}

	return offsets
}

// ReadYAMLWithTimeout 带超时读取 YAML 文件。
//
// opts 先应用；timeout > 0 时再追加 WithTimeout(timeout)。timeout <= 0
// 表示不设置额外超时，此时 opts 完全按传入值生效。
func ReadYAMLWithTimeout(filePath string, v any, timeout time.Duration, opts ...SerializerOption) (int64, error) {
	return ReadYAML(filePath, v, appendTimeoutOption(opts, timeout)...)
}

// WriteYAMLWithTimeout 带超时写入 YAML 文件。
//
// opts 先应用；timeout > 0 时再追加 WithTimeout(timeout)。timeout <= 0
// 表示不设置额外超时，此时 opts 完全按传入值生效。
func WriteYAMLWithTimeout(filePath string, data any, timeout time.Duration, opts ...SerializerOption) (int64, error) {
	return WriteYAML(filePath, data, appendTimeoutOption(opts, timeout)...)
}
