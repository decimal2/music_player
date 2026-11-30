package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"music_player/internal/account"
	"music_player/internal/profile"
	"music_player/internal/qqmusic"
	"music_player/internal/tui"
)

type session struct {
	store    profile.Store
	key, uid string
	fetch    func(context.Context, string, int64, qqmusic.Preview) (qqmusic.Playlist, error)
}

func openSession(root, key, uid string) session {
	if uid == "" {
		return session{store: profile.Open(root, key), key: key, fetch: qqmusic.FetchPages}
	}
	return session{store: profile.Open(root, "qq-account:"+uid), uid: uid, fetch: func(ctx context.Context, _ string, id int64, preview qqmusic.Preview) (qqmusic.Playlist, error) {
		return account.FetchPages(ctx, id, preview)
	}}
}

func synced(s profile.Snapshot) string {
	return "上次同步 " + s.Synced.Local().Format("2006-01-02 15:04:05")
}

func (s session) refresh(ctx context.Context, id int64, preview qqmusic.Preview) (profile.Snapshot, error) {
	ctx, cancel := context.WithTimeout(account.ForUser(ctx, s.uid), 2*time.Minute)
	defer cancel()
	list, err := s.fetch(ctx, s.key, id, preview)
	if err != nil {
		return profile.Snapshot{}, err
	}
	if list.ID != id {
		return profile.Snapshot{}, errors.New("返回的歌单与请求不一致")
	}
	if err := ctx.Err(); err != nil {
		return profile.Snapshot{}, err
	}
	return s.store.Save(list)
}

func (s session) cachedOrFresh(ctx context.Context, id int64, preview qqmusic.Preview) (profile.Snapshot, string, error) {
	snap, err := s.refresh(ctx, id, preview)
	if err == nil {
		return snap, "", nil
	}
	if errors.Is(err, qqmusic.ErrAuthorization) {
		return profile.Snapshot{}, "", err
	}
	if ctx.Err() != nil {
		return profile.Snapshot{}, "", ctx.Err()
	}
	cached, loadErr := s.store.Load(id)
	if loadErr != nil {
		return profile.Snapshot{}, "", err
	}
	return cached, fmt.Sprintf("同步失败，显示缓存（%s）：%s", synced(cached), safeText(err.Error())), nil
}
func (s session) load(ctx context.Context, raw string, preview qqmusic.Preview) (qqmusic.Playlist, error) {
	id, err := qqmusic.ResolvePlaylistInput(ctx, strings.TrimSpace(raw))
	if err != nil {
		return qqmusic.Playlist{}, err
	}
	if preview != nil {
		if cached, err := s.store.Load(id); err == nil {
			preview(cached.List, len(cached.List.Tracks))
		}
	}
	snap, err := s.refresh(ctx, id, preview)
	return snap.List, err
}

func (s session) syncPlaylist(ctx context.Context, preview qqmusic.Preview) (tui.SyncResult, error) {
	var out tui.SyncResult
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	id := s.store.Last()
	if id <= 0 {
		return out, nil
	}
	snap, notice, err := s.cachedOrFresh(ctx, id, preview)
	if err != nil {
		// A refresh timeout can still show the complete snapshot saved on disk.
		if errors.Is(err, context.DeadlineExceeded) {
			if cached, loadErr := s.store.Load(id); loadErr == nil {
				return tui.SyncResult{Playlist: cached.List, Notice: "同步超时，显示缓存 · " + synced(cached)}, nil
			}
		}
		return out, err
	}
	if notice == "" {
		notice = synced(snap)
	}
	return tui.SyncResult{Playlist: snap.List, Notice: notice}, nil
}

func (s session) syncLibrary(ctx context.Context) ([]tui.Choice, error) {
	var remote []account.Choice
	var err error
	if s.uid != "" {
		ctx, cancel := context.WithTimeout(account.ForUser(ctx, s.uid), 8*time.Second)
		defer cancel()
		remote, err = account.Lists(ctx)
	}
	return choices(remote, s.store.Choices()), err
}
