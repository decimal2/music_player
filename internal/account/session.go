package account

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

type credential struct {
	MusicID int64  `json:"musicid"`
	Key     string `json:"musickey"`
}

func accountDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "music_player", "account"), nil
}

func identity(raw json.RawMessage) (string, error) {
	var c credential
	if json.Unmarshal(raw, &c) != nil || c.MusicID <= 0 || c.Key == "" {
		return "", errors.New("扫码凭据无效，请用 -login 重新登录")
	}
	return strconv.FormatInt(c.MusicID, 10), nil
}

func load() (json.RawMessage, error) {
	dir, err := accountDir()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, "session"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取扫码会话: %w", err)
	}
	return unprotect(b)
}

func save(raw json.RawMessage) error {
	if _, err := identity(raw); err != nil {
		return err
	}
	dir, err := accountDir()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	b, err := protect(raw)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*")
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
	return os.Rename(f.Name(), filepath.Join(dir, "session"))
}

// Logout forgets only this operating system user's QR session.
func Logout() error {
	dir, err := accountDir()
	if err != nil {
		return err
	}
	err = os.Remove(filepath.Join(dir, "session"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
