package streamplayer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"music_player/internal/qqmusic"
)

func TestPlayerErrorHidesSignedURL(t *testing.T) {
	p := New()
	defer p.Close()
	err := p.Play(context.Background(), "file:///tmp/secret-token", qqmusic.Track{})
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("unexpected URL error %v", err)
	}
}

func TestEndFileReportsSafeMediaError(t *testing.T) {
	for _, tc := range []struct{ reason, want string }{
		{"loading failed", "音源加载失败"},
		{"unrecognized file format", "无法识别音频格式"},
		{"audio output initialization failed", "音频输出设备初始化失败"},
		{"loading failed https://cdn.example/track?key=secret", "mpv 报告播放错误"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			e := &engine{}
			e.pending = &playback{engine: e}
			e.apply(message{Event: "start-file", EntryID: 1})
			var m message
			if err := json.Unmarshal([]byte(`{"event":"end-file","reason":"error","playlist_entry_id":1,"file_error":"`+tc.reason+`"}`), &m); err != nil {
				t.Fatal(err)
			}
			e.apply(m)
			err := e.active.err
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestMpvLogsExplainOpeningFailuresWithoutExposingSource(t *testing.T) {
	for _, tc := range []struct{ prefix, text, want string }{
		{"ffmpeg", "https: HTTP error 403 Forbidden: https://example/?sig=secret", "HTTP 403"},
		{"curl", "error: Could not resolve hostname https://example/?sig=secret", "域名解析失败"},
		{"curl", "error: Could not connect to server", "无法连接到音源服务器"},
		{"ffmpeg", "tcp: Connection refused for secret", "连接被拒绝"},
		{"ffmpeg", "tls: TLS certificate verification failed.", "TLS 证书验证失败"},
		{"ao", "Failed to initialize audio driver 'secret'", "音频输出设备初始化失败"},
		{"ao/pulse", "Init failed: Connection refused", "音频输出设备连接被拒绝"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			e := &engine{}
			track := &playback{engine: e}
			e.pending = track
			e.apply(message{Event: "start-file", EntryID: 1})
			log, _ := json.Marshal(map[string]string{"event": "log-message", "prefix": tc.prefix, "level": "error", "text": tc.text})
			var m message
			if err := json.Unmarshal(log, &m); err != nil {
				t.Fatal(err)
			}
			e.apply(m)
			timeout := track.openingTimeout()
			if !errors.Is(timeout, context.DeadlineExceeded) || !strings.HasPrefix(timeout.Error(), tc.want) || strings.Contains(timeout.Error(), "secret") {
				t.Fatalf("unexpected timeout: %v", timeout)
			}
			e.apply(message{Event: "end-file", Reason: "error", FileError: "loading failed", EntryID: 1})
			if err := track.err; err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("unexpected loading error: %v", err)
			}
			next := &playback{engine: e}
			e.pending = next
			e.apply(m) // An untagged message between tracks cannot explain the new track.
			e.apply(message{Event: "start-file", EntryID: 2})
			if err := next.openingTimeout(); strings.Contains(err.Error(), tc.want) {
				t.Fatalf("old track's error reached replacement: %v", err)
			}
		})
	}
}

func wav(t *testing.T, length float64) string {
	t.Helper()
	const rate = 8000
	data := make([]byte, int(length*rate)*2)
	buf := new(bytes.Buffer)
	buf.WriteString("RIFF")
	binary.Write(buf, binary.LittleEndian, uint32(36+len(data)))
	buf.WriteString("WAVEfmt ")
	for _, n := range []any{uint32(16), uint16(1), uint16(1), uint32(rate), uint32(rate * 2), uint16(2), uint16(16)} {
		if err := binary.Write(buf, binary.LittleEndian, n); err != nil {
			t.Fatal(err)
		}
	}
	buf.WriteString("data")
	binary.Write(buf, binary.LittleEndian, uint32(len(data)))
	buf.Write(data)
	path := filepath.Join(t.TempDir(), "test audio.wav")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRealMpvTransport(t *testing.T) {
	mpv, err := Executable()
	if err != nil {
		if os.Getenv("MUSIC_PLAYER_REQUIRE_MPV") == "1" {
			t.Fatal("packaged mpv required on PATH for this smoke test")
		}
		t.Skip("install mpv to exercise the real control transport")
	}
	if os.Getenv("MUSIC_PLAYER_REQUIRE_BUNDLE") == "1" {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(filepath.Dir(exe), mpv)
		if err != nil || !filepath.IsLocal(rel) {
			t.Fatalf("expected extracted mpv beside release, got %q", mpv)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	p := New()
	defer p.Close()
	// The null audio driver decodes the WAV and advances the playback clock.
	args := []string{"--ao=null"}
	if err := p.play(ctx, wav(t, 4), qqmusic.Track{Title: "第一首"}, args, nil); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Status(ctx); err != nil || st.Status != "Playing" || st.Title != "第一首" {
		t.Fatalf("%+v %v", st, err)
	}
	updates := p.Updates()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("mpv did not notify progress")
		case <-updates:
		}
		st, err := p.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Status == "Playing" && st.Position > 0 {
			break
		}
	}
	if err := p.Toggle(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := p.Status(ctx); st.Status != "Paused" {
		t.Fatalf("%+v", st)
	}
	if err := p.Toggle(ctx); err != nil {
		t.Fatal(err)
	}
	first := p.current()
	if err := p.play(ctx, wav(t, 0.6), qqmusic.Track{Title: "第二首", MID: "second"}, args, nil); err != nil {
		t.Fatal(err)
	}
	if first.engine != p.current().engine {
		t.Fatal("normal replacement relaunched mpv")
	}
	if err := first.wait(ctx, func(s *playback) bool { return s.eof }); err == nil {
		t.Fatal("replacement looked like natural completion")
	}
	if err := p.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Status(ctx); err != nil || st.Title != "第二首" || st.MID != "second" || st.Status != "Stopped" || st.EndedMID != "second" || st.Position <= 0 || st.Duration <= 0 {
		t.Fatalf("%+v %v", st, err)
	}
	if err := p.play(ctx, wav(t, 4), qqmusic.Track{MID: "exit"}, args, nil); err != nil {
		t.Fatal(err)
	}
	last := p.current()
	p.Close()
	if err := last.wait(ctx, func(t *playback) bool { return t.eof }); err == nil {
		t.Fatal("quit during playback reported natural EOF")
	}
	select {
	case <-first.engine.done:
	default:
		t.Fatal("mpv still running after exit")
	}
	p = New()
	defer p.Close()
	if err := p.play(ctx, filepath.Join(t.TempDir(), "missing.invalid"), qqmusic.Track{Title: "missing"}, args, nil); err == nil {
		t.Fatal("missing file reported Playing")
	}
}

// mpv can deliver a restart from the previous file between a loadfile command
// and the new start-file. The visible track and EOF must follow the entry ID.
func TestReplaceEventAttribution(t *testing.T) {
	e := &engine{}
	old := &playback{engine: e, entryID: 10, loaded: true, started: true, state: State{MID: "a", Status: "Playing"}}
	next := &playback{engine: e, state: State{MID: "b", Status: "Opening"}}
	e.active, e.pending = old, next
	e.apply(message{Event: "playback-restart"})
	if next.started || e.active != old {
		t.Fatal("previous restart confirmed pending track")
	}
	e.apply(message{Event: "start-file", EntryID: 12})
	e.apply(message{Event: "playback-restart"})
	if next.started {
		t.Fatal("untagged restart confirmed an unloaded replacement")
	}
	e.apply(message{Event: "end-file", Reason: "eof", EntryID: 10})
	if !errors.Is(old.err, errReplaced) || next.finished() || next.started {
		t.Fatal("stale EOF applied to replacement")
	}
	e.apply(message{Event: "file-loaded"})
	e.apply(message{Event: "playback-restart"})
	e.apply(message{Event: "end-file", Reason: "eof", EntryID: 12})
	if !next.started || !next.eof || next.state.EndedMID != "b" {
		t.Fatalf("%+v", next.state)
	}
}
