//go:build !linux && !windows

package tui

import "fmt"

func openTerminal() (func(), error) { return nil, fmt.Errorf("请在 Windows 或 WSL 终端运行") }
func dimensions() (int, int)        { return 80, 24 }
