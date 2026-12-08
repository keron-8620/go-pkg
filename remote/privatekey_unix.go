//go:build unix

package remote

import "github.com/keron-8620/go-pkg/fileutils"

func readPrivateKeyFile(path string) ([]byte, error) {
	return fileutils.ReadPrivateKeyFile(path)
}
