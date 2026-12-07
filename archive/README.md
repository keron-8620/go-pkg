# archive

`github.com/keron-8620/go-pkg/archive` 提供 zip 与 tar.gz 的安全压缩/解压、
单顶层目录结构校验，以及暂存目录的识别与清理。只依赖标准库。

```go
import "github.com/keron-8620/go-pkg/archive"

err := archive.Zip("src", "dst.zip")
err = archive.Unzip("dst.zip", "out")

err = archive.TarGz("src", "dst.tar.gz")
err = archive.UntarGz("dst.tar.gz", "out")

top, err := archive.ValidateSingleDirZip("a.zip") // 要求恰好一个顶层目录
```

## 安全模型

- 条目名拒绝空串、NUL、绝对路径、盘符、任何 `..` 段；解压时反斜杠统一按
  分隔符处理。父目录逐段 `Lstat`，文件以 `O_NOFOLLOW` 创建，拒绝写入符号
  链接目标（逐段检查与打开之间仍有 TOCTOU 残余窗口，目标目录应只由可信
  进程写入）。
- 解压先在目标同级临时目录完成：目录先 rename 到位，已存在的目标目录改名
  备份后合并（归档内容优先，旧文件中未被覆盖的部分保留），失败回滚。只有
  “目标已有目录 vs 归档同名非目录条目”才返回 `ErrDestinationConflict`。
  同一进程内并发解压到同一目标时提交阶段按目标路径串行化；跨进程并发提交
  通过目标身份检测，发现目标已被替换时保留备份（含标记）并返回
  `ErrDestinationConflict`，不会回滚删除胜者的目录。
- tar.gz 的 tar 结束标记之后只允许 1 MiB 以内的零字节填充；出现非零字节或
  超出上限返回 `ErrTrailingData`，追加的 gzip member 被忽略。
- 符号链接默认保留；目标必须解析到根内，否则 `ErrSymlinkEscapesRoot`。
  可用 `SymlinkSkip` 跳过，或用 `SymlinkError` 直接报错。
- 硬链接支持前向引用；目标必须存在且为普通文件，否则
  `ErrMissingHardlinkTarget` / `ErrUnsupportedEntryType`。自链或环形链返回
  `ErrMissingHardlinkTarget` 并给出链路；链接自身的父路径经过符号链接时与
  普通文件一致返回 `ErrSymlinkEscapesRoot`。FIFO、设备与未知 tar 类型直接
  拒绝。
- 配额：单文件 100 MiB、条目数 10000、解压总量 1 GiB、路径深度 100（均
  默认开启，0 表示不限制）。压缩时先按 stat 大小预检、再按实际读取字节
  复核；解压时 zip 先读 EOCD 预检声明条目数，避免标准库为巨型中央目录
  提前分配内存；tar.gz 中跳过的条目仍会读尽并计入配额，防止过滤器成为
  绕过大小限制的通道。
- 暂存目录通过 `.marker` 文件识别：解压期间持有排他锁（flock /
  LockFileEx / POSIX 记录锁），无锁平台改用 mtime 租约；`CleanupStaging`
  只删除可安全删除且未被使用的目录。限制见 `doc.go`。

## 平台

Linux、macOS、类 BSD 完整支持；Windows 有 CI 覆盖但按实验性对待（创建
符号链接需要相应权限）；plan9、js/wasm 可编译，锁能力依赖租约降级。

## 已知限制

- 不做 fsync，崩溃/断电不在原子性保证内；提交后备份目录的清理是尽力而为。
- zip 的声明条目数不可靠时仍由标准库解析中央目录后再兜底，超大 zip 仍可能
  占用较多内存。
- 解压去重按条目名字节比较；大小写不敏感或 Unicode 归一化的文件系统上，
  仅大小写/规范化形式不同的条目仍可能落到同一路径。
- 只提供路径 API，不支持从 `io.Reader`/`io.Writer` 流式处理，也没有进度回调
  与格式自动嗅探。
- 归档自带的权限与元数据不会被信任或完整还原（仅执行位可按需保留）。
- Windows 设备名、备用数据流（内嵌冒号）与尾随点/空格只在 Windows 上拒绝；
  其他平台按原样保留这些名字。
- zip 的 SFX 前缀、中央目录与 EOCD 之间的数据以及无法识别的结构返回
  `ErrUnsupportedFormat`；EOCD 之后的多余数据返回 `ErrTrailingData`。

## 测试

```sh
export GOCACHE=/tmp/gocache-archive   # 默认缓存目录不可写时
go test -race -count=1 .
go test -run '^$' -fuzz=FuzzNormalizeEntryName -fuzztime=30s .
go vet ./... && gofmt -l .
```

CI 在 Linux 上跑 race 测试、覆盖率门槛、benchmark smoke、跨平台编译
（含 js/wasm）与 5s fuzz，另有 macOS/Windows/JS 测试任务。
