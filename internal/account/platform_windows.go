//go:build windows

package account

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	crypt          = syscall.NewLazyDLL("crypt32.dll")
	kernel         = syscall.NewLazyDLL("kernel32.dll")
	localFree      = kernel.NewProc("LocalFree")
	setConsoleMode = kernel.NewProc("SetConsoleMode")
)

type dataBlob struct {
	Length uint32
	Data   *byte
}

func protect(b []byte) ([]byte, error)   { return cryptBlob(b, crypt.NewProc("CryptProtectData")) }
func unprotect(b []byte) ([]byte, error) { return cryptBlob(b, crypt.NewProc("CryptUnprotectData")) }

func cryptBlob(b []byte, proc *syscall.LazyProc) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("扫码凭据为空")
	}
	in := dataBlob{uint32(len(b)), &b[0]}
	var out dataBlob
	ok, _, err := proc.Call(uintptr(unsafe.Pointer(&in)), 0, 0, 0, 0, 1, uintptr(unsafe.Pointer(&out)))
	runtime.KeepAlive(b)
	if ok == 0 {
		return nil, err
	}
	defer localFree.Call(uintptr(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Length)...), nil
}

func qrConsole() func() {
	h := syscall.Handle(os.Stderr.Fd())
	var old uint32
	if syscall.GetConsoleMode(h, &old) == nil {
		ok, _, _ := setConsoleMode.Call(uintptr(h), uintptr(old|0x5))
		if ok != 0 {
			return func() { setConsoleMode.Call(uintptr(h), uintptr(old)) }
		}
	}
	return func() {}
}
