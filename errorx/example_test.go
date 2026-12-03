package errorx_test

import (
	"fmt"

	errorx "github.com/keron-8620/go-pkg/errorx"
)

var exampleRegistry = errorx.NewRegistry(errorx.Options{})

// exampleResponseContext 模拟 Web 框架的响应上下文。
type exampleResponseContext struct{}

func (exampleResponseContext) AbortWithStatusJSON(status int, obj any) {
	body := obj.(map[string]any)
	fmt.Printf("%d %v %v\n", status, body["code"], body["msg"])
}

func Example() {
	err := exampleRegistry.New(errorx.CodeInvalidParam, "")
	fmt.Printf("code=%d msg=%s\n", err.Code(), err.Msg())
	// Output: code=10001 msg=参数校验失败
}

func ExampleError_WithDetails() {
	err := exampleRegistry.New(errorx.CodeValidationFailed, "").
		WithDetails("email invalid", "age must be positive")
	fmt.Printf("%d %s %d\n", err.Code(), err.Msg(), len(err.Details()))
	// Output: 10006 参数验证错误 2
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
	// Output: 400 10001 用户名不能为空
}
