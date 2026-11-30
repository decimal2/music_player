package tui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

func (m *model) showResults(q string, tracks []qqmusic.Track) {
	m.enterCatalog(catalogView{query: q, category: qqmusic.CatalogSongs, kind: qqmusic.CatalogSongs}, false)
	m.list.Tracks = tracks
}

func sampleModel() *model {
	return newModel(&App{Playlist: qqmusic.Playlist{ID: 12, Name: "测试", Tracks: []qqmusic.Track{
		{MID: "a", Title: "第一首", Artist: "某人"}, {MID: "b", Title: "第二首", Artist: "歌手"},
	}}})
}
func testController(t *testing.T, a *App) *controller {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	if a.Playlist.ID == 0 && !a.LoginRequired {
		a.Playlist = sampleModel().list
	}
	c := newController(ctx, a)
	t.Cleanup(func() { cancel(); c.work.Wait() })
	return c
}
func waitFor(t *testing.T, c *controller, done func() bool) {
	t.Helper()
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for !done() {
		select {
		case f := <-c.updates:
			f()
		case <-timer.C:
			t.Fatal("timeout waiting for UI event")
		}
	}
}
func TestOrderedBoundaries(t *testing.T) {
	for _, x := range []struct {
		i, n, d, next int
		ok            bool
	}{
		{-1, 0, 1, -1, false}, {-1, 2, 1, 0, true}, {-1, 2, -1, 1, true}, {0, 2, -1, -1, false}, {1, 2, 1, 2, false}, {0, 2, 1, 1, true},
	} {
		i, ok := orderedIndex(x.i, x.n, x.d)
		if i != x.next || ok != x.ok {
			t.Errorf("%+v: got %d/%v", x, i, ok)
		}
	}
}
func TestEndRequiresExactMpvEOF(t *testing.T) {
	m := sampleModel()
	m.active = &selection{list: m.list, index: 0}
	for _, s := range []streamplayer.State{{Title: "第一首", Artist: "某人", Status: "Playing", Duration: time.Minute, Position: 59 * time.Second}, {Title: "第一首", Artist: "某人", Status: "Stopped"}, {Status: "Paused", EndedMID: "a"}, {Status: "Stopped", EndedMID: "b"}} {
		if m.observe(s) {
			t.Fatal("advanced without the selected MID's natural EOF")
		}
	}
}
func TestRefreshAndSelection(t *testing.T) {
	m := sampleModel()
	m.cursor = 0
	m.active = &selection{list: m.list, index: 1}
	list := m.list
	list.Tracks = []qqmusic.Track{list.Tracks[1], list.Tracks[0]}
	m.replace(list)
	if m.cursor != 1 || m.active.index != 1 || m.active.track().MID != "b" {
		t.Fatal("refresh moved the queue or lost the cursor")
	}
	list.ID = 18
	m.replace(list)
	if m.cursor != 0 || m.active.list.ID != 12 {
		t.Fatal("browsing another playlist changed the queue")
	}
}
func TestKeyboardSwitchAndPlay(t *testing.T) {
	c := testController(t, &App{Callbacks: Callbacks{Play: func(context.Context, qqmusic.Track, func(string)) error { return nil }}})
	c.key("down")
	if c.cursor != 1 || c.active != nil {
		t.Fatal("navigation changed playback")
	}
	c.key("enter")
	waitFor(t, c, func() bool { return c.active != nil })
	if c.active.track().MID != "b" {
		t.Fatal("played wrong track")
	}
	c.key("l")
	if !c.key("q") {
		t.Fatal("quit not recognized")
	}
}
func TestNonBlockingRapidRequests(t *testing.T) {
	started, canceled := make(chan struct{}), make(chan struct{})
	finish := make(chan struct{})
	defer close(finish)
	c := testController(t, &App{Callbacks: Callbacks{Play: func(ctx context.Context, tr qqmusic.Track, opening func(string)) error {
		if tr.MID == "a" {
			close(started)
			<-ctx.Done()
			close(canceled)
			<-finish
			opening("mpv 正在打开音频")
		}
		return nil
	}}})
	c.key("enter")
	<-started
	c.key("n")
	waitFor(t, c, func() bool { return c.active != nil })
	if c.active.track().MID != "b" || c.pending != nil {
		t.Fatal("new selection waited for superseded worker")
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("superseded request not canceled")
	}
}
func TestDecodeAndSafeView(t *testing.T) {
	var seq string
	var keys []string
	for _, r := range "\x1b[B\x1b[D\x1b[C\x1bOD\x1bOC\r" {
		if k := decodeKey(&seq, r); k != "" {
			keys = append(keys, k)
		}
	}
	if strings.Join(keys, ",") != "down,left,right,left,right,enter" {
		t.Errorf("keys %v", keys)
	}
	if got := fit("中\n\x1b[1", 6); got != "中  [1" {
		t.Fatalf("unsafe/truncated output %q", got)
	}
	if !strings.Contains(sampleModel().view(80, 24), "第一首") {
		t.Fatal("missing tracks")
	}
}

func TestCatalogSearchReturnsToPlaylist(t *testing.T) {
	called := make(chan string, 1)
	tr := qqmusic.Track{MID: "m9", ID: 9, Title: "满天星", Artist: "歌手"}
	c := testController(t, &App{Callbacks: Callbacks{
		SearchCatalog: func(_ context.Context, _ qqmusic.CatalogKind, q string, _ int) (qqmusic.CatalogPage, error) {
			called <- q
			return qqmusic.CatalogPage{Kind: qqmusic.CatalogSongs, Tracks: []qqmusic.Track{tr}}, nil
		},
		Play: func(_ context.Context, target qqmusic.Track, _ func(string)) error {
			if !reflect.DeepEqual(target, tr) {
				t.Errorf("wrong track %v", target)
			}
			return nil
		},
	}})
	c.cursor = 1
	c.key("/")
	for _, r := range "搜索" {
		c.key(string(r))
	}
	c.key("enter")
	if <-called != "搜索" {
		t.Fatal("中文查询丢失")
	}
	waitFor(t, c, func() bool { return c.browseReq.cancel == nil })
	if c.list.ID != 0 || len(c.saved) != 0 || !reflect.DeepEqual(c.list.Tracks[0], tr) {
		t.Fatal("结果未隔离")
	}
	c.key("enter")
	c.key("esc")
	waitFor(t, c, func() bool { return c.active != nil })
	if c.cursor != 1 || c.list.ID != 12 || !reflect.DeepEqual(c.active.track(), tr) {
		t.Fatal("search playback lost after restoring source page")
	}
}
func TestEmptySearchReturnsToLibrary(t *testing.T) {
	m := newModel(&App{})
	m.showResults("歌曲", nil)
	if !strings.Contains(m.view(80, 24), "未找到") {
		t.Fatal("missing empty state")
	}
	m.back()
	if m.focus != library || m.origin != nil {
		t.Fatal("no way to leave empty search")
	}
}

func TestModifiedArrowDoesNotTypeGarbage(t *testing.T) {
	var seq string
	for _, r := range "\x1b[1;5B" {
		if k := decodeKey(&seq, r); k != "" {
			t.Fatalf("modified arrow became text %q", k)
		}
	}
}
func TestInputDisplaysLastTypedWord(t *testing.T) {
	if got := inputLine([]rune("abcdefgh晴天"), 9); got != "> …h晴天" {
		t.Fatalf("unexpected input view %q", got)
	}
}

func TestOwnedPlayerNaturalEOF(t *testing.T) {
	m := sampleModel()
	m.active = &selection{list: m.list, index: 0}
	// The UI may never observe Playing for a short song. Identical display
	// metadata is common for different recordings and repeated entries.
	m.list.Tracks[1] = m.list.Tracks[0]
	s := streamplayer.State{Status: "Stopped", EndedMID: "different-mid"}
	if m.observe(s) {
		t.Fatal("advanced on another MID")
	}
	s.EndedMID = m.list.Tracks[0].MID
	if !m.observe(s) || m.observe(s) {
		t.Fatal("EOF must be consumed exactly once")
	}
	c := testController(t, &App{Playlist: m.list, Callbacks: Callbacks{Play: func(context.Context, qqmusic.Track, func(string)) error { return nil }}})
	c.model = m
	c.play(1)
	waitFor(t, c, func() bool { return c.pending == nil })
	if !m.observe(s) || m.observe(s) {
		t.Fatal("same MID should advance once after a new play")
	}
}
func TestLongTitleDoesNotHidePlaybackError(t *testing.T) {
	const reason = "音频输出设备初始化失败"
	c := testController(t, &App{Callbacks: Callbacks{Play: func(context.Context, qqmusic.Track, func(string)) error {
		return errors.New(reason)
	}}})
	c.list.Tracks[0].Title = strings.Repeat("长歌名", 20)
	c.play(0)
	waitFor(t, c, func() bool { return c.pending == nil })
	if !strings.Contains(c.view(80, 24), reason) {
		t.Fatal("failure reason was clipped from the player")
	}
}

func TestPlayShowsOpeningAndDoesNotQueueDuplicateRequest(t *testing.T) {
	gate := make(chan struct{})
	var starts atomic.Int32
	c := testController(t, &App{Callbacks: Callbacks{Play: func(ctx context.Context, _ qqmusic.Track, opening func(string)) error {
		starts.Add(1)
		opening("mpv 正在打开音频")
		select {
		case <-gate:
		case <-ctx.Done():
		}
		return nil
	}}})
	c.play(0)
	if !strings.Contains(c.view(80, 24), "正在获取播放地址") {
		t.Fatal("missing URL resolving status")
	}
	c.play(0)
	waitFor(t, c, func() bool { return strings.Contains(c.stage, "mpv 正在打开音频") })
	close(gate)
	waitFor(t, c, func() bool { return c.pending == nil })
	if starts.Load() != 1 || c.active.index != 0 || !strings.Contains(c.notice, "已确认播放") {
		t.Fatal("duplicate dispatch or missing confirmation")
	}
}
func TestSearchAndLibraryRetainQueueThroughEOF(t *testing.T) {
	eof := false
	c := testController(t, &App{Callbacks: Callbacks{
		Play: func(context.Context, qqmusic.Track, func(string)) error { return nil },
	}})
	c.key("enter")
	waitFor(t, c, func() bool { return c.active != nil })
	c.showResults("其他", []qqmusic.Track{{MID: "x", Title: "其他"}})
	if frame := c.view(72, 20); !strings.Contains(frame, "队列 1/2 · 测试") || !strings.Contains(frame, "搜索 · 其他") {
		t.Fatal("search hid the source of transport controls")
	}
	c.app.Callbacks.Status = func(context.Context) (streamplayer.State, error) {
		if eof {
			return streamplayer.State{EndedMID: "a", Status: "Stopped"}, nil
		}
		return streamplayer.State{MID: "b", Status: "Playing", Title: "第二首"}, nil
	}
	eof = true
	c.poll()
	waitFor(t, c, func() bool { return c.active.track().MID == "b" })
	if c.list.Tracks[0].MID != "x" {
		t.Fatal("auto advance hijacked search results")
	}
	c.key("l")
	c.key("p")
	waitFor(t, c, func() bool { return c.active.track().MID == "a" })
	if c.focus != library {
		t.Fatal("transport key changed page")
	}
}
func TestCachedRowsAndControlsDuringSyncAndResolve(t *testing.T) {
	gate := make(chan struct{})
	paused := make(chan struct{}, 1)
	c := testController(t, &App{
		Sync: func(ctx context.Context, _ func(qqmusic.Playlist, int)) (SyncResult, error) {
			select {
			case <-gate:
			case <-ctx.Done():
			}
			return SyncResult{Playlist: sampleModel().list}, nil
		},
		Callbacks: Callbacks{
			Play: func(ctx context.Context, _ qqmusic.Track, _ func(string)) error { <-ctx.Done(); return ctx.Err() },
			Status: func(context.Context) (streamplayer.State, error) {
				return streamplayer.State{MID: "a", Title: "FOCUS", Status: "Playing", Position: 11 * time.Second, Duration: time.Minute}, nil
			},
			Toggle: func(context.Context) error { paused <- struct{}{}; return nil },
		},
	})
	c.startLibrary()
	c.key("down")
	c.key("enter")
	c.key(" ")
	c.key("s")
	select {
	case <-paused:
	case <-time.After(time.Second):
		t.Fatal("pause blocked")
	}
	c.poll()
	waitFor(t, c, func() bool { return c.last.Title == "FOCUS" })
	frame := c.view(80, 24)
	for _, str := range []string{"搜索 QQ 音乐", "FOCUS", "第二首", "00:11/01:00"} {
		if !strings.Contains(frame, str) {
			t.Fatalf("missing %s: %s", str, frame)
		}
	}
	c.key("esc")
	c.key("l")
	close(gate)
	waitFor(t, c, func() bool { return !c.syncing })
	if c.focus != library || !c.key("q") {
		t.Fatal("startup stole navigation or disabled quit")
	}
}
func TestPagingRetryAndStaleSearch(t *testing.T) {
	var attempts atomic.Int32
	c := testController(t, &App{Callbacks: Callbacks{SearchCatalog: func(ctx context.Context, _ qqmusic.CatalogKind, q string, page int) (qqmusic.CatalogPage, error) {
		if q == "abandoned" {
			<-ctx.Done()
			return qqmusic.CatalogPage{}, ctx.Err()
		}
		if page == 1 {
			return qqmusic.CatalogPage{Kind: qqmusic.CatalogSongs, Tracks: []qqmusic.Track{{MID: "first"}}, More: true}, nil
		}
		if attempts.Add(1) == 1 {
			return qqmusic.CatalogPage{}, errors.New("offline")
		}
		return qqmusic.CatalogPage{Kind: qqmusic.CatalogSongs, Tracks: []qqmusic.Track{{MID: "first"}, {MID: "second"}}}, nil
	}}})
	c.searchCategory("abandoned", qqmusic.CatalogSongs)
	c.searchCategory("now", qqmusic.CatalogSongs)
	waitFor(t, c, func() bool { return c.page == 1 })
	c.key("m")
	waitFor(t, c, func() bool { return c.searchFailed })
	if len(c.list.Tracks) != 1 || !strings.Contains(c.browseNote, "offline") {
		t.Fatal("didn't preserve first page on failure")
	}
	c.key("r")
	waitFor(t, c, func() bool { return c.page == 2 })
	if len(c.list.Tracks) != 2 || c.list.Tracks[1].MID != "second" || c.more {
		t.Fatal("bad next page")
	}
}
func TestLoginDialogRetryAndAccountSwitch(t *testing.T) {
	var attempts atomic.Int32
	c := testController(t, &App{Callbacks: Callbacks{Login: func(_ context.Context, show func(string)) (func() (bool, error), error) {
		if attempts.Add(1) == 1 {
			show("请扫码\n     \n █▀▄ \n     ")
			return nil, errors.New("二维码过期")
		}
		return func() (bool, error) { return true, nil }, nil
	}}})
	c.key("u")
	waitFor(t, c, func() bool { return strings.Contains(c.loginText, "▀") })
	if !strings.Contains(c.view(80, 24), "\x1b[30;107m") || !strings.Contains(c.view(5, 24), "请扩") {
		t.Fatal("bad QR display or resize hint")
	}
	waitFor(t, c, func() bool { return strings.Contains(c.loginText, "过期") })
	c.key("r")
	waitFor(t, c, func() bool { return c.dialog == noDialog })
	if c.active != nil || c.list.ID != 0 || c.focus != library || c.loginRequired {
		t.Fatal("new account still has previous account's state")
	}
}

func TestPreviewIsPlayableAndExtendsOnlyItsQueue(t *testing.T) {
	partial := qqmusic.Playlist{ID: 99, Name: "漫画", Tracks: []qqmusic.Track{{MID: "p1", Title: "一首"}}}
	full := partial
	full.Tracks = append([]qqmusic.Track(nil), partial.Tracks...)
	full.Tracks = append(full.Tracks, qqmusic.Track{MID: "p2", Title: "两首"})
	finish := make(chan struct{})
	selected := int64(0)
	c := testController(t, &App{Callbacks: Callbacks{
		Load: func(ctx context.Context, _ string, preview func(qqmusic.Playlist, int)) (qqmusic.Playlist, error) {
			preview(partial, 2)
			select {
			case <-finish:
			case <-ctx.Done():
			}
			return full, nil
		},
		Select: func(id int64) error { selected = id; return nil },
		Play:   func(context.Context, qqmusic.Track, func(string)) error { return nil },
	}})
	c.load("99")
	waitFor(t, c, func() bool { return c.previewID != 0 })
	if len(c.list.Tracks) != 1 || selected != 0 {
		t.Fatal("partial page was not immediately visible or was selected as a complete playlist")
	}
	c.key("enter")
	waitFor(t, c, func() bool { return c.active != nil })
	close(finish)
	waitFor(t, c, func() bool { return c.browseReq.cancel == nil })
	if selected != 99 || c.previewID != 0 || c.active.previewID != 0 {
		t.Fatal("final playlist not committed")
	}
	c.key("l")
	c.key("n")
	waitFor(t, c, func() bool { return c.pending == nil })
	if c.active.track().MID != "p2" || c.focus != library {
		t.Fatal("queue didn't grow with remaining pages")
	}
}
func TestCachedPlaylistStaysCompleteAndManualOpenCancelsStartup(t *testing.T) {
	ready, canceled := make(chan struct{}), make(chan struct{})
	c := testController(t, &App{
		Sync: func(ctx context.Context, preview func(qqmusic.Playlist, int)) (SyncResult, error) {
			p := sampleModel().list
			preview(qqmusic.Playlist{ID: p.ID, Tracks: p.Tracks[:1]}, len(p.Tracks))
			close(ready)
			<-ctx.Done()
			close(canceled)
			return SyncResult{Playlist: p}, nil
		},
		Callbacks: Callbacks{Load: func(context.Context, string, func(qqmusic.Playlist, int)) (qqmusic.Playlist, error) {
			return qqmusic.Playlist{ID: 123, Name: "新的歌单"}, nil
		}},
	})
	c.startLibrary()
	<-ready
	waitFor(t, c, func() bool { return strings.Contains(c.browseNote, "1/2") })
	if len(c.list.Tracks) != 2 || c.previewID != 0 {
		t.Fatal("refresh truncated useful cached rows")
	}
	c.load("123")
	waitFor(t, c, func() bool { return c.list.ID == 123 })
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("manual playlist open did not cancel startup sync")
	}
}
func TestStaleLoginCannotCommit(t *testing.T) {
	calls := 0
	c := testController(t, &App{Callbacks: Callbacks{Login: func(context.Context, func(string)) (func() (bool, error), error) {
		return func() (bool, error) { calls++; return true, nil }, nil
	}}})
	c.key("u")
	// Prepared credentials are already delivered, but the user presses Esc
	// before the event loop accepts this completion.
	commitEvent := <-c.updates
	c.key("esc")
	commitEvent()
	if calls != 0 || c.dialog != noDialog || c.list.ID != 12 {
		t.Fatal("dismissed login changed account")
	}
}
func TestReauthenticateAndResumeSameSelection(t *testing.T) {
	var plays atomic.Int32
	c := testController(t, &App{Callbacks: Callbacks{
		Login: func(context.Context, func(string)) (func() (bool, error), error) {
			return func() (bool, error) { return false, nil }, nil
		},
		Play: func(context.Context, qqmusic.Track, func(string)) error {
			if plays.Add(1) == 1 {
				return qqmusic.ErrAuthorization
			}
			return nil
		},
	}})
	c.key("down")
	c.key("enter")
	waitFor(t, c, func() bool { return c.dialog == login })
	waitFor(t, c, func() bool { return c.active != nil })
	if c.active.track().MID != "b" || c.cursor != 1 || c.dialog != noDialog || plays.Load() != 2 {
		t.Fatal("lost same-account retry or browse location")
	}
}

func TestManualOpenShowsCompleteCacheDuringFailedRefresh(t *testing.T) {
	p := sampleModel().list
	c := testController(t, &App{Callbacks: Callbacks{Load: func(_ context.Context, _ string, show func(qqmusic.Playlist, int)) (qqmusic.Playlist, error) {
		show(p, len(p.Tracks))
		show(qqmusic.Playlist{ID: p.ID, Tracks: p.Tracks[:1]}, len(p.Tracks))
		return qqmusic.Playlist{}, errors.New("offline")
	}}})
	c.key("l")
	c.load("12")
	waitFor(t, c, func() bool { return c.browseReq.cancel == nil })
	if c.focus != songs || c.previewID != 0 || len(c.list.Tracks) != 2 || !strings.Contains(c.browseNote, "R 重试") {
		t.Fatal("did not preserve a complete playable cache and retry action")
	}
}
