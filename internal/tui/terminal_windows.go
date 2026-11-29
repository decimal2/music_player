//go:build windows

package tui

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var setConsoleMode = kernel.NewProc("SetConsoleMode")
var getScreenInfo = kernel.NewProc("GetConsoleScreenBufferInfo")

func setMode(handle syscall.Handle, mode uint32) error {
	ok, _, err := setConsoleMode.Call(uintptr(handle), uintptr(mode))
	if ok == 0 {
		return err
	}
	return nil
}

func openTerminal() (func(), error) {
	in, out := syscall.Handle(os.Stdin.Fd()), syscall.Handle(os.Stdout.Fd())
	var a, b uint32
	if err := syscall.GetConsoleMode(in, &a); err != nil {
		return nil, fmt.Errorf("请在交互式 PowerShell 中启动播放器: %w", err)
	}
	if err := syscall.GetConsoleMode(out, &b); err != nil {
		return nil, err
	}
	// Ask the console host to encode arrow keys as CSI sequences.
	if err := setMode(in, (a&^(0x1|0x2|0x4))|0x200); err != nil {
		return nil, err
	}
	if err := setMode(out, b|0x1|0x4); err != nil {
		_ = setMode(in, a)
		return nil, err
	}
	return func() { _ = setMode(in, a); _ = setMode(out, b) }, nil
}

func dimensions() (int, int) {
	var info struct {
		SizeX, SizeY, CursorX, CursorY       int16
		Attributes                           uint16
		Left, Top, Right, Bottom, MaxX, MaxY int16
	}
	ok, _, _ := getScreenInfo.Call(os.Stdout.Fd(), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 80, 24
	}
	return int(info.Right - info.Left + 1), int(info.Bottom - info.Top + 1)
}
