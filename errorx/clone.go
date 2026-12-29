package errorx

import "reflect"

// DeepCopier 允许类型自定义在 errorx 深拷贝中的行为。
//
// errorx 在 WithDetails / WithField / WithMetadata / Clone / Details / Metadata
// 中会对可变容器做递归深拷贝，以隔离调用方的修改。若类型无法通过反射安全复制
// （例如内部持有 sync.Mutex、context、定时器或连接池），或希望保留自身身份，
// 可实现 DeepCopy 返回一个独立副本：
//
//	func (t *T) DeepCopy() any { return &T{...} }
//
// DeepCopy 的返回值必须与接收者的具体类型可赋值；返回 nil 或类型不匹配时会回退
// 到默认的反射深拷贝。实现 error 接口的值默认不做深拷贝，以保持 errors.Is /
// errors.As 等基于身份的语义；同时实现 DeepCopier 与 error 时 DeepCopier 优先。
type DeepCopier interface {
	DeepCopy() any
}

// cloneDetails 深拷贝明细切片中的可变容器（map/slice/指针等）。
// 标量、函数、通道等无法安全复制的值保持原样；结构体的未导出字段也保持原样，
// 以避免对 time.Time 等标准库类型产生破坏性零值。实现 DeepCopier 的类型按接口
// 约定复制，实现 error 的值按原样保留。
func cloneDetails(in []any) []any {
	if len(in) == 0 {
		return nil
	}
	out := make([]any, len(in))
	seen := make(map[visit]reflect.Value)
	for i, v := range in {
		out[i] = deepCopy(v, seen)
	}
	return out
}

// cloneMetadata 深拷贝 metadata 中的可变容器。
func cloneMetadata(in map[string]any) map[string]any {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]any, len(in))
	seen := make(map[visit]reflect.Value)
	for k, v := range in {
		out[k] = deepCopy(v, seen)
	}
	return out
}

// cloneAny 深拷贝单个值，用于在构造阶段隔离调用方传入的可变容器。
func cloneAny(v any) any {
	return deepCopy(v, make(map[visit]reflect.Value))
}

// visit 是深拷贝的已访问记录键。切片额外记录 len/cap：同一个底层数组的不同
// 切片视图（arr[:1]、arr[:2]、arr[:3]）共享数据指针，若只用 (类型, 指针) 作为键，
// 后续视图会复用第一个视图的克隆，导致长度/容量错误。
type visit struct {
	typ      reflect.Type
	ptr      uintptr
	length   int
	capacity int
}

var (
	deepCopierType = reflect.TypeOf((*DeepCopier)(nil)).Elem()
	errorType      = reflect.TypeOf((*error)(nil)).Elem()
)

func deepCopy(v any, seen map[visit]reflect.Value) any {
	if v == nil {
		return nil
	}
	return deepCopyValue(reflect.ValueOf(v), seen).Interface()
}

// isNilValue 判断指针/接口/map/slice/func/chan 是否为 nil。
func isNilValue(rv reflect.Value) bool {
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

func deepCopyValue(rv reflect.Value, seen map[visit]reflect.Value) reflect.Value {
	if !rv.IsValid() {
		return rv
	}
	// 接口先解包再递归，这样动态值上的 DeepCopier/error 判断才能生效。
	if rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return rv
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(deepCopyValue(rv.Elem(), seen))
		return out
	}
	// DeepCopier 与 error 的判断只针对非 nil 值；typed-nil 交给各 Kind 分支原样返回。
	if !isNilValue(rv) && rv.CanInterface() {
		if rv.Type().Implements(deepCopierType) {
			if dc, ok := rv.Interface().(DeepCopier); ok {
				// nil 或类型不匹配时回退反射深拷贝，避免把不可赋值的值塞回原字段。
				if copied := dc.DeepCopy(); copied != nil {
					if cv := reflect.ValueOf(copied); cv.Type().AssignableTo(rv.Type()) {
						return cv
					}
				}
			}
		}
		if rv.Type().Implements(errorType) {
			// error 通常按不可变值使用，且 errors.Is/errors.As 依赖对象身份；
			// 反射克隆其具体指针会破坏身份比较，因此原样保留。
			return rv
		}
	}
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return rv
		}
		key := visit{typ: rv.Type(), ptr: rv.Pointer()}
		if cloned, ok := seen[key]; ok {
			return cloned
		}
		out := reflect.New(rv.Type().Elem())
		seen[key] = out
		out.Elem().Set(deepCopyValue(rv.Elem(), seen))
		return out
	case reflect.Map:
		if rv.IsNil() {
			return rv
		}
		key := visit{typ: rv.Type(), ptr: rv.Pointer()}
		if cloned, ok := seen[key]; ok {
			return cloned
		}
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		seen[key] = out
		iter := rv.MapRange()
		for iter.Next() {
			// key 也要深拷贝：若 key 为指针/结构体，直接共享会让调用方改 key
			// 指向的数据时，两个错误实例的 metadata/Details 同步变化。注意这会让
			// 指针 key 在克隆 map 中失去原指针身份，需要保持 key 身份请使用
			// DeepCopier 包装类型或值/字符串 key（见 Clone/DeepCopy 文档）。
			out.SetMapIndex(deepCopyValue(iter.Key(), seen), deepCopyValue(iter.Value(), seen))
		}
		return out
	case reflect.Slice:
		if rv.IsNil() {
			return rv
		}
		key := visit{typ: rv.Type(), ptr: rv.Pointer(), length: rv.Len(), capacity: rv.Cap()}
		if cloned, ok := seen[key]; ok {
			return cloned
		}
		// 容量收缩为 len：若按原 cap 克隆，小视图会把 len 之外的隐藏尾部数据
		// 一并分配并零填充（既可能意外带出更多数据，也会按原 cap 放大内存）。
		// 需要保留容量的类型请实现 DeepCopier。
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Len())
		seen[key] = out
		for i := 0; i < rv.Len(); i++ {
			out.Index(i).Set(deepCopyValue(rv.Index(i), seen))
		}
		return out
	case reflect.Array:
		out := reflect.New(rv.Type()).Elem()
		for i := 0; i < rv.Len(); i++ {
			out.Index(i).Set(deepCopyValue(rv.Index(i), seen))
		}
		return out
	case reflect.Struct:
		out := reflect.New(rv.Type()).Elem()
		out.Set(rv)
		for i := 0; i < rv.NumField(); i++ {
			if out.Field(i).CanSet() && rv.Type().Field(i).PkgPath == "" {
				out.Field(i).Set(deepCopyValue(rv.Field(i), seen))
			}
		}
		return out
	default:
		return rv
	}
}
