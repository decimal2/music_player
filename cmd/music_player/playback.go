package main

import (
	"context"

	"music_player/internal/account"
	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

type playback struct {
	*streamplayer.Player
}

func (p *playback) play(ctx context.Context, t qqmusic.Track) error {
	stream, err := account.Stream(ctx, t)
	if err != nil {
		return err
	}
	return p.Play(ctx, stream, t)
}
