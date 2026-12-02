# serializer

通用 JSON/YAML 序列化与文件读写工具包，模块路径：

```text
github.com/keron-8620/go-pkg/serializer
```

包名为 `serializer`，可直接导入：

```go
import "github.com/keron-8620/go-pkg/serializer"
```

## 能力概览

| 函数 | 说明 |
| --- | --- |
| `ReadJSON(path, v, opts...)` / `ReadYAML(...)` | 读取并反序列化文件；`Read*WithTimeout` 是带超时的便捷封装 |
| `WriteJSON(path, data, opts...)` / `WriteYAML(...)` | 序列化后写入文件；默认非原子，`WithAtomic(true)` 开启安全原子写入 |
| `MarshalJSON(data, opts...)` / `MarshalYAML(...)` | 内存序列化，返回 `[]byte` 与非 nil 的 `SerializeResult` |
| `UnmarshalJSON(data, v, opts...)` / `UnmarshalYAML(...)` | 内存反序列化，返回非 nil 的 `SerializeResult` |
| `ReadJSON`/`WriteJSON` 等 | `ReadResult`、`WriteResult`、`SerializeResult` 是同一 `Result` 的别名，失败时也非 nil |

## 常用选项

| 选项 | 默认值 | 说明 |
| --- | --- | --- |
| `WithAtomic(bool)` | `false` | 同目录唯一临时文件 + `fsync` + `rename`；并发写同一路径安全 |
| `WithMaxFileSize(int64)` | `0`（不限制） | 读写文件大小上限；读取用 `io.LimitReader` 防 TOCTOU，写入在打开目标前检查 |
| `WithTimeout(time.Duration)` | `0`（不限制） | 派生带截止时间的 context；取消是协作式的 |
| `WithContext(ctx)` | `context.Background()` | 协作式取消 |
| `WithFileMode(os.FileMode)` | `0644` | 新建文件权限；原子写覆盖已有文件时保留原权限 |
| `WithDirMode(os.FileMode)` | `0755` | 创建父目录的权限 |
| `WithIndent(int)` | `0` | JSON 缩进空格数；`WithIndentString` 可指定 `"\t"` 等自定义缩进 |
| `WithEscapeHTML(bool)` | `true` | JSON 是否转义 `<`、`>`、`&` |
| `WithOptions(SerializerOptions)` | - | 整体替换配置；请以 `DefaultOptions()` 返回值为基础修改，之后传入的选项仍会覆盖对应字段 |

`DefaultOptions()` 返回默认选项的副本，可配合 `WithOptions` 一次性传入整组配置；`SerializerOption` 也可直接复用。

## 行为与约束

- 路径允许相对/绝对路径，仅拒绝空路径、纯空白和 NUL 字节。本包不提供沙箱或路径遍历防护，不可信路径需调用方自行校验。
- `WithAtomic(true)` 覆盖已有文件时保留权限位；写入失败会清理临时文件。非原子写入先完整编码到内存，编码失败或大小超限不会截断原文件，但磁盘写入失败仍可能留下部分内容。
- 目标是符号链接时，原子与非原子写入都跟随链接写入最终目标，链接本身保持不变；悬空链接返回错误。
- 读取时先 `Stat` 检查目录和大小，再用 `io.LimitReader` 限制实际读取量；空文件或纯空白内容返回错误。
- 所有返回的 `error` 都可用 `errors.Is` 检查底层原因（如 `fs.ErrNotExist`、`fs.ErrPermission`、`context.Canceled`、`context.DeadlineExceeded`）。
- `Result.Duration` 在 JSON 中编码为纳秒整数，在 YAML 中由 goccy/go-yaml 编码为 `1ms` 这类可读字符串。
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

	result, err := serializer.WriteJSON(path, map[string]any{
		"name": "demo",
		"port": 8080,
	}, serializer.WithAtomic(true), serializer.WithIndent(2))
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("written=%d bytes success=%t", result.Size, result.Success)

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
