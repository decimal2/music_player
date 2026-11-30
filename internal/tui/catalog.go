package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"music_player/internal/qqmusic"
)

var categories = []qqmusic.CatalogKind{qqmusic.CatalogSongs, qqmusic.CatalogPlaylists, qqmusic.CatalogAlbums, qqmusic.CatalogUsers}

func categoryName(kind qqmusic.CatalogKind) string {
	switch kind {
	case qqmusic.CatalogPlaylists:
		return "歌单"
	case qqmusic.CatalogAlbums:
		return "专辑"
	case qqmusic.CatalogUsers:
		return "用户"
	case qqmusic.CatalogArtists:
		return "艺人"
	default:
		return "单曲"
	}
}
func (m *model) nextCategory() {
	i := slices.Index(categories, m.inputCategory)
	if i < 0 {
		i = 0
	}
	m.inputCategory = categories[(i+1)%len(categories)]
}

type catalogKey struct {
	category qqmusic.CatalogKind
	query    string
	item     qqmusic.CatalogEntry
}
type catalogCacheEntry struct {
	key    catalogKey
	number int
	data   qqmusic.CatalogPage
}

// Revisit pages without another catalog request. This cache contains only
// metadata, is bounded across all categories, and lives in one account session.
func (c *controller) cachedPage(key catalogKey, page int) (qqmusic.CatalogPage, bool) {
	for i, e := range c.cache {
		if e.key == key && e.number == page {
			copy(c.cache[i:], c.cache[i+1:])
			c.cache[len(c.cache)-1] = e
			return e.data, true
		}
	}
	return qqmusic.CatalogPage{}, false
}
func (c *controller) searchCategory(q string, category qqmusic.CatalogKind) {
	if category == "" {
		category = qqmusic.CatalogSongs
	}
	c.openCatalog(catalogView{query: q, category: category, kind: category}, false)
}

func (c *controller) openCatalog(view catalogView, nested bool) {
	c.navigation++
	if c.browseReq.cancel != nil || c.syncing {
		c.browseNote = ""
	}
	c.lastLoad = ""
	c.enterCatalog(view, nested)
	c.searchPage(1)
}

func (c *controller) lookupTrackField(t qqmusic.Track) {
	field := c.field
	if c.dialog == queueView {
		field = c.queueField
	}
	if field < 1 {
		return
	}
	view := catalogView{query: strings.TrimSpace(t.Title), category: qqmusic.CatalogSongs, kind: qqmusic.CatalogSongs}
	if field >= 2 {
		artists := t.Performers()
		if field-2 >= len(artists) {
			return
		}
		artist := artists[field-2]
		view.query = strings.TrimSpace(artist.Name)
		if artist.MID != "" {
			view.item = qqmusic.CatalogEntry{Kind: qqmusic.CatalogArtists, ID: artist.MID, Name: artist.Name}
			view.category, view.query = qqmusic.CatalogArtists, ""
		}
	}
	if view.query == "" && view.item.ID == "" {
		return
	}
	if c.dialog != queueView && c.category == view.category && c.item.ID == view.item.ID && strings.EqualFold(c.query, view.query) {
		c.notice = "已在此页"
		c.field = 0
		return
	}
	c.openCatalog(view, true)
}

func (c *controller) openEntry() {
	if c.cursor < 0 || c.cursor >= len(c.entries) {
		return
	}
	item := c.entries[c.cursor]
	kind := qqmusic.CatalogSongs
	if item.Kind == qqmusic.CatalogUsers {
		kind = qqmusic.CatalogPlaylists
	}
	c.openCatalog(catalogView{item: item, category: item.Kind, kind: kind}, true)
}
func (c *controller) refreshCatalog() {
	if c.browseReq.cancel != nil {
		return
	}
	key := catalogKey{c.category, c.query, c.item}
	c.cache = slices.DeleteFunc(c.cache, func(e catalogCacheEntry) bool { return e.key == key })
	page := 1
	if c.searchFailed {
		page = max(1, c.failedPage)
	}
	c.searchPage(page)
}
func (c *controller) searchPage(page int) {
	c.cancelBrowse()
	key := catalogKey{c.category, c.query, c.item}
	c.searchFailed = false
	c.failedPage = 0
	if data, ok := c.cachedPage(key, page); ok {
		c.applyPage(data, page)
		return
	}
	c.browseNote = fmt.Sprintf("正在读取第 %d 页…", page)
	c.run(c.browseReq, func(ctx context.Context, _ func(func())) func() {
		data, err := c.fetchPage(ctx, key, page)
		return func() {
			if err != nil {
				c.failedPage, c.searchFailed = page, true
				c.browseNote = fmt.Sprintf("读取第 %d 页失败（R 重试）· %v", page, err)
				c.authorization(err, func() { c.searchPage(page) })
				return
			}
			const limit = 32
			if len(c.cache) == limit {
				c.cache = slices.Delete(c.cache, 0, 1)
			}
			c.cache = append(c.cache, catalogCacheEntry{key, page, data})
			c.applyPage(data, page)
		}
	})
}
func (c *controller) fetchPage(ctx context.Context, k catalogKey, page int) (qqmusic.CatalogPage, error) {
	cb := c.app.Callbacks
	if k.item.ID != "" {
		if cb.OpenCatalog != nil {
			return cb.OpenCatalog(ctx, k.item, page)
		}
	} else if cb.SearchCatalog != nil {
		return cb.SearchCatalog(ctx, k.category, k.query, page)
	}
	return qqmusic.CatalogPage{}, errors.New("搜索服务尚未配置")
}
func (c *controller) applyPage(data qqmusic.CatalogPage, page int) {
	c.page, c.more, c.kind = page, data.More, data.Kind
	c.browseNote = ""
	if c.item.ID != "" && data.Name != "" {
		c.list.Name = categoryName(c.item.Kind) + " · " + data.Name
	}
	if page == 1 {
		old := c.list.Tracks
		selected := ""
		if c.cursor < len(c.entries) {
			selected = c.entries[c.cursor].ID
		}
		c.list.Tracks, c.entries = data.Tracks, data.Entries
		if c.kind == qqmusic.CatalogSongs {
			c.cursor, c.field = restoreTrackCursor(old, c.cursor, c.field, data.Tracks)
		} else {
			c.cursor = max(0, min(c.cursor, len(c.entries)-1))
			for i, e := range c.entries {
				if e.ID == selected {
					c.cursor = i
					break
				}
			}
		}
		return
	}

	// Overlapping result pages are common while the public index changes.
	if data.Kind == qqmusic.CatalogSongs {
		seen := map[string]bool{}
		for _, t := range c.list.Tracks {
			seen[t.MID] = true
		}
		tracks := slices.Clone(c.list.Tracks)
		for _, t := range data.Tracks {
			if t.MID != "" && seen[t.MID] {
				continue
			}
			tracks = append(tracks, t)
			seen[t.MID] = true
		}
		c.list.Tracks = tracks
		return
	}
	seen := map[string]bool{}
	for _, e := range c.entries {
		seen[e.ID] = true
	}
	entries := slices.Clone(c.entries)
	for _, e := range data.Entries {
		if e.ID == "" || seen[e.ID] {
			continue
		}
		entries = append(entries, e)
		seen[e.ID] = true
	}
	c.entries = entries
}
