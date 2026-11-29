package tui

import (
	"fmt"
	"strings"
	"unicode"
)

// Render untrusted song metadata as a single line. Prevent terminal control
// bytes and bidi overrides from changing playlist layout or command hints.
func fit(s string, limit int) string {
	var b strings.Builder
	used := 0
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			r = ' '
		}
		w := cellWidth(r)
		if used+w > limit {
			break
		}
		b.WriteRune(r)
		used += w
	}
	return b.String()
}

func cellWidth(r rune) int {
	if unicode.In(r, unicode.Mn, unicode.Me) {
		return 0
	} else if r >= 0x1100 && (r <= 0x115f || r >= 0x2e80 && r <= 0xa4cf || r >= 0xac00 && r <= 0xd7a3 || r >= 0xf900 && r <= 0xfaff || r >= 0xfe10 && r <= 0xfe6f || r >= 0xff01 && r <= 0xff60 || r >= 0x1f000) {
		return 2
	}
	return 1
}

// Keep the insertion point and the changing tail of a long title/link visible.
func inputLine(text []rune, width int) string {
	limit := max(0, width-3)
	used := 0
	for i := len(text) - 1; i >= 0; i-- {
		w := cellWidth(text[i])
		if used+w > limit {
			tail := i + 1
			// Drop one extra cell for the ellipsis if the suffix fills the line.
			for tail < len(text) && used >= limit {
				used -= cellWidth(text[tail])
				tail++
			}
			return "> …" + string(text[tail:])
		}
		used += w
	}
	return "> " + string(text)
}

func (m *model) view(width, height int) string {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[J")
	rows := 0
	line := func(s string) {
		if rows >= height-1 {
			return
		}
		b.WriteString(fit(s, width-1))
		b.WriteString("\r\n")
		rows++
	}
	if m.focus == inputSearch {
		line("搜索 QQ 音乐")
		line("输入歌名或歌手，回车搜索，Esc 返回")
		line(inputLine(m.text, width))
		return b.String()
	}
	if m.focus == inputLink {
		line("添加歌单")
		line("粘贴 QQ 音乐歌单链接或数字 ID，回车打开，Esc 返回")
		line(inputLine(m.text, width))
		return b.String()
	}
	n, selected := len(m.list.Tracks), m.cursor
	if m.focus == library {
		n, selected = len(m.saved)+1, m.choice
		line("歌单")
		line("↑↓ 选择   回车打开   S 搜歌   Esc 返回   Q 退出")
	} else {
		line(fmt.Sprintf("%s  ·  %d 首", m.list.Name, n))
		if m.origin != nil {
			line("↑↓ 选歌   回车播放   S 搜歌   Esc 返回   Q 退出")
		} else {
			line("↑↓ 选歌  回车播放  S 搜歌  空格暂停  N/P 切歌  R 刷新  L 歌单  Q 退出")
		}
	}
	slots := max(1, height-8)
	start := min(max(0, selected-slots/2), max(0, n-slots))
	for i := start; i < min(n, start+slots); i++ {
		var s string
		if m.focus == library {
			if i == len(m.saved) {
				s = "+ 打开新的歌单"
			} else {
				s = m.saved[i].Name
			}
		} else {
			t := m.list.Tracks[i]
			s = fmt.Sprintf("%3d  %s · %s", i+1, t.Title, t.Artist)
		}
		if i == selected {
			s = "> " + s
		} else {
			s = "  " + s
		}
		line(s)
	}
	if n == 0 {
		if m.origin != nil {
			line("未找到匹配的歌曲")
		} else {
			line("歌单为空")
		}
	}
	if m.last.Title != "" && m.pollError == "" {
		name := map[string]string{"Playing": "播放中", "Paused": "已暂停", "Stopped": "已停止"}[m.last.Status]
		if name == "" {
			name = m.last.Status
		}
		line(name + " [mpv]  " + m.last.Title + " · " + m.last.Artist)
		if p := progress(m.last.Position, m.last.Duration, width); p != "" {
			line(p)
		}
	}
	if m.notice != "" {
		line(m.notice)
	}
	if m.pollError != "" {
		line("播放状态未知 · " + m.pollError)
	}
	return b.String()
}
