package streamplayer

import (
	"strings"
	"time"
)

type State struct {
	Title, Artist, Status string
	// EndedMID is set only when the owned player reports natural EOF for this track.
	EndedMID           string
	Position, Duration time.Duration
}

// Matches reports whether the visible title and artist describe a track.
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
