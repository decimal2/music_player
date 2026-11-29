package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

func sampleModel() *model {
	return newModel(&App{Playlist: qqmusic.Playlist{ID: 12, Name: "测试", Tracks: []qqmusic.Track{
		{MID: "a", Title: "第一首", Artist: "某人"}, {MID: "b", Title: "第二首", Artist: "歌手"},
	}}})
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
func TestEndEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, status, title string
		pos                 time.Duration
		duplicate, expect   bool
	}{
		{"真实曲终", "Stopped", "第一首", 59 * time.Second, false, true},
		{"手动暂停", "Paused", "第一首", 59 * time.Second, false, false},
		{"客户端已切换", "Playing", "不同曲目", 59 * time.Second, false, false},
		{"未到曲终", "Stopped", "第一首", 30 * time.Second, false, false},
		{"同名重版", "Stopped", "第一首", 59 * time.Second, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := sampleModel()
			m.playing = 0
			if tc.duplicate {
				m.list.Tracks[1].Title = "第一首"
				m.list.Tracks[1].Artist = "某人"
			}
			state := streamplayer.State{Status: "Playing", Title: "第一首", Artist: "某人", Position: tc.pos, Duration: time.Minute}
			now := time.Now()
			if m.observe(state, now) {
				t.Fatal("提前切歌")
			}
			state.Status = tc.status
			state.Title = tc.title
			if got := m.observe(state, now.Add(2*time.Second)); got != tc.expect {
				t.Errorf("advance=%v", got)
			}
			if m.observe(state, now.Add(3*time.Second)) {
				t.Fatal("重复切歌")
			}
		})
	}
}
func TestRefreshAndSelection(t *testing.T) {
	m := sampleModel()
	m.cursor = 0
	m.playing = 1
	list := m.list
	list.Tracks = []qqmusic.Track{list.Tracks[1], list.Tracks[0]}
	m.replace(list)
	if m.cursor != 1 || m.playing != 0 {
		t.Fatalf("after refresh cursor=%d playing=%d", m.cursor, m.playing)
	}
	list.ID = 18
	m.replace(list)
	if m.cursor != 0 || m.playing != -1 {
		t.Fatal("switch retained old index")
	}
}
func TestKeyboardSwitchAndPlay(t *testing.T) {
	m := sampleModel()
	track := make(chan qqmusic.Track, 1)
	c := controller{model: m, ctx: context.Background(), results: make(chan result, 1), calls: Callbacks{Play: func(_ context.Context, tr qqmusic.Track, _ func()) error { track <- tr; return nil }}}
	c.key("down")
	if c.cursor != 1 || c.playing != -1 {
		t.Fatal("navigation changed playback")
	}
	c.key("enter")
	if (<-track).MID != "b" {
		t.Fatal("played wrong track")
	}
	c.key("l")
	c.key("q")
	if !c.key("q") {
		t.Fatal("quit not recognized")
	}
}
func TestNonBlockingRapidRequests(t *testing.T) {
	m := sampleModel()
	c := controller{model: m, ctx: context.Background(), results: make(chan result, 2), calls: Callbacks{
		Play:   func(context.Context, qqmusic.Track, func()) error { return nil },
		Status: func(context.Context) (streamplayer.State, error) { return streamplayer.State{}, nil },
	}}
	c.key("enter")
	c.key("n")
	if c.pendingPlay != 1 {
		t.Fatal("lost queued next")
	}
	c.completed(<-c.results)
	if c.busy != "play" || c.pendingIndex != 1 {
		t.Fatal("did not dispatch latest request")
	}
	c.completed(<-c.results)
	if c.playing != 1 {
		t.Fatal("wrong final track")
	}
}
func TestDecodeAndSafeView(t *testing.T) {
	var seq string
	var keys []string
	for _, r := range "\x1b[B\r" {
		if k := decodeKey(&seq, r); k != "" {
			keys = append(keys, k)
		}
	}
	if strings.Join(keys, ",") != "down,enter" {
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
	m := sampleModel()
	m.cursor = 1
	called := make(chan string, 1)
	tr := qqmusic.Track{ID: 9, Title: "满天星", Artist: "歌手"}
	c := controller{model: m, ctx: context.Background(), results: make(chan result, 4), calls: Callbacks{
		Search: func(_ context.Context, q string) ([]qqmusic.Track, error) {
			called <- q
			return []qqmusic.Track{tr}, nil
		},
		Status: func(context.Context) (streamplayer.State, error) { return streamplayer.State{}, nil },
		Play: func(_ context.Context, target qqmusic.Track, _ func()) error {
			if target != tr {
				t.Errorf("点播错误 %+v", target)
			}
			return nil
		},
	}}
	c.key("/")
	for _, r := range "搜索" {
		c.key(string(r))
	}
	c.key("enter")
	if <-called != "搜索" {
		t.Fatal("中文查询丢失")
	}
	c.completed(<-c.results)
	if c.list.ID != 0 || len(c.saved) != 0 || c.list.Tracks[0] != tr {
		t.Fatal("结果未隔离")
	}
	c.key("enter")
	c.key("esc")
	for c.busy != "" {
		c.completed(<-c.results)
	}
	if c.cursor != 1 || c.list.ID != 12 || c.playing != -1 {
		t.Fatal("搜索点播后未回到原歌单和选中项")
	}
}

func TestSearchOnlyStartupModel(t *testing.T) {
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
	m.playing = 0
	// The UI may never observe Playing for a short song. Identical display
	// metadata is common for different recordings and repeated entries.
	m.list.Tracks[1] = m.list.Tracks[0]
	s := streamplayer.State{Status: "Stopped", EndedMID: "different-mid"}
	now := time.Now()
	if m.observe(s, now) {
		t.Fatal("advanced on another MID")
	}
	s.EndedMID = m.list.Tracks[0].MID
	if !m.observe(s, now) || m.observe(s, now) {
		t.Fatal("EOF must be consumed exactly once")
	}
	c := controller{model: m, polling: true}
	c.completed(result{kind: "play", index: 1, track: m.list.Tracks[1]})
	if !m.observe(s, now) || m.observe(s, now) {
		t.Fatal("same MID should advance once after a new play")
	}
}

func TestPlayShowsOpeningAndDoesNotQueueDuplicateRequest(t *testing.T) {
	c := controller{model: sampleModel(), ctx: context.Background(), results: make(chan result, 2),
		calls: Callbacks{
			Play: func(_ context.Context, _ qqmusic.Track, opening func()) error {
				opening()
				return nil
			},
			Status: func(context.Context) (streamplayer.State, error) { return streamplayer.State{}, nil },
		}}
	c.play(0)
	if !strings.Contains(c.notice, "正在获取播放地址") {
		t.Fatalf("unexpected request notice: %s", c.notice)
	}
	c.play(0)
	if c.pendingPlay != -1 {
		t.Fatal("queued the track that was already opening")
	}
	c.completed(<-c.results)
	if c.busy != "play" || !strings.Contains(c.notice, "mpv 正在打开音频") {
		t.Fatalf("opening cleared the pending request: %s", c.notice)
	}
	c.completed(<-c.results)
	if c.playing != 0 || !strings.Contains(c.notice, "已确认播放") {
		t.Fatalf("unexpected completed state: %s", c.notice)
	}
}
