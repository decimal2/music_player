//go:build linux || darwin || freebsd || netbsd || openbsd || dragonfly

package streamplayer

import (
	"context"
	"io"
	"os"
	"os/exec"
	"syscall"
)

// mpv takes ownership of fd 3. This connected socket pair has no filesystem
// entry, so unrelated processes cannot join the control connection.
func startWithIPC(_ context.Context, cmd *exec.Cmd) (io.ReadWriteCloser, error) {
	// Atomically establish close-on-exec relative to other Go process starts.
	syscall.ForkLock.RLock()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err == nil {
		syscall.CloseOnExec(fds[0])
		syscall.CloseOnExec(fds[1])
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return nil, err
	}
	parent := os.NewFile(uintptr(fds[0]), "music_player-ipc")
	child := os.NewFile(uintptr(fds[1]), "mpv-ipc")
	defer child.Close()
	cmd.ExtraFiles = []*os.File{child}
	cmd.Args = append(cmd.Args, "--input-ipc-client=fd://3")
	if err := cmd.Start(); err != nil {
		parent.Close()
		return nil, err
	}
	return parent, nil
}
