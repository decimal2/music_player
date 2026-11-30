package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"music_player/internal/qqmusic"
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

func (m *model) footer(width int) []string {
	var lines []string
	if m.last.Title != "" {
		name := map[string]string{"Playing": "播放中", "Paused": "已暂停", "Stopped": "已停止", "Opening": "打开中"}[m.last.Status]
		if name == "" {
			name = m.last.Status
		}
		lines = append(lines, name+" [mpv]  "+m.last.Title+" · "+m.last.Artist)
		if p := progress(m.last.Position, m.last.Duration, width); p != "" {
			lines = append(lines, p)
		}
	} else if m.dialog != login {
		lines = append(lines, "[mpv] 尚未播放")
	}
	queue, label := m.transport(), "队列"
	if m.active == nil {
		label = "待播队列"
	}
	if queue != nil {
		lines = append(lines, fmt.Sprintf("%s %d/%d · %s · V 查看", label, queue.index+1, len(queue.list.Tracks), queue.list.Name))
	}
	if m.pollError != "" {
		lines = append(lines, "读取播放状态失败 · "+m.pollError)
	}
	if m.pending != nil {
		lines = append(lines, fmt.Sprintf("%s · %s（%d 秒） · X 取消", m.stage, m.pending.track().Title, int(time.Since(m.stageAt).Seconds())))
	} else if m.notice != "" && m.dialog != login {
		lines = append(lines, m.notice)
	}
	return lines
}
func (m *model) view(width, height int) string {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[J")
	if width < 2 || height < 2 {
		return b.String()
	}
	footer := m.footer(width)
	rows, limit := 0, height-1
	// Keep the transport visible across pages, including search and link entry.
	// On a short terminal reserve at least one line for the selected page.
	if len(footer) >= limit {
		footer = footer[:limit-1]
	}
	limit -= len(footer)
	line := func(s string) {
		if rows >= limit {
			return
		}
		b.WriteString(fit(s, width-1))
		b.WriteString("\r\n")
		rows++
	}
	switch m.dialog {
	case inputSearch, inputLink:
		if m.dialog == inputSearch {
			line("搜索 QQ 音乐 · " + categoryName(m.inputCategory))
			line("Tab 切换 单曲 / 歌单 / 专辑 / 用户")
		} else {
			line("打开歌单 · 输入分享链接或数字 ID")
		}
		line(inputLine(m.text, width))
		line("回车确认 · Esc 返回")
	case help:
		line("快捷键 · Esc 返回")
		for _, s := range []string{
			"↑ ↓ / K J  移动光标    回车 播放或打开",
			"← →  选歌名或署名艺人    回车 检索    Esc 取消横选",
			"S 或 /  搜索 · Tab 切换类别", "M  加载更多搜索结果",
			"V  查看播放队列",
			"L  歌单目录", "R  刷新或重试",
			"空格  暂停或继续", "N / P  队列下一首 / 上一首",
			"X  取消点播", "U  扫码登录或切换账号",
			">  当前选择     ▶  当前播放曲目",
			"Q / Ctrl+C 退出并停止播放",
		} {
			line(s)
		}
	case queueView:
		q := m.transport()
		if q == nil {
			line("播放队列 · Esc 返回")
			line("队列为空，选中一首歌后按回车播放")
			break
		}
		line(fmt.Sprintf("播放队列 · %s · %d 首", q.list.Name, len(q.list.Tracks)))
		cursor := min(m.queueCursor, len(q.list.Tracks)-1)
		if m.queueField > 0 && cursor >= 0 {
			line(trackFieldHint(q.list.Tracks[cursor], m.queueField))
		} else {
			line("↑↓ 选歌 · ←→ 选歌名/艺人 · 回车播放 · Esc 返回")
		}
		slots := max(0, limit-rows)
		start := min(max(0, cursor-slots/2), max(0, len(q.list.Tracks)-slots))
		playing := -1
		if m.active != nil && (m.last.Status == "Playing" || m.last.Status == "Paused") {
			playing = findTrack(m.active.list.Tracks, m.active.index, q.list.Tracks)
		}
		for i := start; i < min(len(q.list.Tracks), start+slots); i++ {
			line(trackRow(q.list.Tracks[i], i, i == cursor, i == playing, m.queueField))
		}
	case login:
		parts := strings.Split(strings.TrimSuffix(m.loginText, "\n"), "\n")
		line("扫码登录 · R 刷新 · Esc 返回 · Q 退出")
		line(parts[0])
		if len(parts) > 1 {
			qr := parts[1:]
			size := utf8.RuneCountInString(qr[0])
			isQR := size > 0
			for _, row := range qr {
				if utf8.RuneCountInString(row) != size || strings.Trim(row, " █▀▄") != "" {
					isQR = false
					break
				}
			}
			if !isQR {
				for _, row := range qr {
					line(row)
				}
			} else if size > width-1 || rows+len(qr) > limit {
				line(fmt.Sprintf("请扩大终端到至少 %d 列 × %d 行以显示完整二维码", size+1, len(footer)+len(qr)+3))
			} else {
				for _, row := range qr {
					b.WriteString("\x1b[30;107m" + row + "\x1b[0m\r\n")
					rows++
				}
			}
		}
	default:
		n, selected := m.contentLen(), m.cursor
		if m.focus == library {
			n, selected = len(m.saved)+1, m.choice
			line("歌单目录")
		} else if m.origin != nil && m.kind != qqmusic.CatalogSongs {
			line(fmt.Sprintf("%s · 已加载 %d 项", m.list.Name, n))
		} else if m.origin != nil {
			line(fmt.Sprintf("%s · 已加载 %d 首", m.list.Name, n))
		} else {
			line(fmt.Sprintf("%s · %d 首", m.list.Name, n))
		}
		switch {
		case m.focus == songs && m.field > 0 && (m.kind == "" || m.kind == qqmusic.CatalogSongs) && selected >= 0 && selected < len(m.list.Tracks):
			line(trackFieldHint(m.list.Tracks[selected], m.field))
		case width < 65 && m.focus == songs && (m.kind == "" || m.kind == qqmusic.CatalogSongs):
			line("←→ 选歌名/艺人 · 回车播放 · ? 帮助")
		case width < 40:
			line("回车选择 · ? 帮助 · Q 退出")
		case width < 65:
			line("↑↓ 回车 · S 搜歌 · ? 帮助 · Q 退出")
		case m.focus == library:
			line("↑↓ 选择 · 回车打开 · S 搜歌 · U 登录 · ? 帮助 · Q 退出")
		case m.origin != nil && m.kind != qqmusic.CatalogSongs:
			line("↑↓ 选择 · 回车打开 · M 更多 · Esc 返回 · ? 帮助 · Q 退出")
		case m.origin != nil && m.more:
			line("↑↓ 选歌 · ←→ 选歌名/艺人 · 回车播放 · M 更多 · Esc 返回 · ? 帮助 · Q 退出")
		case m.origin != nil:
			line("↑↓ 选歌 · ←→ 选歌名/艺人 · 回车播放 · S 搜歌 · Esc 返回 · ? 帮助 · Q 退出")
		case width >= 83:
			line("↑↓ 选歌 · ←→ 选歌名/艺人 · 回车播放 · S 搜歌 · 空格暂停 · N/P 切歌 · ? 帮助")
		default:
			line("←→ 选歌名/艺人 · 回车播放 · S 搜歌 · L 歌单 · ? 帮助 · Q 退出")
		}
		if m.loginRequired {
			line("按 U 扫码登录")
		}
		if m.loadingLists && m.focus == library {
			line("正在读取账号歌单…")
		}
		if m.syncing {
			line("正在同步 QQ 音乐歌单…")
		}
		if m.browseNote != "" {
			line(m.browseNote)
		}
		slots := limit - rows
		start := min(max(0, selected-slots/2), max(0, n-slots))
		playing := -1
		if m.focus == songs && m.active != nil && (m.last.Status == "Playing" || m.last.Status == "Paused") && (m.last.MID == "" || m.active.track().MID == m.last.MID) {
			playing = findTrack(m.active.list.Tracks, m.active.index, m.list.Tracks)
		}
		for i := start; i < min(n, start+slots); i++ {
			prefix := "  "
			if i == selected {
				prefix = "> "
			}
			if m.focus == library {
				if i == len(m.saved) {
					line(prefix + "+ 打开新的歌单")
				} else {
					line(prefix + m.saved[i].Name)
				}
			} else if m.kind != "" && m.kind != qqmusic.CatalogSongs {
				e := m.entries[i]
				title := e.Name
				if e.Detail != "" {
					title += " · " + e.Detail
				}
				line(fmt.Sprintf("%s%3d  %s", prefix, i+1, title))
			} else {
				line(trackRow(m.list.Tracks[i], i, i == selected, i == playing, m.field))
			}
		}
		if n == 0 && m.browseNote == "" {
			if m.origin != nil && m.kind != qqmusic.CatalogSongs {
				line("没有匹配的" + categoryName(m.kind))
			} else if m.origin != nil {
				if m.more {
					line("本页没有可播放的歌曲 · M 继续")
				} else {
					line("未找到匹配的歌曲")
				}
			} else {
				line("歌单为空")
			}
		}
	}
	if len(footer) > 0 {
		fmt.Fprintf(&b, "\x1b[%d;1H", limit+1)
		limit = height - 1
		for _, s := range footer {
			line(s)
		}
	}
	return b.String()
}

func trackFieldHint(t qqmusic.Track, field int) string {
	if field == 1 {
		return "搜歌名 · " + t.Title + " · 回车搜索 · ←→ 切换 · Esc 取消"
	}
	artists := t.Performers()
	if i := field - 2; i >= 0 && i < len(artists) {
		action := "回车查看作品"
		if artists[i].MID == "" {
			action = "回车按艺人名搜索"
		}
		return "艺人 · " + artists[i].Name + " · " + action + " · ←→ 切换 · Esc 取消"
	}
	return "←→ 选歌名/艺人 · Esc 取消"
}

func trackRow(t qqmusic.Track, i int, selected, playing bool, field int) string {
	prefix, mark := "  ", " "
	title, artist := t.Title, t.Artist
	if selected {
		prefix = "> "
		if field == 1 {
			title = "【" + title + "】"
		} else if field >= 2 {
			var names []string
			for index, a := range t.Performers() {
				name := a.Name
				if index == field-2 {
					name = "【" + name + "】"
				}
				names = append(names, name)
			}
			artist = strings.Join(names, " / ")
		}
	}
	if playing {
		mark = "▶"
	}
	return fmt.Sprintf("%s%s %3d  %s · %s", prefix, mark, i+1, title, artist)
}
