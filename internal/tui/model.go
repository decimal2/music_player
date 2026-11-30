// SPDX-License-Identifier: GPL-3.0-only
package tui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"music_player/internal/qqmusic"
	"music_player/internal/streamplayer"
)

type Choice struct {
	ID   int64
	Name string
}

type Callbacks struct {
	SearchCatalog func(context.Context, qqmusic.CatalogKind, string, int) (qqmusic.CatalogPage, error)
	OpenCatalog   func(context.Context, qqmusic.CatalogEntry, int) (qqmusic.CatalogPage, error)
	Login         func(context.Context, func(string)) (func() (bool, error), error)
	Prefetch      func(context.Context, qqmusic.Track)
	Select        func(int64) error
	Load          func(context.Context, string, func(qqmusic.Playlist, int)) (qqmusic.Playlist, error)
	Play          func(context.Context, qqmusic.Track, func(string)) error
	Toggle        func(context.Context) error
	Status        func(context.Context) (streamplayer.State, error)
}

type App struct {
	Playlist      qqmusic.Playlist
	Saved         []Choice
	Notice        string
	Callbacks     Callbacks
	Sync          func(context.Context, func(qqmusic.Playlist, int)) (SyncResult, error)
	SyncLibrary   func(context.Context) ([]Choice, error)
	Cached        func() (qqmusic.Playlist, []Choice)
	Updates       <-chan struct{}
	LoginRequired bool
}

type SyncResult struct {
	Playlist qqmusic.Playlist
	Saved    []Choice
	Notice   string
}

type screen int

const (
	songs screen = iota
	library
)

type dialog int

const (
	noDialog dialog = iota
	inputLink
	inputSearch
	help
	queueView
	login
)

// A queue is a snapshot of the tracks at the time of an explicit selection.
// Browsing, appending search results, and refreshing replace the view only.
type selection struct {
	list      qqmusic.Playlist
	index     int
	previewID uint64
}

func (s selection) track() qqmusic.Track { return s.list.Tracks[s.index] }

// catalogView describes either a search or a page opened from its results.
type catalogView struct {
	query              string
	category           qqmusic.CatalogKind
	item               qqmusic.CatalogEntry
	kind               qqmusic.CatalogKind
	entries            []qqmusic.CatalogEntry
	page, failedPage   int
	more, searchFailed bool
}
type snapshot struct {
	catalogView
	origin                  *snapshot
	note                    string
	list                    qqmusic.Playlist
	cursor, field           int
	focus                   screen
	previewID               uint64
	dialog                  dialog
	queue                   *selection
	queueCursor, queueField int
}
type model struct {
	catalogView
	inputCategory           qqmusic.CatalogKind
	queueCursor, queueField int
	loadingLists            bool
	previewID               uint64
	origin                  *snapshot
	list                    qqmusic.Playlist
	saved                   []Choice
	focus                   screen
	dialog                  dialog
	cursor, field, choice   int
	text                    []rune
	browseNote              string
	loginText               string
	loginRequired           bool
	notice, pollError       string
	syncing                 bool

	active, pending *selection
	stage           string
	stageAt         time.Time
	last            streamplayer.State
	endConsumed     bool
}

func newModel(a *App) *model {
	m := &model{list: a.Playlist, saved: append([]Choice(nil), a.Saved...), notice: a.Notice, loginRequired: a.LoginRequired}
	if m.list.ID == 0 {
		m.focus = library
	}
	return m
}

// Adapted from go-musicfox/internal/playlist/ordered.go. Ordered playback
// stops at either end; Prev with no active song selects the last track.
func orderedIndex(current, length, delta int) (int, bool) {
	if length == 0 {
		return -1, false
	}
	if current < 0 || current >= length {
		if delta < 0 {
			return length - 1, true
		}
		return 0, true
	}
	next := current + delta
	return next, next >= 0 && next < length
}

func sameTrack(a, b qqmusic.Track) bool {
	if a.MID != "" && b.MID != "" {
		return a.MID == b.MID
	}
	return a.ID > 0 && a.ID == b.ID
}

func findTrack(old []qqmusic.Track, index int, tracks []qqmusic.Track) int {
	if index < 0 || index >= len(old) {
		return -1
	}
	// Preserve the occurrence number of repeated tracks after a refresh.
	t := old[index]
	n := 0
	for _, s := range old[:index] {
		if sameTrack(t, s) {
			n++
		}
	}
	for i, s := range tracks {
		if sameTrack(t, s) {
			if n == 0 {
				return i
			}
			n--
		}
	}
	return -1
}

// Follow the selected credit if a refresh reorders a track or its performers.
func restoreTrackCursor(old []qqmusic.Track, cursor, field int, tracks []qqmusic.Track) (int, int) {
	next := findTrack(old, cursor, tracks)
	if next < 0 {
		return 0, 0
	}
	if field < 2 {
		return next, field
	}
	before := old[cursor].Performers()
	if field-2 < len(before) {
		artist := before[field-2]
		for i, candidate := range tracks[next].Performers() {
			if artist.MID != "" && candidate.MID != "" {
				if artist.MID == candidate.MID {
					return next, i + 2
				}
			} else if artist.Name == candidate.Name {
				return next, i + 2
			}
		}
	}
	return next, 0
}

func (m *model) enterCatalog(view catalogView, nested bool) {
	m.origin = m.snapshot()
	if !nested {
		for m.origin.origin != nil {
			m.origin = m.origin.origin
		}
	}
	m.previewID = 0
	m.catalogView = view
	name := "搜索 · " + view.query + " · " + categoryName(view.category)
	if view.item.ID != "" {
		name = categoryName(view.item.Kind) + " · " + view.item.Name
	}
	m.list = qqmusic.Playlist{Name: name}
	m.cursor, m.field, m.focus, m.dialog = 0, 0, songs, noDialog
	m.queueCursor, m.queueField = 0, 0
}
func (m *model) snapshot() *snapshot {
	s := &snapshot{catalogView: m.catalogView, list: m.list, cursor: m.cursor, field: m.field, focus: m.focus, previewID: m.previewID, origin: m.origin, note: m.browseNote, dialog: m.dialog}
	if m.dialog == queueView {
		s.queue, s.queueCursor, s.queueField = m.transport(), m.queueCursor, m.queueField
	}
	return s
}
func (m *model) back() {
	if o := m.origin; o != nil {
		m.list, m.cursor, m.field, m.focus, m.previewID = o.list, o.cursor, o.field, o.focus, o.previewID
		m.catalogView, m.origin, m.browseNote = o.catalogView, o.origin, o.note
		m.dialog, m.queueCursor, m.queueField = o.dialog, o.queueCursor, o.queueField
		m.followQueueChange(o.queue)
	}
}

func (m *model) followQueueChange(before *selection) {
	if m.dialog != queueView {
		return
	}
	next := m.transport()
	if before == next || (before != nil && next != nil && sameQueue(before.list, next.list)) {
		return
	}
	m.queueCursor, m.queueField = 0, 0
	if next != nil {
		m.queueCursor = next.index
	}
}
func (m *model) contentLen() int {
	if m.kind != "" && m.kind != qqmusic.CatalogSongs {
		return len(m.entries)
	}
	return len(m.list.Tracks)
}
func (m *model) transport() *selection {
	if m.active != nil {
		return m.active
	}
	return m.pending
}
func (m *model) showPlaylist(p qqmusic.Playlist) {
	selected, field := 0, 0
	if p.ID == m.list.ID {
		selected, field = restoreTrackCursor(m.list.Tracks, m.cursor, m.field, p.Tracks)
	}
	m.origin = nil
	m.previewID = 0
	m.catalogView = catalogView{}
	m.list, m.cursor, m.field, m.focus = p, selected, field, songs
}
func (m *model) replace(p qqmusic.Playlist) {
	m.showPlaylist(p)
	for i := range m.saved {
		if m.saved[i].ID == p.ID {
			m.saved[i].Name = p.Name
			return
		}
	}
	m.saved = append(m.saved, Choice{p.ID, p.Name})
}

// Only end-file from the owned mpv may advance a queue. Different
// recordings and unrelated failures can have identical display metadata.
func (m *model) observe(s streamplayer.State) bool {
	m.last = s
	if m.active == nil || m.endConsumed || s.Status != "Stopped" || s.EndedMID == "" || s.EndedMID != m.active.track().MID {
		return false
	}
	m.endConsumed = true
	return true
}

// Adapted from go-musicfox/internal/ui/progress_renderer.go, View.
// Keep the upstream duration clamp and rounded cell count for a narrow terminal.
func progress(pos, total time.Duration, width int) string {
	d := int(total.Seconds())
	if d <= 0 {
		return ""
	}
	p := max(0, min(d, int(pos.Seconds())))
	width = max(0, min(24, width-15))
	full := int(math.Round(float64(width*p) / float64(d)))
	return fmt.Sprintf("%s%s %02d:%02d/%02d:%02d", strings.Repeat("━", full), strings.Repeat("─", width-full), p/60, p%60, d/60, d%60)
}
