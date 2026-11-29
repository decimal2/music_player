// Package tui provides the keyboard-driven playlist view.
package tui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

type result struct {
	query    string
	track    qqmusic.Track
	kind     string
	playlist qqmusic.Playlist
	state    streamplayer.State
	sync     SyncResult
	epoch    uint64
	index    int
	err      error
}
type controller struct {
	*model
	ctx     context.Context
	calls   Callbacks
	results chan result
	polling bool
	work    sync.WaitGroup
}

func (c *controller) async(makeResult func() result) {
	c.work.Add(1)
	go func() {
		defer c.work.Done()
		r := makeResult()
		select {
		case c.results <- r:
		case <-c.ctx.Done():
		}
	}()
}
func (c *controller) begin(kind, note string) {
	c.busy, c.notice = kind, note
	c.epoch++
	c.observed = false
}
func (c *controller) play(i int) {
	if i < 0 || i >= len(c.list.Tracks) {
		return
	}
	if c.busy == "play" {
		c.pendingPlay = -1
		if i != c.pendingIndex {
			c.pendingPlay = i
		}
		return
	}
	if c.busy != "" {
		return
	}
	t := c.list.Tracks[i]
	if c.origin != nil {
		c.origin.playing = -1
	}
	c.begin("play", "正在获取播放地址 · "+t.Title)
	c.pendingIndex = i
	c.async(func() result {
		opening := func() {
			select {
			case c.results <- result{kind: "opening", track: t}:
			case <-c.ctx.Done():
			}
		}
		return result{kind: "play", index: i, track: t, err: c.calls.Play(c.ctx, t, opening)}
	})
}
func (c *controller) step(delta int) {
	i := c.playing
	if c.pendingPlay >= 0 {
		i = c.pendingPlay
	} else if c.busy == "play" {
		i = c.pendingIndex
	}
	next, ok := orderedIndex(i, len(c.list.Tracks), delta)
	if ok {
		c.play(next)
	} else {
		c.notice = "已到歌单边界"
	}
}
func (c *controller) load(input string) {
	if c.busy != "" {
		return
	}
	c.begin("load", "正在同步歌单…")
	c.async(func() result {
		p, err := c.calls.Load(c.ctx, input)
		return result{kind: "load", playlist: p, err: err}
	})
}
func (c *controller) search(query string) {
	if c.busy != "" {
		return
	}
	if c.calls.Search == nil {
		c.notice = "搜索服务尚未配置"
		return
	}
	c.begin("search", "正在搜索 "+query)
	c.async(func() result {
		tracks, err := c.calls.Search(c.ctx, query)
		return result{kind: "search", query: query, playlist: qqmusic.Playlist{Tracks: tracks}, err: err}
	})
}
func (c *controller) poll() {
	if c.polling || c.busy != "" {
		return
	}
	c.polling = true
	epoch := c.epoch
	c.async(func() result {
		s, err := c.calls.Status(c.ctx)
		return result{kind: "status", state: s, epoch: epoch, err: err}
	})
}
func (c *controller) completed(r result) {
	if r.kind == "opening" {
		c.notice = "mpv 正在打开音频 · " + r.track.Title
		return
	}
	if r.kind == "startup" {
		if c.busy == "startup" {
			c.busy = ""
			c.notice = r.sync.Notice
			if r.err != nil {
				c.notice = r.err.Error()
			}
			if r.sync.Saved != nil {
				selected := int64(0)
				if c.choice < len(c.saved) {
					selected = c.saved[c.choice].ID
				}
				c.saved = r.sync.Saved
				c.choice = len(c.saved)
				for i, entry := range c.saved {
					if entry.ID == selected {
						c.choice = i
						break
					}
				}
			}
			if r.sync.Playlist.ID != 0 {
				c.replace(r.sync.Playlist)
			}
			c.poll()
			return
		}
		for _, entry := range r.sync.Saved {
			found := false
			for i := range c.saved {
				if c.saved[i].ID == entry.ID {
					c.saved[i].Name = entry.Name
					found = true
					break
				}
			}
			if !found {
				c.saved = append(c.saved, entry)
			}
		}
		c.poll()
		return
	}
	if r.kind == "status" {
		c.polling = false
		if r.epoch != c.epoch || c.busy != "" {
			return
		}
		if r.err != nil {
			c.observed = false
			c.pollError = r.err.Error()
			return
		}
		c.pollError = ""
		if c.observe(r.state, time.Now()) {
			c.step(1)
		}
		return
	}
	c.busy = ""
	if r.err != nil {
		c.notice = r.err.Error()
		if errors.Is(r.err, qqmusic.ErrAuthorization) {
			c.notice = "授权失效，退出后使用 -login 重新登录"
		}
	} else {
		switch r.kind {
		case "play":
			c.endConsumed = false
			c.playing = -1
			if r.index >= 0 && r.index < len(c.list.Tracks) && r.track == c.list.Tracks[r.index] {
				c.playing = r.index
			}
			c.notice = "已确认播放 " + r.track.Title
		case "search":
			c.showResults(r.query, r.playlist.Tracks)
			c.notice = ""
		case "load":
			c.replace(r.playlist)
			c.notice = "已同步歌单"
		case "toggle":
			c.notice = "已切换播放状态"
		}
	}
	if r.kind == "play" {
		c.pendingIndex = -1
		if r.err != nil {
			c.playing = -1
		}
		if next := c.pendingPlay; next >= 0 {
			c.pendingPlay = -1
			c.play(next)
			return
		}
	}
	c.poll()
}

// key returns true when the user requests exit. Cursor movement never plays.
func (c *controller) key(key string) bool {
	if key == "\x03" {
		return true
	}
	if c.focus == inputLink || c.focus == inputSearch {
		switch key {
		case "esc":
			c.focus = c.returnFocus
			c.text = nil
		case "enter":
			if s := strings.TrimSpace(string(c.text)); s != "" {
				mode := c.focus
				c.focus = c.returnFocus
				if mode == inputSearch {
					c.search(s)
				} else {
					c.load(s)
				}
				c.text = nil
			}
		case "backspace":
			if len(c.text) > 0 {
				c.text = c.text[:len(c.text)-1]
			}
		default:
			u := []rune(key)
			if len(u) == 1 && !unicode.IsControl(u[0]) && len(c.text) < 4096 {
				c.text = append(c.text, u[0])
			}
		}
		return false
	}
	key = strings.ToLower(key)
	if key == "q" {
		return true
	}
	if key == "/" || key == "s" {
		if c.busy == "" {
			c.returnFocus, c.focus = c.focus, inputSearch
			c.text = nil
		}
		return false
	}
	if c.origin != nil && key == "esc" {
		c.pendingPlay = -1
		c.back()
		c.notice = ""
		return false
	}
	if c.focus == library {
		switch key {
		case "down", "j":
			c.choice = min(len(c.saved), c.choice+1)
		case "up", "k":
			c.choice = max(0, c.choice-1)
		case "esc", "l":
			if c.list.ID != 0 {
				c.focus = songs
			}
		case "enter":
			if c.busy != "" {
				return false
			}
			if c.choice == len(c.saved) {
				c.returnFocus, c.focus = library, inputLink
				c.text = nil
			} else {
				c.load(strconv.FormatInt(c.saved[c.choice].ID, 10))
			}
		}
		return false
	}
	switch key {
	case "up", "k":
		c.cursor = max(0, c.cursor-1)
	case "down", "j":
		c.cursor = max(0, min(len(c.list.Tracks)-1, c.cursor+1))
	case "enter":
		c.play(c.cursor)
	case "n":
		c.step(1)
	case "p":
		c.step(-1)
	case "r":
		if c.list.ID != 0 {
			c.load(strconv.FormatInt(c.list.ID, 10))
		}
	case "l":
		if c.origin != nil {
			c.pendingPlay = -1
			c.back()
		}
		c.focus = library
		c.choice = 0
	case " ":
		if c.busy == "" {
			c.begin("toggle", "正在切换播放状态…")
			c.async(func() result { return result{kind: "toggle", err: c.calls.Toggle(c.ctx)} })
		}
	}
	return false
}

func Run(ctx context.Context, a *App) error {
	if a == nil || a.Callbacks.Load == nil || a.Callbacks.Play == nil || a.Callbacks.Toggle == nil || a.Callbacks.Status == nil {
		return errors.New("播放器未配置完整的歌单与播放接口")
	}
	restore, err := openTerminal()
	if err != nil {
		return err
	}
	defer restore()
	ctx, cancel := context.WithCancel(ctx)
	c := &controller{model: newModel(a), ctx: ctx, calls: a.Callbacks, results: make(chan result, 3)}
	defer func() {
		cancel()
		c.work.Wait()
	}()
	chars := make(chan rune, 64)
	inputErr := make(chan error, 1)
	go readInput(ctx, os.Stdin, chars, inputErr)
	fmt.Fprint(os.Stdout, "\x1b[?1049h\x1b[?25l")
	defer fmt.Fprint(os.Stdout, "\x1b[?25h\x1b[?1049l")
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	var seq string
	var escTick <-chan time.Time
	last := ""
	q := strings.TrimSpace(a.SearchQuery)
	if a.Sync != nil {
		if q == "" {
			c.begin("startup", "正在同步 QQ 音乐歌单… 按 Q 或 Ctrl+C 退出")
		}
		c.async(func() result {
			data, err := a.Sync(ctx)
			return result{kind: "startup", sync: data, err: err}
		})
	}
	if q != "" {
		c.search(q)
	} else {
		c.poll()
	}
	for {
		w, h := dimensions()
		frame := c.view(w, h)
		if frame != last {
			if _, err := fmt.Fprint(os.Stdout, frame); err != nil {
				return err
			}
			last = frame
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-inputErr:
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		case r := <-chars:
			// Esc immediately followed by a shortcut is two key presses.
			// Do not swallow the shortcut while waiting for a CSI sequence.
			if seq == "\x1b" && r != '[' && r != 'O' {
				c.key("esc")
				seq = ""
			}
			k := decodeKey(&seq, r)
			if seq != "" {
				escTick = time.After(85 * time.Millisecond)
			} else {
				escTick = nil
			}
			if k != "" && c.key(k) {
				return nil
			}
		case <-escTick:
			if seq == "\x1b" {
				c.key("esc")
			}
			seq = ""
			escTick = nil
		case r := <-c.results:
			c.completed(r)
		case <-tick.C:
			c.poll()
		}
	}
}
func readInput(ctx context.Context, r io.Reader, out chan<- rune, done chan<- error) {
	reader := bufio.NewReader(r)
	for {
		ch, _, err := reader.ReadRune()
		if err != nil {
			done <- err
			return
		}
		select {
		case out <- ch:
		case <-ctx.Done():
			return
		}
	}
}
func decodeKey(seq *string, r rune) string {
	if *seq != "" {
		*seq += string(r)
		switch *seq {
		case "\x1b[", "\x1bO":
			return ""
		case "\x1b[A", "\x1bOA":
			*seq = ""
			return "up"
		case "\x1b[B", "\x1bOB":
			*seq = ""
			return "down"
		}
		// Consume optional CSI parameters together. An unsupported modified
		// arrow must not insert its digits or final byte in the text field.
		if strings.HasPrefix(*seq, "\x1b[") && r >= 0x20 && r <= 0x3f && len(*seq) < 32 {
			return ""
		}
		*seq = ""
		return ""
	}
	switch r {
	case '\x1b':
		*seq = "\x1b"
		return ""
	case '\r', '\n':
		return "enter"
	case '\x7f', '\b':
		return "backspace"
	}
	return string(r)
}
