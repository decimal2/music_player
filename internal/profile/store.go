// Package profile stores complete QQ playlist snapshots in the current user's app directory.
package profile

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"music_player/internal/qqmusic"
)

type Snapshot struct {
	List   qqmusic.Playlist
	Synced time.Time
}

type Choice struct {
	ID   int64
	Name string
}

type Store struct{ dir string }

// Separate caches for different credentials even if both accounts use the same PC.
func Open(root, key string) Store {
	digest := sha256.Sum256([]byte(key))
	return Store{filepath.Join(root, "profiles", hex.EncodeToString(digest[:16]))}
}

func (s Store) Load(id int64) (Snapshot, error) {
	var snap Snapshot
	b, err := os.ReadFile(s.path(id))
	if err != nil {
		return snap, err
	}
	if err := json.Unmarshal(b, &snap); err != nil {
		return Snapshot{}, err
	}
	if id <= 0 || snap.List.ID != id || snap.Synced.IsZero() {
		return Snapshot{}, fmt.Errorf("无效的歌单缓存")
	}
	return snap, nil
}

func (s Store) path(id int64) string {
	return filepath.Join(s.dir, strconv.FormatInt(id, 10)+".json")
}

func (s Store) Save(list qqmusic.Playlist) (Snapshot, error) {
	if list.ID <= 0 {
		return Snapshot{}, fmt.Errorf("无效的歌单 ID")
	}
	snap := Snapshot{List: list, Synced: time.Now().UTC()}
	b, err := json.Marshal(snap)
	if err != nil {
		return Snapshot{}, err
	}
	if err = replace(s.path(list.ID), b); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

func (s Store) Select(id int64) error {
	return replace(filepath.Join(s.dir, "last"), []byte(strconv.FormatInt(id, 10)))
}
func (s Store) Last() int64 {
	b, err := os.ReadFile(filepath.Join(s.dir, "last"))
	if err != nil {
		return 0
	}
	id, _ := strconv.ParseInt(string(b), 10, 64)
	return id
}
func (s Store) Choices() []Choice {
	entries, _ := os.ReadDir(s.dir)
	var choices []Choice
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		id, err := strconv.ParseInt(e.Name()[:len(e.Name())-5], 10, 64)
		if err != nil {
			continue
		}
		if snap, err := s.Load(id); err == nil {
			choices = append(choices, Choice{id, snap.List.Name})
		}
	}
	sort.Slice(choices, func(i, j int) bool { return choices[i].Name < choices[j].Name })
	return choices
}

func replace(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".updating-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}
