// Package streamplayer plays an account-authorized QQ Music URL through mpv.
// Each player owns a private mpv process and reuses it across tracks.
package streamplayer

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"music_player/internal/qqmusic"
)

// Executable prefers the runtime shipped with the player.
func Executable() (string, error) {
	if app, err := os.Executable(); err == nil {
		name := "mpv"
		if runtime.GOOS == "windows" {
			name = "mpv.exe"
		}
		root := filepath.Dir(app)
		for _, path := range []string{filepath.Join(root, "mpv-runtime", name), filepath.Join(root, name)} {
			if path, err := exec.LookPath(path); err == nil {
				return path, nil
			}
		}
	}
	if path, err := exec.LookPath("mpv"); err == nil {
		return path, nil
	}
	return "", errors.New("找不到 mpv，请完整解压带 mpv 的安装包，或将 mpv 加入 PATH")
}

type Player struct {
	mu       sync.Mutex
	engine   *engine
	updates  chan struct{}
	state    State
	stateErr error
	closed   bool
	request  uint64
	cancel   context.CancelFunc
	starting chan struct{}
	// One load can own the stream of start-file events at a time. A more
	// recent request cancels its predecessor before waiting for this gate.
	load chan struct{}
}

func New() *Player { return &Player{} }

// Play waits for the selected file's playback-restart acknowledgement.
// Signed URLs travel only over the private IPC connection.
func (p *Player) Play(ctx context.Context, rawURL string, t qqmusic.Track) error {
	return p.PlayWithStages(ctx, rawURL, t, nil)
}

// PlayWithStages reports the IPC and file-opening boundaries synchronously.
// The callback receives only stage labels, never the authorized address.
func (p *Player) PlayWithStages(ctx context.Context, rawURL string, t qqmusic.Track, stage func(string)) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("QQ 音乐返回了无效的播放地址")
	}
	return p.play(ctx, rawURL, t, nil, stage)
}

func (p *Player) play(ctx context.Context, source string, t qqmusic.Track, extraArgs []string, stage func(string)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errors.New("播放器已关闭")
	}
	if p.cancel != nil {
		p.cancel()
	}
	if p.load == nil {
		p.load = make(chan struct{}, 1)
	}
	p.request++
	id := p.request
	p.cancel = cancel
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		if p.request == id {
			p.cancel = nil
		}
		p.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case p.load <- struct{}{}:
	}
	defer func() { <-p.load }()
	e, err := p.open(ctx, id, extraArgs, stage)
	if err != nil {
		return err
	}
	if stage != nil {
		stage("mpv 正在打开音频")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	track, err := e.load(ctx, source, t)
	if err == nil {
		err = track.wait(ctx, func(t *playback) bool { return t.started })
	}
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			err = track.openingTimeout()
		}
		// An unconfirmed load could still produce start-file or restart
		// events later. Disconnect its process before accepting another URL.
		p.discard(e)
	}
	return err
}

func (p *Player) discard(e *engine) {
	e.close()
	p.mu.Lock()
	if p.engine == e {
		p.engine = nil
		p.publishLocked(nil)
	}
	p.mu.Unlock()
}

func (p *Player) open(ctx context.Context, id uint64, extraArgs []string, stage func(string)) (*engine, error) {
	p.mu.Lock()
	e := p.engine
	p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if e != nil {
		select {
		case <-e.dead:
			e.close()
		default:
			if stage != nil {
				stage("正在复用 mpv")
			}
			return e, nil
		}
	}
	if stage != nil {
		stage("正在连接 mpv")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	exe, err := Executable()
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.closed || p.request != id {
		p.mu.Unlock()
		return nil, context.Canceled
	}
	starting := make(chan struct{})
	p.starting = starting
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.starting = nil
		close(starting)
		p.mu.Unlock()
	}()
	e, err = start(ctx, p, exe, extraArgs)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	if p.closed || p.request != id || ctx.Err() != nil {
		p.mu.Unlock()
		e.close()
		return nil, context.Canceled
	}
	p.engine = e
	p.mu.Unlock()
	for i, name := range []string{"pause", "duration", "time-pos"} {
		if err := e.command(ctx, "observe_property", i+1, name); err != nil {
			p.discard(e)
			return nil, err
		}
	}
	if err := e.command(ctx, "request_log_messages", "warn"); err != nil && !errors.Is(err, errCommandRejected) {
		p.discard(e)
		return nil, err
	}
	return e, nil
}

func (p *Player) current() *playback {
	p.mu.Lock()
	e := p.engine
	p.mu.Unlock()
	if e == nil {
		return nil
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.currentLocked()
}

func (p *Player) Status(ctx context.Context) (State, error) {
	if err := ctx.Err(); err != nil {
		return State{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state.Status == "" {
		return State{Status: "Stopped"}, nil
	}
	return p.state, p.stateErr
}

// Updates signals a change to Status. A slow reader gets one wake-up to
// fetch the most recent state, including progress and natural completion.
func (p *Player) Updates() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.updatesLocked()
}

func (p *Player) updatesLocked() chan struct{} {
	if p.updates == nil {
		p.updates = make(chan struct{}, 1)
	}
	return p.updates
}

// Called with p.mu held and, for a live track, its engine lock held.
func (p *Player) publishLocked(track *playback) {
	var state State
	var err error
	if track != nil {
		state, err = track.state, track.err
	}
	if state == p.state && err == p.stateErr {
		return
	}
	p.state, p.stateErr = state, err
	select {
	case p.updatesLocked() <- struct{}{}:
	default:
	}
}

func (p *Player) Toggle(ctx context.Context) error {
	t := p.current()
	if t == nil {
		return errors.New("请先点播一首歌")
	}
	e := t.engine
	e.mu.Lock()
	status := t.state.Status
	e.mu.Unlock()
	if status != "Playing" && status != "Paused" {
		return errors.New("当前没有正在播放或暂停的歌曲")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// cycle is evaluated inside mpv, including on repeated key presses.
	if err := e.command(ctx, "cycle", "pause"); err != nil {
		return err
	}
	expected := "Paused"
	if status == "Paused" {
		expected = "Playing"
	}
	return t.wait(ctx, func(t *playback) bool { return t.state.Status == expected })
}

// Wait follows the track selected when Wait is called, across a replacement.
func (p *Player) Wait(ctx context.Context) error {
	t := p.current()
	if t == nil {
		return errors.New("还没有播放歌曲")
	}
	return t.wait(ctx, func(t *playback) bool { return t.eof })
}

// Stop tears down playback on account changes. The next Play opens a new process.
func (p *Player) Stop() { p.stop(false) }

func (p *Player) Close() { p.stop(true) }

func (p *Player) stop(final bool) {
	p.mu.Lock()
	p.closed = p.closed || final
	p.request++
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	e, starting := p.engine, p.starting
	p.engine = nil
	p.publishLocked(nil)
	p.mu.Unlock()
	if e != nil {
		e.close()
	}
	if starting != nil {
		select {
		case <-starting:
		case <-time.After(2 * time.Second):
		}
	}
}

// playback belongs to one playlist entry in the engine. All fields below
// are protected by engine.mu, even while an old Wait is finishing.
type playback struct {
	engine   *engine
	state    State
	entryID  int64
	accepted bool
	loaded   bool
	started  bool
	eof      bool
	err      error
	hint     string // Fixed diagnostic category observed while this entry was opening.
}

type openingTimeout string

func (e openingTimeout) Error() string { return string(e) }
func (openingTimeout) Unwrap() error   { return context.DeadlineExceeded }

// Read this entry's last confirmed boundary before discarding its process.
func (t *playback) openingTimeout() error {
	e := t.engine
	e.mu.Lock()
	defer e.mu.Unlock()
	if t.err != nil {
		return t.err
	}
	var stage string
	switch {
	case t.started && !t.accepted:
		stage = "mpv 已确认起播，等待打开命令应答"
	case t.started:
		stage = "mpv 已确认起播，等待完成点播"
	case t.loaded:
		stage = "音频已加载，等待 mpv 确认起播"
	case e.active == t:
		stage = "mpv 已开始打开音源，等待加载完成"
	case t.accepted:
		stage = "mpv 已接受打开命令，等待开始加载"
	default:
		stage = "等待 mpv 应答打开命令"
	}
	return openingTimeout(t.withHint(stage + "超时"))
}

func (t *playback) withHint(text string) string {
	if t.hint == "" {
		return text
	}
	return t.hint + " · " + text
}

func (t *playback) finished() bool { return t.err != nil || t.eof }

func (t *playback) wait(ctx context.Context, condition func(*playback) bool) error {
	e := t.engine
	for {
		e.mu.Lock()
		err, ok, end, changed := t.err, condition(t), t.eof, e.changed
		e.mu.Unlock()
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		if end {
			return errors.New("曲目已结束")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}
