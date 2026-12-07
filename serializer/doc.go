// Package serializer 提供 JSON/YAML 的内存序列化与文件读写。
//
// # 支持的操作
//
//	ReadJSON / WriteJSON / MarshalJSON / UnmarshalJSON
//	ReadYAML / WriteYAML / MarshalYAML / UnmarshalYAML
//
// Read/Write 返回已获知/已写入的字节数与 error；Marshal 返回编码结果与
// error；Unmarshal 只返回 error。失败时的字节数可能为 0，或 Stat/已读取到
// 的大小，便于记录 I/O 规模；调用方应以 error 判断成败。Write 在 rename
// 已提交后同步父目录失败时仍返回 len(data) 和错误：文件内容可能已经更新，
// 错误只表示目录项未确认落盘。
//
// 包职责是序列化 + 受控文件 I/O + YAML 单文档规范化，而不是通用文件库或
// 流式编解码器：复制、删除、遍历目录请使用 fileutils 等工具；大文件流式
// 处理请直接使用 encoding/json 或 goccy/go-yaml。
//
// # 路径
//
// 文件路径可以是相对路径或绝对路径，实际解析遵循操作系统的当前工作目录。
// 本包不提供沙箱、根目录限制或路径遍历防护：路径被视为调用方提供的可信
// 输入。如果路径来自用户输入，调用方必须先自行校验。空路径和包含 NUL
// 字节的路径会被拒绝，并返回包装了 ErrInvalidPath 的错误。写入目标不存在
// 时会自动创建父目录；父目录中的 "."/".." 仅在不会改变内核解析结果时做
// 词法归一化，".." 之前含符号链接的路径保留原样交给操作系统解析。
//
// # 错误分类
//
// 调用方可以用 errors.Is 判断失败类别：
//
//	ErrEmptyFile      读取到的文件为空或仅含空白
//	ErrEmptyData      内存反序列化的输入为空或仅含空白
//	ErrFileTooLarge   文件或编码结果超过 MaxFileSize
//	ErrInvalidPath    路径为空、包含 NUL，或目标不存在但以分隔符结尾
//	ErrInvalidReceiver 反序列化目标不是非空指针
//	ErrNonRegularFile 目标不是普通文件
//	ErrMultipleDocuments YAML 输入包含多个非空数据文档
//	ErrYAMLExpansionTooLarge YAML 别名展开超过节点数或字节数上限
//	ErrUnsupportedIndent YAML 缩进包含非空格字符
//
// 文件不存在/权限不足等系统错误仍保留在错误链中（fs.ErrNotExist、
// fs.ErrPermission、*fs.PathError），上下文取消/超时保留
// context.Canceled/context.DeadlineExceeded。公共错误文本为英文；跨语言
// 调用应以哨兵分类，不要匹配文案。
//
// # 原子写入
//
// WithAtomic(true) 使用目标目录内的唯一临时文件（os.CreateTemp）写入，
// 依次执行 fsync、close、rename，并同步父目录（文件系统不支持目录 fsync
// 时忽略 EINVAL，其余失败返回错误；此时 rename 已提交，写入会同时返回
// len(data) 与错误）。它保证：
//   - 并发写同一路径不会因为共享临时文件名而互相破坏（最后一个 rename
//     获胜，每次写入的内容都是完整的）；
//   - 成功返回后目标文件内容完整；
//   - 在 Unix 上覆盖已有文件时只保留其普通权限位（os.ModePerm）；新文件使用
//     FileMode 且不受 umask 影响；覆盖时 setuid/setgid/sticky 不保留。
//
// 临时文件初始权限为 0600，写入完成、fsync 之前才 chmod 到目标权限，避免
// 半写内容在写入期间被其他用户读取。rename 会创建新 inode：保留普通权限位，
// 但属主和组会变为当前进程用户/组，扩展属性与 ACL 不会保留，
// 已有硬链接仍指向旧 inode。在 Unix 上写入只需要父目录权限，目标文件只读
// 也能被替换；Windows 的 MoveFileEx 替换只读目标会失败，且 setuid/setgid/
// sticky 等 Unix 特殊位没有对应语义：覆盖已有文件时不保留；新建文件按
// FileMode 精确应用（不受 umask 影响），调用方显式设置的特殊位会保留。
// 非原子写新文件仍受 umask 影响。
//
// 非原子写入（默认）先完整编码到内存；目标已存在时以 O_WRONLY 打开
// （不截断），明确不存在时才以 O_CREATE|O_EXCL 创建。打开后复查 context
// 并确认普通文件，成功写完才截断到实际长度。首块写入前取消不会改动已有
// 文件；若目标原本不存在，会尽力删除本次创建的空文件。开始写入后取消或
// 失败时，会尽量截断到实际写入长度，避免旧尾部残留；若截断本身失败，仍
// 可能留下新旧混合内容。非原子写入不调用 fsync，成功返回不保证数据已落盘；
// 对持久性与完整性敏感的场景应开启 Atomic。
//
// 如果目标路径本身是符号链接，原子与非原子写入都会跟随链接写入最终目标，
// 链接本身保持不变；悬空符号链接会返回错误。解析链接与实际 rename 之间
// 存在理论上的 TOCTOU 窗口：本包把路径视为可信输入，不额外锁定链接。
//
// 在 Windows 上，rename 通过 MoveFileEx 替换已有文件，只读目标会失败；目录
// fsync 为 no-op。
//
// # 普通文件限制
//
// 读取和写入只接受普通文件。目录、FIFO、设备文件等会返回
// ErrNonRegularFile：读取和写入都在打开之前先用 os.Stat 检查；Unix 下
// 读取与非原子写都以 O_NONBLOCK 打开，即使路径在 Stat 与 Open 之间被替换
// 为 FIFO 也不会阻塞，打开后还会用 file.Stat 复核。原子写只操作临时文件，
// 不打开目标。非 Unix 平台仍存在极小的替换窗口。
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
// context。取消是协作式的：序列化/反序列化本身不可中断，文件 I/O 在关键
// 边界检查上下文；读取在反序列化完成后、非原子写入在截断后关闭前、原子
// 写入在 rename 前还会再检查一次。耗时超过 deadline 的调用会尽量返回超时，
// 但检查点之后（例如 rename、sync 或 close 期间）到期仍可能成功；需要严格
// 保证时应在上层重试或改用 Atomic。WithTimeout(0) 以及
// Read/Write*WithTimeout 的 timeout <= 0 都表示不设置额外超时。
//
// Read/Write*WithTimeout 还接受 opts ...SerializerOption；timeout > 0 时
// 等价的超时选项最后追加，因此优先于 opts 中的 WithTimeout。
//
// # 默认值
//
//	FileMode               0644
//	DirMode                0755
//	Indent                 0（紧凑 JSON；YAML 使用 goccy 默认缩进）
//	IndentString           ""（YAML 仅支持纯空格）
//	Atomic                 false
//	MaxFileSize            0（不限制）
//	MaxYAMLExpansion       1000000
//	MaxYAMLExpansionBytes  8388608（8 MiB）
//	Timeout                0（不限制）
//	EscapeHTML             true
//
// # JSON 与 YAML 的差异
//
// 两者共享文件、原子写、大小限制和取消语义，但底层实现不同：
//   - JSON 把 null 解码到 map/slice 时会将其置为 nil 并成功；goccy/go-yaml
//     把 null 解码到 mapping 目标时会返回错误。不要依赖 null 的跨格式行为。
//   - YAML 文件/输入必须是单个文档：多个非空数据文档返回
//     ErrMultipleDocuments，尾随空文档按单文档处理；仅注释或仅文档分隔符
//     （如 "---"）返回 ErrEmptyFile/ErrEmptyData。goccy 解析器在空文档之后
//     会丢弃后续数据文档，本包按文档分隔符逐段解析，避免静默丢数据；
//     %YAML/%TAG 指令会与后续文档一起解析，语法错误会换算回原文件行号。
//   - YAML 支持锚点/别名，默认按 AST 估算展开规模：节点数超过
//     MaxYAMLExpansion（默认 1,000,000）或别名展开的标量字节数超过
//     MaxYAMLExpansionBytes（默认 8 MiB）时返回 ErrYAMLExpansionTooLarge。
//     锚点重名时按别名位置之前最近的锚点计算，避免通过末尾重定义绕过
//     上限；估算不等同于 goccy 解码后的精确规模。
//   - YAML 缩进通过 goccy 的 MarshalWithOptions(yaml.Indent(n)) 实现，只支持
//     空格；IndentString 含制表符等非空格字符时返回 ErrUnsupportedIndent。
//   - 本包不提供流式 Encoder/Decoder，大文件会整体编码到内存后写入；需要
//     流式处理时应直接使用 encoding/json 或 goccy/go-yaml。
//   - 本包不提供严格模式（strict/DisallowUnknownFields）：JSON 与 YAML 都
//     忽略目标结构中不存在的字段；需要严格校验时请自行实现或直接使用底层库。
//   - 嵌套深度没有包级上限：encoding/json 与 goccy 各自带有深度保护（分别
//     约 10000 层与 goccy ErrExceededMaxDepth），超限时返回错误而不是栈
//     溢出；但恶意超深输入仍会消耗与深度成正比的内存与 CPU。
//   - 单文档切分基于 goccy 词法器的文档头标记；跨行双引号标量中恰好位于
//     第 0 列的 "---" 会被当作文档分隔符而解析失败。这是 goccy 的既有限制
//     （直接使用 goccy 也无法解析该输入），需要支持时请改写输入。
//
// WithOptions 会归一化零值与负值：FileMode 0 回退 0644、DirMode 0 回退
// 0755、Context 为 nil 时使用 context.Background()、负的 Indent/MaxFileSize/
// Timeout 归零、MaxYAMLExpansion/MaxYAMLExpansionBytes <= 0 回退默认值。
// 注意 WithOptions 是整体替换，EscapeHTML 的零值是 false；需要默认 HTML
// 转义时必须显式写 EscapeHTML: true。
package serializer
