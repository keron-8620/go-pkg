package errorx

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDeepCopy_SliceViewsWithSharedBacking 验证同一底层数组的不同切片视图
// 不会被误当成同一个值复用克隆：arr[:1]、arr[:2]、arr[:3] 的数据指针相同，
// 但长度/容量不同，必须分别复制。
func TestDeepCopy_SliceViewsWithSharedBacking(t *testing.T) {
	arr := [3]int{1, 2, 3}
	base := arr[:]

	e := testRegistry.New(CodeInvalidParam, "").WithDetails(base[:1], base[:2], base[:3])
	got := e.Details()
	require.Len(t, got, 3)

	first := got[0].([]int)
	second := got[1].([]int)
	third := got[2].([]int)
	assert.Equal(t, []int{1}, first)
	assert.Equal(t, []int{1, 2}, second)
	assert.Equal(t, []int{1, 2, 3}, third)
	// 克隆切片的容量收缩为 len，避免把 len 之外的隐藏尾部一并零填充/放大分配。
	assert.Equal(t, len(first), cap(first))
	assert.Equal(t, len(second), cap(second))
	assert.Equal(t, len(third), cap(third))

	// 克隆必须与原始底层数组隔离。
	base[0] = 99
	assert.Equal(t, []int{1}, got[0].([]int))
	assert.Equal(t, []int{1, 2}, got[1].([]int))
	assert.Equal(t, []int{1, 2, 3}, got[2].([]int))
}

// TestDeepCopy_DeepCopierHook 验证 DeepCopier 由 WithDetails/WithField 调用。
func TestDeepCopy_DeepCopierHook(t *testing.T) {
	var calls int
	e := testRegistry.New(CodeInvalidParam, "").
		WithDetails(deepCopyPayload{Value: "v", Calls: &calls}).
		WithField("payload", deepCopyPayload{Value: "meta", Calls: &calls})

	detail := e.Details()[0].(deepCopyPayload)
	assert.Equal(t, "v", detail.Value)
	meta := e.Metadata()["payload"].(deepCopyPayload)
	assert.Equal(t, "meta", meta.Value)
	// WithDetails/WithField/Clone/Details/Metadata 都会经过 DeepCopier，
	// 这里只验证钩子确实被调用（而非具体次数）。
	assert.GreaterOrEqual(t, calls, 2)
}

// TestDeepCopy_DeepCopierFallbacks 验证 DeepCopy 返回 nil 或不可赋值类型时
// 回退到反射深拷贝，而不是把非法值塞回原字段。
func TestDeepCopy_DeepCopierFallbacks(t *testing.T) {
	nilCopy := testRegistry.New(CodeInvalidParam, "").WithDetails(nilDeepCopier{Value: "keep"})
	assert.Equal(t, nilDeepCopier{Value: "keep"}, nilCopy.Details()[0])

	wrongCopy := testRegistry.New(CodeInvalidParam, "").WithDetails(wrongTypeDeepCopier{Value: "keep"})
	assert.Equal(t, wrongTypeDeepCopier{Value: "keep"}, wrongCopy.Details()[0])
}

// TestDeepCopy_PreservesErrorIdentity 验证 error 值不做反射克隆：
// 否则 errors.Is / errors.As 依赖的对象身份会被破坏。
func TestDeepCopy_PreservesErrorIdentity(t *testing.T) {
	sentinel := errors.New("sentinel")
	e := testRegistry.New(CodeInvalidParam, "").
		WithDetails(sentinel).
		WithField("cause", sentinel)

	got, ok := e.Details()[0].(error)
	require.True(t, ok)
	assert.Same(t, sentinel, got)
	assert.True(t, errors.Is(got, sentinel))
	assert.Same(t, sentinel, e.Metadata()["cause"])

	// typed-nil error 也应原样保留，不能被反射解引用。
	var nilErr *nilTypedError
	e = testRegistry.New(CodeInvalidParam, "").WithDetails(error(nilErr))
	gotNil, ok := e.Details()[0].(*nilTypedError)
	require.True(t, ok)
	assert.Nil(t, gotNil)
}

type deepCopyPayload struct {
	Value string
	Calls *int
}

func (p deepCopyPayload) DeepCopy() any {
	if p.Calls != nil {
		*p.Calls++
	}
	return deepCopyPayload{Value: p.Value, Calls: p.Calls}
}

type nilDeepCopier struct{ Value string }

func (nilDeepCopier) DeepCopy() any { return nil }

type wrongTypeDeepCopier struct{ Value string }

func (wrongTypeDeepCopier) DeepCopy() any { return "not-assignable" }

type nilTypedError struct{}

func (*nilTypedError) Error() string { return "typed nil" }
