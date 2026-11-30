package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

func TestPendingSearchDoesNotTakeOverCommittedQueue(t *testing.T) {
	list := sampleModel().list
	list.Tracks = append(list.Tracks, qqmusic.Track{MID: "c", Title: "第三首"})
	c := testController(t, &App{Playlist: list, Callbacks: Callbacks{Play: func(ctx context.Context, t qqmusic.Track, _ func(string)) error {
		if t.MID == "x" || t.MID == "b" {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}}})
	c.key("enter")
	waitFor(t, c, func() bool { return c.active != nil })
	c.showResults("x", []qqmusic.Track{{MID: "x", Title: "搜索曲目"}, {MID: "y"}})
	c.key("enter")
	c.key("v")
	if frame := c.view(80, 24); !strings.Contains(frame, "播放队列 · 测试 · 3 首") || !strings.Contains(frame, "队列 1/3 · 测试") {
		t.Fatalf("pending selection replaced committed queue: %s", frame)
	}
	c.key("n")
	if c.pending.track().MID != "b" {
		t.Fatalf("N followed %s", c.pending.track().MID)
	}
	c.key("n") // Walk ahead while b in the same committed queue is resolving.
	waitFor(t, c, func() bool { return c.active.track().MID == "c" })
	c.key("esc")
	c.key("enter")
	c.key("p")
	if c.pending.track().MID != "b" {
		t.Fatal("P followed a pending search instead of the committed queue")
	}
}
func TestFailedOrCanceledReplacementPreservesCommittedEOF(t *testing.T) {
	for _, action := range []string{"fail", "cancel", "quit"} {
		t.Run(action, func(t *testing.T) {
			fail := make(chan struct{})
			c := testController(t, &App{Callbacks: Callbacks{Play: func(ctx context.Context, t qqmusic.Track, _ func(string)) error {
				if t.MID == "x" {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-fail:
						return errors.New("no stream")
					}
				}
				return nil
			}}})
			c.play(0)
			waitFor(t, c, func() bool { return c.active != nil })
			c.showResults("x", []qqmusic.Track{{MID: "x"}, {MID: "y"}})
			c.play(0)
			c.app.Callbacks.Status = func(context.Context) (streamplayer.State, error) {
				return streamplayer.State{Status: "Stopped", EndedMID: "a"}, nil
			}
			c.statusChanged()
			waitFor(t, c, func() bool { return c.deferredEnd })
			switch action {
			case "fail":
				close(fail)
			case "cancel":
				c.key("x")
			case "quit":
				if !c.key("q") || c.pending.track().MID != "x" {
					t.Fatal("quit scheduled another play")
				}
				return
			}
			waitFor(t, c, func() bool { return c.active.track().MID == "b" })
			if c.list.Tracks[0].MID != "x" || c.deferredEnd {
				t.Fatal("resume lost the search view or double-consumed EOF")
			}
		})
	}
}
func TestManualPartialQueueFinishesBehindSearch(t *testing.T) {
	for _, result := range []string{"page2", "error"} {
		t.Run(result, func(t *testing.T) {
			first := qqmusic.Playlist{ID: 123, Name: "大歌单", Tracks: []qqmusic.Track{{MID: "one", Title: "1"}}}
			all := first
			all.Tracks = append([]qqmusic.Track{{MID: "one", Title: "1"}}, qqmusic.Track{MID: "two", Title: "2"})
			finish := make(chan struct{})
			c := testController(t, &App{Callbacks: Callbacks{
				Load: func(ctx context.Context, _ string, show func(qqmusic.Playlist, int)) (qqmusic.Playlist, error) {
					show(first, 2)
					select {
					case <-ctx.Done():
						return qqmusic.Playlist{}, ctx.Err()
					case <-finish:
					}
					if result == "error" {
						return qqmusic.Playlist{}, errors.New("offline")
					}
					return all, nil
				},
				Select: func(int64) error { t.Error("background completion selected an abandoned view"); return nil },
				SearchCatalog: func(context.Context, qqmusic.CatalogKind, string, int) (qqmusic.CatalogPage, error) {
					return qqmusic.CatalogPage{Kind: qqmusic.CatalogSongs}, nil
				},
				Play: func(context.Context, qqmusic.Track, func(string)) error { return nil },
			}})
			c.load("123")
			waitFor(t, c, func() bool { return c.previewID != 0 })
			c.play(0)
			waitFor(t, c, func() bool { return c.active != nil })
			c.searchCategory("别的歌", qqmusic.CatalogSongs)
			waitFor(t, c, func() bool { return c.page == 1 })
			if len(c.retained) != 1 {
				t.Fatal("dropped selected partial stream")
			}
			c.app.Callbacks.Status = func(context.Context) (streamplayer.State, error) {
				return streamplayer.State{Status: "Stopped", EndedMID: "one"}, nil
			}
			c.statusChanged()
			waitFor(t, c, func() bool { return c.deferredEnd })
			close(finish)
			waitFor(t, c, func() bool { return len(c.retained) == 0 && c.active.previewID == 0 && c.pending == nil })
			if (c.active.track().MID == "two") != (result == "page2") || c.deferredEnd || c.query != "别的歌" {
				t.Fatal("bad queue or navigation after background load")
			}
			c.key("esc")
			if c.previewID != 0 || len(c.list.Tracks) != len(c.active.list.Tracks) {
				t.Fatal("saved return location still stuck on partial load")
			}
		})
	}
}
