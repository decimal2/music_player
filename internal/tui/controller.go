// SPDX-License-Identifier: GPL-3.0-only
package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

// All controller mutations, including completions, run on the terminal loop.
type request struct {
	generation uint64
	cancel     context.CancelFunc
}

func (r *request) stop() {
	r.generation++
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
	}
}

type controller struct {
	*model
	app                        *App
	ctx                        context.Context
	work                       sync.WaitGroup
	updates                    chan func()
	playReq, listsReq          request
	browseReq, syncReq         *request
	retained                   map[uint64]*request
	loginReq, prefetchReq      request
	statusReq, toggleReq       request
	cache                      []catalogCacheEntry
	statusDirty                bool
	nextPreviewID              uint64
	browsePreview, syncPreview uint64
	navigation                 uint64
	retryLogin                 func()
	recovering                 bool
	prefetchMID                string
	deferredEnd                bool
	lastLoad                   string
}

func newController(ctx context.Context, app *App) *controller {
	return &controller{model: newModel(app), app: app, ctx: ctx, browseReq: new(request), syncReq: new(request), retained: make(map[uint64]*request), updates: make(chan func(), 32)}
}
func (c *controller) send(ctx context.Context, update func()) {
	select {
	case c.updates <- update:
	case <-ctx.Done():
	}
}

// deliver can also report intermediate events, such as a QR code or mpv opening.
// Checking the generation on delivery covers even workers that finish after cancellation.
func (c *controller) run(r *request, worker func(context.Context, func(func())) func()) {
	r.stop()
	id := r.generation
	ctx, cancel := context.WithCancel(c.ctx)
	r.cancel = cancel
	c.work.Add(1)
	go func() {
		defer c.work.Done()
		if ctx.Err() != nil {
			return
		}
		deliver := func(f func()) {
			c.send(ctx, func() {
				if ctx.Err() == nil && id == r.generation {
					f()
				}
			})
		}
		finish := worker(ctx, deliver)
		deliver(func() {
			defer cancel()
			r.cancel = nil
			if finish != nil {
				finish()
			}
		})
	}()
}
func (c *controller) play(i int) {
	c.requestPlay(c.list, i, c.previewID)
}
func (c *controller) cancelPlay() {
	previous := c.transport()
	c.playReq.stop()
	c.pending = nil
	c.followQueueChange(previous)
}
func (c *controller) dismissPending() {
	if c.pending == nil {
		return
	}
	c.cancelPlay()
	c.notice = "已取消点播"
	c.prunePreviews()
	c.advanceEnded()
}
func (c *controller) requestPlay(list qqmusic.Playlist, i int, previewID uint64) {
	if i < 0 || i >= len(list.Tracks) {
		return
	}
	if c.loginRequired {
		c.retryLogin = func() { c.requestPlay(list, i, previewID) }
		c.startLogin()
		return
	}
	if p := c.pending; p != nil && p.index == i && sameQueue(p.list, list) {
		return
	}
	// The browse layer replaces its track slices and never edits existing elements.
	pick := &selection{list: list, index: i, previewID: previewID}
	t := pick.track()
	if t.MID != c.prefetchMID {
		c.prefetchReq.stop()
	}
	previous := c.transport()
	c.pending = pick
	c.followQueueChange(previous)
	c.prunePreviews()
	c.stage = "正在获取播放地址"
	c.notice = ""
	c.stageAt = time.Now()
	requested := c.stageAt
	c.run(&c.playReq, func(ctx context.Context, deliver func(func())) func() {
		timings := playTimings{at: requested}
		report := func(stage string) {
			at := time.Now()
			timings.change(stage, at)
			deliver(func() { c.stage = stage; c.stageAt = at })
		}
		err := c.app.Callbacks.Play(ctx, t, report)
		timings.change("", time.Now())
		summary := fmt.Sprintf("取址 %.1fs · IPC %.1fs · 起播 %.1fs", timings.elapsed[0].Seconds(), timings.elapsed[1].Seconds(), timings.elapsed[2].Seconds())
		return func() {
			defer c.followQueueChange(c.transport())
			c.pending = nil
			if err != nil {
				c.notice = fmt.Sprintf("点播失败 · %v · 《%s》 · %s", err, t.Title, summary)
				c.authorization(err, func() { c.requestPlay(pick.list, i, pick.previewID) })
				c.advanceEnded()
				c.prunePreviews()
				c.poll()
				return
			}
			c.recovering = false
			c.active = pick
			c.deferredEnd = false
			c.prunePreviews()
			c.endConsumed = false
			c.last = streamplayer.State{Status: "Playing", Title: t.Title, Artist: t.Artist, MID: t.MID}
			c.notice = "已确认播放 " + t.Title + " · " + summary
			c.statusReq.stop()
			c.poll()
			c.prefetchNext()
		}
	})
}

type playTimings struct {
	at      time.Time
	phase   int
	elapsed [3]time.Duration
}

func (t *playTimings) change(stage string, at time.Time) {
	t.elapsed[t.phase] += at.Sub(t.at)
	t.at = at
	switch stage {
	case "正在连接 mpv", "正在复用 mpv":
		t.phase = 1
	case "mpv 正在打开音频":
		t.phase = 2
	default:
		t.phase = 0
	}
}
func sameQueue(a, b qqmusic.Playlist) bool {
	return a.ID == b.ID && a.Name == b.Name && len(a.Tracks) == len(b.Tracks) && len(a.Tracks) > 0 && &a.Tracks[0] == &b.Tracks[0]
}
func (c *controller) step(delta int) {
	list, i, previewID := c.list, -1, c.previewID
	if q := c.transport(); q != nil {
		list, i, previewID = q.list, q.index, q.previewID
		// Rapid presses can walk ahead in the current immutable queue.
		// A pending selection in another source may still fail to start.
		if p := c.pending; p != nil && sameQueue(p.list, list) {
			i = p.index
		}
	}
	next, ok := orderedIndex(i, len(list.Tracks), delta)
	if !ok {
		if c.pending != nil && !sameQueue(c.pending.list, list) {
			c.dismissPending()
		}
		c.notice = "已到播放队列边界"
		return
	}
	c.requestPlay(list, next, previewID)
}
func (c *controller) prefetchNext() {
	c.prefetchReq.stop()
	if c.app.Callbacks.Prefetch == nil || c.active == nil {
		return
	}
	q := c.active
	i, ok := orderedIndex(q.index, len(q.list.Tracks), 1)
	if !ok {
		return
	}
	track := q.list.Tracks[i]
	c.prefetchMID = track.MID
	c.run(&c.prefetchReq, func(ctx context.Context, _ func(func())) func() {
		timer := time.NewTimer(2500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
			c.app.Callbacks.Prefetch(ctx, track)
		}
		return nil
	})
}
func (c *controller) statusChanged() {
	if c.statusReq.cancel != nil {
		c.statusDirty = true
		return
	}
	c.poll()
}
func (c *controller) poll() {
	if c.statusReq.cancel != nil || c.app.Callbacks.Status == nil {
		return
	}
	c.run(&c.statusReq, func(ctx context.Context, _ func(func())) func() {
		s, err := c.app.Callbacks.Status(ctx)
		return func() {
			if c.statusDirty {
				c.statusDirty = false
				defer c.poll()
			}
			if err != nil {
				c.pollError = err.Error()
				if s.Status != "" {
					c.last = s
				}

				return
			}
			c.pollError = ""
			if c.observe(s) {
				c.deferredEnd = true
				c.advanceEnded()
			}
		}
	})
}
func (c *controller) advanceEnded() {
	if !c.deferredEnd || c.dialog == login || c.loginRequired || c.active == nil || c.pending != nil {
		return
	}
	if c.active.index+1 == len(c.active.list.Tracks) && c.active.previewID != 0 {
		return
	}
	c.deferredEnd = false
	c.step(1)
}
func (c *controller) toggle() {
	if c.toggleReq.cancel != nil || c.app.Callbacks.Toggle == nil {
		return
	}
	c.run(&c.toggleReq, func(ctx context.Context, _ func(func())) func() {
		err := c.app.Callbacks.Toggle(ctx)
		return func() {
			if err != nil {
				c.notice = err.Error()
			}
			c.statusReq.stop()
			c.poll()
		}
	})
}
func (c *controller) authorization(err error, retry func()) {
	if errors.Is(err, qqmusic.ErrAuthorization) && c.app.Callbacks.Login != nil {
		c.loginRequired = true
		if !c.recovering && c.dialog != login {
			c.retryLogin = retry
			c.startLogin()
		} else {
			c.notice = "授权失败，按 U 重新扫码"
		}
	}
}
func (c *controller) selectPlaylist(p qqmusic.Playlist) {
	c.replace(p)
	if selectID := c.app.Callbacks.Select; selectID != nil {
		if err := selectID(p.ID); err != nil {
			c.notice = "保存当前歌单失败 · " + err.Error()
		}
	}
}

// Partial pages may grow the queue only while they belong to the very same
// load, and only if every previously exposed track retains its identity/order.
func (c *controller) extendQueue(p qqmusic.Playlist, source uint64) {
	for _, pick := range []*selection{c.active, c.pending} {
		if pick == nil || pick.previewID != source || pick.list.ID != p.ID || len(p.Tracks) <= len(pick.list.Tracks) {
			continue
		}
		if slices.EqualFunc(pick.list.Tracks, p.Tracks[:len(pick.list.Tracks)], sameTrack) {
			needsPrefetch := pick == c.active && c.pending == nil && pick.index+1 == len(pick.list.Tracks)
			if c.dialog == queueView && c.transport() == pick && c.queueField >= 2 {
				c.queueCursor, c.queueField = restoreTrackCursor(pick.list.Tracks, c.queueCursor, c.queueField, p.Tracks)
			}
			for o := c.origin; o != nil; o = o.origin {
				if o.queue == pick && o.queueField >= 2 {
					o.queueCursor, o.queueField = restoreTrackCursor(pick.list.Tracks, o.queueCursor, o.queueField, p.Tracks)
				}
			}
			pick.list = p
			if needsPrefetch {
				c.prefetchNext()
			}
		}
	}
	c.advanceEnded()
}
func (c *controller) finishPreview(p qqmusic.Playlist, source uint64) {
	c.extendQueue(p, source)
	for _, pick := range []*selection{c.active, c.pending} {
		if pick != nil && pick.previewID == source {
			pick.previewID = 0
		}
	}
	if c.previewID == source {
		c.previewID = 0
		if p.ID == 0 {
			c.browseNote = "仅载入部分歌曲 · R 重试"
		}
	}
	for o := c.origin; o != nil; o = o.origin {
		if o.previewID == source {
			o.previewID = 0
			if p.ID == 0 {
				o.note = "仅载入部分歌曲 · R 重试"
			}
		}
	}
	c.advanceEnded()
}
func (c *controller) preview(p qqmusic.Playlist, total int, source uint64, open bool) {
	c.extendQueue(p, source)
	c.browseNote = fmt.Sprintf("正在读取歌单 · 已加载 %d/%d 首", len(p.Tracks), total)
	if p.ID == 0 {
		return
	}
	if total == len(p.Tracks) {
		keepLibrary := !open && c.focus == library && c.list.ID != 0
		c.showPlaylist(p)
		if keepLibrary {
			c.focus = library
		}
		c.browseNote = fmt.Sprintf("已载入 %d 首 · 正在同步…", total)
		return
	}
	if len(p.Tracks) == 0 {
		return
	}
	if c.list.ID == p.ID && c.previewID != source && (c.previewID == 0 || len(p.Tracks) <= len(c.list.Tracks)) {
		return
	}
	c.showPlaylist(p)
	c.previewID = source
}

func (c *controller) needsPreview(source uint64) bool {
	return source != 0 && (c.active != nil && c.active.previewID == source || c.pending != nil && c.pending.previewID == source)
}

// Once a selection owns a partial queue it can continue receiving the same
// playlist in the background. Other abandoned requests are canceled.
func (c *controller) detach(source uint64, r *request) *request {
	if c.needsPreview(source) {
		c.retained[source] = r
		return new(request)
	}
	r.stop()
	if source != 0 {
		c.finishPreview(qqmusic.Playlist{}, source)
	}
	return r
}
func (c *controller) prunePreviews() {
	for source, r := range c.retained {
		if !c.needsPreview(source) {
			delete(c.retained, source)
			r.stop()
			c.finishPreview(qqmusic.Playlist{}, source)
		}
	}
}
func (c *controller) cancelBrowse() {
	c.browseReq = c.detach(c.browsePreview, c.browseReq)
	c.browsePreview = 0
}
func (c *controller) detachSync() {
	c.syncReq = c.detach(c.syncPreview, c.syncReq)
	c.syncPreview = 0
	c.syncing = false
}
func (c *controller) detachedUpdate(p qqmusic.Playlist, source uint64) {
	c.extendQueue(p, source)
	c.refreshReturnPage(p, source, false, false)
}
func (c *controller) detachedDone(source uint64, p qqmusic.Playlist, err error) bool {
	if _, ok := c.retained[source]; !ok {
		return false
	}
	delete(c.retained, source)
	c.refreshReturnPage(p, source, true, false)
	c.finishPreview(p, source)
	if err != nil {
		c.notice = "播放队列补全失败 · " + err.Error()
	}
	return true
}
func (c *controller) load(input string) {
	c.navigation++
	c.cancelBrowse()
	c.detachSync()
	c.nextPreviewID++
	source := c.nextPreviewID
	c.browsePreview = source
	c.lastLoad = input
	c.browseNote = "正在打开歌单…"
	c.run(c.browseReq, func(ctx context.Context, deliver func(func())) func() {
		p, err := c.app.Callbacks.Load(ctx, input, func(p qqmusic.Playlist, total int) {
			deliver(func() {
				if c.browsePreview == source {
					c.preview(p, total, source, true)
				} else {
					c.detachedUpdate(p, source)
				}
			})
		})
		return func() {
			if c.detachedDone(source, p, err) {
				return
			}
			c.browsePreview = 0
			c.finishPreview(p, source)
			if err != nil {
				c.browseNote = "打开歌单失败（R 重试）· " + err.Error()
				c.authorization(err, func() { c.load(input) })
				return
			}
			c.browseNote = ""
			c.lastLoad = ""
			c.recovering = false
			c.selectPlaylist(p)
		}
	})
}
func (c *controller) savedLists(entries []Choice) {
	var selected int64
	if c.choice < len(c.saved) {
		selected = c.saved[c.choice].ID
	}
	onAdd := len(c.saved) > 0 && c.choice == len(c.saved)
	c.saved, c.choice = entries, 0
	for i, p := range entries {
		if p.ID == selected {
			c.choice = i
			break
		}
	}
	if onAdd {
		c.choice = len(c.saved)
	}
}

// Update the saved return page when a startup refresh finishes behind a
// search or directory. Its new rows must not steal the current page or cursor.
func (c *controller) refreshReturnPage(p qqmusic.Playlist, source uint64, final, includeCached bool) {
	if p.ID == 0 {
		return
	}
	for o := c.origin; o != nil; o = o.origin {
		if o.list.ID != p.ID || (o.previewID != source && !(final && includeCached && o.previewID == 0)) {
			continue
		}
		o.cursor, o.field = restoreTrackCursor(o.list.Tracks, o.cursor, o.field, p.Tracks)
		o.list = p
		o.note = ""
		if final {
			o.previewID = 0
		}
	}
	if c.focus == library && c.list.ID == p.ID && (c.previewID == source || final && includeCached && c.previewID == 0) {
		c.cursor, c.field = restoreTrackCursor(c.list.Tracks, c.cursor, c.field, p.Tracks)
		c.list = p
		if final {
			c.previewID = 0
		}
	}
}
func (c *controller) startLibrary() {
	nav := c.navigation
	c.nextPreviewID++
	source := c.nextPreviewID
	if c.app.Sync != nil {
		c.detachSync()
		c.syncPreview = source
		c.syncing = true
		c.run(c.syncReq, func(ctx context.Context, deliver func(func())) func() {
			data, err := c.app.Sync(ctx, func(p qqmusic.Playlist, total int) {
				deliver(func() {
					if c.syncPreview != source {
						c.detachedUpdate(p, source)
						return
					}
					if nav == c.navigation && c.origin == nil {
						c.preview(p, total, source, false)
					} else {
						c.refreshReturnPage(p, source, false, true)
						c.extendQueue(p, source)
					}
				})
			})
			return func() {
				if c.detachedDone(source, data.Playlist, err) {
					return
				}
				c.syncPreview = 0
				c.syncing = false
				if data.Saved != nil {
					c.savedLists(data.Saved)
				}
				if err != nil {
					c.notice = err.Error()
					c.authorization(err, nil)
				}
				if nav != c.navigation {
					c.refreshReturnPage(data.Playlist, source, true, true)
				}
				c.finishPreview(data.Playlist, source)
				if nav != c.navigation {
					return
				}
				if c.origin == nil {
					c.browseNote = data.Notice
				}
				if data.Playlist.ID != 0 && c.origin == nil && (c.list.ID == 0 || c.list.ID == data.Playlist.ID) {
					keepLibrary := c.focus == library && c.list.ID != 0
					c.selectPlaylist(data.Playlist)
					if keepLibrary {
						c.focus = library
					}
				}
			}
		})
	}
	if c.app.SyncLibrary != nil {
		c.loadingLists = true
		c.run(&c.listsReq, func(ctx context.Context, _ func(func())) func() {
			saved, err := c.app.SyncLibrary(ctx)
			return func() {
				c.loadingLists = false
				if err != nil {
					if saved != nil && len(c.saved) == 0 {
						c.savedLists(saved)
					}
					c.notice = "账号歌单读取失败 · " + err.Error()
					c.authorization(err, nil)
					return
				}
				c.savedLists(saved)
			}
		})
	}
}
func (c *controller) startLogin() {
	if c.app.Callbacks.Login == nil {
		c.notice = "当前无法打开扫码登录"
		return
	}
	c.dialog = login
	c.cancelPlay()
	c.prefetchReq.stop()
	c.cancelBrowse()
	c.detachSync()
	for source, r := range c.retained {
		delete(c.retained, source)
		r.stop()
		c.finishPreview(qqmusic.Playlist{}, source)
	}
	c.listsReq.stop()
	c.toggleReq.stop()
	c.syncing = false
	c.loadingLists = false
	c.browseNote = ""
	c.loginText = "正在获取二维码…"
	c.run(&c.loginReq, func(ctx context.Context, deliver func(func())) func() {
		commit, err := c.app.Callbacks.Login(ctx, func(message string) { deliver(func() { c.loginText = message }) })
		return func() {
			var changed bool
			if err == nil {
				if commit == nil {
					err = errors.New("缺少扫码确认")
				} else {
					changed, err = commit()
				}
			}
			if err != nil {
				c.loginText = err.Error() + "\n按 R 获取新的二维码"
				return
			}
			retry := c.retryLogin
			if changed {
				c.statusReq.stop()
				var fresh App
				if c.app.Cached != nil {
					fresh.Playlist, fresh.Saved = c.app.Cached()
				}
				c.cache = nil
				c.model = newModel(&fresh)
				c.deferredEnd = false
				c.navigation++
				c.lastLoad = ""
				retry = nil
			}
			c.retryLogin = nil
			c.loginRequired = false
			c.dialog = noDialog
			c.loginText = ""
			c.notice = "QQ 音乐账号已连接"
			c.recovering = true
			c.startLibrary()
			if retry != nil {
				retry()
			} else {
				c.advanceEnded()
			}
			c.poll()
		}
	})
}
