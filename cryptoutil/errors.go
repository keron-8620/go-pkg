package cryptoutil

import (
	"errors"
	"fmt"
)

// Sentinel errors returned (wrapped) by cryptoutil. Every validation and
// authentication failure in this package carries one of these sentinels, so
// callers can classify failures with errors.Is instead of matching message text:
//
//	_, err := cryptoutil.NewAESFileEncryptor(key)
//	if errors.Is(err, cryptoutil.ErrInvalidKeySize) { ... }
//
// Messages keep the human-readable detail, so errors.Is and error text remain
// useful at the same time.
var (
	// ErrInvalidKey is returned when key material is structurally invalid or missing.
	ErrInvalidKey = errors.New("cryptoutil: invalid key")
	// ErrInvalidKeySize is returned when key material has the wrong length.
	ErrInvalidKeySize = errors.New("cryptoutil: invalid key size")
	// ErrInvalidParameter is returned when an argument, option, or hasher parameter is out of range.
	ErrInvalidParameter = errors.New("cryptoutil: invalid parameter")
	// ErrUnsupportedAlgorithm is returned for unknown or disallowed algorithms.
	ErrUnsupportedAlgorithm = errors.New("cryptoutil: unsupported algorithm")
	// ErrEmptyKey is returned when an empty key is passed where key material is required.
	ErrEmptyKey = errors.New("cryptoutil: empty key")
	// ErrInvalidHashFormat is returned when a hash string cannot be parsed.
	ErrInvalidHashFormat = errors.New("cryptoutil: invalid hash format")
	// ErrInvalidCiphertext is returned when a ciphertext, stream header, frame, or signature encoding is malformed.
	ErrInvalidCiphertext = errors.New("cryptoutil: invalid ciphertext")
	// ErrUnsupportedFormat is returned when a container or stream uses an unknown format version.
	ErrUnsupportedFormat = errors.New("cryptoutil: unsupported format")
	// ErrKeyIDMismatch is returned when a stream's embedded key ID does not match the
	// key ID the decryptor was configured to expect. It indicates that a different
	// master key (or key version) is required; the stream is not decrypted further.
	ErrKeyIDMismatch = errors.New("cryptoutil: file key ID mismatch")
	// ErrNotRegularFile is returned when a file operation target is not a regular file.
	ErrNotRegularFile = errors.New("cryptoutil: source is not a regular file")
	// ErrDirSyncAfterRename is returned when the destination file was fully written and
	// installed, but syncing the parent directory failed. The data is in place; only the
	// crash-durability of the directory entry is weaker.
	ErrDirSyncAfterRename = errors.New("cryptoutil: destination is complete but directory sync failed")
)

// wrapIf annotates err with msg when err is non-nil and returns nil otherwise.
// It preserves the wrapped error chain for errors.Is and errors.As.
func wrapIf(err error, msg string) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", msg, err)
}

// wrapSentinel annotates err with msg and attaches sentinel so that errors.Is(err, sentinel)
// reports true. The original message text is preserved after the sentinel prefix.
func wrapSentinel(err error, sentinel error, msg string) error {
	if err == nil {
		return nil
	}
	if msg == "" {
		return fmt.Errorf("%w: %w", sentinel, err)
	}
	return fmt.Errorf("%w: %s: %w", sentinel, msg, err)
}

// sentinelf builds an error that carries sentinel and a formatted human-readable detail.
func sentinelf(sentinel error, format string, args ...any) error {
	return fmt.Errorf("%w: %s", sentinel, fmt.Sprintf(format, args...))
}
