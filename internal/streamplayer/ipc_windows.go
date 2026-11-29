//go:build windows

package streamplayer

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

func startWithIPC(ctx context.Context, cmd *exec.Cmd) (io.ReadWriteCloser, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	addr := fmt.Sprintf(`\\.\pipe\music_player_%x`, id)
	cmd.Args = append(cmd.Args, "--input-ipc-server="+addr)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		conn, err := os.OpenFile(addr, os.O_RDWR, 0)
		if err == nil {
			return conn, nil
		}
		select {
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return nil, fmt.Errorf("无法连接 mpv 命名管道: %w", ctx.Err())
		case <-time.After(35 * time.Millisecond):
		}
	}
}
