package llm

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kishlin/setlist-rehearse/internal/matcher"
	"github.com/kishlin/setlist-rehearse/internal/selector"
)

func buildPickSetlistPrompt(in selector.PickInput) string {
	candidatesJSON, _ := json.MarshalIndent(in.Candidates, "", "  ")
	var b strings.Builder
	b.WriteString("You are helping select a setlist for rehearsal. ")
	b.WriteString("From the candidates below, pick the most representative recent full headlining show. ")
	b.WriteString("Avoid festival appearances, radio sessions, encore-only entries, or incomplete entries. ")
	b.WriteString("Prefer larger song counts and headlining tour stops when present.\n\n")
	b.WriteString("Candidates (JSON):\n")
	b.Write(candidatesJSON)
	b.WriteString("\n\nCall pick_setlist with the 0-based index of your chosen candidate and a short reason.")
	return b.String()
}

func buildResolveMatchesPrompt(in matcher.ResolveInput) string {
	type cand struct {
		ID         string   `json:"id"`
		Title      string   `json:"title"`
		Album      string   `json:"album"`
		Artists    []string `json:"artists"`
		IsLive     bool     `json:"is_live"`
		Popularity int      `json:"popularity"`
	}
	type amb struct {
		Index      int    `json:"setlist_song_index"`
		Title      string `json:"setlist_title"`
		Candidates []cand `json:"candidates"`
	}

	out := struct {
		Artist    string `json:"artist"`
		Ambiguous []amb  `json:"ambiguous"`
	}{Artist: in.Artist}

	for _, a := range in.Ambiguous {
		var cs []cand
		for _, t := range a.Candidates {
			cs = append(cs, cand{
				ID:         t.ID,
				Title:      t.Title,
				Album:      t.Album,
				Artists:    t.Artists,
				IsLive:     t.IsLive,
				Popularity: t.Popularity,
			})
		}
		out.Ambiguous = append(out.Ambiguous, amb{
			Index:      a.SetlistSongIndex,
			Title:      a.SetlistTitle,
			Candidates: cs,
		})
	}

	payload, _ := json.MarshalIndent(out, "", "  ")

	var b strings.Builder
	b.WriteString("For each ambiguous setlist song below, pick the best Spotify track from its candidate list. ")
	b.WriteString("Prefer studio versions over live recordings unless the live version is clearly the canonical release. ")
	b.WriteString("Prefer recordings by the headlining artist (")
	b.WriteString(in.Artist)
	b.WriteString("). If none of the candidates is a good match for a song, return null for that song's spotify_track_id.\n\n")
	b.WriteString("Input (JSON):\n")
	b.Write(payload)
	b.WriteString("\n\nCall resolve_matches once with a decision for every ambiguous song.")
	return fmt.Sprintf("%s", b.String())
}
