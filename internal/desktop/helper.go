package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// childEnv keeps the account credential inside music_player even when the
// caller provided it via a case-insensitive Windows environment variable.
func childEnv(env []string) []string {
	filtered := make([]string, 0, len(env))
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(name, "QQMUSIC_API_KEY") {
			filtered = append(filtered, entry)
		}
	}
	return filtered
}

// The helper owns a single PowerShell process. Each request gets one UTF-8
// JSON line in response. stdin closes on parent exit, which ends ReadLine().
type helper struct {
	newCmd func() *exec.Cmd
	gate   chan struct{}
	cmd    *exec.Cmd
	input  io.WriteCloser
	output *bufio.Scanner
}

func newHelper(newCmd func() *exec.Cmd) *helper {
	return &helper{newCmd: newCmd, gate: make(chan struct{}, 1)}
}

func (h *helper) start() error {
	cmd := h.newCmd()
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		out.Close()
		return err
	}
	h.cmd, h.input, h.output = cmd, in, bufio.NewScanner(out)
	return nil
}

func (h *helper) stop() {
	h.input.Close()
	_ = h.cmd.Process.Kill()
	_ = h.cmd.Wait()
	h.cmd, h.input, h.output = nil, nil, nil
}

type reply struct {
	Title, Artist, Status, Error string
	PositionMS, DurationMS       int64
}

func (h *helper) exchange(op string) (reply, error) {
	var r reply
	if _, err := io.WriteString(h.input, op+"\n"); err != nil {
		return r, err
	}
	if !h.output.Scan() {
		if err := h.output.Err(); err != nil {
			return r, err
		}
		return r, io.ErrUnexpectedEOF
	}
	line := bytes.TrimPrefix(h.output.Bytes(), []byte{0xef, 0xbb, 0xbf})
	if err := json.Unmarshal(line, &r); err != nil {
		return r, fmt.Errorf("无法解析 Windows 媒体状态: %w", err)
	}
	if r.Error == "" && r.Status == "" {
		return r, errors.New("媒体会话助手返回空状态")
	}
	return r, nil
}

func (h *helper) query(ctx context.Context, op string) (State, error) {
	// Queue time counts toward the same deadline as the underlying WinRT calls.
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	select {
	case h.gate <- struct{}{}:
		defer func() { <-h.gate }()
	case <-ctx.Done():
		return State{}, ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	if h.cmd == nil {
		if err := h.start(); err != nil {
			return State{}, fmt.Errorf("启动 Windows 媒体会话助手: %w", err)
		}
	}
	// Cancel blocked pipe I/O by terminating only the helper. Wait for the
	// cancellation callback before releasing the gate for the next request.
	process := h.cmd.Process
	killed := make(chan struct{})
	stopCancel := context.AfterFunc(ctx, func() { _ = process.Kill(); close(killed) })
	r, err := h.exchange(op)
	if !stopCancel() {
		<-killed
	}
	if err != nil || ctx.Err() != nil {
		h.stop()
		if ctx.Err() != nil {
			return State{}, ctx.Err()
		}
		return State{}, fmt.Errorf("Windows 媒体会话连接中断: %w", err)
	}
	if r.Error != "" {
		return State{}, fmt.Errorf("QQ 音乐媒体会话: %s", r.Error)
	}
	return State{Title: r.Title, Artist: r.Artist, Status: r.Status, Position: time.Duration(r.PositionMS) * time.Millisecond, Duration: time.Duration(r.DurationMS) * time.Millisecond}, nil
}
