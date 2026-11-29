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
	Search func(context.Context, string) ([]qqmusic.Track, error)
	Load   func(context.Context, string) (qqmusic.Playlist, error)
	Play   func(context.Context, qqmusic.Track, func()) error
	Toggle func(context.Context) error
	Status func(context.Context) (streamplayer.State, error)
}

type App struct {
	SearchQuery string
	Playlist    qqmusic.Playlist
	Saved       []Choice
	Notice      string
	Callbacks   Callbacks
	Sync        func(context.Context) (SyncResult, error)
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
	inputLink
	inputSearch
)

type snapshot struct {
	list            qqmusic.Playlist
	cursor, playing int
	focus           screen
}

type model struct {
	origin            *snapshot
	returnFocus       screen
	list              qqmusic.Playlist
	saved             []Choice
	focus             screen
	cursor, choice    int
	text              []rune
	notice, pollError string

	// Active indexes are associated with this exact playlist snapshot.
	playing      int
	last         streamplayer.State
	endConsumed  bool
	observed     bool
	observedAt   time.Time
	busy         string
	pendingPlay  int
	pendingIndex int
	epoch        uint64
}

func newModel(a *App) *model {
	m := &model{list: a.Playlist, saved: append([]Choice(nil), a.Saved...), notice: a.Notice, playing: -1, pendingPlay: -1, pendingIndex: -1}
	if a.Playlist.ID == 0 {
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

func findTrack(old []qqmusic.Track, index int, tracks []qqmusic.Track) int {
	if index < 0 || index >= len(old) {
		return -1
	}
	// Preserve the occurrence number of repeated tracks after a refresh.
	t := old[index]
	same := func(s qqmusic.Track) bool { return t.MID != "" && t.MID == s.MID || t.ID > 0 && t.ID == s.ID }
	n := 0
	for _, s := range old[:index] {
		if same(s) {
			n++
		}
	}
	for i, s := range tracks {
		if same(s) {
			if n == 0 {
				return i
			}
			n--
		}
	}
	return -1
}

func (m *model) showResults(query string, tracks []qqmusic.Track) {
	if m.origin == nil {
		m.origin = &snapshot{m.list, m.cursor, m.playing, m.focus}
	}
	m.list = qqmusic.Playlist{Name: "搜索 · " + query, Tracks: tracks}
	m.cursor, m.playing, m.focus = 0, -1, songs
	m.observed = false
}
func (m *model) back() {
	if o := m.origin; o != nil {
		m.list, m.cursor, m.playing, m.focus = o.list, o.cursor, o.playing, o.focus
		m.observed = false
		m.origin = nil
	}
}
func (m *model) replace(p qqmusic.Playlist) {
	selected, playing := 0, -1
	if p.ID == m.list.ID {
		selected = max(0, findTrack(m.list.Tracks, m.cursor, p.Tracks))
		playing = findTrack(m.list.Tracks, m.playing, p.Tracks)
	}
	m.list, m.cursor, m.playing, m.focus = p, selected, playing, songs
	m.observed = false
	for i := range m.saved {
		if m.saved[i].ID == p.ID {
			m.saved[i].Name = p.Name
			return
		}
	}
	m.saved = append(m.saved, Choice{p.ID, p.Name})
}

func sameMetadata(t qqmusic.Track, s streamplayer.State) bool {
	return strings.TrimSpace(t.Title) != "" && strings.TrimSpace(t.Artist) != "" &&
		s.Matches(t.Title, t.Artist)
}

// Prefer the end-of-file event. With metadata alone, look for a fresh
// transition from Playing near the end to Stopped.
func (m *model) observe(s streamplayer.State, at time.Time) bool {
	prev, was, seenAt := m.last, m.observed, m.observedAt
	m.last, m.observed, m.observedAt = s, false, at
	if m.playing < 0 || m.playing >= len(m.list.Tracks) {
		return false
	}
	t := m.list.Tracks[m.playing]
	if s.EndedMID != "" {
		if s.Status == "Stopped" && s.EndedMID == t.MID && !m.endConsumed {
			m.endConsumed = true
			return true
		}
		return false
	}
	if !sameMetadata(t, s) {
		if s.Title != "" && (s.Status == "Playing" || s.Status == "Paused") {
			m.playing = -1
		}
		return false
	}
	if s.Status == "Playing" {
		m.observed = true
		return false
	}
	if s.Status != "Stopped" || !was || at.Sub(seenAt) > 7*time.Second || prev.Duration <= 0 ||
		prev.Position <= 0 || prev.Duration-prev.Position > 4*time.Second {
		return false
	}
	// Different versions can have the same displayed title/artist.
	for i, other := range m.list.Tracks {
		if i != m.playing && sameMetadata(other, s) {
			return false
		}
	}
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
