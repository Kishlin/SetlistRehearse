// Package domain holds pure types and logic with no external dependencies.
package domain

import (
	"strings"
	"time"
)

type Artist struct {
	Name     string
	MBID     string
	SortName string
}

type Song struct {
	Title string
	Tape  bool
	Cover *Cover
}

type Cover struct {
	OriginalArtist string
}

type Setlist struct {
	ID         string
	ArtistName string
	EventDate  time.Time
	Venue      string
	City       string
	Country    string
	TourName   string
	Songs      []Song
}

// PlayableSongs returns the songs in setlist order with intro tapes and empty
// titles removed. The returned slice indexes correspond to the *playable*
// position, not the original Songs index — callers using setlist indexes for
// LLM matching should work directly off this slice.
func (s Setlist) PlayableSongs() []Song {
	out := make([]Song, 0, len(s.Songs))
	for _, song := range s.Songs {
		if song.Tape {
			continue
		}
		if strings.TrimSpace(song.Title) == "" {
			continue
		}
		out = append(out, song)
	}
	return out
}

type Track struct {
	ID         string
	URI        string
	Title      string
	Album      string
	Artists    []string
	IsLive     bool
	Popularity int
}

type MatchSource int

const (
	MatchUnmatched MatchSource = iota
	MatchHeuristic
	MatchLLMFallback
)

type Match struct {
	SetlistSongIndex int
	Track            *Track
	Source           MatchSource
}
