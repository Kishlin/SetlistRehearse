package spotify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("loading fixture %s: %v", name, err)
	}
	return b
}

// buildTestClient wires a Client against a custom mux for the api.spotify.com
// host, and a separate mux for accounts.spotify.com (token endpoint). The
// caller provides handlers for both.
func buildTestClient(t *testing.T, cache *TokenCache, apiHandler, tokenHandler http.Handler) (*Client, *httptest.Server, *httptest.Server) {
	t.Helper()
	api := httptest.NewServer(apiHandler)
	t.Cleanup(api.Close)
	tok := httptest.NewServer(tokenHandler)
	t.Cleanup(tok.Close)

	// Reach into the package to swap the accounts URL for the token endpoint
	// used by refreshToken/exchangeCode. We do this with a transport hook.
	transport := &rewriteTransport{
		base:    http.DefaultTransport,
		fromURL: accountsBaseURL,
		toURL:   tok.URL,
	}
	hc := &http.Client{Transport: transport, Timeout: 5 * time.Second}

	auth := AuthConfig{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		RedirectURI:  "http://127.0.0.1:9999/callback",
	}
	c := NewClient(auth, cache, "", WithAPIBaseURL(api.URL), WithClientHTTPClient(hc))
	return c, api, tok
}

type rewriteTransport struct {
	base    http.RoundTripper
	fromURL string
	toURL   string
}

func (rt *rewriteTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if strings.HasPrefix(r.URL.String(), rt.fromURL) {
		u, err := url.Parse(rt.toURL + strings.TrimPrefix(r.URL.String(), rt.fromURL))
		if err != nil {
			return nil, err
		}
		r.URL = u
		r.Host = u.Host
	}
	return rt.base.RoundTrip(r)
}

func futureToken() *TokenCache {
	return &TokenCache{
		AccessToken:  "valid-access",
		RefreshToken: "valid-refresh",
		TokenType:    "Bearer",
		Scope:        strings.Join(DefaultScopes, " "),
		ExpiresAt:    time.Now().Add(time.Hour),
	}
}

func TestMe(t *testing.T) {
	var gotAuth string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/v1/me" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.Write(loadFixture(t, "me.json"))
	})
	c, _, _ := buildTestClient(t, futureToken(), api, http.NotFoundHandler())

	id, err := c.Me(context.Background())
	if err != nil {
		t.Fatalf("Me() error: %v", err)
	}
	if id != "user-pierre" {
		t.Errorf("id = %q", id)
	}
	if gotAuth != "Bearer valid-access" {
		t.Errorf("Authorization = %q", gotAuth)
	}
}

func TestSearchTrack_StructuredHit(t *testing.T) {
	var queries []string
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query().Get("q"))
		w.Write(loadFixture(t, "search_paranoid_android.json"))
	})
	c, _, _ := buildTestClient(t, futureToken(), api, http.NotFoundHandler())

	tracks, err := c.SearchTrack(context.Background(), "Radiohead", "Paranoid Android")
	if err != nil {
		t.Fatalf("SearchTrack: %v", err)
	}
	if len(tracks) != 2 {
		t.Errorf("expected 2 tracks, got %d", len(tracks))
	}
	if !tracks[1].IsLive {
		t.Errorf("expected second track to be flagged live")
	}
	if tracks[0].IsLive {
		t.Errorf("studio track should not be flagged live")
	}
	if len(queries) != 1 {
		t.Errorf("expected 1 search call (structured hit), got %d", len(queries))
	}
	if !strings.Contains(queries[0], "track:") || !strings.Contains(queries[0], "artist:") {
		t.Errorf("first query should be structured, got %q", queries[0])
	}
}

func TestSearchTrack_FallbackToPlain(t *testing.T) {
	var calls int32
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		if n == 1 {
			w.Write(loadFixture(t, "search_empty.json"))
			return
		}
		w.Write(loadFixture(t, "search_paranoid_android.json"))
	})
	c, _, _ := buildTestClient(t, futureToken(), api, http.NotFoundHandler())

	tracks, err := c.SearchTrack(context.Background(), "Radiohead", "Paranoid Android")
	if err != nil {
		t.Fatalf("SearchTrack: %v", err)
	}
	if calls != 2 {
		t.Errorf("expected 2 search calls (structured miss + plain), got %d", calls)
	}
	if len(tracks) != 2 {
		t.Errorf("expected 2 tracks from fallback, got %d", len(tracks))
	}
}

func TestCreatePlaylistAndAddTracks(t *testing.T) {
	var createBody, addBody []byte
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/users/user-pierre/playlists" && r.Method == "POST":
			createBody, _ = io.ReadAll(r.Body)
			w.Write(loadFixture(t, "create_playlist.json"))
		case r.URL.Path == "/v1/playlists/playlist-abc123/tracks" && r.Method == "POST":
			addBody, _ = io.ReadAll(r.Body)
			w.Write([]byte(`{"snapshot_id":"snap-1"}`))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	})
	c, _, _ := buildTestClient(t, futureToken(), api, http.NotFoundHandler())

	id, url, err := c.CreatePlaylist(context.Background(), "user-pierre", "Radiohead — Rehearse (2026-05-23)", "From O2 Arena 2026-05-18", false)
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if id != "playlist-abc123" {
		t.Errorf("id = %q", id)
	}
	if !strings.Contains(url, "playlist-abc123") {
		t.Errorf("url = %q", url)
	}

	var parsedCreate createPlaylistRequest
	if err := json.Unmarshal(createBody, &parsedCreate); err != nil {
		t.Fatalf("decoding create body: %v", err)
	}
	if parsedCreate.Public {
		t.Errorf("playlist should default to private")
	}
	if !strings.Contains(parsedCreate.Name, "Radiohead") {
		t.Errorf("name = %q", parsedCreate.Name)
	}

	uris := []string{"spotify:track:a", "spotify:track:b", "spotify:track:c"}
	if err := c.AddTracks(context.Background(), id, uris); err != nil {
		t.Fatalf("AddTracks: %v", err)
	}

	var parsedAdd addTracksRequest
	if err := json.Unmarshal(addBody, &parsedAdd); err != nil {
		t.Fatalf("decoding add body: %v", err)
	}
	if len(parsedAdd.URIs) != 3 {
		t.Errorf("URIs = %v, want 3", parsedAdd.URIs)
	}
}

func TestRefreshOn401(t *testing.T) {
	var apiCalls int32
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&apiCalls, 1)
		auth := r.Header.Get("Authorization")
		if n == 1 {
			if auth != "Bearer expired-access" {
				t.Errorf("first call should use old token, got %q", auth)
			}
			http.Error(w, `{"error":"expired"}`, http.StatusUnauthorized)
			return
		}
		if auth != "Bearer fresh-access" {
			t.Errorf("retry should use refreshed token, got %q", auth)
		}
		w.Write(loadFixture(t, "me.json"))
	})

	var tokenCalls int32
	tok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&tokenCalls, 1)
		if r.Method != "POST" || r.URL.Path != "/api/token" {
			t.Errorf("unexpected token request %s %s", r.Method, r.URL.Path)
		}
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" {
			t.Errorf("grant_type = %q", r.Form.Get("grant_type"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"fresh-access","token_type":"Bearer","scope":"x","expires_in":3600}`))
	})

	cache := &TokenCache{
		AccessToken:  "expired-access",
		RefreshToken: "refresh-1",
		ExpiresAt:    time.Now().Add(time.Hour),
	}
	c, _, _ := buildTestClient(t, cache, api, tok)

	if _, err := c.Me(context.Background()); err != nil {
		t.Fatalf("Me() error after 401-replay: %v", err)
	}
	if apiCalls != 2 {
		t.Errorf("apiCalls = %d, want 2", apiCalls)
	}
	if tokenCalls != 1 {
		t.Errorf("tokenCalls = %d, want 1", tokenCalls)
	}
	if c.cache.AccessToken != "fresh-access" {
		t.Errorf("cache not updated; AccessToken = %q", c.cache.AccessToken)
	}
}

func TestProactiveRefreshWhenExpired(t *testing.T) {
	var apiCalls int32
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&apiCalls, 1)
		if r.Header.Get("Authorization") != "Bearer fresh-access" {
			t.Errorf("expected fresh token, got %q", r.Header.Get("Authorization"))
		}
		w.Write(loadFixture(t, "me.json"))
	})
	tok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"access_token":"fresh-access","token_type":"Bearer","scope":"x","expires_in":3600}`))
	})

	cache := &TokenCache{
		AccessToken:  "stale-access",
		RefreshToken: "refresh-1",
		ExpiresAt:    time.Now().Add(-time.Hour),
	}
	c, _, _ := buildTestClient(t, cache, api, tok)

	if _, err := c.Me(context.Background()); err != nil {
		t.Fatalf("Me: %v", err)
	}
	if apiCalls != 1 {
		t.Errorf("apiCalls = %d, want 1 (no 401 retry)", apiCalls)
	}
}
