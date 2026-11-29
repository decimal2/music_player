//go:build !windows

package credential

func Read() (string, error) { return "", nil }
