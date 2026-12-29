package errorx

import (
	"bytes"
	"encoding/json"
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

	// 旧实现直接调用 err.Error() 会解引用空指针。
	e := testRegistry.Wrap(err, CodeDBError, "db failed")
	if e != nil {
		t.Fatalf("Wrap(typed-nil) = %v, want nil", e)
	}
	if got := testRegistry.WrapAt(err, CodeDBError, "db failed", 0); got != nil {
		t.Fatalf("WrapAt(typed-nil) = %v, want nil", got)
	}
	if got := testRegistry.Wrapf(err, CodeDBError, "db failed: %s", "x"); got != nil {
		t.Fatalf("Wrapf(typed-nil) = %v, want nil", got)
	}
	base := testRegistry.New(CodeDBError, "db failed")
	if got := base.WithCause(err); got != base {
		t.Fatalf("WithCause(typed-nil) must return receiver unchanged")
	}
	if isErrAbortHandlerPanic(err) {
		t.Fatal("typed-nil error panic must not be treated as http.ErrAbortHandler")
	}

	c := &mockResponseContext{}
	testRegistry.RespondWithError(c, err)
	if c.called {
		t.Fatal("RespondWithError(typed-nil) must not write a response")
	}
}

// 其他 typed-nil 入口（ResponseContext、panic 值）必须同样视为空值而不是崩溃。
func TestTypedNilResponseContext(t *testing.T) {
	buf := captureSlog(t)

	var c *mockResponseContext
	testRegistry.RespondWithError(c, testRegistry.New(CodeInvalidParam, ""))
	if !strings.Contains(buf.String(), "nil response context") {
		t.Fatalf("typed-nil context must be logged as nil, got %q", buf.String())
	}

	buf.Reset()
	func() {
		defer testRegistry.Recover(c)
		panic("boom with typed-nil response context")
	}()
	if !strings.Contains(buf.String(), "response context is nil") {
		t.Fatalf("Recover with typed-nil context must be logged as nil, got %q", buf.String())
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
	l.Unlock() //nolint:staticcheck // 空临界区是 noCopy 覆盖测试，方法本身无状态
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
	if err := json.Unmarshal([]byte(`{"code":4000001,"msg":"client visible"}`), &decoded); err != nil {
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
