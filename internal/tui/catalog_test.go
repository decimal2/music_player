package tui

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

func TestHorizontalLookupReturnsToLoadedSearchAndPlayingQueue(t *testing.T) {
	tr := qqmusic.Track{MID: "triple", Title: "Triple Threat", Artist: "三Z-STUDIO / HOYO-MiX",
		Artists: []qqmusic.Artist{{Name: "三Z-STUDIO", MID: "studio"}, {Name: "HOYO-MiX", MID: "hoyo"}}}
	c := testController(t, &App{Callbacks: Callbacks{
		SearchCatalog: func(_ context.Context, k qqmusic.CatalogKind, q string, page int) (qqmusic.CatalogPage, error) {
			p := qqmusic.CatalogPage{Kind: k}
			switch {
			case q == "3Z_studio" && page == 1:
				p.Tracks, p.More = []qqmusic.Track{{MID: "gambit", Title: "GAMBIT 险棋"}}, true
			case q == "3Z_studio" && page == 2, q == tr.Title && page == 1:
				p.Tracks = []qqmusic.Track{tr}
			default:
				t.Errorf("unexpected search %q, page %d", q, page)
			}
			return p, nil
		},
		OpenCatalog: func(_ context.Context, e qqmusic.CatalogEntry, page int) (qqmusic.CatalogPage, error) {
			if e.Kind != qqmusic.CatalogArtists || e.ID != "hoyo" || page != 1 {
				t.Errorf("wrong artist request: %+v page %d", e, page)
			}
			return qqmusic.CatalogPage{Kind: qqmusic.CatalogSongs, Tracks: []qqmusic.Track{tr}}, nil
		},
		Play: func(context.Context, qqmusic.Track, func(string)) error { return nil },
	}})
	c.searchCategory("3Z_studio", qqmusic.CatalogSongs)
	waitFor(t, c, func() bool { return c.page == 1 })
	c.key("m")
	waitFor(t, c, func() bool { return c.page == 2 })
	c.key("down")
	c.key("enter")
	waitFor(t, c, func() bool { return c.active != nil })
	original := c.active
	c.key("right")
	if !strings.Contains(c.view(90, 20), "【三Z-STUDIO】") {
		t.Fatal("first credited artist was not highlighted")
	}
	c.key("right")
	c.key("enter")
	waitFor(t, c, func() bool { return c.page == 1 })
	if c.item.ID != "hoyo" || c.list.Name != "艺人 · HOYO-MiX" || c.active != original || c.pending != nil {
		t.Fatal("artist lookup changed playback or opened the wrong artist")
	}
	c.key("esc")
	if c.page != 2 || c.cursor != 1 || c.active != original || !strings.Contains(c.view(90, 20), "【HOYO-MiX】") {
		t.Fatal("did not restore the original result page, row and artist")
	}
	c.key("left")
	c.key("left")
	c.key("enter")
	waitFor(t, c, func() bool { return c.page == 1 })
	if c.query != tr.Title || c.field != 0 || c.active != original {
		t.Fatal("song title did not open a song search")
	}
	c.key("left")
	before := c.origin
	c.key("enter")
	if c.origin != before || c.field != 0 {
		t.Fatal("a search for the current title stacked the same search again")
	}
}

func TestQueueCreditWithoutArtistMIDSearchesByName(t *testing.T) {
	var calls atomic.Int32
	c := testController(t, &App{Callbacks: Callbacks{SearchCatalog: func(_ context.Context, k qqmusic.CatalogKind, q string, page int) (qqmusic.CatalogPage, error) {
		calls.Add(1)
		if k != qqmusic.CatalogSongs || q != "AC/DC" || page != 1 {
			t.Errorf("wrong name lookup %s %q %d", k, q, page)
		}
		return qqmusic.CatalogPage{Kind: k}, nil
	}}})
	playing := &selection{list: qqmusic.Playlist{Name: "缓存歌单", Tracks: []qqmusic.Track{{MID: "old", Title: "旧缓存", Artist: "AC/DC / 合作者"}}}}
	c.active = playing
	c.key("v")
	c.key("right")
	c.key("enter")
	waitFor(t, c, func() bool { return c.page == 1 })
	if c.dialog != noDialog || c.active != playing || c.query != "AC/DC" || calls.Load() != 1 {
		t.Fatal("queue lookup lost playback or opened the wrong result")
	}
	c.key("esc")
	if c.dialog != queueView || c.queueCursor != 0 || !strings.Contains(c.view(80, 24), "【AC/DC】") {
		t.Fatal("missing original queue and highlighted credit")
	}
	c.key("esc")
	if c.dialog != queueView || c.queueField != 0 {
		t.Fatal("Escape must clear horizontal selection first")
	}
}

func TestCategoryDrillDownBackAndQueue(t *testing.T) {
	users := []qqmusic.CatalogEntry{
		{Kind: qqmusic.CatalogUsers, ID: "one", Name: "一"},
		{Kind: qqmusic.CatalogUsers, ID: "two", Name: "二"},
	}
	playlist := qqmusic.CatalogEntry{Kind: qqmusic.CatalogPlaylists, ID: "345", Name: "收藏"}
	tr := qqmusic.Track{MID: "album-song", Title: "歌曲"}
	c := testController(t, &App{Callbacks: Callbacks{
		SearchCatalog: func(_ context.Context, k qqmusic.CatalogKind, q string, page int) (qqmusic.CatalogPage, error) {
			if k != qqmusic.CatalogUsers || q != "林" || page != 1 {
				t.Errorf("bad catalog query %s %q %d", k, q, page)
			}
			return qqmusic.CatalogPage{Kind: k, Entries: users}, nil
		},
		OpenCatalog: func(_ context.Context, e qqmusic.CatalogEntry, _ int) (qqmusic.CatalogPage, error) {
			if e == users[1] {
				return qqmusic.CatalogPage{Kind: qqmusic.CatalogPlaylists, Entries: []qqmusic.CatalogEntry{playlist}}, nil
			}
			if e != playlist {
				t.Errorf("wrong detail ID %v", e)
			}
			return qqmusic.CatalogPage{Kind: qqmusic.CatalogSongs, Tracks: []qqmusic.Track{tr}}, nil
		},
		Play:   func(context.Context, qqmusic.Track, func(string)) error { return nil },
		Select: func(int64) error { t.Fatal("drill-down changed the configured main playlist"); return nil },
	}})
	c.cursor = 1
	c.key("s")
	for _, name := range []string{"单曲", "歌单", "专辑"} {
		if !strings.Contains(c.view(70, 20), "搜索 QQ 音乐 · "+name) {
			t.Fatal("missing category", name)
		}
		c.key("tab")
	}
	c.key("林")
	c.key("enter")
	waitFor(t, c, func() bool { return c.page == 1 })
	c.key("down")
	c.key("enter")
	waitFor(t, c, func() bool { return c.page == 1 })
	c.key("enter")
	waitFor(t, c, func() bool { return c.page == 1 })
	c.key("enter")
	waitFor(t, c, func() bool { return c.active != nil })
	c.key("esc")
	c.key("esc")
	if c.kind != qqmusic.CatalogUsers || c.cursor != 1 || len(c.entries) != 2 {
		t.Fatal("didn't restore nested browse position")
	}
	c.key("v")
	if frame := c.view(80, 24); !strings.Contains(frame, "播放队列 · 歌单 · 收藏") || !strings.Contains(frame, tr.Title) {
		t.Fatalf("bad queue view %s", frame)
	}
	c.key("enter")
	waitFor(t, c, func() bool { return c.pending == nil })
	c.key("esc")
	if c.dialog != noDialog || c.cursor != 1 || c.kind != qqmusic.CatalogUsers {
		t.Fatal("queue view disturbed browse location")
	}
	c.key("esc")
	if c.cursor != 1 || c.list.ID != 12 || len(c.saved) != 0 {
		t.Fatal("lost original page or polluted saved library")
	}
}
func TestCatalogCacheRefreshAndAccountScope(t *testing.T) {
	var searches atomic.Int32
	c := testController(t, &App{Callbacks: Callbacks{
		SearchCatalog: func(_ context.Context, k qqmusic.CatalogKind, q string, _ int) (qqmusic.CatalogPage, error) {
			searches.Add(1)
			return qqmusic.CatalogPage{Kind: k, Entries: []qqmusic.CatalogEntry{{Kind: k, ID: "artist", Name: q}}}, nil
		},
		Login: func(context.Context, func(string)) (func() (bool, error), error) {
			return func() (bool, error) { return true, nil }, nil
		},
	}})
	get := func() {
		c.searchCategory("x", qqmusic.CatalogAlbums)
		waitFor(t, c, func() bool { return c.page == 1 })
	}
	get()
	c.key("esc")
	get()
	if searches.Load() != 1 {
		t.Fatal("same search bypassed its session cache")
	}
	c.key("r")
	waitFor(t, c, func() bool { return c.browseReq.cancel == nil })
	if searches.Load() != 2 {
		t.Fatal("R did not refresh catalog pages")
	}
	c.key("u")
	waitFor(t, c, func() bool { return c.dialog == noDialog })
	get()
	if searches.Load() != 3 {
		t.Fatal("shared a catalog cache across accounts")
	}
}
func TestPlayerEventIsNotLostDuringPoll(t *testing.T) {
	release := make(chan struct{})
	var reads atomic.Int32
	c := testController(t, &App{Callbacks: Callbacks{Status: func(ctx context.Context) (streamplayer.State, error) {
		if reads.Add(1) == 1 {
			select {
			case <-ctx.Done():
				return streamplayer.State{}, ctx.Err()
			case <-release:
			}
			return streamplayer.State{Status: "Playing", MID: "a"}, nil
		}
		return streamplayer.State{Status: "Paused", MID: "a"}, nil
	}}})
	c.statusChanged()
	c.statusChanged()
	close(release)
	waitFor(t, c, func() bool { return c.last.Status == "Paused" })
	if reads.Load() != 2 {
		t.Fatal("event burst not coalesced")
	}
}
func TestTimingsAccumulateRetryByStage(t *testing.T) {
	at := time.Unix(0, 0)
	timing := playTimings{at: at}
	for i, stage := range []string{"正在连接 mpv", "mpv 正在打开音频", "正在重新获取播放地址", "正在复用 mpv", "mpv 正在打开音频", ""} {
		timing.change(stage, at.Add(time.Duration(i+1)*time.Second))
	}
	for i, d := range timing.elapsed {
		if d != 2*time.Second {
			t.Errorf("stage %d duration %v", i, d)
		}
	}
}
