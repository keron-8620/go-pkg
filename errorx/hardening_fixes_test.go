package errorx

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestOptions_DisableStackCapture 验证关闭自动抓栈后，New/Errorf/Wrap/FromDBError、
// WithCause 以及 CodeOK 归一都不再抓栈；显式 WithStack/NewWithStack 仍然生效。
func TestOptions_DisableStackCapture(t *testing.T) {
	reg := NewRegistry(Options{DisableStackCapture: true})

	assert.Empty(t, reg.New(CodeDBError, "").Stack())
	assert.Empty(t, reg.Errorf(CodeDBError, "db failed: %s", "x").Stack())
	assert.Empty(t, reg.Wrap(errors.New("io error"), CodeDBError, "").Stack())
	assert.Empty(t, reg.Wrapf(errors.New("io error"), CodeThirdPartyError, "down: %s", "x").Stack())
	assert.Empty(t, reg.FromDBError(errors.New("unknown db failure")).Stack())
	// CodeOK 归一为 CodeSystemError 的补栈路径同样遵守开关。
	assert.Empty(t, reg.FromDBError(reg.New(CodeOK, "")).Stack())
	// WithCause 是构造之后唯一的自动补栈入口，同样必须遵守开关。
	assert.Empty(t, reg.New(CodeDBError, "").WithCause(errors.New("db failure")).Stack())
	assert.Empty(t, reg.Wrap(errors.New("io error"), CodeDBError, "").WithCause(errors.New("cause")).Stack())
	assert.Empty(t, reg.FromDBError(errors.New("unknown db failure")).WithCause(errors.New("cause")).Stack())

	// 显式抓栈的入口不受开关影响。
	assert.NotEmpty(t, reg.NewWithStack(CodeDBError, "").Stack())
	assert.NotEmpty(t, reg.ErrorfWithStack(CodeDBError, "%s", "x").Stack())
	assert.NotEmpty(t, reg.New(CodeDBError, "").WithStack().Stack())
	assert.NotEmpty(t, reg.New(CodeDBError, "").WithCause(errors.New("cause")).WithStack().Stack())

	// 默认 Options 与零值 Registry 仍抓栈。
	assert.NotEmpty(t, testRegistry.New(CodeDBError, "").Stack())
	assert.NotEmpty(t, testRegistry.New(CodeDBError, "").WithCause(errors.New("cause")).Stack())
	var zero Registry
	assert.NotEmpty(t, zero.New(CodeDBError, "").Stack())
}

// TestErrorChainDepthBoundary 验证错误链遍历恰好允许 maxErrorChainDepth 层：
// 第 64 个节点（depth 63）可见，第 65 个节点（depth 64）被截断。
func TestErrorChainDepthBoundary(t *testing.T) {
	base := testRegistry.New(CodeInvalidParam, "base")

	// base + 63 个包装 = 64 层。
	chain := base
	for i := 1; i < maxErrorChainDepth; i++ {
		chain = testRegistry.Wrap(chain, CodeBusinessError, "")
	}
	assert.True(t, IsCode(chain, CodeInvalidParam))
	assert.Contains(t, Codes(chain), CodeInvalidParam)

	// base + 64 个包装 = 65 层，base 位于 depth 64，应被截断。
	tooDeep := base
	for i := 0; i <= maxErrorChainDepth; i++ {
		tooDeep = testRegistry.Wrap(tooDeep, CodeBusinessError, "")
	}
	assert.False(t, IsCode(tooDeep, CodeInvalidParam))
	assert.NotContains(t, Codes(tooDeep), CodeInvalidParam)
}

// TestError_LogValueCopiesInternalState 验证 LogValue 属性中的 data/metadata
// 是副本：自定义 handler 修改属性不会污染错误实例。
func TestError_LogValueCopiesInternalState(t *testing.T) {
	e := testRegistry.New(CodeInvalidParam, "x").
		WithDetails("detail").
		WithField("nested", map[string]any{"k": "v"})

	for _, attr := range e.LogValue().Group() {
		switch attr.Key {
		case "data":
			data := attr.Value.Any().([]any)
			data[0] = "changed"
		case "metadata":
			meta := attr.Value.Any().(map[string]any)
			meta["nested"].(map[string]any)["k"] = "changed"
			meta["extra"] = "changed"
		}
	}

	assert.Equal(t, []any{"detail"}, e.Details())
	assert.Equal(t, map[string]any{"nested": map[string]any{"k": "v"}}, e.Metadata())
}
