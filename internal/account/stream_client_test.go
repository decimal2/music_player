package account

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"music_player/internal/qqmusic"
)

// Stand in for the Python process, with the same stdin/stdout protocol on
// both operating systems. No SDK, network or real credential is involved.
func init() {
	if os.Getenv("MUSIC_PLAYER_TEST_STREAM_CHILD") != "1" || os.Args[len(os.Args)-1] != "stream-worker" {
		return
	}
	scan, out := bufio.NewScanner(os.Stdin), json.NewEncoder(os.Stdout)
	var id string
	for scan.Scan() {
		var req request
		if json.Unmarshal(scan.Bytes(), &req) != nil || req.Op != "stream" {
			os.Exit(2)
		}
		if id == "" {
			var err error
			id, err = identity(req.Credential)
			if err != nil || filepath.Base(req.Device) != "device.json" {
				os.Exit(2)
			}
		} else if len(req.Credential) != 0 || req.Device != "" {
			os.Exit(2)
		}
		switch req.MID {
		case "denied":
			_ = out.Encode(map[string]any{"error": "歌曲没有播放授权"})
			continue
		case "expired":
			_ = out.Encode(map[string]any{"expired": true, "error": "会话过期"})
			continue
		case "malformed":
			fmt.Fprintln(os.Stdout, "{")
			continue
		case "hold":
			dir := os.Getenv("MUSIC_PLAYER_TEST_STREAM_SIGNALS")
			if os.WriteFile(filepath.Join(dir, "ready"), nil, 0600) != nil {
				os.Exit(2)
			}
			for {
				if _, err := os.Stat(filepath.Join(dir, "release")); err == nil {
					break
				}
				time.Sleep(time.Millisecond)
			}
		}
		_ = out.Encode(map[string]string{"value": fmt.Sprintf("https://test.qq.com/%d/%s/%s", os.Getpid(), id, req.MID)})
	}
	os.Exit(0)
}

func setupStreamClient(t *testing.T) (*StreamClient, context.Context, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	me, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUSIC_PLAYER_PYTHON", me)
	t.Setenv("MUSIC_PLAYER_TEST_STREAM_CHILD", "1")
	t.Setenv("MUSIC_PLAYER_TEST_STREAM_SIGNALS", dir)
	switchStreamAccount(t, "1", "one")
	c := NewStreamClient()
	t.Cleanup(c.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	t.Cleanup(cancel)
	return c, ctx, dir
}

func switchStreamAccount(t *testing.T, id, key string) {
	t.Helper()
	if err := save([]byte(fmt.Sprintf(`{"musicid":%s,"musickey":%q}`, id, key))); err != nil {
		t.Fatal(err)
	}
}

func streamPID(t *testing.T, c *StreamClient, ctx context.Context, id, mid string) int {
	t.Helper()
	value, err := c.Stream(ForUser(ctx, id), qqmusic.Track{MID: mid})
	if err != nil {
		t.Fatal(err)
	}
	pidText, track, ok := strings.Cut(strings.TrimPrefix(value, "https://test.qq.com/"), "/")
	pid, err := strconv.Atoi(pidText)
	if !ok || err != nil || track != id+"/"+mid {
		t.Fatal("worker returned the wrong account or track")
	}
	return pid
}

func holdStream(t *testing.T, c *StreamClient, ctx context.Context, dir string) (<-chan error, *streamWorker) {
	t.Helper()
	result := make(chan error, 1)
	go func() {
		_, err := c.Stream(ForUser(ctx, "1"), qqmusic.Track{MID: "hold"})
		result <- err
	}()
	for {
		if _, err := os.Stat(filepath.Join(dir, "ready")); err == nil {
			break
		}
		select {
		case err := <-result:
			t.Fatalf("worker returned before hold: %v", err)
		case <-ctx.Done():
			t.Fatal("worker did not receive the request")
		case <-time.After(time.Millisecond):
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return result, c.worker
}

func assertReaped(t *testing.T, worker *streamWorker) {
	t.Helper()
	select {
	case <-worker.done:
	default:
		t.Fatal("worker was not reaped")
	}
}

func TestStreamClientReusesCredentialAndRecovers(t *testing.T) {
	c, ctx, _ := setupStreamClient(t)
	a := streamPID(t, c, ctx, "1", "one")
	if _, err := c.Stream(ctx, qqmusic.Track{MID: "denied"}); err == nil || errors.Is(err, qqmusic.ErrAuthorization) {
		t.Fatalf("track entitlement error %v", err)
	}
	if b := streamPID(t, c, ctx, "1", "two"); b != a {
		t.Fatal("healthy SDK client restarted")
	}
	for _, mid := range []string{"expired", "malformed"} {
		w := c.worker
		if _, err := c.Stream(ctx, qqmusic.Track{MID: mid}); err == nil || errors.Is(err, qqmusic.ErrAuthorization) != (mid == "expired") {
			t.Fatalf("%s returned %v", mid, err)
		}
		assertReaped(t, w)
		if pid := streamPID(t, c, ctx, "1", "again"); pid == w.process.Process.Pid {
			t.Fatal("unusable SDK client was retained")
		}
	}
	before := c.worker
	switchStreamAccount(t, "1", "rotated")
	streamPID(t, c, ctx, "1", "same-user")
	assertReaped(t, before)
	before = c.worker
	switchStreamAccount(t, "2", "two")
	if _, err := c.Stream(ForUser(ctx, "1"), qqmusic.Track{MID: "wrong-account"}); !errors.Is(err, qqmusic.ErrAuthorization) {
		t.Fatalf("stale library could use another login: %v", err)
	}
	streamPID(t, c, ctx, "2", "new-user")
	assertReaped(t, before)
	now := c.worker
	c.Close()
	assertReaped(t, now)
	if _, err := c.Stream(ctx, qqmusic.Track{MID: "after-close"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestCancelStreamReapsWorkerBeforeReplacement(t *testing.T) {
	c, ctx, dir := setupStreamClient(t)
	slow, cancel := context.WithCancel(ctx)
	defer cancel()
	result, w := holdStream(t, c, slow, dir)
	cancel()
	if pid := streamPID(t, c, ctx, "1", "latest"); pid == w.process.Process.Pid {
		t.Fatal("canceled child retained")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	assertReaped(t, w)
}

func TestSessionChangedDuringStreamDiscardsOldResult(t *testing.T) {
	c, ctx, dir := setupStreamClient(t)
	result, w := holdStream(t, c, ctx, dir)
	switchStreamAccount(t, "2", "new-login")
	if err := os.WriteFile(filepath.Join(dir, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if !errors.Is(err, qqmusic.ErrAuthorization) {
			t.Fatalf("old account's response reached playback: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("worker did not release")
	}
	assertReaped(t, w)
	streamPID(t, c, ctx, "2", "new")
}

// Done is evaluated when a second Stream call reaches the busy gate.
type waitingStreamContext struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (c *waitingStreamContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.Context.Done()
}

func TestResetDiscardsInFlightAndReopens(t *testing.T) {
	c, ctx, dir := setupStreamClient(t)
	result, w := holdStream(t, c, ctx, dir)
	waiter := &waitingStreamContext{Context: ctx, waiting: make(chan struct{})}
	queued := make(chan error, 1)
	go func() {
		_, err := c.Stream(waiter, qqmusic.Track{MID: "queued"})
		queued <- err
	}()
	select {
	case <-waiter.waiting:
	case <-ctx.Done():
		t.Fatal("second lookup missed gate")
	}
	c.Reset()
	assertReaped(t, w)
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("reset returned %v", err)
	}
	if err := <-queued; !errors.Is(err, context.Canceled) {
		t.Fatalf("old queued selection survived reset: %v", err)
	}
	streamPID(t, c, ctx, "1", "new")
}
