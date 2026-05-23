package domain

import "strings"

// MatchThreshold is the minimum score required for a heuristic match to be
// accepted without LLM fallback. Below this, the candidate goes into the
// ambiguous bucket.
const MatchThreshold = 10

var negativeTitleTerms = []string{
	"live",
	"remix",
	"acoustic version",
	"demo",
	"karaoke",
	"tribute",
}

var negativeAlbumTerms = []string{
	"live",
	"concert",
	"unplugged",
}

// ScoreCandidate scores a Spotify track candidate against a setlist song title
// and the headlining artist. Higher is better.
//
// Scoring rules (per SPECS.md §Step 4):
//   - +10 exact artist match (case-insensitive, any of the track's artists)
//   - +5  exact title match (case-insensitive, after trimming)
//   - -5  if the track title contains a "negative" term (live, remix, …)
//   - -3  if the album name contains a "negative" term (live, concert, …)
//   - +2  per popularity decile (popularity 0-100 → +0..+20)
func ScoreCandidate(songTitle string, candidate Track, artist string) int {
	score := 0

	wantTitle := strings.ToLower(strings.TrimSpace(songTitle))
	gotTitle := strings.ToLower(strings.TrimSpace(candidate.Title))
	wantArtist := strings.ToLower(strings.TrimSpace(artist))

	for _, a := range candidate.Artists {
		if strings.ToLower(strings.TrimSpace(a)) == wantArtist {
			score += 10
			break
		}
	}

	if gotTitle == wantTitle {
		score += 5
	}

	for _, term := range negativeTitleTerms {
		if strings.Contains(gotTitle, term) {
			score -= 5
			break
		}
	}

	album := strings.ToLower(candidate.Album)
	for _, term := range negativeAlbumTerms {
		if strings.Contains(album, term) {
			score -= 3
			break
		}
	}

	if candidate.Popularity > 0 {
		score += candidate.Popularity / 10 * 2
	}

	return score
}
