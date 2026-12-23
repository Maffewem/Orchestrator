//go:build !linux

package agent

func isMountpoint(string) bool { return false }
