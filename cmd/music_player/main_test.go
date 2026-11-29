package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"music_player/internal/profile"
	"music_player/internal/qqmusic"
)

func TestPlaylistRefreshAndOfflineRestore(t *testing.T) {
	root := t.TempDir()
	store := profile.Open(root, "account-one")
	want := qqmusic.Playlist{ID: 42, Name: "流行", Tracks: []qqmusic.Track{{MID: "mid1", Title: "歌一"}}}
	var fetchErr error
	s := session{store: store, fetch: func(context.Context, string, int64) (qqmusic.Playlist, error) { return want, fetchErr }}
	ctx := context.Background()
	if snap, notice, err := s.start(ctx, 42); err != nil || notice != "" || snap.List.Name != "流行" || store.Last() != 42 {
		t.Fatalf("%+v %q %v", snap, notice, err)
	}
	fetchErr = errors.New("network offline")
	if snap, notice, err := s.start(ctx, 42); err != nil || !strings.Contains(notice, "缓存") || len(snap.List.Tracks) != 1 {
		t.Fatalf("%+v %q %v", snap, notice, err)
	}
	if _, err := s.load(ctx, "43"); err == nil || store.Last() != 42 {
		t.Fatal("failed refresh changed selection")
	}
	if _, err := profile.Open(root, "account-two").Load(42); err == nil {
		t.Fatal("cache crossed accounts")
	}
	fetchErr = qqmusic.ErrAuthorization
	if _, _, err := s.start(ctx, 42); !errors.Is(err, qqmusic.ErrAuthorization) {
		t.Fatal("expired key hidden by cache")
	}
	fetchErr = nil
	want.Tracks = nil
	if _, err := s.load(ctx, "42"); err != nil {
		t.Fatal(err)
	}
	snap, err := store.Load(42)
	if err != nil || len(snap.List.Tracks) != 0 {
		t.Fatal("remote empty playlist should clear old tracks")
	}
}

type roundTripper func(*http.Request) (*http.Response, error)

func (fn roundTripper) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

// Exercise the CLI just as PowerShell would: search without a playlist, then
// confirm the normal startup still targets the previously selected playlist.
func TestSearchNeverChangesSavedPlaylist(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("AppData", dir)
	t.Setenv("QQMUSIC_API_KEY", "test-key")
	root, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	store := profile.Open(filepath.Join(root, "music_player"), "test-key")
	if _, err := store.Save(qqmusic.Playlist{ID: 42, Name: "original"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Select(42); err != nil {
		t.Fatal(err)
	}
	prev := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = prev })
	calls := 0
	http.DefaultTransport = roundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/soso/fcgi-bin/client_search_cp" || r.URL.Query().Get("w") != "晴天" {
			t.Fatalf("unexpected request %v", r.URL)
		}
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"code":0,"data":{"song":{"list":[{"songid":97773,"songmid":"abc","songname":"晴天","type":0,"singer":[{"name":"周杰伦"}]}]}}}`))}, nil
	})
	if err := run(context.Background(), []string{"-search", "晴天", "-list"}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || store.Last() != 42 || len(store.Choices()) != 1 {
		t.Fatal("search must query catalog and preserve last playlist")
	}
}
