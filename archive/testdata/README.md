# 归档测试样本

`cli.zip` 与 `cli.tar.gz` 由 Python 标准库 `zipfile` / `tarfile` 生成（第三方写入器，用于验证与 Go
标准库实现的互操作），内容固定、时间戳固定为 2020-01-01。样本包含：

- 顶层目录 `sample/`，子目录 `sample/sub/`；
- 文本文件 `sample/hello.txt`、二进制文件 `sample/sub/data.bin`（0–255 字节）；
- 可执行文件 `sample/exec.sh`（0755）；
- 符号链接 `sample/link.txt -> hello.txt`；
- tar.gz 额外包含硬链接 `sample/hard.txt -> sample/hello.txt`。

重新生成可参考仓库历史中的生成脚本；不要手动修改这些二进制样本。
