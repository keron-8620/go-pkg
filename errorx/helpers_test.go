package errorx

// testRegistry 是所有包内白盒测试共享的默认 Registry。
//
// 这里只保留共享 fixture，不提供任何模拟已删除包级 API 的包装函数：
// 测试直接调用 Registry 的公开方法，避免出现一套只在测试里存在的接口。
// 面向公开 API 的黑盒用例在 api_test.go（package errorx_test）中。
var testRegistry = NewRegistry(Options{})
