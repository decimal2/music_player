//go:build linux

package streamplayer

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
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
	for r.Scan() {
		var req struct{ Command []any }
		if err := json.Unmarshal(r.Bytes(), &req); err != nil {
			os.Exit(2)
		}
		if len(req.Command) == 0 {
			os.Exit(2)
		}
		switch req.Command[0] {
		case "loadfile":
			_ = e.Encode(map[string]any{"event": "property-change", "name": "duration", "data": 3})
			_ = e.Encode(map[string]string{"event": "playback-restart"})
			_ = e.Encode(map[string]any{"event": "property-change", "name": "time-pos", "data": 2.5})
		case "set_property":
			_ = e.Encode(map[string]any{"event": "property-change", "name": "pause", "data": req.Command[2]})
			if req.Command[2] == false {
				_ = e.Encode(map[string]string{"event": "end-file", "reason": "eof"})
			}
		}
	}
	os.Exit(0)
}

func TestPlaybackProcessLifecycle(t *testing.T) {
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
	// Completing a paused track in another session must not complete a Wait
	// that was observing the first track.
	before := p.current()
	if err := p.Play(ctx, "https://music.example/b", qqmusic.Track{Title: "Two", MID: "test-b"}); err != nil {
		t.Fatal(err)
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
