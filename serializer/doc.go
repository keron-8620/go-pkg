// Package serializer 提供 JSON/YAML 的内存序列化与文件读写。
//
// # 支持的操作
//
//	ReadJSON / WriteJSON / MarshalJSON / UnmarshalJSON
//	ReadYAML / WriteYAML / MarshalYAML / UnmarshalYAML
//
// 每次调用都会返回一个 Result（ReadResult/WriteResult/SerializeResult 是
// 同一结构的别名），其中包含路径、大小、耗时、成功标志和错误信息。即使
// 失败，Result 也非 nil。
//
// # 路径
//
// 文件路径可以是相对路径或绝对路径，实际解析遵循操作系统的当前工作目录。
// 本包不提供沙箱、根目录限制或路径遍历防护：路径被视为调用方提供的可信
// 输入。如果路径来自用户输入，调用方必须先自行校验。空路径和包含 NUL
// 字节的路径会被拒绝。
//
// # 原子写入
//
// WithAtomic(true) 使用目标目录内的唯一临时文件（os.CreateTemp）写入，
// 依次执行 fsync、close、rename，并尽力同步父目录。它保证：
//   - 并发写同一路径不会因为共享临时文件名而互相破坏（最后一个 rename
//     获胜，每次写入的内容都是完整的）；
//   - 成功返回后目标文件内容完整；
//   - 覆盖已有文件时保留其权限位，新文件使用 FileMode。
//
// 非原子写入（默认）先完整编码到内存，再以 O_TRUNC 打开目标文件；编码
// 失败或大小超限不会截断文件，但磁盘写入失败可能留下部分内容。对完整性
// 敏感的场景应开启 Atomic。
//
// 如果目标路径本身是符号链接，原子与非原子写入都会跟随链接写入最终目标，
// 链接本身保持不变；悬空符号链接会返回错误。
//
// 在 Windows 上，rename 通过 MoveFileEx 替换已有文件；目录 fsync 为 no-op。
//
// # 文件大小限制
//
// MaxFileSize > 0 时：读取先检查 Stat，再用 io.LimitReader 防止文件在
// Stat 之后增长（TOCTOU）；写入在打开目标文件之前检查编码后的大小。
// 0 表示不限制。内存序列化不受该限制。
//
// # 上下文与超时
//
// 所有 API 都接受 WithContext；WithTimeout > 0 会派生带截止时间的
// context。取消是协作式的：序列化/反序列化本身不可中断，文件 I/O 在每次
// 读写前检查上下文。WithTimeout(0)（默认）表示不设置额外超时。
//
// # 默认值
//
//	FileMode     0644
//	DirMode      0755
//	Indent       0（紧凑 JSON）
//	Atomic       false
//	MaxFileSize  0（不限制）
//	Timeout      0（不限制）
//	EscapeHTML   true
//
// Result.Duration 使用 time.Duration：JSON 编码为纳秒整数，YAML 由
// goccy/go-yaml 编码为可读的时长字符串（例如 "1ms"）。
package serializer
