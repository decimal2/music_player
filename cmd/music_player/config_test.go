package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"music_player/internal/account"
	"music_player/internal/profile"
)

func TestConfigureScopedToUserAndValidatesBeforeSaving(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(t.TempDir(), "My QQ Music", "QQMusic.exe")
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := configure(root, "", strings.NewReader("\""+file+"\"\r\n"), &out); err != nil {
		t.Fatal(err)
	}
	get := func() string {
		cfg, err := profile.ReadSettings(root)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.DesktopExecutable
	}
	if got := get(); got != file {
		t.Fatal(got)
	}
	for _, bad := range []string{"relative/QQMusic.exe", filepath.Join(t.TempDir(), "QQMusic.exe"), filepath.Dir(file)} {
		if err := configure(root, bad, nil, &out); err == nil {
			t.Errorf("accepted %s", bad)
		}
		if get() != file {
			t.Fatal("invalid config replaced original")
		}
	}
	if err := configure(root, "auto", nil, &out); err != nil || get() != "" {
		t.Fatal("reset failed", err)
	}
}
func TestAccountLibraryIncludesPreviouslyOpened(t *testing.T) {
	list := choices([]account.Choice{{ID: 2, Name: "自建"}, {ID: 1, Name: "收藏"}}, []profile.Choice{{ID: 2, Name: "旧名"}, {ID: 3, Name: "朋友的歌单"}})
	if len(list) != 3 || list[0].Name != "自建" || list[1].ID != 1 || list[2].ID != 3 {
		t.Fatal(list)
	}
}
