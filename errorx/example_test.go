package errorx_test

import (
	"bytes"
	"encoding/json"
	"fmt"

	errorx "github.com/keron-8620/go-pkg/errorx"
)

var exampleRegistry = errorx.NewRegistry(errorx.Options{})

// exampleResponseContext 模拟 Web 框架的响应上下文。
type exampleResponseContext struct{}

func (exampleResponseContext) AbortWithStatusJSON(status int, obj any) {
	// ResponseContext 只约定 obj 可序列化；示例按真实框架的行为解码后展示。
	raw, err := json.Marshal(obj)
	if err != nil {
		panic(err)
	}
	body := make(map[string]any)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&body); err != nil {
		panic(err)
	}
	fmt.Printf("%d %v %v\n", status, body["code"], body["msg"])
}

func Example() {
	err := exampleRegistry.New(errorx.CodeInvalidParam, "")
	fmt.Printf("code=%d msg=%s\n", err.Code(), err.Msg())
	// Output: code=1000001 msg=参数校验失败
}

func ExampleError_WithDetails() {
	err := exampleRegistry.New(errorx.CodeValidationFailed, "").
		WithDetails("email invalid", "age must be positive")
	fmt.Printf("%d %s %d\n", err.Code(), err.Msg(), len(err.Details()))
	// Output: 1000004 参数验证错误 2
}

func ExampleFromError() {
	inner := exampleRegistry.New(errorx.CodeResourceNotFound, "")
	err := fmt.Errorf("query failed: %w", inner)

	bizErr, ok := errorx.FromError(err)
	fmt.Println(ok, bizErr.Code() == errorx.CodeResourceNotFound)
	// Output: true true
}

func ExampleRegistry_RespondWithError() {
	err := exampleRegistry.New(errorx.CodeInvalidParam, "用户名不能为空")
	exampleRegistry.RespondWithError(exampleResponseContext{}, err)
	// Output: 400 1000001 用户名不能为空
}
