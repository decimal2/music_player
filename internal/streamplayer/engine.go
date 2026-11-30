package streamplayer

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"music_player/internal/qqmusic"
)

var errDisconnected = errors.New("mpv 控制连接已关闭")
var errReplaced = errors.New("当前播放已结束或被切换")
var errCommandRejected = errors.New("mpv 未接受播放控制命令")

type engine struct {
	owner   *Player
	process *exec.Cmd
	conn    io.ReadWriteCloser
	done    chan struct{} // process reaped
	dead    chan struct{} // IPC closed
	once    sync.Once
	writes  chan command

	mu      sync.Mutex
	changed chan struct{}
	active  *playback // bound by mpv start-file, retained after EOF
	pending *playback // awaiting start-file
	paused  bool
	nextID  int64
	replies map[int64]chan error
}

func start(ctx context.Context, owner *Player, exe string, extraArgs []string) (*engine, error) {
	args := []string{"--no-config", "--idle=yes", "--no-terminal", "--no-video", "--audio-display=no", "--load-scripts=no", "--ytdl=no", "--referrer=https://y.qq.com/"}
	cmd := exec.Command(exe, append(args, extraArgs...)...)
	cmd.Env = []string{}
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if !strings.EqualFold(key, "QQMUSIC_API_KEY") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	conn, err := startWithIPC(ctx, cmd)
	if err != nil {
		return nil, fmt.Errorf("启动 mpv: %w", err)
	}
	e := &engine{owner: owner, process: cmd, conn: conn, done: make(chan struct{}), dead: make(chan struct{}), writes: make(chan command), changed: make(chan struct{}), replies: make(map[int64]chan error)}
	go func() {
		_ = cmd.Wait()
		close(e.done)
		_ = conn.Close()
	}()
	go e.write()
	go e.read()
	return e, nil
}

func (e *engine) load(ctx context.Context, source string, t qqmusic.Track) (*playback, error) {
	e.mu.Lock()
	x := &playback{engine: e, state: State{MID: t.MID, Title: t.Title, Artist: t.Artist, Status: "Opening"}}
	e.pending = x
	paused := e.paused
	e.notify()
	e.mu.Unlock()
	if err := e.command(ctx, "loadfile", source, "replace"); err != nil {
		return x, err
	}
	e.mu.Lock()
	x.accepted = true
	e.mu.Unlock()
	if paused {
		if err := e.command(ctx, "set_property", "pause", false); err != nil {
			return x, err
		}
		if err := x.wait(ctx, func(t *playback) bool { return !e.paused }); err != nil {
			return x, err
		}
	}
	return x, nil
}

func (e *engine) close() {
	e.once.Do(func() {
		e.mu.Lock()
		for _, t := range []*playback{e.active, e.pending} {
			if t != nil && !t.finished() {
				t.err = errReplaced
				t.state.Status = "Stopped"
			}
		}
		e.notify()
		e.mu.Unlock()
		// Reap only this player’s child and interrupt its outstanding IPC.
		_ = e.process.Process.Kill()
		select {
		case <-e.done:
		case <-time.After(2 * time.Second):
		}
	})
}

func (e *engine) currentLocked() *playback {
	if e.pending != nil && (e.active == nil || e.active.finished()) {
		return e.pending
	}
	return e.active
}

func (e *engine) notify() {
	close(e.changed)
	e.changed = make(chan struct{})
	p := e.owner
	p.mu.Lock()
	if p.engine == e {
		p.publishLocked(e.currentLocked())
	}
	p.mu.Unlock()
}

type command struct {
	ID   int64 `json:"request_id"`
	Args []any `json:"command"`
	ctx  context.Context
}

func (e *engine) command(ctx context.Context, args ...any) error {
	e.mu.Lock()
	e.nextID++
	id := e.nextID
	reply := make(chan error, 1)
	e.replies[id] = reply
	e.mu.Unlock()
	defer func() { e.mu.Lock(); delete(e.replies, id); e.mu.Unlock() }()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.dead:
		return errDisconnected
	case e.writes <- command{ID: id, Args: args, ctx: ctx}:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-e.dead:
		return errDisconnected
	case err := <-reply:
		return err
	}
}

func (e *engine) write() {
	enc := json.NewEncoder(e.conn)
	for {
		select {
		case <-e.dead:
			return
		case c := <-e.writes:
			if c.ctx.Err() == nil && enc.Encode(c) != nil {
				_ = e.process.Process.Kill()
				return
			}
		}
	}
}

type message struct {
	Event, Name, Reason, Error string
	Prefix, Level, Text        string
	FileError                  string `json:"file_error"`
	Data                       json.RawMessage
	ID                         int64 `json:"request_id"`
	EntryID                    int64 `json:"playlist_entry_id"`
}

func (e *engine) read() {
	r := bufio.NewReaderSize(e.conn, 64*1024)
	for {
		line, partial, err := r.ReadLine()
		if err != nil {
			break
		}
		if partial {
			// An oversized log/metadata event is optional. Drain its remaining
			// fragments without allocating its full text or closing the IPC.
			for partial && err == nil {
				_, partial, err = r.ReadLine()
			}
			continue
		}
		var m message
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		e.mu.Lock()
		e.apply(m)
		if m.Event != "log-message" {
			e.notify()
		}
		e.mu.Unlock()
	}
	e.mu.Lock()
	for _, t := range []*playback{e.active, e.pending} {
		if t != nil && !t.finished() {
			t.err = errDisconnected
			t.state.Status = "Stopped"
		}
	}
	close(e.dead)
	e.notify()
	e.mu.Unlock()
}

func (e *engine) apply(m message) {
	switch m.Event {
	case "":
		if ch := e.replies[m.ID]; ch != nil {
			var err error
			if m.Error != "success" {
				err = errCommandRejected
			}
			ch <- err
			delete(e.replies, m.ID)
		}
		return
	case "start-file":
		if e.pending != nil {
			if e.active != nil && !e.active.finished() {
				e.active.err = errReplaced
				e.active.state.Status = "Stopped"
			}
			e.active, e.pending = e.pending, nil
			e.active.entryID = m.EntryID
		}
		return
	case "property-change":
		if m.Name == "pause" {
			_ = json.Unmarshal(m.Data, &e.paused)
		}
	}
	t := e.active
	if t == nil || t.finished() {
		return
	}
	switch m.Event {
	case "file-loaded":
		t.loaded = true
	case "log-message":
		// mpv logs have no entry ID. Only collect them between this track's
		// start-file and its first restart, with no replacement in flight.
		if e.pending == nil && !t.started {
			if hint := m.openingHint(); hint != "" {
				t.hint = hint
			}
		}
	case "playback-restart":
		// restart is untagged and can also acknowledge a seek in the
		// previous file. Require this entry's file-loaded boundary first.
		if !t.loaded {
			return
		}
		t.started = true
		t.hint = ""
		t.updatePause(e.paused)
	case "property-change":
		switch m.Name {
		case "pause":
			if t.started {
				t.updatePause(e.paused)
			}
		case "time-pos", "duration":
			var seconds *float64
			if json.Unmarshal(m.Data, &seconds) == nil && seconds != nil && *seconds >= 0 {
				d := time.Duration(*seconds * float64(time.Second))
				if m.Name == "time-pos" {
					t.state.Position = d
				} else {
					t.state.Duration = d
				}
			}
		}
	case "end-file":
		if m.EntryID != t.entryID {
			return
		}
		t.state.Status = "Stopped"
		switch {
		case m.Reason == "eof" && t.started:
			t.eof = true
			t.state.EndedMID = t.state.MID
			if t.state.Duration > 0 {
				t.state.Position = t.state.Duration
			}
		case m.Reason == "stop":
			t.err = errReplaced
		case m.Reason == "error":
			t.err = errors.New(t.withHint(fileError(m.FileError)))
		default:
			t.err = errors.New("mpv 未能播放完整曲目，请检查账号播放权限、网络及音频设备")
		}
	}
}

// Only fixed libmpv error names are suitable for display. Runtime diagnostics
// can contain the signed media URL.
func fileError(name string) string {
	switch name {
	case "loading failed":
		return "mpv 报告音源加载失败"
	case "unrecognized file format":
		return "mpv 无法识别音频格式"
	case "audio output initialization failed":
		return "mpv 报告音频输出设备初始化失败"
	case "no audio or video data played":
		return "mpv 没有读到可播放的音视频数据"
	default:
		return "mpv 报告播放错误"
	}
}

var httpFailure = regexp.MustCompile(`\bhttp error ([45][0-9]{2})\b`)

func (m message) openingHint() string {
	if m.Level != "warn" && m.Level != "error" && m.Level != "fatal" {
		return ""
	}
	text := strings.ToLower(m.Text)
	module, _, _ := strings.Cut(m.Prefix, "/")
	switch module {
	case "ao", "cplayer":
		if module == "ao" && strings.Contains(text, "init failed: connection refused") {
			return "音频输出设备连接被拒绝"
		}
		if strings.Contains(text, "failed to initialize audio driver") || strings.Contains(text, "could not open/initialize audio device") {
			return "音频输出设备初始化失败"
		}
	case "curl", "ffmpeg":
		switch {
		case strings.Contains(text, "could not resolve host"), strings.Contains(text, "failed to resolve hostname"):
			return "域名解析失败"
		case strings.Contains(text, "connection refused"):
			return "连接被拒绝"
		case strings.Contains(text, "could not connect to server"), strings.Contains(text, "couldn't connect to server"):
			return "无法连接到音源服务器"
		case strings.Contains(text, "certificate verification failed"), strings.Contains(text, "ssl certificate problem"), strings.Contains(text, "ssl peer certificate"):
			return "TLS 证书验证失败"
		case strings.Contains(text, "ssl connect error"), strings.Contains(text, "tls connect error"), strings.Contains(text, "handshake failed"):
			return "TLS 握手失败"
		}
		if match := httpFailure.FindStringSubmatch(text); match != nil {
			return "HTTP " + match[1]
		}
	}
	return ""
}

func (t *playback) updatePause(paused bool) {
	if paused {
		t.state.Status = "Paused"
	} else {
		t.state.Status = "Playing"
	}
}
