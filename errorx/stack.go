package errorx

import (
	"runtime"
	"strconv"
	"strings"
)

// maxStackDepth 限制单次调用栈捕获的最大帧数，避免深递归场景下的无界分配。
const maxStackDepth = 64

// captureStack 捕获当前调用栈的 PC 列表。
//
// skip 表示需要跳过 captureStack 调用方之上的帧数：skip 为 0 时首个帧是
// captureStack 的调用方（通常是 newError），调用方通过传入不同的 skip 值
// 保证 Stack() 返回的首帧始终是业务调用方。
//
// 采用 runtime.Callers 而非第三方堆栈库：
//   - 不引入额外依赖，避免传递依赖（如已归档的 github.com/pkg/errors）；
//   - 抓栈位置可控，修复 FromDBError 等内部函数栈顶帧错误的问题。
//
//go:noinline
func captureStack(skip int) []uintptr {
	// 先写入固定大小数组，再按实际帧数拷贝一份精确大小的切片，
	// 避免为栈保留 64 帧（约 512B）的过度分配。
	var pcs [maxStackDepth]uintptr
	// runtime.Callers 的 skip：0 表示 runtime.Callers 自身，1 表示 captureStack，
	// 2 表示 captureStack 的调用方，因此这里额外 +2。
	n := runtime.Callers(skip+2, pcs[:])
	if n == 0 {
		return nil
	}
	return append([]uintptr(nil), pcs[:n]...)
}

// stackTextFromPCs 将 PC 列表格式化为可读的栈帧文本。
// 每帧格式为 "函数名\n\t文件:行号"，帧之间以换行分隔；无帧时返回空字符串。
func stackTextFromPCs(stack []uintptr) string {
	if len(stack) == 0 {
		return ""
	}
	frames := runtime.CallersFrames(stack)
	var b strings.Builder
	first := true
	for {
		frame, more := frames.Next()
		if !first {
			b.WriteByte('\n')
		}
		first = false
		b.WriteString(frame.Function)
		b.WriteString("\n\t")
		b.WriteString(frame.File)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(frame.Line))
		if !more {
			break
		}
	}
	return b.String()
}
