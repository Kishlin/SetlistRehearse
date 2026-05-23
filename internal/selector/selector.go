// Package selector picks the most representative recent setlist from a
// shortlist of candidates, using a pre-filter pipeline followed by an LLM call
// when 2+ candidates remain.
package selector

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

const (
	minSongs        = 5
	freshnessDays   = 90
	dominantTourMin = 3
)

var ErrNoCandidates = errors.New("no setlists pass the selection filters")

// LLM is the slice of Anthropic functionality the selector needs. Interface
// owned by the consumer per spec convention.
type LLM interface {
	PickSetlist(ctx context.Context, in PickInput) (*PickOutput, error)
}

type PickInput struct {
	Candidates []PickCandidate
}

// PickCandidate is the compact view we hand to the LLM. We intentionally do
// NOT pass full domain.Setlist values — the LLM doesn't need MBIDs or venue
// IDs.
type PickCandidate struct {
	Index     int      `json:"index"`
	Date      string   `json:"date"`
	Venue     string   `json:"venue"`
	City      string   `json:"city"`
	Country   string   `json:"country"`
	Tour      string   `json:"tour,omitempty"`
	SongCount int      `json:"song_count"`
	Songs     []string `json:"songs"`
}

type PickOutput struct {
	Index  int
	Reason string
}

type Selector struct {
	llm    LLM
	clock  func() time.Time
	logger *slog.Logger
}

func New(llm LLM, clock func() time.Time, logger *slog.Logger) *Selector {
	if clock == nil {
		clock = time.Now
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Selector{llm: llm, clock: clock, logger: logger}
}

// Select runs the pre-filter pipeline; if 2+ candidates remain, calls the LLM
// to pick the best one; falls back to "newest with most songs" on LLM failure.
func (s *Selector) Select(ctx context.Context, candidates []domain.Setlist) (domain.Setlist, error) {
	if len(candidates) == 0 {
		return domain.Setlist{}, ErrNoCandidates
	}

	filtered := s.applyFilters(candidates, true)
	if len(filtered) == 0 {
		// Relax: drop the date constraint.
		s.logger.Debug("no candidates passed full filter; relaxing date constraint")
		filtered = s.applyFilters(candidates, false)
	}
	if len(filtered) == 0 {
		return domain.Setlist{}, ErrNoCandidates
	}

	if len(filtered) == 1 {
		s.logger.Debug("single candidate after filtering; skipping LLM", "setlist_id", filtered[0].ID)
		return filtered[0], nil
	}

	if s.llm == nil {
		return fallbackPick(filtered), nil
	}

	in := PickInput{Candidates: buildPickCandidates(filtered)}
	out, err := s.llm.PickSetlist(ctx, in)
	if err != nil {
		s.logger.Warn("LLM PickSetlist failed; using deterministic fallback", "error", err)
		return fallbackPick(filtered), nil
	}
	if out.Index < 0 || out.Index >= len(filtered) {
		s.logger.Warn("LLM returned out-of-range index; using fallback", "index", out.Index)
		return fallbackPick(filtered), nil
	}
	s.logger.Info("LLM picked setlist", "setlist_id", filtered[out.Index].ID, "reason", out.Reason)
	return filtered[out.Index], nil
}

func (s *Selector) applyFilters(candidates []domain.Setlist, applyDate bool) []domain.Setlist {
	out := candidates[:0:0]
	cutoff := s.clock().Add(-time.Duration(freshnessDays) * 24 * time.Hour)

	for _, c := range candidates {
		if countPlayable(c) < minSongs {
			continue
		}
		if applyDate && c.EventDate.Before(cutoff) {
			continue
		}
		out = append(out, c)
	}
	return preferDominantTour(out)
}

// preferDominantTour: if 3+ of the candidates share the same non-empty
// tour.name, keep only those.
func preferDominantTour(candidates []domain.Setlist) []domain.Setlist {
	if len(candidates) < dominantTourMin {
		return candidates
	}
	tally := make(map[string]int)
	for _, c := range candidates {
		if c.TourName == "" {
			continue
		}
		tally[c.TourName]++
	}
	bestTour := ""
	bestCount := 0
	for name, n := range tally {
		if n > bestCount {
			bestTour = name
			bestCount = n
		}
	}
	if bestCount < dominantTourMin {
		return candidates
	}

	pruned := make([]domain.Setlist, 0, bestCount)
	for _, c := range candidates {
		if c.TourName == bestTour {
			pruned = append(pruned, c)
		}
	}
	return pruned
}

func countPlayable(s domain.Setlist) int {
	n := 0
	for _, song := range s.Songs {
		if song.Tape {
			continue
		}
		if strings.TrimSpace(song.Title) == "" {
			continue
		}
		n++
	}
	return n
}

func buildPickCandidates(setlists []domain.Setlist) []PickCandidate {
	out := make([]PickCandidate, 0, len(setlists))
	for i, s := range setlists {
		titles := make([]string, 0, len(s.Songs))
		for _, song := range s.Songs {
			if song.Tape || strings.TrimSpace(song.Title) == "" {
				continue
			}
			titles = append(titles, song.Title)
		}
		out = append(out, PickCandidate{
			Index:     i,
			Date:      s.EventDate.Format("2006-01-02"),
			Venue:     s.Venue,
			City:      s.City,
			Country:   s.Country,
			Tour:      s.TourName,
			SongCount: len(titles),
			Songs:     titles,
		})
	}
	return out
}

func fallbackPick(setlists []domain.Setlist) domain.Setlist {
	sorted := append([]domain.Setlist(nil), setlists...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ni := countPlayable(sorted[i])
		nj := countPlayable(sorted[j])
		if sorted[i].EventDate.Equal(sorted[j].EventDate) {
			return ni > nj
		}
		// More recent first; tie-break by song count.
		if sorted[i].EventDate.After(sorted[j].EventDate) {
			return true
		}
		if sorted[i].EventDate.Before(sorted[j].EventDate) {
			return false
		}
		return ni > nj
	})
	return sorted[0]
}

// String renders a one-line debug summary; helpful for the user-facing
// "Selected: …" line.
func Summary(s domain.Setlist) string {
	playable := countPlayable(s)
	venue := s.Venue
	if s.City != "" {
		venue = fmt.Sprintf("%s, %s", venue, s.City)
	}
	return fmt.Sprintf("%s — %s (%d songs)", s.EventDate.Format("2006-01-02"), venue, playable)
}
