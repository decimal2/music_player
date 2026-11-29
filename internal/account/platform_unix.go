//go:build !windows

package account

// The session file uses mode 0600 inside a mode 0700 account directory.
func protect(b []byte) ([]byte, error)   { return b, nil }
func unprotect(b []byte) ([]byte, error) { return b, nil }
func qrConsole() func()                  { return func() {} }
