// Package matcher resolves setlist songs to Spotify tracks via a scored
// heuristic and, when the heuristic is unsure, a batched LLM call.
package matcher

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

// Searcher is the slice of Spotify functionality the matcher needs.
type Searcher interface {
	SearchTrack(ctx context.Context, artist, title string) ([]domain.Track, error)
}

// LLM is the slice of Anthropic functionality the matcher needs. The interface
// lives in this package per the spec convention (consumer owns the interface).
type LLM interface {
	ResolveMatches(ctx context.Context, in ResolveInput) (*ResolveOutput, error)
}

// ResolveInput is what the matcher sends to the LLM for ambiguous songs.
type ResolveInput struct {
	Artist    string
	Ambiguous []AmbiguousSong
}

type AmbiguousSong struct {
	SetlistSongIndex int
	SetlistTitle     string
	Candidates       []domain.Track
}

// ResolveOutput is what the LLM returns. Each Decision carries the original
// SetlistSongIndex so the matcher can merge by index. An empty SpotifyTrackID
// means "no good match, skip this song".
type ResolveOutput struct {
	Decisions []Decision
}

type Decision struct {
	SetlistSongIndex int
	SpotifyTrackID   string
	Reason           string
}

type Matcher struct {
	spotify Searcher
	llm     LLM
	logger  *slog.Logger
}

func New(spotify Searcher, llm LLM, logger *slog.Logger) *Matcher {
	if logger == nil {
		logger = slog.Default()
	}
	return &Matcher{spotify: spotify, llm: llm, logger: logger}
}

// Match runs the two-stage match for every playable song in setlist order. The
// returned slice has the same length as len(songs); entries with
// Track == nil represent unmatched songs the caller should skip.
func (m *Matcher) Match(ctx context.Context, artist string, songs []domain.Song) ([]domain.Match, error) {
	matches := make([]domain.Match, len(songs))
	type ambiguous struct {
		idx        int
		candidates []domain.Track
	}
	var ambig []ambiguous

	for i, song := range songs {
		matches[i] = domain.Match{SetlistSongIndex: i, Source: domain.MatchUnmatched}
		if song.Tape {
			continue
		}

		candidates, err := m.spotify.SearchTrack(ctx, artist, song.Title)
		if err != nil {
			return nil, fmt.Errorf("searching %q: %w", song.Title, err)
		}
		if len(candidates) == 0 {
			m.logger.Debug("no Spotify candidates", "song", song.Title)
			continue
		}

		best, bestScore := pickBest(candidates, song.Title, artist)
		if bestScore >= domain.MatchThreshold {
			t := best
			matches[i] = domain.Match{
				SetlistSongIndex: i,
				Track:            &t,
				Source:           domain.MatchHeuristic,
			}
			m.logger.Debug("heuristic match", "song", song.Title, "track", best.Title, "score", bestScore)
			continue
		}

		m.logger.Debug("ambiguous; queued for LLM", "song", song.Title, "best_score", bestScore)
		ambig = append(ambig, ambiguous{idx: i, candidates: candidates})
	}

	if len(ambig) == 0 || m.llm == nil {
		return matches, nil
	}

	in := ResolveInput{Artist: artist}
	for _, a := range ambig {
		in.Ambiguous = append(in.Ambiguous, AmbiguousSong{
			SetlistSongIndex: a.idx,
			SetlistTitle:     songs[a.idx].Title,
			Candidates:       a.candidates,
		})
	}

	out, err := m.llm.ResolveMatches(ctx, in)
	if err != nil {
		// LLM failure is non-fatal — leave ambiguous songs unmatched.
		m.logger.Warn("LLM resolution failed; leaving ambiguous songs unmatched", "error", err, "count", len(ambig))
		return matches, nil
	}

	candidatesByIdx := make(map[int][]domain.Track, len(ambig))
	for _, a := range ambig {
		candidatesByIdx[a.idx] = a.candidates
	}

	for _, d := range out.Decisions {
		if d.SpotifyTrackID == "" {
			continue
		}
		cands, ok := candidatesByIdx[d.SetlistSongIndex]
		if !ok {
			m.logger.Warn("LLM returned unknown index", "index", d.SetlistSongIndex)
			continue
		}
		for _, c := range cands {
			if c.ID == d.SpotifyTrackID {
				t := c
				matches[d.SetlistSongIndex] = domain.Match{
					SetlistSongIndex: d.SetlistSongIndex,
					Track:            &t,
					Source:           domain.MatchLLMFallback,
				}
				break
			}
		}
	}

	return matches, nil
}

func pickBest(candidates []domain.Track, title, artist string) (domain.Track, int) {
	bestIdx := 0
	bestScore := domain.ScoreCandidate(title, candidates[0], artist)
	for i := 1; i < len(candidates); i++ {
		score := domain.ScoreCandidate(title, candidates[i], artist)
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	return candidates[bestIdx], bestScore
}
