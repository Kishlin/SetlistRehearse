package llm

import (
	"strings"
	"testing"

	"github.com/kishlin/setlist-rehearse/internal/domain"
	"github.com/kishlin/setlist-rehearse/internal/matcher"
	"github.com/kishlin/setlist-rehearse/internal/selector"
)

func TestBuildPickSetlistPrompt_ContainsAllCandidates(t *testing.T) {
	in := selector.PickInput{
		Candidates: []selector.PickCandidate{
			{Index: 0, Date: "2026-05-18", Venue: "O2 Arena", City: "London", Tour: "Spring Tour 2026", SongCount: 6, Songs: []string{"Daydreaming", "Idioteque"}},
			{Index: 1, Date: "2026-04-10", Venue: "MSG", City: "New York", Tour: "Spring Tour 2026", SongCount: 5, Songs: []string{"Karma Police"}},
		},
	}
	p := buildPickSetlistPrompt(in)
	for _, want := range []string{
		"O2 Arena", "MSG", "Spring Tour 2026", "Daydreaming",
		"pick_setlist",
		"0-based index",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q\n--- prompt ---\n%s", want, p)
		}
	}
}

func TestBuildResolveMatchesPrompt_EmitsArtistAndIds(t *testing.T) {
	in := matcher.ResolveInput{
		Artist: "Radiohead",
		Ambiguous: []matcher.AmbiguousSong{
			{
				SetlistSongIndex: 3,
				SetlistTitle:     "Idioteque",
				Candidates: []domain.Track{
					{ID: "stu-1", Title: "Idioteque", Album: "Kid A", Artists: []string{"Radiohead"}, Popularity: 72},
					{ID: "live-1", Title: "Idioteque - Live", Album: "Live Recordings", Artists: []string{"Radiohead"}, IsLive: true, Popularity: 41},
				},
			},
		},
	}
	p := buildResolveMatchesPrompt(in)
	for _, want := range []string{
		"Radiohead", "stu-1", "live-1", `"is_live": true`, "Idioteque", "resolve_matches",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("prompt missing %q\n--- prompt ---\n%s", want, p)
		}
	}
}
