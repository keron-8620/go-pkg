package errorx

import "reflect"

// cloneDetails 深拷贝明细切片中的可变容器（map/slice/指针等）。
// 标量、函数、通道等无法安全复制的值保持原样；结构体的未导出字段也保持原样，
// 以避免对 time.Time 等标准库类型产生破坏性零值。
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

type visit struct {
	typ reflect.Type
	ptr uintptr
}

func deepCopy(v any, seen map[visit]reflect.Value) any {
	if v == nil {
		return nil
	}
	return deepCopyValue(reflect.ValueOf(v), seen).Interface()
}

func deepCopyValue(rv reflect.Value, seen map[visit]reflect.Value) reflect.Value {
	if !rv.IsValid() {
		return rv
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return rv
		}
		out := reflect.New(rv.Type()).Elem()
		out.Set(deepCopyValue(rv.Elem(), seen))
		return out
	case reflect.Pointer:
		if rv.IsNil() {
			return rv
		}
		key := visit{rv.Type(), rv.Pointer()}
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
		key := visit{rv.Type(), rv.Pointer()}
		if cloned, ok := seen[key]; ok {
			return cloned
		}
		out := reflect.MakeMapWithSize(rv.Type(), rv.Len())
		seen[key] = out
		iter := rv.MapRange()
		for iter.Next() {
			// key 也要深拷贝：若 key 为指针/结构体，直接共享会让调用方改 key
			// 指向的数据时，两个错误实例的 metadata/Details 同步变化。
			out.SetMapIndex(deepCopyValue(iter.Key(), seen), deepCopyValue(iter.Value(), seen))
		}
		return out
	case reflect.Slice:
		if rv.IsNil() {
			return rv
		}
		key := visit{rv.Type(), rv.Pointer()}
		if cloned, ok := seen[key]; ok {
			return cloned
		}
		out := reflect.MakeSlice(rv.Type(), rv.Len(), rv.Cap())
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
