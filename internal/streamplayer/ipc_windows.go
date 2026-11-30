//go:build windows

package streamplayer

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

func startWithIPC(ctx context.Context, cmd *exec.Cmd) (io.ReadWriteCloser, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, err
	}
	addr := fmt.Sprintf(`\\.\pipe\music_player_%x`, id)
	name, err := syscall.UTF16PtrFromString(addr)
	if err != nil {
		return nil, err
	}
	cmd.Args = append(cmd.Args, "--input-ipc-server="+addr)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		h, err := syscall.CreateFile(name, syscall.GENERIC_READ|syscall.GENERIC_WRITE, 0, nil,
			syscall.OPEN_EXISTING, syscall.FILE_FLAG_OVERLAPPED, 0)
		if err == nil {
			return &duplexPipe{handle: h}, nil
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

// os.File on Windows holds the same lock across blocking pipe reads and
// writes. An idle event listener can therefore prevent its own next command
// from being sent. Use an overlapped handle and a per-operation completion
// event so the JSON reader and writer can run independently.
type duplexPipe struct {
	handle    syscall.Handle
	mu        sync.Mutex
	closed    bool
	pending   sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
}

var (
	kernel32            = syscall.NewLazyDLL("kernel32.dll")
	createEvent         = kernel32.NewProc("CreateEventW")
	getOverlappedResult = kernel32.NewProc("GetOverlappedResult")
)

func (p *duplexPipe) Read(buf []byte) (int, error)  { return p.transfer(buf, syscall.ReadFile) }
func (p *duplexPipe) Write(buf []byte) (int, error) { return p.transfer(buf, syscall.WriteFile) }

type pipeOperation func(syscall.Handle, []byte, *uint32, *syscall.Overlapped) error

func (p *duplexPipe) transfer(buf []byte, submit pipeOperation) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	ev, _, winErr := createEvent.Call(0, 1, 0, 0)
	if ev == 0 {
		return 0, winErr
	}
	defer syscall.CloseHandle(syscall.Handle(ev))

	op := &syscall.Overlapped{HEvent: syscall.Handle(ev)}
	var n uint32
	var pinned runtime.Pinner
	pinned.Pin(&buf[0])
	pinned.Pin(op)
	pinned.Pin(&n)
	defer pinned.Unpin()

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0, os.ErrClosed
	}
	p.pending.Add(1)
	// Submit under the close lock so CancelIoEx sees every outstanding I/O.
	err := submit(p.handle, buf, &n, op)
	p.mu.Unlock()
	defer p.pending.Done()
	if err == nil || err == syscall.ERROR_IO_PENDING {
		ok, _, result := getOverlappedResult.Call(uintptr(p.handle), uintptr(unsafe.Pointer(op)), uintptr(unsafe.Pointer(&n)), 1)
		if ok == 0 {
			err = result
		} else {
			err = nil
		}
	}
	if err == syscall.ERROR_BROKEN_PIPE {
		return int(n), io.EOF
	}
	return int(n), err
}

func (p *duplexPipe) Close() error {
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		_ = syscall.CancelIoEx(p.handle, nil)
		p.mu.Unlock()
		p.pending.Wait()
		p.closeErr = syscall.CloseHandle(p.handle)
	})
	return p.closeErr
}
