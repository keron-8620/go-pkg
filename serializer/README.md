# serializer

通用 JSON/YAML 序列化与文件读写工具包，模块路径：

```text
github.com/keron-8620/go-pkg/serializer
```

English documentation: [README.en.md](README.en.md)。

包名为 `serializer`，可直接导入：

```go
import "github.com/keron-8620/go-pkg/serializer"
```

## 能力概览

| 函数 | 说明 |
| --- | --- |
| `ReadJSON(path, v, opts...)` / `ReadYAML(...)` | 读取并反序列化文件，返回已读取字节数与 `error`；`Read*WithTimeout(path, v, timeout, opts...)` 是带超时的便捷封装 |
| `WriteJSON(path, data, opts...)` / `WriteYAML(...)` | 序列化后写入文件，返回已写入字节数与 `error`；默认非原子，`WithAtomic(true)` 开启安全原子写入；`Write*WithTimeout(path, data, timeout, opts...)` 是带超时的便捷封装 |
| `MarshalJSON(data, opts...)` / `MarshalYAML(...)` | 内存序列化，返回 `[]byte` 与 `error` |
| `UnmarshalJSON(data, v, opts...)` / `UnmarshalYAML(...)` | 内存反序列化，只返回 `error` |

## 常用选项

| 选项 | 默认值 | 说明 |
| --- | --- | --- |
| `WithAtomic(bool)` | `false` | 同目录唯一临时文件 + `fsync` + `rename`；并发写同一路径安全；Unix 上可替换只读目标，Windows 上只读目标会失败 |
| `WithMaxFileSize(int64)` | `0`（不限制） | 读写文件大小上限；读取用 `io.LimitReader` 防 TOCTOU，写入在打开目标前检查 |
| `WithTimeout(time.Duration)` | `0`（不限制） | 派生带截止时间的 context；取消是协作式的；`0`/负数表示不设置超时 |
| `WithContext(ctx)` | `context.Background()` | 协作式取消 |
| `WithFileMode(os.FileMode)` | `0644` | 新建文件权限（原子写精确应用、不受 umask 影响）；Unix 原子写覆盖已有文件时只保留普通权限位，不保留 setuid/setgid/sticky |
| `WithDirMode(os.FileMode)` | `0755` | 创建父目录的权限 |
| `WithIndent(int)` | `0` | JSON 缩进空格数，也用于 YAML；YAML 只支持空格，`0` 使用格式默认缩进 |
| `WithIndentString(string)` | `""` | 自定义缩进字符串；JSON 支持 `"\t"` 等任意字符串，YAML 仅支持纯空格，否则返回 `ErrUnsupportedIndent` |
| `WithMaxYAMLExpansion(int)` | `1000000` | YAML 锚点/别名展开的估算节点数上限，超限返回 `ErrYAMLExpansionTooLarge`；估算值不等同于解码后的精确大小 |
| `WithMaxYAMLExpansionBytes(int64)` | `8388608`（8 MiB） | 别名展开后累计的标量字节数上限，防止少量别名引用超大标量造成放大；普通文档（无别名）不受影响 |
| `WithEscapeHTML(bool)` | `true` | JSON 是否转义 `<`、`>`、`&` |
| `WithOptions(SerializerOptions)` | - | 整体替换配置；`FileMode`/`DirMode` 为 0 时回退默认值，`Context` 为 nil 时使用 `context.Background()`，负的 `Indent`/`MaxFileSize`/`Timeout` 归零，`MaxYAMLExpansion`/`MaxYAMLExpansionBytes<=0` 回退默认值；注意 `EscapeHTML` 零值是 `false`，需要默认转义时必须显式写 `EscapeHTML: true`；之后传入的选项仍会覆盖对应字段 |

`DefaultOptions()` 返回默认选项的副本，可配合 `WithOptions` 一次性传入整组配置；`SerializerOption` 也可直接复用。

## 行为与约束

- 路径允许相对/绝对路径，仅拒绝空路径、纯空白和 NUL 字节。本包不提供沙箱或路径遍历防护，不可信路径需调用方自行校验。
- 目标不存在时会自动创建父目录。父目录中的 `.`/`..` 只在不会改变内核解析结果时做词法归一化（避免为不存在的中间目录建目录）；`..` 之前含符号链接时保留原路径，由操作系统解析。
- `WithAtomic(true)` 在 Unix 上覆盖已有文件时保留普通权限位（不保留 setuid/setgid/sticky）；临时文件写入完成前保持 `0600`，写入并 `chmod` 后才 `fsync`/`rename`。rename 会创建新 inode，属主和组会变为当前进程用户/组，ACL/xattr 不保留，已有硬链接仍指向旧 inode；Unix 上写入只需父目录权限，目标文件只读也能被替换；原子新文件不受 umask 影响。写入失败会清理临时文件。Windows 的 `MoveFileEx` 替换只读目标会失败，setuid/setgid/sticky 也没有对应语义；目录 `fsync` 为 no-op。Unix 上目录 `fsync` 返回 `EINVAL`（文件系统不支持）时忽略该错误，其余同步错误仍返回；此时 rename 已提交，目标内容已是新数据，写入会返回实际字节数 `len(data)` 和该错误。
- 非原子写入（默认）先完整编码到内存；目标已存在时以 `O_WRONLY` 打开（不截断），明确不存在时才以 `O_CREATE|O_EXCL` 创建。复查 context 并确认普通文件后写入，成功写完才截断到实际长度。首块写入前取消不会改动已有文件；若目标原本不存在，会尽力删除本次创建的空文件。开始写入后取消或失败时，会尽量截断到实际写入长度，避免旧尾部残留；若截断本身失败，仍可能留下新旧混合内容。编码失败或大小超限不会截断原文件。非原子写入不调用 `fsync`，成功返回不保证数据已落盘；对持久性敏感时应开启 `WithAtomic(true)`。
- 目标是符号链接时，原子与非原子写入都跟随链接写入最终目标，链接本身保持不变；悬空链接返回错误。与同仓库 `fileutils` 模块有意不同：`fileutils.CopyFile`/`WriteReaderToFile`/`Move` 会替换目标链接本身，本包则跟随链接写入；混用两个模块时请注意这一差异。
- 读取会先 `Stat` 检查目录/普通文件类型并用 `Stat` 大小做上限预检，再用 `io.LimitReader` 限制实际读取量；写入不读取目标大小（目标可能不存在），而是在完整编码后、打开目标前检查编码结果长度。空文件或纯空白内容返回错误。目录、FIFO、设备文件返回 `ErrNonRegularFile`；目标不存在且路径以路径分隔符结尾时返回 `ErrInvalidPath`，不会先创建父目录再失败。Unix 下读取与非原子写都以 `O_NONBLOCK` 打开（原子写只创建临时文件），即使路径在 `Stat` 与 `Open` 之间被替换为 FIFO 也不会阻塞，打开后还会复核；非 Unix 平台仍存在极小的替换窗口。
- 所有返回的 `error` 都可用 `errors.Is` 检查底层原因（如 `fs.ErrNotExist`、`fs.ErrPermission`、`context.Canceled`、`context.DeadlineExceeded`）；文件不存在时错误链保留原始 `*fs.PathError`。
- 业务错误哨兵：`ErrEmptyFile`、`ErrEmptyData`、`ErrFileTooLarge`、`ErrInvalidPath`、`ErrInvalidReceiver`、`ErrNonRegularFile`、`ErrMultipleDocuments`、`ErrYAMLExpansionTooLarge`、`ErrUnsupportedIndent`，可用 `errors.Is` 分类。公共错误文本为英文；跨语言调用建议以哨兵分类，不要匹配文案。
- 本包不提供严格模式（strict/DisallowUnknownFields）：JSON 与 YAML 都忽略目标结构中不存在的字段；需要严格校验时请自行实现或直接使用底层库。
- JSON 数字解码到 `interface{}` 时使用 `float64`，整数超过 2^53 会丢失精度；需要精确整数时请使用 `encoding/json` 的 `UseNumber`、`json.Number` 或具体类型字段，本包不改变该行为。
- UTF-8 BOM 是底层库行为：JSON 会解码失败；YAML 不会报错，而是把 BOM 当作第一个键名的一部分（如 `\ufeffkey`），导致按 `key` 访问失败。本包不做 BOM 剥离。
- 嵌套深度没有包级上限：`encoding/json` 与 goccy 各自带有深度保护（分别约 10000 层与 goccy `ErrExceededMaxDepth`），超限时返回错误而不是栈溢出；恶意超深输入仍会消耗与深度成正比的内存与 CPU。
- 单文档切分基于 goccy 词法器的文档头标记；跨行双引号标量中恰好位于第 0 列的 `---` 会被当作文档分隔符而解析失败。这是 goccy 的既有限制（直接使用 goccy 也无法解析该输入），需要支持时请改写输入。
- `Read/Write*WithTimeout(path, ..., timeout, opts...)` 的 `timeout<=0` 与 `WithTimeout(0)` 一致，表示不设置额外超时；`timeout>0` 时超时选项最后追加，优先于 `opts` 里的 `WithTimeout`。读取在反序列化完成后、非原子写入在截断后关闭前、原子写入在 rename 前会再次检查 context。超过 deadline 的调用会尽量返回超时，但检查点之后（rename/sync/close 期间）到期仍可能成功。
- YAML 文件/输入必须是单个文档：多个非空数据文档返回 `ErrMultipleDocuments`，尾随空文档按单文档处理；仅注释、仅 `---` 或仅 `...` 返回 `ErrEmptyFile`/`ErrEmptyData`。goccy 解析器在空文档之后会丢弃后续数据文档，本包按文档分隔符逐段解析，避免静默丢数据；`%YAML`/`%TAG` 指令会归入后续文档，语法错误会换算回原文件行号。JSON 把 `null` 解码到 map/slice 时置 nil 并成功；goccy/go-yaml 把 `null` 解码到 mapping 目标会报错。
- YAML 锚点/别名默认按 AST 估算展开规模：节点数超过 `MaxYAMLExpansion`（默认 1,000,000）或别名展开的标量字节数超过 `MaxYAMLExpansionBytes`（默认 8 MiB）时返回 `ErrYAMLExpansionTooLarge`。字节预算只统计别名实际引用的内容，普通文档不受影响；锚点重名时按别名位置之前最近的锚点计算，避免通过末尾重定义绕过上限。估算不等同于解码后的精确大小。YAML 缩进通过 `yaml.MarshalWithOptions(yaml.Indent(n))` 实现，只支持空格；`IndentString` 含非空格字符时返回 `ErrUnsupportedIndent`。
- 本包不提供流式 Encoder/Decoder，读写都会把完整内容放入内存；大文件或流式场景请直接使用 `encoding/json` 或 `goccy/go-yaml`。
- 并发写同一路径建议开启 `WithAtomic(true)`：最后一次 rename 获胜，每次读到的都是某次完整写入的内容。

## 示例

```go
package main

import (
	"errors"
	"io/fs"
	"log"

	"github.com/keron-8620/go-pkg/serializer"
)

func main() {
	path := "config.json"

	written, err := serializer.WriteJSON(path, map[string]any{
		"name": "demo",
		"port": 8080,
	}, serializer.WithAtomic(true), serializer.WithIndent(2))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("written=%d bytes", written)

	var cfg map[string]any
	if _, err := serializer.ReadJSON(path, &cfg, serializer.WithMaxFileSize(1<<20)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			log.Fatal("配置文件不存在")
		}
		log.Fatal(err)
	}
}
```

## 测试

```bash
cd serializer
go test -race ./...
go test -cover ./...
```
