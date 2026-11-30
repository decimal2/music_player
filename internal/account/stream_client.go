package account

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"

	"music_player/internal/qqmusic"
)

// StreamClient keeps the SDK and its HTTP connection pool warm for successive
// songs. Each child has exactly one credential and handles one request at a time.
type StreamClient struct {
	gate       chan struct{}
	mu         sync.Mutex
	worker     *streamWorker
	generation uint64
	closed     bool
}

type streamWorker struct {
	key     [32]byte
	process *exec.Cmd
	input   io.WriteCloser
	output  io.ReadCloser
	lines   *bufio.Scanner
	done    chan struct{}
	stop    sync.Once
}

func NewStreamClient() *StreamClient { return &StreamClient{gate: make(chan struct{}, 1)} }

func startStreamWorker(key [32]byte, dir string) (*streamWorker, error) {
	python, err := interpreter()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(python, "-I", "-X", "utf8", "-B", "-u", "-c", bridge, "stream-worker")
	cmd.Dir = dir
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	// Keep the read end independent of cmd.Wait so a final diagnostic from
	// an early-exiting Python interpreter can still be read in full.
	output, childOut, err := os.Pipe()
	if err != nil {
		input.Close()
		return nil, err
	}
	cmd.Stdout = childOut
	err = cmd.Start()
	childOut.Close()
	if err != nil {
		input.Close()
		output.Close()
		return nil, fmt.Errorf("启动取流组件: %w", err)
	}
	w := &streamWorker{key: key, process: cmd, input: input, output: output, lines: bufio.NewScanner(output), done: make(chan struct{})}
	w.lines.Buffer(make([]byte, 4096), 1<<20)
	go func() { _ = cmd.Wait(); close(w.done) }()
	return w, nil
}

func (w *streamWorker) close() {
	w.stop.Do(func() {
		_ = w.process.Process.Kill()
		_ = w.input.Close()
		_ = w.output.Close()
		<-w.done
	})
}

func (c *StreamClient) getWorker(key [32]byte, dir string, generation uint64) (*streamWorker, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.generation != generation {
		return nil, false, context.Canceled
	}
	if w := c.worker; w != nil {
		if w.key == key {
			select {
			case <-w.done:
			default:
				return w, false, nil
			}
		}
		w.close()
		c.worker = nil
	}
	w, err := startStreamWorker(key, dir)
	if err == nil {
		c.worker = w
	}
	return w, true, err
}

func (c *StreamClient) Stream(ctx context.Context, t qqmusic.Track) (string, error) {
	if t.MID == "" {
		return "", errors.New("曲目缺少 MID")
	}
	c.mu.Lock()
	generation := c.generation
	closed := c.closed
	c.mu.Unlock()
	if closed {
		return "", context.Canceled
	}
	select {
	case c.gate <- struct{}{}:
		defer func() { <-c.gate }()
	case <-ctx.Done():
		return "", ctx.Err()
	}
	cred, err := boundCredential(ctx)
	if err != nil {
		c.mu.Lock()
		if generation != c.generation {
			c.mu.Unlock()
			return "", context.Canceled
		}
		w := c.worker
		c.mu.Unlock()
		if errors.Is(err, qqmusic.ErrAuthorization) && w != nil {
			w.close()
		}
		return "", err
	}
	dir, err := accountDir()
	if err != nil {
		return "", err
	}
	w, fresh, err := c.getWorker(sha256.Sum256(cred), dir, generation)
	if err != nil {
		return "", err
	}
	req := request{Op: "stream", MID: t.MID, MediaMID: t.MediaMID, SongType: t.SongType}
	if fresh {
		req.Credential = cred
		req.Device = filepath.Join(dir, "device.json")
	}
	// Canceling an in-flight line discards that child, never allowing a late
	// response to become the next song's URL.
	stop := context.AfterFunc(ctx, w.close)
	var reply struct {
		Value   string
		Error   string
		Expired bool
	}
	err = json.NewEncoder(w.input).Encode(req)
	if err == nil {
		if w.lines.Scan() {
			err = json.Unmarshal(w.lines.Bytes(), &reply)
		} else {
			err = io.ErrUnexpectedEOF
		}
	}
	stopped := stop()
	c.mu.Lock()
	invalidated := generation != c.generation
	c.mu.Unlock()
	if !stopped || err != nil || invalidated {
		w.close()
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if invalidated {
			return "", context.Canceled
		}
		return "", errors.New("取流组件连接中断，请重试点播")
	}
	if reply.Expired {
		w.close()
		return "", fmt.Errorf("%s: %w", reply.Error, qqmusic.ErrAuthorization)
	}
	if reply.Error != "" {
		return "", errors.New(reply.Error)
	}
	if reply.Value == "" {
		w.close()
		return "", errors.New("QQ 音乐未返回播放地址")
	}
	// A different terminal can log out, renew credentials, or switch users
	// while the SDK is awaiting QQ Music. Only hand the URL to this session.
	current, err := StreamSession(ctx)
	if err != nil || current != w.key {
		w.close()
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("本机扫码会话已更换，请重新点播: %w", qqmusic.ErrAuthorization)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if generation != c.generation {
		return "", context.Canceled
	}
	return reply.Value, nil
}

func (c *StreamClient) reset(final bool) {
	c.mu.Lock()
	c.generation++
	w := c.worker
	c.worker = nil
	c.closed = c.closed || final
	c.mu.Unlock()
	if w != nil {
		w.close()
	}
}
func (c *StreamClient) Reset() { c.reset(false) }
func (c *StreamClient) Close() { c.reset(true) }
