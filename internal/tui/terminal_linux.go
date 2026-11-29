//go:build linux

package tui

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func ioctl(fd, request uintptr, ptr unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, request, uintptr(ptr))
	if errno != 0 {
		return errno
	}
	return nil
}
func openTerminal() (func(), error) {
	fd := os.Stdin.Fd()
	var old syscall.Termios
	if err := ioctl(fd, syscall.TCGETS, unsafe.Pointer(&old)); err != nil {
		return nil, fmt.Errorf("需要交互式终端: %w", err)
	}
	var out syscall.Termios
	if err := ioctl(os.Stdout.Fd(), syscall.TCGETS, unsafe.Pointer(&out)); err != nil {
		return nil, err
	}
	mode := old
	mode.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG
	mode.Iflag &^= syscall.IXON | syscall.ICRNL
	mode.Cc[syscall.VMIN] = 1
	mode.Cc[syscall.VTIME] = 0
	if err := ioctl(fd, syscall.TCSETS, unsafe.Pointer(&mode)); err != nil {
		return nil, err
	}
	return func() { _ = ioctl(fd, syscall.TCSETS, unsafe.Pointer(&old)) }, nil
}
func dimensions() (int, int) {
	var size [4]uint16
	if ioctl(os.Stdout.Fd(), syscall.TIOCGWINSZ, unsafe.Pointer(&size)) != nil || size[0] == 0 {
		return 80, 24
	}
	return int(size[1]), int(size[0])
}
