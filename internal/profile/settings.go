package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Settings belongs to a computer user, independently of their QQ account.
type Settings struct {
	DesktopExecutable string `json:"qqmusic_exe,omitempty"`
}

func ReadSettings(root string) (Settings, error) {
	var c Settings
	data, err := os.ReadFile(filepath.Join(root, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(data, &c); err != nil {
		return Settings{}, fmt.Errorf("用户配置文件格式错误，请运行 -configure 重新配置: %w", err)
	}
	return c, nil
}
func SaveSettings(root string, c Settings) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return replace(filepath.Join(root, "config.json"), append(b, '\n'))
}
