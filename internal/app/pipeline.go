// Package app orchestrates the end-to-end setlist-rehearse pipeline.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"sort"
	"strings"
	"time"

	"github.com/kishlin/setlist-rehearse/internal/domain"
	"github.com/kishlin/setlist-rehearse/internal/matcher"
	"github.com/kishlin/setlist-rehearse/internal/selector"
	"github.com/kishlin/setlist-rehearse/internal/setlistfm"
)

// SetlistFM is the slice of setlist.fm functionality we need.
type SetlistFM interface {
	SearchArtists(ctx context.Context, name string) ([]domain.Artist, error)
	ArtistSetlists(ctx context.Context, mbid string, page int) ([]domain.Setlist, error)
}

// SpotifyAPI is the slice of Spotify functionality the pipeline needs (search
// is consumed by the matcher, not here, so we only need the playlist mutation
// methods plus user identity).
type SpotifyAPI interface {
	Me(ctx context.Context) (string, error)
	CreatePlaylist(ctx context.Context, userID, name, description string, public bool) (playlistID, playlistURL string, err error)
	AddTracks(ctx context.Context, playlistID string, uris []string) error
}

// Selector is the slice of selector functionality we need.
type Selector interface {
	Select(ctx context.Context, candidates []domain.Setlist) (domain.Setlist, error)
}

// Matcher is the slice of matcher functionality we need.
type Matcher interface {
	Match(ctx context.Context, artist string, songs []domain.Song) ([]domain.Match, error)
}

type Deps struct {
	SetlistFM SetlistFM
	Spotify   SpotifyAPI
	Selector  Selector
	Matcher   Matcher
	Logger    *slog.Logger
	Clock     func() time.Time
	Rand      *rand.Rand
	Progress  io.Writer // stderr-style progress lines; nil suppresses
}

type Options struct {
	Artist string
	DryRun bool
}

type Result struct {
	Setlist         domain.Setlist
	Matches         []domain.Match
	MatchedTrackIDs []string
	UnmatchedTitles []string
	PlaylistName    string
	PlaylistURL     string
	DryRun          bool
}

// Run executes the full pipeline. The user-facing progress lines from the
// spec's example are written to deps.Progress when non-nil.
func Run(ctx context.Context, deps Deps, opts Options) (*Result, error) {
	if opts.Artist == "" {
		return nil, errors.New("artist name is required")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.Clock == nil {
		deps.Clock = time.Now
	}
	if deps.Rand == nil {
		deps.Rand = rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), 0))
	}

	progress(deps, "Fetching recent setlists from setlist.fm…")

	artists, err := deps.SetlistFM.SearchArtists(ctx, opts.Artist)
	if err != nil {
		if errors.Is(err, setlistfm.ErrNoMatchingArtist) {
			return nil, fmt.Errorf("no artists matching %q on setlist.fm", opts.Artist)
		}
		return nil, err
	}
	artist, err := resolveArtist(artists, opts.Artist)
	if err != nil {
		return nil, err
	}

	candidates, err := deps.SetlistFM.ArtistSetlists(ctx, artist.MBID, 1)
	if err != nil {
		return nil, err
	}
	progress(deps, fmt.Sprintf("Found %d candidate shows. Selecting best match…", len(candidates)))

	chosen, err := deps.Selector.Select(ctx, candidates)
	if err != nil {
		return nil, err
	}
	progress(deps, "Selected: "+selector.Summary(chosen))

	progress(deps, "Matching tracks on Spotify…")
	matches, err := deps.Matcher.Match(ctx, artist.Name, chosen.Songs)
	if err != nil {
		return nil, err
	}

	var matchedURIs []string
	var unmatched []string
	for i, m := range matches {
		if m.Track != nil {
			matchedURIs = append(matchedURIs, m.Track.URI)
			continue
		}
		if i < len(chosen.Songs) && !chosen.Songs[i].Tape && strings.TrimSpace(chosen.Songs[i].Title) != "" {
			unmatched = append(unmatched, chosen.Songs[i].Title)
		}
	}

	total := 0
	for _, song := range chosen.Songs {
		if song.Tape || strings.TrimSpace(song.Title) == "" {
			continue
		}
		total++
	}

	if len(unmatched) == 0 {
		progress(deps, fmt.Sprintf("%d/%d tracks matched.", len(matchedURIs), total))
	} else {
		progress(deps, fmt.Sprintf("%d/%d tracks matched (%d unmatched: %s)",
			len(matchedURIs), total, len(unmatched), strings.Join(quoted(unmatched), ", ")))
	}

	domain.Shuffle(deps.Rand, matchedURIs)

	playlistName := fmt.Sprintf("%s — Rehearse (%s)", artist.Name, deps.Clock().UTC().Format("2006-01-02"))
	description := fmt.Sprintf("Setlist from %s at %s on %s.", artist.Name, chosen.Venue, chosen.EventDate.UTC().Format("2006-01-02"))

	result := &Result{
		Setlist:         chosen,
		Matches:         matches,
		MatchedTrackIDs: matchedURIs,
		UnmatchedTitles: unmatched,
		PlaylistName:    playlistName,
		DryRun:          opts.DryRun,
	}

	if opts.DryRun {
		progress(deps, fmt.Sprintf("[dry-run] Would create playlist %q with %d shuffled tracks.", playlistName, len(matchedURIs)))
		return result, nil
	}

	userID, err := deps.Spotify.Me(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetching Spotify user: %w", err)
	}

	playlistID, playlistURL, err := deps.Spotify.CreatePlaylist(ctx, userID, playlistName, description, false)
	if err != nil {
		return nil, err
	}
	if len(matchedURIs) > 0 {
		if err := deps.Spotify.AddTracks(ctx, playlistID, matchedURIs); err != nil {
			return nil, err
		}
	}
	result.PlaylistURL = playlistURL
	progress(deps, fmt.Sprintf("Created playlist %q with %d shuffled tracks.", playlistName, len(matchedURIs)))
	progress(deps, playlistURL)
	return result, nil
}

func resolveArtist(candidates []domain.Artist, query string) (domain.Artist, error) {
	if len(candidates) == 0 {
		return domain.Artist{}, fmt.Errorf("no artists matching %q on setlist.fm", query)
	}

	queryLower := strings.ToLower(strings.TrimSpace(query))

	var exact []domain.Artist
	for _, a := range candidates {
		if strings.ToLower(a.Name) == queryLower || strings.ToLower(a.SortName) == queryLower {
			exact = append(exact, a)
		}
	}
	if len(exact) == 1 {
		return exact[0], nil
	}
	if len(exact) > 1 {
		return domain.Artist{}, ambiguousArtistError(exact)
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	// More than one fuzzy match, no exact hit — surface the top few to help the
	// user be more specific.
	sort.SliceStable(candidates, func(i, j int) bool {
		return strings.ToLower(candidates[i].Name) < strings.ToLower(candidates[j].Name)
	})
	limit := 5
	if len(candidates) < limit {
		limit = len(candidates)
	}
	return domain.Artist{}, ambiguousArtistError(candidates[:limit])
}

func ambiguousArtistError(candidates []domain.Artist) error {
	names := make([]string, 0, len(candidates))
	for _, a := range candidates {
		names = append(names, a.Name)
	}
	return fmt.Errorf("multiple artists matched; please be more specific. Candidates: %s", strings.Join(names, ", "))
}

func progress(deps Deps, msg string) {
	if deps.Progress == nil {
		return
	}
	fmt.Fprintln(deps.Progress, "→ "+msg)
}

func quoted(xs []string) []string {
	out := make([]string, len(xs))
	for i, x := range xs {
		out[i] = `"` + x + `"`
	}
	return out
}

// Compile-time interface checks against the concrete implementations.
var (
	_ Selector = (*selector.Selector)(nil)
	_ Matcher  = (*matcher.Matcher)(nil)
)
