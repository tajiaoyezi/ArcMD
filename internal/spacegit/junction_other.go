//go:build !windows

package spacegit

func isJunction(string) bool { return false }
