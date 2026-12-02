//go:build windows

package fileutils

import (
	"os"
)

func openPrivateKey(path string) (*os.File, error) {
	return os.Open(path)
}

func checkPrivateKeyOwner(os.FileInfo) error {
	// Windows ACLs are not represented by Unix owner/mode bits.
	return nil
}

func checkPrivateKeyPermissions(os.FileInfo) error {
	// Windows exposes only 0666/0444 via os.FileMode; ACLs are the authority,
	// so a Unix-style 0600 check would reject every normal file.
	return nil
}

func tightenPrivateKeyDir(string) error {
	return nil
}

func syncDir(string) error {
	return nil
}
