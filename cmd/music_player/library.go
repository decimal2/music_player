package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"music_player/internal/profile"
	"music_player/internal/qqmusic"
)

type session struct {
	store profile.Store
	key   string
	fetch func(context.Context, string, int64) (qqmusic.Playlist, error)
}

func synced(s profile.Snapshot) string {
	return "上次同步 " + s.Synced.Local().Format("2006-01-02 15:04:05")
}

func (s session) refresh(ctx context.Context, id int64) (profile.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	list, err := s.fetch(ctx, s.key, id)
	if err != nil {
		return profile.Snapshot{}, err
	}
	if list.ID != id {
		return profile.Snapshot{}, errors.New("返回的歌单与请求不一致")
	}
	snap, err := s.store.Save(list)
	if err == nil {
		err = s.store.Select(id)
	}
	return snap, err
}

func (s session) start(ctx context.Context, id int64) (profile.Snapshot, string, error) {
	snap, err := s.refresh(ctx, id)
	if err == nil {
		return snap, "", nil
	}
	if errors.Is(err, qqmusic.ErrAuthorization) {
		return profile.Snapshot{}, "", fmt.Errorf("%w；请用 -login 重新连接", err)
	}
	if ctx.Err() != nil {
		return profile.Snapshot{}, "", ctx.Err()
	}
	cached, loadErr := s.store.Load(id)
	if loadErr != nil {
		return profile.Snapshot{}, "", err
	}
	if selectErr := s.store.Select(id); selectErr != nil {
		return profile.Snapshot{}, "", selectErr
	}
	return cached, fmt.Sprintf("同步失败，显示缓存（%s）：%s", synced(cached), safeText(err.Error())), nil
}
func (s session) load(ctx context.Context, raw string) (qqmusic.Playlist, error) {
	id, err := qqmusic.ResolvePlaylistInput(ctx, strings.TrimSpace(raw))
	if err != nil {
		return qqmusic.Playlist{}, err
	}
	snap, err := s.refresh(ctx, id)
	if errors.Is(err, qqmusic.ErrAuthorization) {
		return qqmusic.Playlist{}, fmt.Errorf("%w；请用 -login 重新连接", err)
	}
	return snap.List, err
}
