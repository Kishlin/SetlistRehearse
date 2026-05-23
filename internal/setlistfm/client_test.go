package setlistfm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func mustLoadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("loading fixture %s: %v", name, err)
	}
	return b
}

func newTestClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	c := New("test-api-key", WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	return c, srv
}

func TestSearchArtists_Success(t *testing.T) {
	var gotAPIKey, gotAccept string
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		gotAPIKey = r.Header.Get("x-api-key")
		gotAccept = r.Header.Get("Accept")
		if r.URL.Path != "/1.0/search/artists" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		if got := r.URL.Query().Get("artistName"); got != "Radiohead" {
			t.Errorf("artistName = %q, want Radiohead", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(mustLoadFixture(t, "search_artists_radiohead.json"))
	})

	artists, err := c.SearchArtists(context.Background(), "Radiohead")
	if err != nil {
		t.Fatalf("SearchArtists() error: %v", err)
	}
	if gotAPIKey != "test-api-key" {
		t.Errorf("x-api-key header = %q", gotAPIKey)
	}
	if gotAccept != "application/json" {
		t.Errorf("Accept header = %q", gotAccept)
	}
	if len(artists) != 1 || artists[0].Name != "Radiohead" {
		t.Errorf("got %+v, want one Radiohead", artists)
	}
	if artists[0].MBID != "a74b1b7f-71a5-4011-9441-d0b5e4122711" {
		t.Errorf("unexpected MBID %q", artists[0].MBID)
	}
}

func TestSearchArtists_NoResults(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write(mustLoadFixture(t, "search_artists_empty.json"))
	})

	_, err := c.SearchArtists(context.Background(), "asdfqwerty")
	if !errors.Is(err, ErrNoMatchingArtist) {
		t.Errorf("expected ErrNoMatchingArtist, got %v", err)
	}
}

func TestArtistSetlists_ParsesDatesAndSongs(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		want := "/1.0/artist/a74b1b7f-71a5-4011-9441-d0b5e4122711/setlists"
		if r.URL.Path != want {
			t.Errorf("path = %q, want %q", r.URL.Path, want)
		}
		if got := r.URL.Query().Get("p"); got != "1" {
			t.Errorf("page param = %q, want 1", got)
		}
		w.Write(mustLoadFixture(t, "artist_setlists_radiohead.json"))
	})

	setlists, err := c.ArtistSetlists(context.Background(), "a74b1b7f-71a5-4011-9441-d0b5e4122711", 1)
	if err != nil {
		t.Fatalf("ArtistSetlists() error: %v", err)
	}
	if len(setlists) != 3 {
		t.Fatalf("got %d setlists, want 3", len(setlists))
	}

	first := setlists[0]
	wantDate := time.Date(2026, 5, 18, 0, 0, 0, 0, time.UTC)
	if !first.EventDate.Equal(wantDate) {
		t.Errorf("first.EventDate = %s, want %s", first.EventDate, wantDate)
	}
	if first.Venue != "O2 Arena" || first.City != "London" {
		t.Errorf("venue parsing wrong: %+v", first)
	}
	if first.TourName != "Spring Tour 2026" {
		t.Errorf("tour name = %q", first.TourName)
	}
	if len(first.Songs) != 7 {
		t.Errorf("song count = %d, want 7", len(first.Songs))
	}
	if !first.Songs[0].Tape {
		t.Errorf("first song should be tape, got %+v", first.Songs[0])
	}

	playable := first.PlayableSongs()
	if len(playable) != 6 {
		t.Errorf("PlayableSongs count = %d, want 6", len(playable))
	}

	// Third setlist has no tour.
	third := setlists[2]
	if third.TourName != "" {
		t.Errorf("third tour name should be empty, got %q", third.TourName)
	}
}

func TestArtistSetlists_RetriesOn5xx(t *testing.T) {
	calls := 0
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 3 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Write(mustLoadFixture(t, "artist_setlists_radiohead.json"))
	})

	// Speed up backoff for the test.
	c.http = &http.Client{Timeout: 5 * time.Second}

	setlists, err := c.ArtistSetlists(context.Background(), "any-mbid", 1)
	if err != nil {
		t.Fatalf("ArtistSetlists() error after retries: %v", err)
	}
	if calls != 3 {
		t.Errorf("calls = %d, want 3", calls)
	}
	if len(setlists) != 3 {
		t.Errorf("len(setlists) = %d, want 3", len(setlists))
	}
}

func TestArtistSetlists_FailsAfterRetriesExhausted(t *testing.T) {
	calls := 0
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadGateway)
	})

	_, err := c.ArtistSetlists(context.Background(), "any-mbid", 1)
	if err == nil {
		t.Fatal("expected error after exhausting retries")
	}
	if calls != maxRetries {
		t.Errorf("calls = %d, want %d", calls, maxRetries)
	}
}

func TestArtistSetlists_4xxNoRetry(t *testing.T) {
	calls := 0
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		http.Error(w, `{"error":"bad request"}`, http.StatusBadRequest)
	})

	_, err := c.ArtistSetlists(context.Background(), "any-mbid", 1)
	if err == nil {
		t.Fatal("expected error on 400")
	}
	if calls != 1 {
		t.Errorf("calls = %d, want 1 (no retry on 4xx)", calls)
	}
}
