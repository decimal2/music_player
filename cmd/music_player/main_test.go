package main

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"music_player/internal/profile"
	"music_player/internal/qqmusic"
)

func TestPlaylistRefreshAndOfflineRestore(t *testing.T) {
	root := t.TempDir()
	store := profile.Open(root, "account-one")
	want := qqmusic.Playlist{ID: 42, Name: "流行", Tracks: []qqmusic.Track{{MID: "mid1", Title: "歌一"}}}
	var fetchErr error
	s := session{store: store, fetch: func(context.Context, string, int64, qqmusic.Preview) (qqmusic.Playlist, error) { return want, fetchErr }}
	ctx := context.Background()
	if err := store.Select(42); err != nil {
		t.Fatal(err)
	}
	if result, err := s.syncPlaylist(ctx, nil); err != nil || result.Playlist.Name != "流行" || store.Last() != 42 {
		t.Fatalf("%+v %v", result, err)
	}
	fetchErr = errors.New("network offline")
	if result, err := s.syncPlaylist(ctx, nil); err != nil || !strings.Contains(result.Notice, "缓存") || len(result.Playlist.Tracks) != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	if _, err := s.load(ctx, "43", nil); err == nil || store.Last() != 42 {
		t.Fatal("failed refresh changed selection")
	}
	if _, err := profile.Open(root, "account-two").Load(42); err == nil {
		t.Fatal("cache crossed accounts")
	}
	fetchErr = qqmusic.ErrAuthorization
	if _, err := s.syncPlaylist(ctx, nil); !errors.Is(err, qqmusic.ErrAuthorization) {
		t.Fatal("expired key hidden by cache")
	}
	fetchErr = nil
	want.Tracks = nil
	if _, err := s.load(ctx, "42", nil); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(42)
	if err != nil || len(snap.List.Tracks) != 0 {
		t.Fatal("remote empty playlist should clear old tracks")
	}
}

func TestRemovedActionFlagsAreRejected(t *testing.T) {
	for _, name := range []string{"login", "login-method", "list", "playlist", "search", "play", "logout"} {
		t.Run(name, func(t *testing.T) {
			if err := run(context.Background(), []string{"-" + name}); err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
				t.Fatalf("expected removed flag -%s to be rejected during parsing, got %v", name, err)
			}
		})
	}
}

func TestPrefetchedAddressBoundToTrackAndSession(t *testing.T) {
	p := newPlayback()
	key := [32]byte{1}
	for _, tc := range []struct {
		mid    string
		key    [32]byte
		expiry time.Duration
		hit    bool
	}{
		{"幽霊東京", key, time.Minute, true}, {"FOCUS", key, time.Minute, false}, {"幽霊東京", [32]byte{2}, time.Minute, false}, {"幽霊東京", key, -time.Minute, false},
	} {
		p.next = nextStream{mid: "幽霊東京", session: key, url: "test-url", expires: time.Now().Add(tc.expiry)}
		if got := p.takeNext(tc.key, tc.mid); (got != "") != tc.hit {
			t.Fatalf("%+v hit=%t", tc, got != "")
		}
	}
}

func TestConcurrentPrefetchAndPlayShareLookup(t *testing.T) {
	p := newPlayback()
	var calls atomic.Int32
	entered, release := make(chan struct{}), make(chan struct{})
	p.resolve = func(ctx context.Context, tr qqmusic.Track) (string, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
			return "test-url", nil
		}
	}
	key := [32]byte{1}
	track := qqmusic.Track{MID: "a"}
	result := make(chan string, 1)
	go func() { u, _ := p.stream(context.Background(), key, track); result <- u }()
	<-entered
	// A second caller waits for the first lookup and can leave immediately.
	wait, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := p.stream(wait, key, track); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	close(release)
	if <-result != "test-url" || calls.Load() != 1 {
		t.Fatalf("lookups=%d", calls.Load())
	}
}

func TestIncompletePreviewNeverReplacesCachedPlaylist(t *testing.T) {
	store := profile.Open(t.TempDir(), "test")
	cached := qqmusic.Playlist{ID: 42, Name: "complete"}
	if _, err := store.Save(cached); err != nil {
		t.Fatal(err)
	}
	s := session{store: store, fetch: func(ctx context.Context, key string, id int64, preview qqmusic.Preview) (qqmusic.Playlist, error) {
		preview(qqmusic.Playlist{ID: id, Name: "preview", Tracks: []qqmusic.Track{{MID: "one"}}}, 2)
		return qqmusic.Playlist{}, errors.New("second page unavailable")
	}}
	var seen bool
	_, err := s.load(context.Background(), "42", func(p qqmusic.Playlist, n int) { seen = n == 2 && len(p.Tracks) == 1 })
	snap, readErr := store.Load(42)
	if err == nil || !seen || readErr != nil || snap.List.Name != "complete" || store.Last() != 0 {
		t.Fatalf("err=%v preview=%v cache=%+v", err, seen, snap)
	}
}
