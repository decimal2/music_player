package streamplayer

import "time"

type State struct {
	MID, Title, Artist, Status string
	// EndedMID is set only when the owned player reports natural EOF for this track.
	EndedMID           string
	Position, Duration time.Duration
}
