package errorx

import "reflect"

// isNilInterface 判断接口值是否为 typed-nil（接口本身非 nil，但底层指针为 nil）。
// 直接对 typed-nil 调用方法会 panic；这类错误应视为未声明码或无错误。
func isNilInterface(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}
