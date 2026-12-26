//go:build (!darwin && !windows) || ios

package editor

// DismissNativeIME is a no-op outside macOS desktop and Windows.
func DismissNativeIME() {}
