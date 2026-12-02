package serializer

import (
	"bytes"
	"testing"
)

func FuzzUnmarshalJSON(f *testing.F) {
	for _, seed := range []string{
		`{}`,
		`{"key":"value"}`,
		`[]`,
		`null`,
		`{"key":`,
		`{"key":"\u0000"}`,
	} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		var value any

		result, err := UnmarshalJSON(data, &value)
		if result == nil {
			t.Fatal("UnmarshalJSON 返回了 nil Result")
		}

		if err != nil {
			if result.Success {
				t.Fatal("返回错误时 Success 不应为 true")
			}

			return
		}

		if !result.Success {
			t.Fatal("无错误时 Success 应为 true")
		}
	})
}

func FuzzUnmarshalYAML(f *testing.F) {
	for _, seed := range []string{
		"",
		"key: value\n",
		"- a\n- b\n",
		"key: [\n",
		"null\n",
	} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		var value any

		result, err := UnmarshalYAML(data, &value)
		if result == nil {
			t.Fatal("UnmarshalYAML 返回了 nil Result")
		}

		if err != nil {
			if result.Success {
				t.Fatal("返回错误时 Success 不应为 true")
			}

			return
		}

		if !result.Success {
			t.Fatal("无错误时 Success 应为 true")
		}

		if len(bytes.TrimSpace(data)) == 0 {
			t.Fatal("空数据不应解析成功")
		}
	})
}
