//go:build !windows

package desktop

import (
	"context"
	"errors"
)

var errUnsupported = errors.New("QQ 音乐桌面播放控制需要在 Windows PowerShell 中运行 music_player.exe")

func launch(string, []string) error         { return errUnsupported }
func Status(context.Context) (State, error) { return State{}, errUnsupported }
func Toggle(context.Context) error          { return errUnsupported }

func Locate(context.Context) string { return "" }
