//go:build !unix

package cryptoutil

// isDirSyncUnsupported is always false on platforms where syncDir already
// ignores unsupported directory fsync failures (for example Windows).
func isDirSyncUnsupported(error) bool { return false }
