package errorx

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestErrorValue_FormattingDoesNotLeak 验证 Error 值（而不仅是指针）经 fmt 输出时
// 不会反射打印 metadata/cause/stack。
func TestErrorValue_FormattingDoesNotLeak(t *testing.T) {
	e := testRegistry.New(CodeDBError, "SQL: select secret from users").
		WithDetails(map[string]any{"token": "tok"}).
		WithField("token", "tok").
		WithCause(errors.New("underlying secret"))
	v := *e

	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
		out := fmt.Sprintf(format, v)
		assert.NotContains(t, out, "underlying secret", "format %s", format)
		assert.NotContains(t, out, "metadata", "format %s", format)
		assert.NotContains(t, out, "stack", "format %s", format)
		assert.NotContains(t, out, "token:", "format %s", format)
	}

	// 敏感码的 Error 值只保留错误码，不输出可能含 SQL/凭据的 Msg。
	assert.Equal(t, "error: code = 2000002", fmt.Sprintf("%v", v))
	assert.NotContains(t, fmt.Sprintf("%#v", v), "token")
}

func TestErrorValue_SlogDoesNotLeak(t *testing.T) {
	buf := captureSlog(t)
	e := testRegistry.New(CodeSystemError, "boom").WithField("token", "tok").WithCause(errors.New("cause secret"))
	slog.Any("e", *e)
	_ = slog.Default().Handler()
	logger := slog.New(slog.NewTextHandler(buf, nil))
	logger.Info("value", slog.Any("e", *e))
	out := buf.String()
	assert.NotContains(t, out, "cause secret")
	assert.NotContains(t, out, "token")
	assert.NotContains(t, out, "stack")
}

func TestResponse_CustomStatusRedactsSensitiveError(t *testing.T) {
	t.Cleanup(func() { testRegistry.ResetHTTPStatuses() })
	testRegistry.RegisterHTTPStatus(CodeDBError, httpStatusBadRequest)
	e := testRegistry.New(CodeDBError, "SQL: select secret from users").
		WithDetails("row=secret").
		WithPublicMessage("")

	mock := &mockResponseContext{}
	testRegistry.RespondWithError(mock, e)
	assert.Equal(t, httpStatusBadRequest, mock.statusCode)
	assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
	assert.Nil(t, mock.body["data"])

	// 业务错误自定义成 5xx 时，同样不能泄漏 Msg/Details。
	testRegistry.RegisterHTTPStatus(CodeBusinessError, httpStatusInternalServerError)
	mock = &mockResponseContext{}
	testRegistry.RespondWithError(mock, testRegistry.New(CodeBusinessError, "").WithDetails("secret detail"))
	assert.Equal(t, httpStatusInternalServerError, mock.statusCode)
	assert.Equal(t, publicServerErrorMessage, mock.body["msg"])
	assert.Nil(t, mock.body["data"])
}

func TestResponse_ClientErrorKeepsMessageAndDetails(t *testing.T) {
	mock := &mockResponseContext{}
	testRegistry.RespondWithError(mock, testRegistry.New(CodeInvalidParam, "字段非法").WithDetails("age=999"))
	assert.Equal(t, httpStatusBadRequest, mock.statusCode)
	assert.Equal(t, "字段非法", mock.body["msg"])
	assert.Equal(t, []any{"age=999"}, mock.body["data"])
}

func TestGoString_ServerErrorOmitsDetails(t *testing.T) {
	e := testRegistry.New(CodeSystemError, "boom").
		WithDetails("secret detail").
		WithPublicMessage("please retry")
	got := e.GoString()
	assert.Contains(t, got, "errorx.NewRegistry(errorx.Options{}).New(errorx.BizCode(2000001)")
	assert.NotContains(t, got, "secret detail")
	assert.NotContains(t, got, "WithDetails")
	assert.False(t, strings.Contains(got, "stack"))
	assert.Equal(t, "(*errorx.Error)(nil)", (*Error)(nil).GoString())
}

func TestCodeNoContext_InternalFailure(t *testing.T) {
	assert.Equal(t, httpStatusInternalServerError, testRegistry.HTTPStatus(CodeNoContext))
	e := testRegistry.New(CodeNoContext, "")
	assert.Equal(t, httpStatusInternalServerError, e.HTTPStatus())
	assert.NotEmpty(t, e.Stack())
}

func TestSensitive_UnknownCode(t *testing.T) {
	e := testRegistry.New(BizCode(5_999_999), "secret unknown").WithDetails("secret detail")
	b, err := json.Marshal(e)
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(b, &body))
	assert.NotContains(t, string(b), "secret unknown")
	assert.NotContains(t, string(b), "secret detail")
	assert.Equal(t, publicServerErrorMessage, body["msg"])
	assert.Nil(t, body["data"])
}

func TestWithDetails_InputIsolation(t *testing.T) {
	inner := map[string]any{"k": "v"}
	e := testRegistry.New(CodeInvalidParam, "x").WithDetails(inner)
	inner["k"] = "changed"
	got := e.Details()[0].(map[string]any)
	assert.Equal(t, "v", got["k"])
}

func TestWithFieldAndMetadata_InputIsolation(t *testing.T) {
	inner := map[string]any{"k": "v"}
	e := testRegistry.New(CodeInvalidParam, "x").WithField("field", inner)
	inner["k"] = "changed"
	assert.Equal(t, "v", e.Metadata()["field"].(map[string]any)["k"])

	inner2 := map[string]any{"k": "v2"}
	e = e.WithMetadata(map[string]any{"meta": inner2})
	inner2["k"] = "changed"
	assert.Equal(t, "v2", e.Metadata()["meta"].(map[string]any)["k"])
}

func TestClone_DeepCopiesNestedValues(t *testing.T) {
	inner := map[string]any{"k": "v"}
	slice := []any{inner}
	e := testRegistry.New(CodeInvalidParam, "x").WithDetails(slice).WithField("nested", inner)
	c := Clone(e)
	require.NotNil(t, c)

	gotDetails := c.Details()[0].([]any)[0].(map[string]any)
	gotDetails["k"] = "changed"
	assert.Equal(t, "v", inner["k"], "details deep copy must isolate nested maps")
	gotMeta := c.Metadata()["nested"].(map[string]any)
	gotMeta["k"] = "changed-again"
	assert.Equal(t, "v", inner["k"], "metadata deep copy must isolate nested maps")
}

func TestClone_ZeroAndNil(t *testing.T) {
	assert.Nil(t, Clone(nil))
	c := Clone(&Error{})
	require.NotNil(t, c)
	assert.Equal(t, CodeOK, c.Code())
	assert.Empty(t, c.Msg())
}

func TestErrorZeroValue_MutableMethods(t *testing.T) {
	var e Error
	got := e.WithField("k", "v")
	require.NotNil(t, got)
	assert.Equal(t, "v", got.Metadata()["k"])
	assert.Equal(t, CodeOK, got.Code())
	assert.Equal(t, "error: code = 0 msg = ", got.String())
}

func TestIsNilInterface(t *testing.T) {
	assert.True(t, isNilInterface(nil))
	var p *int
	assert.True(t, isNilInterface(p))
	assert.False(t, isNilInterface(1))
}

// TestDeepCopyValue_Branches 覆盖 clone.go 中各种反射分支和循环引用。
func TestDeepCopyValue_Branches(t *testing.T) {
	seen := make(map[visit]reflect.Value)

	// invalid / nil
	assert.False(t, deepCopyValue(reflect.Value{}, seen).IsValid())
	assert.Nil(t, deepCopy(nil, seen))

	// 接口 nil 与非 nil
	var anyNil any
	ifaceNil := reflect.ValueOf(&anyNil).Elem()
	assert.True(t, deepCopyValue(ifaceNil, seen).IsNil())
	var anyVal any = "x"
	ifaceVal := reflect.ValueOf(&anyVal).Elem()
	assert.Equal(t, "x", deepCopyValue(ifaceVal, seen).Interface())

	// 指针 nil / 正常 / 已见循环
	var ptrNil *int
	assert.True(t, deepCopyValue(reflect.ValueOf(ptrNil), seen).IsNil())
	n := 7
	ptr := &n
	clonedPtr := deepCopyValue(reflect.ValueOf(ptr), seen)
	require.Equal(t, 7, clonedPtr.Elem().Interface())
	again := deepCopyValue(reflect.ValueOf(ptr), seen)
	assert.Equal(t, clonedPtr.Pointer(), again.Pointer())

	// map nil / 正常 / 循环
	var mapNil map[string]any
	assert.True(t, deepCopyValue(reflect.ValueOf(mapNil), seen).IsNil())
	cyclic := map[string]any{}
	cyclic["self"] = cyclic
	clonedMap := deepCopyValue(reflect.ValueOf(cyclic), seen)
	selfMap := clonedMap.Interface().(map[string]any)["self"].(map[string]any)
	assert.True(t, reflect.ValueOf(selfMap).Pointer() == clonedMap.Pointer())

	// slice nil / 正常
	var sliceNil []any
	assert.True(t, deepCopyValue(reflect.ValueOf(sliceNil), seen).IsNil())
	sl := []any{1, "two"}
	clonedSlice := deepCopyValue(reflect.ValueOf(sl), seen)
	assert.Equal(t, sl, clonedSlice.Interface())

	// slice 循环引用
	var cyclicSlice []any
	cyclicSlice = append(cyclicSlice, nil)
	cyclicSlice[0] = cyclicSlice
	clonedCyclic := deepCopyValue(reflect.ValueOf(cyclicSlice), seen)
	first := clonedCyclic.Index(0).Interface().([]any)
	assert.True(t, reflect.ValueOf(first).Pointer() == clonedCyclic.Pointer())

	// array
	arr := [2]int{1, 2}
	clonedArr := deepCopyValue(reflect.ValueOf(arr), seen)
	assert.Equal(t, arr, clonedArr.Interface())

	// struct 导出字段深拷贝、未导出字段保持
	type sample struct {
		Exported map[string]any
		hidden   string
	}
	s := sample{Exported: map[string]any{"k": "v"}, hidden: "h"}
	clonedStruct := deepCopyValue(reflect.ValueOf(s), seen).Interface().(sample)
	clonedStruct.Exported["k"] = "changed"
	assert.Equal(t, "v", s.Exported["k"])
	assert.Equal(t, "h", clonedStruct.hidden)

	// default 标量
	assert.Equal(t, 42, deepCopyValue(reflect.ValueOf(42), seen).Interface())
}

func TestGoString_UnknownSensitiveCodeFallback(t *testing.T) {
	err := testRegistry.New(BizCode(5_999_999), "secret internal detail")
	got := fmt.Sprintf("%#v", err)
	assert.Contains(t, got, "errorx.NewRegistry(errorx.Options{}).New(errorx.BizCode(5999999)")
	assert.NotContains(t, got, "secret internal detail")
	assert.Contains(t, got, fallbackMessage(BizCode(5_999_999), err.HTTPStatus()))
}
