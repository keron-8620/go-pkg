package serializer

import (
	"bytes"
	"errors"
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

		err := UnmarshalJSON(data, &value)
		if len(bytes.TrimSpace(data)) == 0 {
			if !errors.Is(err, ErrEmptyData) {
				t.Fatalf("empty input should return ErrEmptyData, got err=%v", err)
			}

			return
		}

		_ = err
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

		err := UnmarshalYAML(data, &value)
		if len(bytes.TrimSpace(data)) == 0 {
			if !errors.Is(err, ErrEmptyData) {
				t.Fatalf("empty input should return ErrEmptyData, got err=%v", err)
			}

			return
		}

		_ = err
	})
}
