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
	"runtime/debug"
	"strings"
	"sync/atomic"

	"music_player/internal/account"
	"music_player/internal/credential"
	"music_player/internal/profile"
	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
	"music_player/internal/tui"
)

// Release packaging sets these with -ldflags.
var version = "dev"
var commit = ""

func printVersion() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if path, err := filepath.EvalSymlinks(exe); err == nil {
		exe = path
	}
	rev := commit
	if rev == "" {
		if info, ok := debug.ReadBuildInfo(); ok {
			for _, setting := range info.Settings {
				if setting.Key == "vcs.revision" {
					rev = setting.Value
					break
				}
			}
		}
	}
	if rev == "" {
		rev = "unknown"
	}
	fmt.Printf("music_player %s (%s) %s/%s\n%s\n", version, rev, runtime.GOOS, runtime.GOARCH, exe)
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:])
	stop()
	if err != nil && !errors.Is(err, flag.ErrHelp) && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, "music_player:", safeText(err.Error()))
		os.Exit(1)
	}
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
	flags := flag.NewFlagSet(filepath.Base(os.Args[0]), flag.ContinueOnError)
	showVersion := flags.Bool("version", false, "显示版本、构建提交和当前程序路径")
	backend := flags.String("backend", "mpv", "播放方式：mpv（兼容旧命令中的 auto）")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("直接运行程序即可打开播放器，使用 -help 查看用法")
	}
	if *backend != "mpv" && *backend != "auto" {
		return errors.New("当前仅支持 mpv 播放")
	}
	if *showVersion {
		return printVersion()
	}

	root, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	root = filepath.Join(root, "music_player")
	// An unreadable or expired local session can be recovered in the login dialog.
	uid, _ := account.Current(ctx)
	if err := ctx.Err(); err != nil {
		return err
	}
	key := strings.TrimSpace(os.Getenv("QQMUSIC_API_KEY"))
	if uid == "" && key == "" {
		key, err = credential.Read()
		if err != nil {
			return err
		}
	}
	if _, err := streamplayer.Executable(); err != nil {
		return err
	}
	player := newPlayback()
	defer player.Close()
	return runInteractive(ctx, root, openSession(root, key, uid), player)
}

func runInteractive(ctx context.Context, root string, initial session, p *playback) error {
	// Capture one immutable account per asynchronous operation. Switching replaces
	// all future callbacks' profile and expected credential together.
	var active atomic.Pointer[session]
	active.Store(&initial)
	cachedLibrary := func() (qqmusic.Playlist, []tui.Choice) {
		s := active.Load()
		snap, _ := s.store.Load(s.store.Last())
		return snap.List, choices(nil, s.store.Choices())
	}
	list, saved := cachedLibrary()
	app := tui.App{
		Playlist: list, Saved: saved, Cached: cachedLibrary,
		LoginRequired: initial.uid == "", Updates: p.Updates(),
		Sync: func(ctx context.Context, preview qqmusic.Preview) (tui.SyncResult, error) {
			return active.Load().syncPlaylist(ctx, preview)
		},
		SyncLibrary: func(ctx context.Context) ([]tui.Choice, error) { return active.Load().syncLibrary(ctx) },
	}
	app.Callbacks = tui.Callbacks{
		SearchCatalog: func(ctx context.Context, k qqmusic.CatalogKind, q string, page int) (qqmusic.CatalogPage, error) {
			return account.SearchCatalog(account.ForUser(ctx, active.Load().uid), k, q, page)
		},
		OpenCatalog: func(ctx context.Context, entry qqmusic.CatalogEntry, page int) (qqmusic.CatalogPage, error) {
			return account.OpenCatalog(account.ForUser(ctx, active.Load().uid), entry, page)
		},
		Load: func(ctx context.Context, raw string, preview qqmusic.Preview) (qqmusic.Playlist, error) {
			return active.Load().load(ctx, raw, preview)
		},
		Select: func(id int64) error { return active.Load().store.Select(id) },
		Play: func(ctx context.Context, t qqmusic.Track, stage func(string)) error {
			return p.play(account.ForUser(ctx, active.Load().uid), t, stage)
		},
		Prefetch: func(ctx context.Context, t qqmusic.Track) { p.prefetch(account.ForUser(ctx, active.Load().uid), t) },
		Toggle:   p.Toggle, Status: p.Status,
		Login: func(ctx context.Context, display func(string)) (func() (bool, error), error) {
			commit, err := account.PrepareLogin(ctx, "qq", display)
			if err != nil {
				return nil, err
			}
			return func() (bool, error) {
				uid, err := commit()
				if err != nil {
					return false, err
				}
				next := openSession(root, "", uid)
				previous := active.Swap(&next)
				changed := previous.uid != uid
				if changed {
					p.Stop()
				}
				return changed, nil
			}, nil
		},
	}
	return tui.Run(ctx, &app)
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
