// Package desktop sends catalog tracks to the QQ Music Windows client and
// observes that client's Windows system media session.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type State struct {
	Title, Artist, Status string
	// EndedMID is set only when the owned player reports natural EOF for this track.
	EndedMID           string
	Position, Duration time.Duration
}

func trackArgs(id int64) ([]string, error) {
	if id <= 0 {
		return nil, errors.New("QQ 音乐点播需要正整数歌曲 ID")
	}
	// The QQMusic launcher accepts one argument containing this literal payload.
	return []string{"/playbysongid", fmt.Sprintf("cmd_count==1&&id_0==%d&&songtype_0==0", id)}, nil
}

// Matches reports whether the visible title and artist describe a track.
// SMTC does not expose a numeric song ID. Preserve version names in titles.
func (s State) Matches(title, artist string) bool {
	title = strings.TrimSpace(title)
	if title == "" || !strings.EqualFold(strings.TrimSpace(s.Title), title) {
		return false
	}
	return strings.TrimSpace(artist) == "" || strings.EqualFold(artistKey(s.Artist), artistKey(artist))
}

func artistKey(value string) string {
	value = strings.NewReplacer("、", "/", "；", "/", ";", "/").Replace(value)
	parts := strings.Split(value, "/")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	return strings.Join(parts, "/")
}

// Play dispatches once. A nil result means a matching Playing session was
// observed; the platform has no exact-ID or audio-device acknowledgement.
func Play(ctx context.Context, exe string, id int64, title, artist string) error {
	args, err := trackArgs(id)
	if err != nil {
		return err
	}
	if strings.TrimSpace(title) == "" {
		return errors.New("缺少用于核对播放状态的曲名")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if exe == "" {
		exe = Locate(ctx)
		if exe == "" {
			return errors.New("未找到 QQ 音乐桌面客户端。可打开客户端、用 -qqmusic 指定路径，或安装 mpv")
		}
	}
	if err := launch(exe, args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return waitForTrack(ctx, title, artist, 400*time.Millisecond, Status)
}

func waitForTrack(ctx context.Context, title, artist string, interval time.Duration, status func(context.Context) (State, error)) error {
	last := "客户端尚未报告状态"
	for {
		st, err := status(ctx)
		if err == nil {
			if st.Status == "Playing" && st.Matches(title, artist) {
				return nil
			}
			last = fmt.Sprintf("%s %q %q", st.Status, st.Title, st.Artist)
		} else if ctx.Err() == nil {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("已发送点播，尚未确认播放《%s》。最近状态 %s (%w)", title, last, ctx.Err())
		case <-time.After(interval):
		}
	}
}
