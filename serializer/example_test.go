package serializer

import (
	"fmt"
	"os"
	"path/filepath"
)

func ExampleMarshalJSON() {
	data := map[string]string{"name": "gopher"}

	encoded, _, err := MarshalJSON(data, WithIndent(2))
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	fmt.Println(string(encoded))
	// Output:
	// {
	//   "name": "gopher"
	// }
}

func ExampleWriteJSON() {
	dir, err := os.MkdirTemp("", "serializer-example")
	if err != nil {
		fmt.Println("error:", err)

		return
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "config.json")

	result, err := WriteJSON(path, map[string]int{"value": 1})
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	content, err := os.ReadFile(path)
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	fmt.Printf("success=%t content=%s\n", result.Success, content)
	// Output:
	// success=true content={"value":1}
}

func ExampleReadJSON() {
	dir, err := os.MkdirTemp("", "serializer-example")
	if err != nil {
		fmt.Println("error:", err)

		return
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "config.json")
	if _, err := WriteJSON(path, map[string]string{"key": "value"}); err != nil {
		fmt.Println("error:", err)

		return
	}

	var got map[string]string

	result, err := ReadJSON(path, &got)
	fmt.Println(err == nil, result.Success, got["key"])
	// Output:
	// true true value
}

func ExampleWriteYAML() {
	dir, err := os.MkdirTemp("", "serializer-example")
	if err != nil {
		fmt.Println("error:", err)

		return
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "config.yaml")

	result, err := WriteYAML(path, map[string]string{"key": "value"})
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	content, err := os.ReadFile(path)
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	fmt.Printf("success=%t content=%s", result.Success, content)
	// Output:
	// success=true content=key: value
}
