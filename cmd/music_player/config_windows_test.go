//go:build windows

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"music_player/internal/profile"
)

func TestConfigureCommandPersistsNonstandardWindowsLocation(t *testing.T) {
	root := t.TempDir()
	t.Setenv("APPDATA", root)
	exe := filepath.Join(root, "音乐软件", "custom install", "QQMusic.exe")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("test fixture path"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := run(context.Background(), []string{"-configure", "-qqmusic", exe}); err != nil {
		t.Fatal(err)
	}
	cfg, err := profile.ReadSettings(filepath.Join(root, "music_player"))
	if err != nil || cfg.DesktopExecutable != exe {
		t.Fatalf("settings: %#v, %v", cfg, err)
	}
	if err = run(context.Background(), []string{"-configure", "-qqmusic", "auto"}); err != nil {
		t.Fatal(err)
	}
	cfg, err = profile.ReadSettings(filepath.Join(root, "music_player"))
	if err != nil || cfg.DesktopExecutable != "" {
		t.Fatalf("reset: %#v, %v", cfg, err)
	}
}
