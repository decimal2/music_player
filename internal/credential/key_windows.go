//go:build windows

package credential

import (
	"errors"
	"fmt"
	"syscall"
	"unsafe"
)

var (
	advapi    = syscall.NewLazyDLL("advapi32.dll")
	credRead  = advapi.NewProc("CredReadW")
	credFree  = advapi.NewProc("CredFree")
	target, _ = syscall.UTF16PtrFromString("music_player/QQMusic/APIKey")
)

type nativeCredential struct {
	Flags, Type             uint32
	TargetName, Comment     *uint16
	LastWritten             syscall.Filetime
	BlobSize                uint32
	Blob                    *byte
	Persist, AttributeCount uint32
	Attributes              uintptr
	Alias, UserName         *uint16
}

func Read() (string, error) {
	var c *nativeCredential
	ok, _, err := credRead.Call(uintptr(unsafe.Pointer(target)), 1, 0, uintptr(unsafe.Pointer(&c)))
	if ok == 0 {
		if errors.Is(err, syscall.Errno(1168)) {
			return "", nil
		}
		return "", fmt.Errorf("读取 Windows 凭据管理器失败: %w", err)
	}
	defer credFree.Call(uintptr(unsafe.Pointer(c)))
	if c.BlobSize == 0 {
		return "", nil
	}
	return string(unsafe.Slice(c.Blob, c.BlobSize)), nil
}
