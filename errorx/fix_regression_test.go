package errorx

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// TestErrAbortHandlerText_Contract 钉住 net/http.ErrAbortHandler 的错误文本。
// errorx 刻意不 import net/http（否则 CLI 场景会多链接数 MB），Recover 通过文本
// 识别该控制信号；若标准库改动文案，本测试会失败，此时需要同步 errAbortHandlerText，
// 否则 abort 语义会退化为 500。
func TestErrAbortHandlerText_Contract(t *testing.T) {
	if got := http.ErrAbortHandler.Error(); got != errAbortHandlerText {
		t.Fatalf("net/http.ErrAbortHandler text = %q, want %q (update errAbortHandlerText)", got, errAbortHandlerText)
	}
}

// typedNilError 用于构造“接口非 nil、底层指针为 nil”的错误。
type typedNilError struct{ msg string }

func (e *typedNilError) Error() string { return e.msg }

func TestDBHelpersIgnoreTypedNilError(t *testing.T) {
	var p *typedNilError
	var err error = p

	if got := IsRecordNotFound(err); got {
		t.Fatalf("IsRecordNotFound(typed-nil) = %v, want false", got)
	}
	if got := testRegistry.IsDBErrorCode(err, CodeResourceNotFound); got {
		t.Fatalf("IsDBErrorCode(typed-nil) = %v, want false", got)
	}

	// 旧实现直接调用 err.Error() 会解引用空指针。
	e := testRegistry.Wrap(err, CodeDBError, "db failed")
	_ = e.LogValue()

	c := &mockResponseContext{}
	testRegistry.RespondWithError(c, err)
	if c.called {
		t.Fatal("RespondWithError(typed-nil) must not write a response")
	}
}

// 已有 *Error 时，DB 便捷判断必须只比较它的 Code，不能被 cause 文本兜底
// 覆盖（Wrap(..., CodeDBError) 的 cause 文案里出现 "record not found" 很常见）。
func TestDBHelpersRespectExplicitErrorCode(t *testing.T) {
	err := testRegistry.Wrap(errors.New("record not found"), CodeDBError, "查询失败")

	if got := IsRecordNotFound(err); got {
		t.Fatal("IsRecordNotFound must not match a DB error whose Code is CodeDBError")
	}
	if got := testRegistry.IsDBErrorCode(err, CodeResourceNotFound); got {
		t.Fatal("Registry.IsDBErrorCode must not match CodeResourceNotFound")
	}
	if got := testRegistry.IsDBErrorCode(err, CodeDBError); !got {
		t.Fatal("Registry.IsDBErrorCode must match the explicit CodeDBError")
	}
	if got := testRegistry.FromDBError(err).Code(); got != CodeDBError {
		t.Fatalf("FromDBError code = %v, want CodeDBError", got)
	}
}

// http.ErrAbortHandler 是 net/http 的中止信号，恢复中间件必须继续上抛，
// 否则会发布一个多余的 500 并破坏 abort 行为。
func TestRecoverRethrowsErrAbortHandler(t *testing.T) {
	c := &mockResponseContext{}
	defer func() {
		if r := recover(); r != http.ErrAbortHandler {
			t.Fatalf("recover = %v, want http.ErrAbortHandler", r)
		}
	}()
	func() {
		defer testRegistry.Recover(c)
		panic(http.ErrAbortHandler)
	}()
}

func TestNoCopyLockerMethods(t *testing.T) {
	// noCopy 通过实现 sync.Locker 参与 go vet 的 copylocks 检查；这里实际
	// 调用一次，保证覆盖率门禁（100%）不因两个空方法失败。
	var l sync.Locker = (*noCopy)(nil)
	l.Lock()
	l.Unlock()
}

func TestDBHelperMismatchPaths(t *testing.T) {
	if IsRecordNotFound(nil) {
		t.Fatal("IsRecordNotFound(nil) must be false")
	}
	if !matchesDBErrorCodeWith(func(error) BizCode { return 0 }, &depthBizCoder{code: CodeDBError}, CodeDBError) {
		t.Fatal("IsCode fast path must match a BizCoder with the requested code")
	}
}

// RecoverWithFilter(c, nil) 必须与 Recover 完全等价，包括 ErrAbortHandler。
func TestRecoverWithFilterNilFilterFollowsDefault(t *testing.T) {
	c := &mockResponseContext{}
	func() {
		defer testRegistry.RecoverWithFilter(c, nil)
		panic("boom")
	}()
	if !c.called || c.statusCode != 500 {
		t.Fatalf("panic was not converted: called=%v status=%d", c.called, c.statusCode)
	}

	defer func() {
		if r := recover(); r != http.ErrAbortHandler {
			t.Fatalf("recover = %v, want http.ErrAbortHandler", r)
		}
	}()
	func() {
		defer testRegistry.RecoverWithFilter(&mockResponseContext{}, nil)
		panic(http.ErrAbortHandler)
	}()
}

// 超过错误链深度上限时 IsCode 会提前返回 false；此时 matchCustomErrorCode
// 的 BizCoder 兜底仍然生效，需覆盖这条兜底分支。
type depthBizCoder struct{ code BizCode }

func (e *depthBizCoder) Error() string    { return "depth" }
func (e *depthBizCoder) BizCode() BizCode { return e.code }

func TestDBErrorCodeFallsBackBeyondChainDepthLimit(t *testing.T) {
	var err error = &depthBizCoder{code: CodeInvalidValue}
	for i := 0; i < maxErrorChainDepth+5; i++ {
		err = fmt.Errorf("wrap %d: %w", i, err)
	}
	zeroMapper := func(error) BizCode { return 0 }
	if !matchesDBErrorCodeWith(zeroMapper, err, CodeInvalidValue) {
		t.Fatal("BizCoder fallback must still match beyond the chain depth limit")
	}
	if matchesDBErrorCodeWith(zeroMapper, err, CodeDBError) {
		t.Fatal("BizCoder fallback must not match a different code")
	}
}

// customIsError 通过自定义 Is 声明业务码，覆盖 IsCode 的 errors.Is 兜底路径。
type customIsError struct{ code BizCode }

func (e customIsError) Error() string { return "custom-is" }
func (e customIsError) Is(target error) bool {
	te, ok := target.(*Error)
	return ok && te.Code() == e.code
}

func TestDBErrorCodeUsesCustomIsPath(t *testing.T) {
	err := customIsError{code: CodeInvalidValue}
	if !matchesDBErrorCodeWith(func(error) BizCode { return 0 }, err, CodeInvalidValue) {
		t.Fatal("custom Is implementation must satisfy IsCode")
	}
}

// RecoverWithFilter 必须无条件上抛 net/http.ErrAbortHandler：即使 filter 返回 true，
// 吞掉 abort 信号也会把已中止的连接再写成 500。
func TestRecoverWithFilterAlwaysRethrowsErrAbortHandler(t *testing.T) {
	defer func() {
		if r := recover(); r != http.ErrAbortHandler {
			t.Fatalf("recover = %v, want http.ErrAbortHandler", r)
		}
	}()
	func() {
		defer testRegistry.RecoverWithFilter(&mockResponseContext{}, func(any) bool { return true })
		panic(http.ErrAbortHandler)
	}()
}

// 解码错误只含 code，直接写回会按内置映射重算状态（可能 422 → 400）；
// RespondWithError 必须留下 Warn 提示这一误用，而不是静默改变语义。
func TestRespondWithErrorWarnsOnJSONDecodedError(t *testing.T) {
	var buf bytes.Buffer
	reg := NewRegistry(Options{Logger: slog.New(slog.NewTextHandler(&buf, nil))})

	var decoded Error
	if err := json.Unmarshal([]byte(`{"code":40000,"msg":"client visible"}`), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}

	c := &mockResponseContext{}
	reg.RespondWithError(c, &decoded)
	if !c.called || c.statusCode != 400 {
		t.Fatalf("decoded error response: called=%v status=%d, want called=true status=400", c.called, c.statusCode)
	}
	if !strings.Contains(buf.String(), "decoded from JSON") {
		t.Fatalf("logger must warn about decoded error, got %q", buf.String())
	}
}

// 不带错误号/SQLSTATE 的检查约束文案（MySQL 8 裸文本、PostgreSQL 旧版）也应映射为
// CodeCheckConstraintViolated，而不是兜底成 CodeDBError。
func TestFromDBErrorBareCheckConstraintTexts(t *testing.T) {
	cases := []struct {
		name string
		text string
		want BizCode
	}{
		{"mysql8 bare", "Check constraint 'age_check' is violated.", CodeCheckConstraintViolated},
		{"postgres old", `check constraint "t_chk" of relation "t" is violated`, CodeCheckConstraintViolated},
		{"mysql8 with code", "Error 3819 (HY000): Check constraint 't_chk' is violated.", CodeCheckConstraintViolated},
		{"postgres new", `new row for relation "t" violates check constraint "t_chk"`, CodeCheckConstraintViolated},
		{"ddl statement is not a violation", "failed to add check constraint 'x'", CodeDBError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := testRegistry.FromDBError(errors.New(tc.text)).Code(); got != tc.want {
				t.Fatalf("FromDBError(%q).Code() = %v, want %v", tc.text, got, tc.want)
			}
		})
	}

	wrapped := fmt.Errorf("update users: %w", errors.New("Check constraint 'age_check' is violated."))
	if got := testRegistry.FromDBError(wrapped).Code(); got != CodeCheckConstraintViolated {
		t.Fatalf("wrapped bare check text code = %v, want %v", got, CodeCheckConstraintViolated)
	}
}
