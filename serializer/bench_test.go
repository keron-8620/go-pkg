package serializer

import (
	"path/filepath"
	"testing"
)

func BenchmarkMarshalJSON(b *testing.B) {
	data := map[string]any{
		"name":  "gopher",
		"tags":  []string{"fast", "safe", "simple"},
		"count": 42,
	}

	b.ReportAllocs()

	for b.Loop() {
		if _, err := MarshalJSON(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalJSON(b *testing.B) {
	data := []byte(`{"name":"gopher","tags":["fast","safe","simple"],"count":42}`)

	b.ReportAllocs()

	for b.Loop() {
		var value map[string]any

		if err := UnmarshalJSON(data, &value); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWriteJSONDirect(b *testing.B) {
	path := filepath.Join(b.TempDir(), "bench-direct.json")
	data := map[string]string{"key": "value"}

	b.ReportAllocs()

	for b.Loop() {
		if _, err := WriteJSON(path, data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkWriteJSONAtomic(b *testing.B) {
	path := filepath.Join(b.TempDir(), "bench-atomic.json")
	data := map[string]string{"key": "value"}

	b.ReportAllocs()

	for b.Loop() {
		if _, err := WriteJSON(path, data, WithAtomic(true)); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkReadJSON(b *testing.B) {
	path := filepath.Join(b.TempDir(), "bench-read.json")

	if _, err := WriteJSON(path, map[string]string{"key": "value"}); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()

	for b.Loop() {
		var value map[string]string

		if _, err := ReadJSON(path, &value); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalYAML(b *testing.B) {
	data := map[string]any{
		"name":  "gopher",
		"tags":  []string{"fast", "safe", "simple"},
		"count": 42,
	}

	b.ReportAllocs()

	for b.Loop() {
		if _, err := MarshalYAML(data); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalYAML(b *testing.B) {
	data := []byte("name: gopher\ntags:\n  - fast\n  - safe\n  - simple\ncount: 42\n")

	b.ReportAllocs()

	for b.Loop() {
		var value map[string]any

		if err := UnmarshalYAML(data, &value); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalYAMLAnchors(b *testing.B) {
	data := []byte("base: &b {name: gopher, tags: [fast, safe, simple], count: 42}\ncopy: *b\n")

	b.ReportAllocs()

	for b.Loop() {
		var value map[string]any

		if err := UnmarshalYAML(data, &value); err != nil {
			b.Fatal(err)
		}
	}
}
