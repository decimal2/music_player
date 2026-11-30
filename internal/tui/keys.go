package tui

import (
	"strconv"
	"strings"
	"unicode"

	"music_player/internal/qqmusic"
)

// Cursor movement changes only the page. Transport keys use the active queue
// from either the search results, a playlist, or the library.
func (c *controller) key(key string) bool {
	if key == "\x03" {
		return true
	}
	if c.dialog == inputLink || c.dialog == inputSearch {
		switch key {
		case "tab":
			if c.dialog == inputSearch {
				c.nextCategory()
			}
		case "esc":
			c.dialog = noDialog
			c.text = nil
		case "enter":
			if s := strings.TrimSpace(string(c.text)); s != "" {
				mode := c.dialog
				c.dialog = noDialog
				c.text = nil
				if mode == inputSearch {
					c.searchCategory(s, c.inputCategory)
				} else {
					c.load(s)
				}
			}
		case "backspace":
			if len(c.text) > 0 {
				c.text = c.text[:len(c.text)-1]
			}
		default:
			u := []rune(key)
			if len(u) == 1 && !unicode.IsControl(u[0]) && len(c.text) < 4096 {
				c.text = append(c.text, u[0])
			}
		}
		return false
	}
	key = strings.ToLower(key)
	if key == "q" {
		return true
	}
	if c.dialog == login {
		switch key {
		case "esc":
			c.loginReq.stop()
			c.dialog = noDialog
			c.retryLogin = nil
			c.loginText = ""
			c.notice = "已取消扫码 · U 登录"
			c.advanceEnded()
		case "r":
			c.startLogin()
		}
		return false
	}
	if c.dialog == help {
		if key == "?" || key == "esc" || key == "enter" {
			c.dialog = noDialog
		}
		return false
	}
	if c.dialog == queueView {
		q := c.transport()
		if q != nil {
			c.queueCursor = min(c.queueCursor, len(q.list.Tracks)-1)
		}
		switch key {
		case "esc":
			if c.queueField != 0 {
				c.queueField = 0
				break
			}
			c.dialog = noDialog
		case "v":
			c.dialog = noDialog
		case "up", "k":
			c.queueField = 0
			c.queueCursor = max(0, c.queueCursor-1)
		case "down", "j":
			c.queueField = 0
			if q != nil {
				c.queueCursor = min(len(q.list.Tracks)-1, c.queueCursor+1)
			}
		case "left", "right":
			if q != nil && c.queueCursor >= 0 && c.queueCursor < len(q.list.Tracks) {
				c.queueField = moveTrackField(c.queueField, key, q.list.Tracks[c.queueCursor])
			}
		case "enter":
			if q != nil && c.queueCursor >= 0 && c.queueCursor < len(q.list.Tracks) && c.queueField != 0 {
				c.lookupTrackField(q.list.Tracks[c.queueCursor])
			} else if q != nil {
				c.requestPlay(q.list, c.queueCursor, q.previewID)
			}
		case " ":
			c.toggle()
		case "n":
			c.step(1)
		case "p":
			c.step(-1)
		case "x":
			c.dismissPending()
		}
		return false
	}
	c.recovering = false
	switch key {
	case "s", "/":
		c.dialog = inputSearch
		if c.inputCategory == "" {
			c.inputCategory = qqmusic.CatalogSongs
		}
		c.text = nil
		return false
	case "v":
		c.dialog = queueView
		c.queueField = 0
		c.queueCursor = 0
		if q := c.transport(); q != nil {
			c.queueCursor = q.index
		}
		return false
	case "?":
		c.dialog = help
		return false
	case "u":
		c.startLogin()
		return false
	case " ":
		c.toggle()
		return false
	case "n":
		c.step(1)
		return false
	case "p":
		c.step(-1)
		return false
	case "x":
		c.dismissPending()
		return false
	case "r":
		if c.lastLoad != "" {
			c.load(c.lastLoad)
			return false
		}
	}
	if c.focus == library {
		switch key {
		case "down", "j":
			c.navigation++
			c.choice = min(len(c.saved), c.choice+1)
		case "up", "k":
			c.navigation++
			c.choice = max(0, c.choice-1)
		case "esc", "l":
			c.leavePage()
			if c.list.ID != 0 {
				c.focus = songs
			}
		case "enter":
			if c.choice == len(c.saved) {
				c.dialog = inputLink
				c.text = nil
			} else {
				c.load(strconv.FormatInt(c.saved[c.choice].ID, 10))
			}
		case "r":
			c.startLibrary()
		}
		return false
	}
	switch key {
	case "up", "k":
		c.field = 0
		c.cursor = max(0, c.cursor-1)
	case "down", "j":
		c.field = 0
		if c.cursor == c.contentLen()-1 && c.more && !c.searchFailed && c.browseReq.cancel == nil {
			c.searchPage(c.page + 1)
		} else {
			c.cursor = max(0, min(c.contentLen()-1, c.cursor+1))
		}
	case "m":
		if c.more && c.browseReq.cancel == nil {
			c.searchPage(c.page + 1)
		}
	case "left", "right":
		if (c.kind == "" || c.kind == qqmusic.CatalogSongs) && c.cursor >= 0 && c.cursor < len(c.list.Tracks) {
			c.field = moveTrackField(c.field, key, c.list.Tracks[c.cursor])
		}
	case "enter":
		if c.kind != "" && c.kind != qqmusic.CatalogSongs {
			c.openEntry()
		} else if c.field != 0 && c.cursor >= 0 && c.cursor < len(c.list.Tracks) {
			c.lookupTrackField(c.list.Tracks[c.cursor])
		} else {
			c.play(c.cursor)
		}
	case "r":
		if c.origin != nil {
			c.refreshCatalog()
		} else if c.list.ID != 0 {
			c.load(strconv.FormatInt(c.list.ID, 10))
		}
	case "l", "esc":
		if key == "esc" && c.field != 0 {
			c.field = 0
			break
		}
		if c.origin != nil {
			c.leavePage()
			c.back()
			if key == "esc" {
				break
			}
		}
		if key == "l" {
			for c.origin != nil {
				c.back()
			}
			c.leavePage()
			c.dialog = noDialog
			c.field = 0
			c.focus = library
			c.choice = 0
		}
	}
	return false
}

// Field 0 selects the whole row for playback. From there, Left selects the
// title and Right selects the first credited artist, when one is available.
func moveTrackField(field int, key string, track qqmusic.Track) int {
	if key == "left" {
		return max(1, field-1)
	}
	last := 1 + len(track.Performers())
	if field == 0 {
		return min(2, last)
	}
	return min(field+1, last)
}

func (c *controller) leavePage() {
	c.navigation++
	c.cancelBrowse()
	c.browseNote = ""
	c.lastLoad = ""
}
