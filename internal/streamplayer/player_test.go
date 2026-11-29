package streamplayer

import (
	"bytes"
	"context"
	"encoding/binary"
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
	if _, err := Executable(); err != nil {
		t.Skip("install mpv to exercise the real control transport")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	p := New()
	defer p.Close()
	// The null audio driver decodes the WAV and advances the playback clock.
	args := []string{"--ao=null"}
	if err := p.play(ctx, wav(t, 4), qqmusic.Track{Title: "第一首"}, args); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Status(ctx); err != nil || st.Status != "Playing" || st.Title != "第一首" {
		t.Fatalf("%+v %v", st, err)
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
	if err := p.play(ctx, wav(t, 0.6), qqmusic.Track{Title: "第二首", MID: "second"}, args); err != nil {
		t.Fatal(err)
	}
	if err := first.wait(ctx, func(s *playback) bool { return s.eof }); err == nil {
		t.Fatal("replacement looked like natural completion")
	}
	if err := p.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Status(ctx); err != nil || st.Title != "第二首" || st.Status != "Stopped" || st.EndedMID != "second" || st.Position <= 0 || st.Duration <= 0 {
		t.Fatalf("%+v %v", st, err)
	}
	if err := p.play(ctx, filepath.Join(t.TempDir(), "missing.invalid"), qqmusic.Track{Title: "missing"}, args); err == nil {
		t.Fatal("missing file reported Playing")
	}
}
