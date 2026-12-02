//go:build !unix && !windows

package fileutils

import (
	"os"
)

func openPrivateKey(path string) (*os.File, error) {
	return os.Open(path)
}

func checkPrivateKeyOwner(os.FileInfo) error {
	return nil
}

func checkPrivateKeyPermissions(os.FileInfo) error {
	return nil
}

func tightenPrivateKeyDir(string) error {
	return nil
}

func syncDir(string) error {
	return nil
}
