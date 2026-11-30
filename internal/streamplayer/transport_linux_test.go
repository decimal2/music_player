//go:build linux

package streamplayer

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"music_player/internal/qqmusic"
)

// The subprocess has the same inherited fd as mpv and uses plain read/write.
// This exercises switching, command ordering, cancellation and exit cleanup
// on builders which do not have an audio device or a system mpv install.
func init() {
	if os.Getenv("MUSIC_PLAYER_TEST_MPV_CHILD") != "1" {
		return
	}
	ipc := os.NewFile(3, "mpv-ipc")
	r := bufio.NewScanner(ipc)
	e := json.NewEncoder(ipc)
	var entry int64
	var paused bool
	var logs bool
	for r.Scan() {
		var req struct {
			ID      int64 `json:"request_id"`
			Command []any
		}
		if err := json.Unmarshal(r.Bytes(), &req); err != nil {
			os.Exit(2)
		}
		if len(req.Command) == 0 {
			os.Exit(2)
		}
		if req.Command[0] == "observe_property" && os.Getenv("MUSIC_PLAYER_TEST_HOLD_OBSERVE") == "1" {
			continue
		}
		if req.Command[0] == "request_log_messages" && req.Command[1] == "warn" {
			switch os.Getenv("MUSIC_PLAYER_TEST_LOG_MODE") {
			case "unsupported":
				_ = e.Encode(map[string]any{"request_id": req.ID, "error": "command not found"})
				continue
			case "long":
				_ = e.Encode(map[string]any{"event": "log-message", "text": strings.Repeat("x", 200000)})
			}
			logs = true
		}
		if req.Command[0] == "loadfile" && os.Getenv("MUSIC_PLAYER_TEST_REQUIRE_LOGS") == "1" && !logs {
			os.Exit(2)
		}
		var stall string
		if req.Command[0] == "loadfile" && req.Command[1] == "https://music.example/stall?sig=secret" {
			stall = os.Getenv("MUSIC_PLAYER_TEST_STALL")
		}
		if stall == "reply" {
			continue
		}
		_ = e.Encode(map[string]any{"request_id": req.ID, "error": "success"})
		switch req.Command[0] {
		case "loadfile":
			if stall == "start-file" {
				continue
			}
			if entry > 0 {
				_ = e.Encode(map[string]any{"event": "end-file", "reason": "stop", "playlist_entry_id": entry})
			}
			entry++
			if stall == "file-loaded" {
				_ = e.Encode(map[string]any{"event": "start-file", "playlist_entry_id": 0})
				continue
			}
			_ = e.Encode(map[string]any{"event": "start-file", "playlist_entry_id": entry})
			if req.Command[1] == "https://music.example/slow" {
				continue // no acknowledgement of playback until cancelled by the caller
			}
			_ = e.Encode(map[string]string{"event": "file-loaded"})
			if stall == "playback-restart" {
				continue
			}
			_ = e.Encode(map[string]any{"event": "property-change", "name": "duration", "data": 3})
			_ = e.Encode(map[string]string{"event": "playback-restart"})
			_ = e.Encode(map[string]any{"event": "property-change", "name": "time-pos", "data": 2.5})
		case "cycle", "set_property":
			if req.Command[0] == "cycle" {
				paused = !paused
			} else {
				paused = req.Command[2].(bool)
			}
			_ = e.Encode(map[string]any{"event": "property-change", "name": "pause", "data": paused})
			if !paused && req.Command[0] == "cycle" {
				_ = e.Encode(map[string]any{"event": "end-file", "reason": "eof", "playlist_entry_id": entry})
			}
		}
	}
	os.Exit(0)
}

func TestOptionalMpvDiagnosticsDoNotBlockPlayback(t *testing.T) {
	for _, mode := range []string{"unsupported", "long"} {
		t.Run(mode, func(t *testing.T) {
			fakeMpv(t)
			t.Setenv("MUSIC_PLAYER_TEST_LOG_MODE", mode)
			p := New()
			defer p.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := p.Play(ctx, "https://music.example/normal", qqmusic.Track{}); err != nil {
				t.Fatalf("play with %s diagnostic log: %v", mode, err)
			}
		})
	}
}

func TestOpeningTimeoutReportsMpvProgress(t *testing.T) {
	for _, tc := range []struct{ stall, want string }{
		{"reply", "等待 mpv 应答打开命令"},
		{"start-file", "mpv 已接受打开命令，等待开始加载"},
		{"file-loaded", "mpv 已开始打开音源，等待加载完成"},
		{"playback-restart", "音频已加载，等待 mpv 确认起播"},
	} {
		t.Run(tc.stall, func(t *testing.T) {
			fakeMpv(t)
			t.Setenv("MUSIC_PLAYER_TEST_STALL", tc.stall)
			p := New()
			defer p.Close()
			if err := p.Play(context.Background(), "https://music.example/ready", qqmusic.Track{}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			err := p.Play(ctx, "https://music.example/stall?sig=secret", qqmusic.Track{Title: "原色"})
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("expected timeout at %q, got %v", tc.want, err)
			}
		})
	}
}

func fakeMpv(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	me, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(me, filepath.Join(dir, "mpv")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("MUSIC_PLAYER_TEST_MPV_CHILD", "1")
}

func TestPlaybackProcessLifecycle(t *testing.T) {
	fakeMpv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := New()
	defer p.Close()
	if err := p.Play(ctx, "https://music.example/f?sig=hidden", qqmusic.Track{Title: "One"}); err != nil {
		t.Fatal(err)
	}
	if err := p.Toggle(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Status(ctx); err != nil || st.Status != "Paused" || st.Position <= 0 {
		t.Fatalf("%+v %v", st, err)
	}
	// Replacing a paused track starts the new track and wakes old waiters.
	before := p.current()
	if err := p.Play(ctx, "https://music.example/b", qqmusic.Track{Title: "Two", MID: "test-b"}); err != nil {
		t.Fatal(err)
	}
	if before.engine != p.current().engine {
		t.Fatal("normal replacement relaunched mpv")
	}
	if err := before.wait(ctx, func(s *playback) bool { return s.eof }); err == nil {
		t.Fatal("stale track completed")
	}
	if err := p.Toggle(ctx); err != nil {
		t.Fatal(err)
	}
	// If the final playback event follows the resume immediately, Toggle may
	// observe EOF before observing the intermediate resumed state.
	_ = p.Toggle(ctx)
	if err := p.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := p.Status(ctx)
	if err != nil || st.Title != "Two" || st.Status != "Stopped" || st.EndedMID != "test-b" || st.Position != 3*time.Second {
		t.Fatalf("%+v %v", st, err)
	}
	p.Close()
	if err := p.Play(ctx, "https://music.example/b", qqmusic.Track{}); err == nil {
		t.Fatal("play after Close")
	}
}

// A user can replace an opening track even when mpv never confirms it.
func TestLatestPlayInterruptsOpeningAndStopAllowsNewAccount(t *testing.T) {
	fakeMpv(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := New()
	defer p.Close()
	first := make(chan error, 1)
	go func() {
		first <- p.Play(ctx, "https://music.example/slow", qqmusic.Track{MID: "slow"})
	}()
	for {
		s, _ := p.Status(ctx)
		if s.MID == "slow" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("first track did not reach opening")
		case <-time.After(time.Millisecond):
		}
	}
	slow := p.current().engine
	if err := p.Play(ctx, "https://music.example/new", qqmusic.Track{MID: "new"}); err != nil {
		t.Fatal(err)
	}
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("superseded load returned %v", err)
	}
	select {
	case <-slow.done:
	default:
		t.Fatal("stale loading process still running")
	}
	current := p.current()
	if current.state.MID != "new" {
		t.Fatalf("unexpected current track %q", current.state.MID)
	}
	p.Stop()
	select {
	case <-current.engine.done:
	default:
		t.Fatal("stopped process still running")
	}
	if s, err := p.Status(ctx); err != nil || s.Status != "Stopped" {
		t.Fatalf("%+v %v", s, err)
	}
	if err := p.Play(ctx, "https://music.example/relogin", qqmusic.Track{MID: "other"}); err != nil {
		t.Fatal(err)
	}
}

func TestCloseWhileRuntimeStarts(t *testing.T) {
	fakeMpv(t)
	t.Setenv("MUSIC_PLAYER_TEST_HOLD_OBSERVE", "1")
	p := New()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.Play(ctx, "https://music.example/a", qqmusic.Track{MID: "a"}) }()
	var engine *engine
	for engine == nil {
		p.mu.Lock()
		engine = p.engine
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			t.Fatal("runtime missing")
		case <-time.After(time.Millisecond):
		}
	}
	p.Close()
	select {
	case <-engine.done:
	default:
		t.Fatal("quit returned before mpv exited")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled startup reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("load still waiting after quit")
	}
}

func TestPlayStagesAndEventDrivenStatus(t *testing.T) {
	fakeMpv(t)
	t.Setenv("MUSIC_PLAYER_TEST_REQUIRE_LOGS", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p := New()
	defer p.Close()
	updates := p.Updates()
	if cap(updates) != 1 || p.Updates() != updates {
		t.Fatal("updates must coalesce on a stable channel")
	}

	var stages []string
	report := func(label string) {
		stages = append(stages, label)
		if label == "mpv 正在打开音频" {
			p.mu.Lock()
			e := p.engine
			p.mu.Unlock()
			if e == nil {
				t.Fatal("reported opening before startup")
			}
			e.mu.Lock()
			observed := e.nextID >= 3 && len(e.replies) == 0
			e.mu.Unlock()
			if !observed {
				t.Fatal("reported opening before the observation handshake finished")
			}
		}
	}
	checkStage := func(wantFirst string) {
		t.Helper()
		if len(stages) != 2 || stages[0] != wantFirst || stages[1] != "mpv 正在打开音频" {
			t.Fatalf("unexpected stages %q", stages)
		}
		stages = nil
	}

	// Drive the assertions exclusively from notifications, as the UI does.
	await := func(matches func(State) bool) {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				t.Fatal("no player update for expected state")
			case <-updates:
				st, err := p.Status(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if matches(st) {
					return
				}
			}
		}
	}
	if err := p.PlayWithStages(ctx, "https://music.example/one", qqmusic.Track{MID: "one"}, report); err != nil {
		t.Fatal(err)
	}
	checkStage("正在连接 mpv")
	await(func(st State) bool { return st.Status == "Playing" && st.MID == "one" && st.Position > 0 })
	if err := p.Toggle(ctx); err != nil {
		t.Fatal(err)
	}
	await(func(st State) bool { return st.Status == "Paused" })

	if err := p.PlayWithStages(ctx, "https://music.example/two", qqmusic.Track{MID: "two"}, report); err != nil {
		t.Fatal(err)
	}
	checkStage("正在复用 mpv")
	await(func(st State) bool { return st.Status == "Playing" && st.MID == "two" && st.Position > 0 })

	old := p.current().engine
	p.Stop()
	await(func(st State) bool { return st.Status == "Stopped" && st.MID == "" })
	old.mu.Lock()
	old.notify()
	old.mu.Unlock()
	select {
	case <-updates:
		t.Fatal("detached transport emitted an update")
	default:
	}
}
