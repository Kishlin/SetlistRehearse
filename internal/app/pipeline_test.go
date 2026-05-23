package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

type fakeSetlistFM struct {
	artists  []domain.Artist
	setlists []domain.Setlist
	err      error
}

func (f *fakeSetlistFM) SearchArtists(_ context.Context, _ string) ([]domain.Artist, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.artists, nil
}
func (f *fakeSetlistFM) ArtistSetlists(_ context.Context, _ string, _ int) ([]domain.Setlist, error) {
	return f.setlists, nil
}

type fakeSelector struct {
	pick domain.Setlist
	err  error
}

func (f *fakeSelector) Select(_ context.Context, _ []domain.Setlist) (domain.Setlist, error) {
	if f.err != nil {
		return domain.Setlist{}, f.err
	}
	return f.pick, nil
}

type fakeMatcher struct {
	matches []domain.Match
}

func (f *fakeMatcher) Match(_ context.Context, _ string, songs []domain.Song) ([]domain.Match, error) {
	if f.matches != nil {
		return f.matches, nil
	}
	out := make([]domain.Match, len(songs))
	for i, s := range songs {
		if s.Tape || strings.TrimSpace(s.Title) == "" {
			out[i] = domain.Match{SetlistSongIndex: i}
			continue
		}
		t := domain.Track{ID: "id-" + s.Title, URI: "spotify:track:id-" + s.Title}
		out[i] = domain.Match{SetlistSongIndex: i, Track: &t, Source: domain.MatchHeuristic}
	}
	return out, nil
}

type fakeSpotify struct {
	userID         string
	createCalled   bool
	addCalled      bool
	gotName        string
	gotDescription string
	gotURIs        []string
	playlistID     string
	playlistURL    string
}

func (f *fakeSpotify) Me(_ context.Context) (string, error) {
	return f.userID, nil
}
func (f *fakeSpotify) CreatePlaylist(_ context.Context, _, name, description string, _ bool) (string, string, error) {
	f.createCalled = true
	f.gotName = name
	f.gotDescription = description
	return f.playlistID, f.playlistURL, nil
}
func (f *fakeSpotify) AddTracks(_ context.Context, _ string, uris []string) error {
	f.addCalled = true
	f.gotURIs = append(f.gotURIs, uris...)
	return nil
}

func sampleSetlist() domain.Setlist {
	return domain.Setlist{
		ID:         "show-1",
		ArtistName: "Radiohead",
		EventDate:  time.Date(2026, 5, 18, 0, 0, 0, 0, time.UTC),
		Venue:      "O2 Arena",
		City:       "London",
		Country:    "United Kingdom",
		TourName:   "Spring Tour 2026",
		Songs: []domain.Song{
			{Title: "Intro Tape", Tape: true},
			{Title: "Daydreaming"},
			{Title: "Paranoid Android"},
			{Title: "Karma Police"},
			{Title: "Idioteque"},
			{Title: "Creep"},
		},
	}
}

func fixedClock() time.Time {
	return time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC)
}

func TestRun_DryRunSkipsPlaylistCreation(t *testing.T) {
	sp := &fakeSpotify{userID: "user-1", playlistID: "p-1", playlistURL: "https://open.spotify.com/playlist/p-1"}
	deps := Deps{
		SetlistFM: &fakeSetlistFM{artists: []domain.Artist{{Name: "Radiohead", MBID: "mbid-1"}}, setlists: []domain.Setlist{sampleSetlist()}},
		Spotify:   sp,
		Selector:  &fakeSelector{pick: sampleSetlist()},
		Matcher:   &fakeMatcher{},
		Logger:    slog.New(slog.NewTextHandler(new(bytes.Buffer), nil)),
		Clock:     fixedClock,
		Rand:      rand.New(rand.NewPCG(1, 1)),
	}

	res, err := Run(context.Background(), deps, Options{Artist: "Radiohead", DryRun: true})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if sp.createCalled || sp.addCalled {
		t.Errorf("dry-run should not create playlist or add tracks (create=%v add=%v)", sp.createCalled, sp.addCalled)
	}
	if !res.DryRun {
		t.Errorf("result.DryRun should be true")
	}
	if !strings.Contains(res.PlaylistName, "Radiohead") || !strings.Contains(res.PlaylistName, "2026-05-23") {
		t.Errorf("playlist name = %q", res.PlaylistName)
	}
	if len(res.MatchedTrackIDs) != 5 {
		t.Errorf("matched count = %d, want 5 (6 songs minus the tape)", len(res.MatchedTrackIDs))
	}
}

func TestRun_FullPipelineCreatesPlaylist(t *testing.T) {
	sp := &fakeSpotify{userID: "user-1", playlistID: "p-1", playlistURL: "https://open.spotify.com/playlist/p-1"}
	progress := new(bytes.Buffer)
	deps := Deps{
		SetlistFM: &fakeSetlistFM{artists: []domain.Artist{{Name: "Radiohead", MBID: "mbid-1"}}, setlists: []domain.Setlist{sampleSetlist()}},
		Spotify:   sp,
		Selector:  &fakeSelector{pick: sampleSetlist()},
		Matcher:   &fakeMatcher{},
		Logger:    slog.New(slog.NewTextHandler(new(bytes.Buffer), nil)),
		Clock:     fixedClock,
		Rand:      rand.New(rand.NewPCG(1, 1)),
		Progress:  progress,
	}

	res, err := Run(context.Background(), deps, Options{Artist: "Radiohead"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !sp.createCalled || !sp.addCalled {
		t.Errorf("expected playlist creation and track addition (create=%v add=%v)", sp.createCalled, sp.addCalled)
	}
	if res.PlaylistURL != sp.playlistURL {
		t.Errorf("PlaylistURL = %q, want %q", res.PlaylistURL, sp.playlistURL)
	}
	if len(sp.gotURIs) != 5 {
		t.Errorf("AddTracks got %d URIs, want 5", len(sp.gotURIs))
	}
	if !strings.Contains(sp.gotName, "Rehearse") {
		t.Errorf("playlist name lacks 'Rehearse': %q", sp.gotName)
	}
	for _, want := range []string{"Found", "Selected", "Matching", "Created playlist"} {
		if !strings.Contains(progress.String(), want) {
			t.Errorf("progress missing %q\noutput:\n%s", want, progress.String())
		}
	}
}

func TestResolveArtist_SingleHit(t *testing.T) {
	got, err := resolveArtist([]domain.Artist{{Name: "Radiohead", MBID: "x"}}, "Radiohead")
	if err != nil {
		t.Fatalf("resolveArtist: %v", err)
	}
	if got.Name != "Radiohead" {
		t.Errorf("got %q", got.Name)
	}
}

func TestResolveArtist_ExactAmongMany(t *testing.T) {
	got, err := resolveArtist([]domain.Artist{
		{Name: "Radiohead Tribute", MBID: "a"},
		{Name: "Radiohead", MBID: "b"},
	}, "Radiohead")
	if err != nil {
		t.Fatalf("resolveArtist: %v", err)
	}
	if got.MBID != "b" {
		t.Errorf("expected exact 'Radiohead' (MBID b), got %q", got.MBID)
	}
}

func TestResolveArtist_AmbiguousErrors(t *testing.T) {
	_, err := resolveArtist([]domain.Artist{
		{Name: "Radiohead Tribute", MBID: "a"},
		{Name: "Radiohead Covers", MBID: "b"},
	}, "Radiohead")
	if err == nil {
		t.Fatal("expected ambiguous error")
	}
	if !strings.Contains(err.Error(), "multiple") {
		t.Errorf("unhelpful error: %v", err)
	}
}

func TestRun_NoArtistMatchFriendlyError(t *testing.T) {
	deps := Deps{
		SetlistFM: &fakeSetlistFM{err: errors.New("no artists matched query")},
	}
	_, err := Run(context.Background(), deps, Options{Artist: "asdfqwerty"})
	if err == nil {
		t.Fatal("expected error")
	}
}
