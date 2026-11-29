// Package streamplayer plays an account-authorized QQ Music URL through mpv.
// Each invocation owns its playback and controls an isolated mpv process.
package streamplayer

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"music_player/internal/desktop"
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
	actions sync.Mutex
	mu      sync.RWMutex
	now     *playback
	closed  bool
}

func New() *Player { return &Player{} }

// Play replaces the current track and waits for mpv's playback-restart event.
// Signed URLs are sent over IPC and are never included in command lines or errors.
func (p *Player) Play(ctx context.Context, rawURL string, t qqmusic.Track) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return errors.New("QQ 音乐返回了无效的播放地址")
	}
	return p.play(ctx, rawURL, t, nil)
}

func (p *Player) play(ctx context.Context, source string, t qqmusic.Track, extraArgs []string) error {
	p.actions.Lock()
	defer p.actions.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.closed {
		return errors.New("播放器已关闭")
	}
	exe, err := Executable()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	old := p.current()
	if old != nil {
		old.close()
	}
	s, err := start(ctx, exe, t, extraArgs)
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.now = s
	p.mu.Unlock()
	ok := false
	defer func() {
		if !ok {
			s.close()
		}
	}()

	for i, name := range []string{"pause", "duration", "time-pos"} {
		if err := s.send("observe_property", i+1, name); err != nil {
			return err
		}
	}
	if err := s.send("loadfile", source, "replace"); err != nil {
		return err
	}
	if err := s.wait(ctx, func(s *playback) bool { return s.started }); err != nil {
		return err
	}
	ok = true
	return nil
}

func (p *Player) current() *playback { p.mu.RLock(); defer p.mu.RUnlock(); return p.now }

func (p *Player) Status(ctx context.Context) (desktop.State, error) {
	if err := ctx.Err(); err != nil {
		return desktop.State{}, err
	}
	s := p.current()
	if s == nil {
		return desktop.State{Status: "Stopped"}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.err
}

func (p *Player) Toggle(ctx context.Context) error {
	p.actions.Lock()
	defer p.actions.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	s := p.current()
	if s == nil {
		return errors.New("请先点播一首歌")
	}
	state, err := p.Status(ctx)
	if err != nil {
		return err
	}
	if state.Status != "Playing" && state.Status != "Paused" {
		return errors.New("当前没有正在播放或暂停的歌曲")
	}
	pause := state.Status == "Playing"
	if err = s.send("set_property", "pause", pause); err != nil {
		return err
	}
	expected := "Playing"
	if pause {
		expected = "Paused"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return s.wait(ctx, func(s *playback) bool { return s.state.Status == expected })
}

// Wait waits for natural EOF; replacement, explicit shutdown, decode errors
// and cancellation are distinct from a successfully completed song.
func (p *Player) Wait(ctx context.Context) error {
	s := p.current()
	if s == nil {
		return errors.New("还没有播放歌曲")
	}
	return s.wait(ctx, func(s *playback) bool { return s.eof })
}

func (p *Player) Close() {
	p.actions.Lock()
	defer p.actions.Unlock()
	p.closed = true
	if s := p.current(); s != nil {
		s.close()
	}
}

type playback struct {
	process              *exec.Cmd
	conn                 io.ReadWriteCloser
	done                 chan struct{}
	once                 sync.Once
	mu                   sync.Mutex
	changed              chan struct{}
	mid                  string
	state                desktop.State
	err                  error
	started, paused, eof bool
}

func start(ctx context.Context, exe string, t qqmusic.Track, extraArgs []string) (*playback, error) {
	args := []string{"--no-config", "--idle=yes", "--no-terminal", "--no-video", "--audio-display=no", "--load-scripts=no", "--ytdl=no", "--referrer=https://y.qq.com/"}
	cmd := exec.Command(exe, append(args, extraArgs...)...)
	// Account tokens remain with the caller; mpv receives only the signed URL.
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
	s := &playback{mid: t.MID, process: cmd, conn: conn, done: make(chan struct{}), changed: make(chan struct{}), state: desktop.State{Title: t.Title, Artist: t.Artist, Status: "Opening"}}
	go func() { _ = cmd.Wait(); close(s.done) }()
	go s.read()
	return s, nil
}

func (s *playback) close() {
	s.once.Do(func() {
		s.mu.Lock()
		if s.err == nil && !s.eof {
			s.err = errors.New("当前播放已结束或被切换")
		}
		s.state.Status = "Stopped"
		s.notify()
		s.mu.Unlock()
		_ = s.process.Process.Kill()
		<-s.done
		if s.conn != nil {
			_ = s.conn.Close()
		}
	})
}

// All commands are serialized by Player.actions. The reader applies all
// events in delivery order and wakes waiters without losing a transition.
func (s *playback) send(command ...any) error {
	err := json.NewEncoder(s.conn).Encode(map[string]any{"command": command})
	if err != nil {
		return errors.New("向 mpv 发送控制命令失败")
	}
	return nil
}
func (s *playback) notify() { close(s.changed); s.changed = make(chan struct{}) }
func (s *playback) wait(ctx context.Context, condition func(*playback) bool) error {
	for {
		s.mu.Lock()
		err, ok, end, next := s.err, condition(s), s.eof, s.changed
		s.mu.Unlock()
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
		case <-next:
		}
	}
}

type message struct {
	Event, Name, Reason, Error string
	Data                       json.RawMessage
}

func (s *playback) read() {
	r := bufio.NewScanner(s.conn)
	for r.Scan() {
		var m message
		if json.Unmarshal(r.Bytes(), &m) != nil {
			continue
		}
		s.mu.Lock()
		if !s.eof && s.err == nil {
			s.apply(m)
		}
		s.notify()
		s.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.eof && s.err == nil {
		s.err = errors.New("mpv 控制连接意外中断")
		s.state.Status = "Stopped"
	}
	s.notify()
}
func (s *playback) apply(m message) {
	switch m.Event {
	case "":
		if m.Error != "" && m.Error != "success" {
			s.err = errors.New("mpv 未接受播放控制命令")
		}
	case "playback-restart":
		s.started = true
		s.state.Status = "Playing"
		if s.paused {
			s.state.Status = "Paused"
		}
	case "property-change":
		if len(m.Data) == 0 || string(m.Data) == "null" {
			return
		}
		switch m.Name {
		case "pause":
			if json.Unmarshal(m.Data, &s.paused) == nil && s.started {
				s.state.Status = "Playing"
				if s.paused {
					s.state.Status = "Paused"
				}
			}
		case "time-pos", "duration":
			var seconds float64
			if json.Unmarshal(m.Data, &seconds) == nil && seconds >= 0 {
				d := time.Duration(seconds * float64(time.Second))
				if m.Name == "time-pos" {
					s.state.Position = d
				} else {
					s.state.Duration = d
				}
			}
		}
	case "end-file":
		s.state.Status = "Stopped"
		if m.Reason == "eof" && s.started {
			s.eof = true
			s.state.EndedMID = s.mid
			if s.state.Duration > 0 {
				s.state.Position = s.state.Duration
			}
		} else {
			s.err = errors.New("mpv 未能播放完整曲目，请检查账号播放权限、网络及音频设备")
		}
	}
}
