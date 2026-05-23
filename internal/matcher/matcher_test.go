package matcher

import (
	"context"
	"testing"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

type fakeSearcher struct {
	byTitle map[string][]domain.Track
}

func (f *fakeSearcher) SearchTrack(_ context.Context, _, title string) ([]domain.Track, error) {
	return f.byTitle[title], nil
}

type fakeLLM struct {
	calls []ResolveInput
	out   *ResolveOutput
	err   error
}

func (f *fakeLLM) ResolveMatches(_ context.Context, in ResolveInput) (*ResolveOutput, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	return f.out, nil
}

func studio(id, title string, pop int) domain.Track {
	return domain.Track{
		ID:         id,
		URI:        "spotify:track:" + id,
		Title:      title,
		Album:      "OK Computer",
		Artists:    []string{"Radiohead"},
		Popularity: pop,
	}
}

func live(id, title string, pop int) domain.Track {
	return domain.Track{
		ID:         id,
		URI:        "spotify:track:" + id,
		Title:      title,
		Album:      "Live in Oslo",
		Artists:    []string{"Radiohead"},
		IsLive:     true,
		Popularity: pop,
	}
}

func TestMatch_HeuristicOnly(t *testing.T) {
	fs := &fakeSearcher{
		byTitle: map[string][]domain.Track{
			"Paranoid Android": {studio("pa-1", "Paranoid Android", 80)},
			"Karma Police":     {studio("kp-1", "Karma Police", 75)},
		},
	}
	m := New(fs, nil, nil)

	songs := []domain.Song{
		{Title: "Paranoid Android"},
		{Title: "Karma Police"},
	}
	matches, err := m.Match(context.Background(), "Radiohead", songs)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("expected 2 matches, got %d", len(matches))
	}
	for i, mat := range matches {
		if mat.Track == nil {
			t.Errorf("match[%d] unmatched: %+v", i, mat)
		}
		if mat.Source != domain.MatchHeuristic {
			t.Errorf("match[%d] source = %v, want MatchHeuristic", i, mat.Source)
		}
	}
}

func TestMatch_TapeSongsSkipped(t *testing.T) {
	fs := &fakeSearcher{}
	m := New(fs, nil, nil)

	songs := []domain.Song{
		{Title: "Intro Tape", Tape: true},
		{Title: "Daydreaming"},
	}
	fs.byTitle = map[string][]domain.Track{
		"Daydreaming": {studio("dd-1", "Daydreaming", 70)},
	}
	matches, err := m.Match(context.Background(), "Radiohead", songs)
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if matches[0].Track != nil {
		t.Errorf("tape song should be unmatched, got %+v", matches[0])
	}
	if matches[1].Track == nil {
		t.Errorf("Daydreaming should be matched")
	}
}

func TestMatch_NoCandidatesLeavesUnmatched(t *testing.T) {
	fs := &fakeSearcher{byTitle: map[string][]domain.Track{}}
	m := New(fs, nil, nil)

	matches, err := m.Match(context.Background(), "Radiohead", []domain.Song{{Title: "Unknown Song"}})
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if matches[0].Track != nil {
		t.Errorf("expected unmatched, got %+v", matches[0])
	}
}

func TestMatch_LowScoreGoesToLLM(t *testing.T) {
	fs := &fakeSearcher{
		byTitle: map[string][]domain.Track{
			// All candidates are live versions — no candidate clears threshold 10.
			// Live track: +10 artist + 0 title + -5 negTitle + -3 negAlbum + 4 (pop 20) = 6 (below threshold)
			"Idioteque": {live("id-live-1", "Idioteque - Live", 20)},
		},
	}
	llm := &fakeLLM{
		out: &ResolveOutput{Decisions: []Decision{
			{SetlistSongIndex: 0, SpotifyTrackID: "id-live-1", Reason: "best available"},
		}},
	}
	m := New(fs, llm, nil)

	matches, err := m.Match(context.Background(), "Radiohead", []domain.Song{{Title: "Idioteque"}})
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if len(llm.calls) != 1 {
		t.Errorf("expected 1 LLM call, got %d", len(llm.calls))
	}
	if matches[0].Track == nil || matches[0].Track.ID != "id-live-1" {
		t.Errorf("expected LLM-resolved match, got %+v", matches[0])
	}
	if matches[0].Source != domain.MatchLLMFallback {
		t.Errorf("source = %v, want MatchLLMFallback", matches[0].Source)
	}
}

func TestMatch_LLMNullSkipsSong(t *testing.T) {
	fs := &fakeSearcher{
		byTitle: map[string][]domain.Track{
			"Unreleased": {live("u-1", "Unreleased - Live", 10)},
		},
	}
	llm := &fakeLLM{
		out: &ResolveOutput{Decisions: []Decision{
			{SetlistSongIndex: 0, SpotifyTrackID: "", Reason: "no good match"},
		}},
	}
	m := New(fs, llm, nil)

	matches, err := m.Match(context.Background(), "Radiohead", []domain.Song{{Title: "Unreleased"}})
	if err != nil {
		t.Fatalf("Match: %v", err)
	}
	if matches[0].Track != nil {
		t.Errorf("expected nil track (LLM said skip), got %+v", matches[0])
	}
}

func TestMatch_LLMErrorIsNonFatal(t *testing.T) {
	fs := &fakeSearcher{
		byTitle: map[string][]domain.Track{
			"Idioteque": {live("id-live-1", "Idioteque - Live", 20)},
		},
	}
	llm := &fakeLLM{err: context.DeadlineExceeded}
	m := New(fs, llm, nil)

	matches, err := m.Match(context.Background(), "Radiohead", []domain.Song{{Title: "Idioteque"}})
	if err != nil {
		t.Fatalf("Match should not error on LLM failure: %v", err)
	}
	if matches[0].Track != nil {
		t.Errorf("expected unmatched on LLM failure, got %+v", matches[0])
	}
}
