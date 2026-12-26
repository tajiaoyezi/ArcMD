//go:build !windows && !linux && !darwin

package fsutil

// FolderID is empty: the system does not say.
func FolderID(path string) string { return "" }
