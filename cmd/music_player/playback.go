package main

import (
	"context"
	"fmt"
	"time"

	"music_player/internal/account"
	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

type playback struct {
	*streamplayer.Player
}

func (p *playback) play(ctx context.Context, t qqmusic.Track, opening func()) error {
	urlCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	stream, err := account.Stream(urlCtx, t)
	cancel()
	if err != nil {
		return fmt.Errorf("获取播放地址失败：%w", err)
	}
	if opening != nil {
		opening()
	}
	openCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if err := p.Play(openCtx, stream, t); err != nil {
		return fmt.Errorf("mpv 开始播放失败：%w", err)
	}
	return nil
}
