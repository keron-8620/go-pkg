package serializer

import (
	"fmt"
	"os"
	"path/filepath"
)

func ExampleMarshalJSON() {
	data := map[string]string{"name": "gopher"}

	encoded, err := MarshalJSON(data, WithIndent(2))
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

	_, err = WriteJSON(path, map[string]int{"value": 1})
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	content, err := os.ReadFile(path)
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	fmt.Printf("success=%t content=%s\n", err == nil, content)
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

	_, err = ReadJSON(path, &got)
	fmt.Println(err == nil, got["key"])
	// Output:
	// true value
}

func ExampleWriteYAML() {
	dir, err := os.MkdirTemp("", "serializer-example")
	if err != nil {
		fmt.Println("error:", err)

		return
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "config.yaml")

	_, err = WriteYAML(path, map[string]string{"key": "value"})
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	content, err := os.ReadFile(path)
	if err != nil {
		fmt.Println("error:", err)

		return
	}

	fmt.Printf("success=%t content=%s", err == nil, content)
	// Output:
	// success=true content=key: value
}
