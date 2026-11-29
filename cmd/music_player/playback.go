package main

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"music_player/internal/account"
	"music_player/internal/desktop"
	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

var errNoDesktop = errors.New("未发现播放后端。运行 music_player.exe -configure 设置 QQMusic.exe 完整路径，或安装 mpv 后重试")

type playback struct {
	exe    string
	stream *streamplayer.Player
}

func openPlayback(ctx context.Context, o options, connected bool) (*playback, error) {
	if o.backend == "desktop" && runtime.GOOS != "windows" {
		return nil, errors.New("desktop 播放方式仅支持 Windows，请使用 mpv")
	}
	if runtime.GOOS == "windows" && o.backend != "mpv" {
		// Explicit desktop selection always wins. With a QR account prefer
		// mpv when available so playback uses the same account as the library.
		if o.exe != "" {
			path, err := executablePath(o.exe)
			if err != nil {
				return nil, fmt.Errorf("%w；可用 music_player.exe -configure 更新本机路径", err)
			}
			return &playback{exe: path}, nil
		}
		_, mpvErr := streamplayer.Executable()
		if o.backend == "desktop" || !connected || mpvErr != nil {
			path := desktop.Locate(ctx)
			if path == "" && (o.backend == "desktop" || mpvErr != nil) {
				return nil, errNoDesktop
			}
			if path != "" {
				return &playback{exe: path}, nil
			}
		}
	}
	return &playback{stream: streamplayer.New()}, nil
}

func (p *playback) play(ctx context.Context, t qqmusic.Track) error {
	if p.stream != nil {
		if _, err := streamplayer.Executable(); err != nil {
			return err
		}
		stream, err := account.Stream(ctx, t)
		if err != nil {
			return err
		}
		return p.stream.Play(ctx, stream, t)
	}
	id, err := qqmusic.ResolveID(ctx, t)
	if err != nil {
		return err
	}
	return desktop.Play(ctx, p.exe, id, t.Title, t.Artist)
}
func (p *playback) close() {
	if p.stream != nil {
		p.stream.Close()
	}
}
func (p *playback) status(ctx context.Context) (desktop.State, error) {
	if p.stream != nil {
		return p.stream.Status(ctx)
	}
	return desktop.Status(ctx)
}
func (p *playback) toggle(ctx context.Context) error {
	if p.stream != nil {
		return p.stream.Toggle(ctx)
	}
	return desktop.Toggle(ctx)
}
