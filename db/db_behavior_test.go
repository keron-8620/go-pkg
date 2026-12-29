package db

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/keron-8620/go-pkg/errorx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stackTopLine 返回 Stack() 文本的第一帧（"函数名\n\t文件:行号" 形态中的函数名行）。
func stackTopLine(t *testing.T, e *errorx.Error) (funcName, location string) {
	t.Helper()
	text := strings.TrimSpace(e.Stack())
	require.NotEmpty(t, text, "expected non-empty stack")
	lines := strings.Split(text, "\n")
	require.GreaterOrEqual(t, len(lines), 2, "stack should contain function and location lines")
	return lines[0], strings.TrimSpace(lines[1])
}

// TestFromDBError_StackTopFrameIsCaller 验证 FromDBError 捕获的栈顶帧是业务调用方，
// 而不是 db/errorx 包内部的 FromDBError / WrapAt / newError / captureStack。
func TestFromDBError_StackTopFrameIsCaller(t *testing.T) {
	err := testRegistry.FromDBError(errors.New("boom"))
	require.NotNil(t, err)
	require.Equal(t, errorx.CodeDBError, err.Code())

	funcName, location := stackTopLine(t, err)
	assert.Contains(t, funcName, "TestFromDBError_StackTopFrameIsCaller")
	assert.Contains(t, location, "db_behavior_test.go")
	for _, internal := range []string{"db.(*Registry).FromDBError", "errorx.(*Registry).WrapAt", "errorx.(*Registry).newError", "errorx.captureStack"} {
		assert.NotContains(t, funcName, internal)
	}
}

// TestMapError_StackTopFrameIsCaller 验证 MapError 不会把 db 内部的
// mapViaRegistry / fromDBError 帧暴露为栈顶。
func TestMapError_StackTopFrameIsCaller(t *testing.T) {
	mapped := MapError(errors.New("boom"))
	require.NotNil(t, mapped)
	e, ok := errorx.FromError(mapped)
	require.True(t, ok)

	funcName, location := stackTopLine(t, e)
	assert.Contains(t, funcName, "TestMapError_StackTopFrameIsCaller")
	assert.Contains(t, location, "db_behavior_test.go")
	for _, internal := range []string{"db.MapError", "db.mapViaRegistry", "db.(*Registry).fromDBError", "errorx.(*Registry).WrapAt"} {
		assert.NotContains(t, funcName, internal)
	}
}

// TestMapError_CodeOKStackTopFrameIsCaller 验证 CodeOK 归一化分支同样保留调用方栈顶。
func TestMapError_CodeOKStackTopFrameIsCaller(t *testing.T) {
	mapped := MapError(testRegistry.New(errorx.CodeOK, ""))
	require.NotNil(t, mapped)
	e, ok := errorx.FromError(mapped)
	require.True(t, ok)
	require.Equal(t, errorx.CodeSystemError, e.Code())

	funcName, location := stackTopLine(t, e)
	assert.Contains(t, funcName, "TestMapError_CodeOKStackTopFrameIsCaller")
	assert.Contains(t, location, "db_behavior_test.go")
}

// TestFromDBError_NormalizesCodeOK 验证误用 CodeOK 时归一为 500 并补栈。
func TestFromDBError_NormalizesCodeOK(t *testing.T) {
	got := testRegistry.FromDBError(testRegistry.New(errorx.CodeOK, "ok"))
	require.NotNil(t, got)
	assert.Equal(t, errorx.CodeSystemError, got.Code())
	assert.Equal(t, 500, got.HTTPStatus())
	assert.Equal(t, testRegistry.Message(errorx.CodeSystemError), got.Msg())
	assert.NotEmpty(t, got.Stack(), "normalized CodeOK should capture a stack")
}

// TestFromDBError_SQLSentinels 验证 sql.ErrTxDone / sql.ErrConnDone 的映射。
func TestFromDBError_SQLSentinels(t *testing.T) {
	assert.Equal(t, errorx.CodeInvalidTransaction, testRegistry.FromDBError(sql.ErrTxDone).Code())
	assert.Equal(t, errorx.CodeInvalidDB, testRegistry.FromDBError(sql.ErrConnDone).Code())
}

// TestFromDBError_MsgVariadicIgnoresExtras 固化 msg 变参只使用第一个参数。
func TestFromDBError_MsgVariadicIgnoresExtras(t *testing.T) {
	first := testRegistry.FromDBError(errors.New("driver: bad connection"), "first", "second")
	require.NotNil(t, first)
	assert.Equal(t, "first", first.Msg())

	empty := testRegistry.FromDBError(errors.New("driver: bad connection"), "", "second")
	require.NotNil(t, empty)
	assert.Equal(t, testRegistry.Message(empty.Code()), empty.Msg())
	assert.NotEqual(t, "second", empty.Msg())
}

// TestFromDBError_GenericWordsExactMatch 验证泛化词只在整串相等或 ": 关键词" 后缀时命中。
func TestFromDBError_GenericWordsExactMatch(t *testing.T) {
	unrelated := []string{
		"driver already registered",
		"not implemented by upstream",
		"invalid field name in config",
		"invalid db handle",
		"invalid transaction state",
	}
	for _, msg := range unrelated {
		mapped := testRegistry.FromDBError(errors.New(msg))
		assert.Equal(t, errorx.CodeDBError, mapped.Code(), "msg %q should not be treated as an ORM sentinel", msg)
	}

	matched := map[string]errorx.BizCode{
		"invalid field":           errorx.CodeInvalidField,
		"repo: not implemented":   errorx.CodeNotImplemented,
		"db: invalid transaction": errorx.CodeInvalidTransaction,
		"schema: invalid db":      errorx.CodeInvalidDB,
		"store: registered":       errorx.CodeRegistered,
	}
	for msg, want := range matched {
		assert.Equal(t, want, testRegistry.FromDBError(errors.New(msg)).Code(), "msg %q", msg)
	}

	assert.False(t, IsRecordNotFound(errors.New("driver already registered")))
	assert.True(t, IsDuplicatedKey(errors.New("repo: duplicated key not allowed")))
}

// TestFromDBError_NoFalsePositives 验证非数据库错误不会因泛化词被误判。
func TestFromDBError_NoFalsePositives(t *testing.T) {
	for _, msg := range []string{
		"config record not found in yaml",
		"duplicate entry in cache",
		"unique constraint on config key",
		"user already registered",
		"invalid field name in config",
		"record not found in table users",
	} {
		mapped := testRegistry.FromDBError(errors.New(msg))
		assert.Equal(t, errorx.CodeDBError, mapped.Code(), "msg %q", msg)
	}
}

// TestFromDBError_UnwrapsExactSentinel 验证逐层 unwrap 后仍能识别精确 ORM 文案。
func TestFromDBError_UnwrapsExactSentinel(t *testing.T) {
	err := testRegistry.FromDBError(fmt.Errorf("repo: %w (retryable)", errors.New("WHERE conditions required")))
	assert.Equal(t, errorx.CodeMissingWhereClause, err.Code())
	assert.NotEmpty(t, err.Stack(), "2xxxxxx should capture stack")
}

// TestFromDBError_WrappedErrorKeepsInnerPointer 验证已有 *errorx.Error 时保留原实例。
func TestFromDBError_WrappedErrorKeepsInnerPointer(t *testing.T) {
	inner := testRegistry.New(errorx.CodeInvalidParam, "bad input")
	got := testRegistry.FromDBError(fmt.Errorf("repo layer: %w", inner))
	assert.Same(t, inner, got)
	assert.Equal(t, errorx.CodeInvalidParam, got.Code())
	assert.Empty(t, got.Stack())
}

// TestFromDBError_Join 验证 errors.Join 的多错误展开可被文本规则识别。
func TestFromDBError_Join(t *testing.T) {
	joined := errors.Join(errors.New("record not found"), errors.New("context: retry later"))
	got := testRegistry.FromDBError(joined)
	assert.Equal(t, errorx.CodeResourceNotFound, got.Code())
	assert.True(t, IsRecordNotFound(got))

	assert.Equal(t, errorx.CodeDBError, testRegistry.FromDBError(errors.Join(errors.New("cache miss"), errors.New("other"))).Code())
}

// TestFromDBError_MsgOverrideClearsPublicMsg 验证覆盖文案时同步清空旧公开文案。
func TestFromDBError_MsgOverrideClearsPublicMsg(t *testing.T) {
	inner := testRegistry.New(errorx.CodeInvalidParam, "internal detail").WithPublicMessage("safe old message")
	got := testRegistry.FromDBError(fmt.Errorf("repo: %w", inner), "override detail")
	assert.NotSame(t, inner, got)
	assert.Equal(t, "override detail", got.Msg())
	assert.Empty(t, got.PublicMsg())
}

// TestRegistry_FromDBErrorUsesRegistry 验证自定义文案/HTTP 状态会作用到映射出的错误。
func TestRegistry_FromDBErrorUsesRegistry(t *testing.T) {
	r := NewRegistry(errorx.Options{
		HTTPStatuses: map[errorx.BizCode]int{errorx.CodeDBError: 503},
		Messages:     map[errorx.BizCode]string{errorx.CodeDBError: "数据库暂不可用"},
	})
	e := r.FromDBError(errors.New("dial tcp: refused"))
	require.NotNil(t, e)
	assert.Equal(t, errorx.CodeDBError, e.Code())
	assert.Equal(t, 503, e.HTTPStatus())
	assert.Equal(t, "数据库暂不可用", e.Msg())
	assert.NotEmpty(t, e.Stack())
}

// TestRegistry_DisableStackCaptureForDB 验证关闭自动抓栈对 FromDBError 与 CodeOK 归一同样生效。
func TestRegistry_DisableStackCaptureForDB(t *testing.T) {
	reg := NewRegistry(errorx.Options{DisableStackCapture: true})
	assert.Empty(t, reg.FromDBError(errors.New("unknown db failure")).Stack())
	assert.Empty(t, reg.FromDBError(reg.New(errorx.CodeOK, "")).Stack())
	assert.NotEmpty(t, reg.FromDBError(errors.New("unknown db failure")).WithStack().Stack())
}

// TestDBHelpersIgnoreTypedNilError 验证 DB 便捷判断不会解引用 typed-nil。
func TestDBHelpersIgnoreTypedNilError(t *testing.T) {
	var p *typedNilError
	var err error = p
	assert.False(t, IsRecordNotFound(err))
	assert.False(t, testRegistry.IsDBErrorCode(err, errorx.CodeResourceNotFound))
	assert.Nil(t, testRegistry.FromDBError(err))
}

type typedNilError struct{ msg string }

func (e *typedNilError) Error() string { return e.msg }

// TestFromDBError_BareCheckConstraintTexts 覆盖不带错误号/SQLSTATE 的检查约束文案。
func TestFromDBError_BareCheckConstraintTexts(t *testing.T) {
	cases := []struct {
		name string
		text string
		want errorx.BizCode
	}{
		{"mysql8 bare", "Check constraint 'age_check' is violated.", errorx.CodeCheckConstraintViolated},
		{"postgres old", `check constraint "t_chk" of relation "t" is violated`, errorx.CodeCheckConstraintViolated},
		{"mysql8 with code", "Error 3819 (HY000): Check constraint 't_chk' is violated.", errorx.CodeCheckConstraintViolated},
		{"postgres new", `new row for relation "t" violates check constraint "t_chk"`, errorx.CodeCheckConstraintViolated},
		{"ddl statement is not a violation", "failed to add check constraint 'x'", errorx.CodeDBError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, testRegistry.FromDBError(errors.New(tc.text)).Code())
		})
	}

	wrapped := fmt.Errorf("update users: %w", errors.New("Check constraint 'age_check' is violated."))
	assert.Equal(t, errorx.CodeCheckConstraintViolated, testRegistry.FromDBError(wrapped).Code())
}

// FuzzFromDBError 验证任意错误文本都不会导致映射 panic。
func FuzzFromDBError(f *testing.F) {
	for _, seed := range []string{
		"",
		"record not found",
		"error 1062: duplicate entry",
		"config record not found in yaml",
		"SQLSTATE 23505",
		errorx.CodeInvalidValueOfLength.String(),
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, msg string) {
		mapped := testRegistry.FromDBError(errors.New(msg))
		if mapped == nil {
			t.Fatalf("FromDBError returned nil for %q", msg)
		}
		_ = mapped.Code()
		_ = mapped.Stack()
		_ = IsRecordNotFound(mapped)
		_ = strings.ToUpper(mapped.Error())
	})
}

func BenchmarkFromDBError(b *testing.B) {
	cause := errors.New("record not found")
	b.ReportAllocs()
	for b.Loop() {
		_ = testRegistry.FromDBError(cause)
	}
}
