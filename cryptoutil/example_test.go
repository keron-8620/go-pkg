package cryptoutil_test

import (
	"fmt"

	"github.com/keron-8620/go-pkg/cryptoutil"
)

func ExampleEncryptString() {
	key := []byte("0123456789abcdef0123456789abcdef") // 32-byte AES-256 key
	cipher, err := cryptoutil.NewAESGCMCipher(key)
	if err != nil {
		panic(err)
	}

	ciphertext, err := cryptoutil.EncryptString(cipher, "hello")
	if err != nil {
		panic(err)
	}
	plaintext, err := cryptoutil.DecryptString(cipher, ciphertext)
	if err != nil {
		panic(err)
	}
	fmt.Println(plaintext)
	// Output: hello
}

func ExampleSHA256Hasher_HashHex() {
	hasher := cryptoutil.NewSHA256Hasher()

	sum, err := hasher.HashHex("hello")
	if err != nil {
		panic(err)
	}
	fmt.Println(sum)
	// Output: 2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824
}
