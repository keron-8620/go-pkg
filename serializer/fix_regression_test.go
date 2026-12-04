package serializer

import "testing"

func TestJSONInvalidPathRejectedEarly(t *testing.T) {
	var v map[string]any
	if _, err := ReadJSON("", &v); err == nil {
		t.Fatal("ReadJSON with empty path must fail")
	}
	if _, err := WriteJSON("", map[string]any{"a": 1}); err == nil {
		t.Fatal("WriteJSON with empty path must fail")
	}
}
