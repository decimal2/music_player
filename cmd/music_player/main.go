package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"music_player/internal/account"
	"music_player/internal/credential"
	"music_player/internal/profile"
	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
	"music_player/internal/tui"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "music_player:", safeText(err.Error()))
		os.Exit(1)
	}
}

type options struct {
	playlist, query, backend string
	list, login, logout      bool
	method                   string
	play                     int
}

func parse(args []string) (options, error) {
	var o options
	f := flag.NewFlagSet(filepath.Base(os.Args[0]), flag.ContinueOnError)
	f.StringVar(&o.playlist, "playlist", "", "QQ 音乐歌单 ID 或分享链接")
	f.StringVar(&o.query, "search", "", "在 QQ 音乐曲库搜索歌名或歌手")
	f.StringVar(&o.backend, "backend", "mpv", "播放方式：mpv（兼容旧命令中的 auto）")
	f.BoolVar(&o.list, "list", false, "列出账号歌单、指定歌单中的歌曲或搜索结果")
	f.IntVar(&o.play, "play", 0, "播放结果中的第 N 首（从 1 开始）")
	f.BoolVar(&o.login, "login", false, "在终端扫码登录或切换 QQ 音乐账号")
	f.StringVar(&o.method, "login-method", "qq", "扫码应用：qq（手机 QQ）、wx（微信）、mobile（QQ 音乐）")
	f.BoolVar(&o.logout, "logout", false, "清除此设备上的扫码登录会话")
	if err := f.Parse(args); err != nil {
		return o, err
	}
	if f.NArg() != 0 || o.play < 0 {
		return o, errors.New("参数无效，使用 -help 查看用法")
	}
	if o.logout && len(args) != 1 {
		return o, errors.New("-logout 需单独使用")
	}
	if o.query != "" && o.playlist != "" || o.play > 0 && o.list {
		return o, errors.New("请分别使用 -playlist 或 -search、-list 或 -play")
	}
	if o.method != "qq" && o.method != "wx" && o.method != "mobile" {
		return o, errors.New("扫码方式应为 qq、wx 或 mobile")
	}
	if o.backend != "auto" && o.backend != "mpv" {
		return o, errors.New("当前仅支持 mpv 播放")
	}
	return o, nil
}

// Combine the account library and previously opened links while retaining the
// server's ordering and the authoritative name for duplicate playlist IDs.
func choices(remote []account.Choice, local []profile.Choice) []tui.Choice {
	seen := map[int64]bool{}
	var out []tui.Choice
	add := func(id int64, name string) {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, tui.Choice{ID: id, Name: name})
		}
	}
	for _, p := range remote {
		add(p.ID, p.Name)
	}
	for _, p := range local {
		add(p.ID, p.Name)
	}
	return out
}

func run(ctx context.Context, args []string) error {
	o, err := parse(args)
	if err != nil {
		return err
	}
	if o.logout {
		if err := account.Logout(); err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, "已清除本机扫码会话")
		return nil
	}
	root, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	root = filepath.Join(root, "music_player")
	uid, err := account.Current(ctx)
	if err != nil && !o.login {
		return err
	}
	key := strings.TrimSpace(os.Getenv("QQMUSIC_API_KEY"))
	if uid == "" && key == "" && !o.login {
		key, err = credential.Read()
		if err != nil {
			return err
		}
	}
	store := profile.Open(root, key)
	var player *playback
	if !o.list && !(o.login && o.query == "" && o.playlist == "" && o.play == 0) {
		if _, err := streamplayer.Executable(); err != nil {
			return err
		}
		player = &playback{Player: streamplayer.New()}
		defer player.Close()
	}
	bare := o.query == "" && o.playlist == "" && o.play == 0
	firstRun := bare && store.Last() == 0 && key == ""
	needsStream := player != nil
	if o.login || uid == "" && (firstRun || needsStream) {
		uid, err = account.LoginWith(ctx, o.method)
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "QQ 音乐账号已连接。")
		if o.login && bare && !o.list {
			if runtime.GOOS == "windows" {
				fmt.Fprintln(os.Stderr, `运行 music_player.exe 即可进入播放器。在程序所在目录也可运行 .\music_player.exe。`)
			} else {
				fmt.Fprintln(os.Stderr, "运行 music_player 即可进入播放器。在程序所在目录也可运行 ./music_player。")
			}
			return nil
		}
	}
	s := session{key: key, store: store, fetch: qqmusic.Fetch}
	if uid != "" {
		ctx = account.ForUser(ctx, uid)
		s.key = ""
		s.store = profile.Open(root, "qq-account:"+uid)
		s.fetch = func(ctx context.Context, _ string, id int64) (qqmusic.Playlist, error) { return account.Fetch(ctx, id) }
	}
	id := s.store.Last()
	if player != nil && o.play == 0 {
		var cached profile.Snapshot
		if o.playlist == "" && id > 0 {
			cached, _ = s.store.Load(id)
		}
		app := tui.App{
			SearchQuery: o.query,
			Playlist:    cached.List,
			Saved:       choices(nil, s.store.Choices()),
			Callbacks:   tui.Callbacks{Search: qqmusic.Search, Load: s.load, Play: player.play, Toggle: player.Toggle, Status: player.Status},
		}
		app.Sync = func(ctx context.Context) (tui.SyncResult, error) {
			return s.syncInteractive(ctx, id, o.playlist, o.query, uid != "")
		}
		return tui.Run(ctx, &app)
	}
	if o.list && bare && uid != "" {
		listsCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		remote, err := account.Lists(listsCtx)
		cancel()
		if err != nil {
			return err
		}
		for _, p := range remote {
			fmt.Printf("%d  %s\n", p.ID, safeText(p.Name))
		}
		if len(remote) == 0 {
			fmt.Println("账号中没有歌单。")
		}
		return nil
	}
	if o.playlist != "" {
		id, err = qqmusic.ResolvePlaylistInput(ctx, strings.TrimSpace(o.playlist))
		if err != nil {
			return err
		}
	}
	var snap profile.Snapshot
	var notices []string
	if o.query == "" && id > 0 {
		fmt.Fprintln(os.Stderr, "正在同步 QQ 音乐歌单…")
		var notice string
		snap, notice, err = s.start(ctx, id)
		if err != nil {
			return err
		}
		if notice == "" {
			notice = synced(snap)
		}
		notices = append(notices, notice)
	} else if id > 0 {
		snap, _ = s.store.Load(id)
	}
	list := snap.List
	if o.query != "" {
		tracks, err := qqmusic.Search(ctx, o.query)
		if err != nil {
			return err
		}
		list = qqmusic.Playlist{Name: "搜索 · " + o.query, Tracks: tracks}
	} else if id == 0 {
		return errors.New("请选择 -playlist 歌单ID 或 -search 歌名")
	}
	for _, msg := range notices {
		fmt.Fprintln(os.Stderr, safeText(msg))
	}
	if o.list {
		fmt.Printf("%s（%d 首）\n", safeText(list.Name), len(list.Tracks))
		for i, t := range list.Tracks {
			fmt.Printf("%3d  %s — %s\n", i+1, safeText(t.Title), safeText(t.Artist))
		}
		return nil
	}
	if o.play > len(list.Tracks) {
		return fmt.Errorf("序号超出范围，列表共有 %d 首", len(list.Tracks))
	}
	t := list.Tracks[o.play-1]
	if err := player.play(ctx, t, nil); err != nil {
		return err
	}
	fmt.Printf("播放中：%s — %s\n", safeText(t.Title), safeText(t.Artist))
	return player.Wait(ctx)
}

// Keep service-supplied metadata from creating control sequences in the terminal.
func safeText(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 32 || r >= 127 && r <= 159 {
			return ' '
		}
		return r
	}, s)
}
