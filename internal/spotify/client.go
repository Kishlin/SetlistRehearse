package spotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"
)

const (
	defaultAPIBaseURL = "https://api.spotify.com"
	clientTimeout     = 10 * time.Second
	maxRetryAttempts  = 3
	maxRetryAfter     = 30 * time.Second
)

// Client is a small Spotify Web API client that handles token refresh
// (proactive + 401-replay-once) and 429 Retry-After backoff.
type Client struct {
	auth      AuthConfig
	cache     *TokenCache
	cachePath string
	apiBase   string
	http      *http.Client
	now       func() time.Time
	mu        sync.Mutex
}

type ClientOption func(*Client)

func WithAPIBaseURL(u string) ClientOption             { return func(c *Client) { c.apiBase = u } }
func WithClientHTTPClient(h *http.Client) ClientOption { return func(c *Client) { c.http = h } }
func WithClock(fn func() time.Time) ClientOption       { return func(c *Client) { c.now = fn } }

// NewClient builds a Client from an existing token cache. Callers are
// responsible for ensuring the cache exists (e.g. by running InitialAuthFlow
// first). Use Open to load-or-auth in one call.
func NewClient(auth AuthConfig, cache *TokenCache, cachePath string, opts ...ClientOption) *Client {
	c := &Client{
		auth:      auth,
		cache:     cache,
		cachePath: cachePath,
		apiBase:   defaultAPIBaseURL,
		http:      &http.Client{Timeout: clientTimeout},
		now:       time.Now,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Open loads the token cache from cachePath, runs InitialAuthFlow if it is
// missing, persists the resulting cache, and returns a ready Client.
func Open(ctx context.Context, auth AuthConfig, cachePath string, opts ...ClientOption) (*Client, error) {
	cache, err := LoadTokenCache(cachePath)
	if errors.Is(err, ErrNoTokenCache) {
		cache, err = InitialAuthFlow(ctx, auth)
		if err != nil {
			return nil, err
		}
		if err := SaveTokenCache(cachePath, cache); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	return NewClient(auth, cache, cachePath, opts...), nil
}

// Me returns the authenticated user's ID.
func (c *Client) Me(ctx context.Context) (string, error) {
	var m meResponse
	if err := c.getJSON(ctx, "/v1/me", &m); err != nil {
		return "", fmt.Errorf("fetching current user: %w", err)
	}
	return m.ID, nil
}

type createPlaylistRequest struct {
	Name        string `json:"name"`
	Public      bool   `json:"public"`
	Description string `json:"description,omitempty"`
}

// CreatePlaylist creates a playlist for userID and returns (playlistID,
// publicURL).
func (c *Client) CreatePlaylist(ctx context.Context, userID, name, description string, public bool) (string, string, error) {
	body, err := json.Marshal(createPlaylistRequest{Name: name, Public: public, Description: description})
	if err != nil {
		return "", "", err
	}

	var resp createPlaylistResponse
	path := fmt.Sprintf("/v1/users/%s/playlists", userID)
	if err := c.postJSON(ctx, path, bytes.NewReader(body), &resp); err != nil {
		return "", "", fmt.Errorf("creating playlist: %w", err)
	}
	url := resp.ExternalURLs.Spotify
	if url == "" && resp.ID != "" {
		url = "https://open.spotify.com/playlist/" + resp.ID
	}
	return resp.ID, url, nil
}

type addTracksRequest struct {
	URIs []string `json:"uris"`
}

// AddTracks appends URIs (in order) to playlistID. Chunks into 100-URI batches
// per Spotify's documented limit.
func (c *Client) AddTracks(ctx context.Context, playlistID string, uris []string) error {
	const batchSize = 100
	for start := 0; start < len(uris); start += batchSize {
		end := start + batchSize
		if end > len(uris) {
			end = len(uris)
		}
		body, err := json.Marshal(addTracksRequest{URIs: uris[start:end]})
		if err != nil {
			return err
		}
		path := fmt.Sprintf("/v1/playlists/%s/tracks", playlistID)
		var out struct {
			SnapshotID string `json:"snapshot_id"`
		}
		if err := c.postJSON(ctx, path, bytes.NewReader(body), &out); err != nil {
			return fmt.Errorf("adding tracks (batch starting %d): %w", start, err)
		}
	}
	return nil
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	body, err := c.do(ctx, "GET", path, nil)
	if err != nil {
		return err
	}
	defer body.Close()
	return json.NewDecoder(body).Decode(out)
}

func (c *Client) postJSON(ctx context.Context, path string, body io.Reader, out any) error {
	respBody, err := c.do(ctx, "POST", path, body)
	if err != nil {
		return err
	}
	defer respBody.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, respBody)
		return nil
	}
	return json.NewDecoder(respBody).Decode(out)
}

// do issues a request with the auth header, refreshing the access token if it
// has expired (proactive) or if Spotify returns 401 (replay once). Honors 429
// Retry-After up to maxRetryAttempts.
func (c *Client) do(ctx context.Context, method, path string, body io.Reader) (io.ReadCloser, error) {
	if err := c.ensureFreshToken(ctx); err != nil {
		return nil, err
	}

	var bodyBytes []byte
	if body != nil {
		b, err := io.ReadAll(body)
		if err != nil {
			return nil, err
		}
		bodyBytes = b
	}

	refreshed := false
	for attempt := 1; attempt <= maxRetryAttempts; attempt++ {
		req, err := c.buildRequest(ctx, method, path, bodyBytes)
		if err != nil {
			return nil, err
		}
		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}

		switch {
		case resp.StatusCode == http.StatusUnauthorized && !refreshed:
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if err := c.refresh(ctx); err != nil {
				return nil, fmt.Errorf("token refresh after 401: %w", err)
			}
			refreshed = true
			continue

		case resp.StatusCode == http.StatusTooManyRequests:
			wait := parseRetryAfter(resp.Header.Get("Retry-After"))
			if wait > maxRetryAfter {
				wait = maxRetryAfter
			}
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if attempt == maxRetryAttempts {
				return nil, fmt.Errorf("spotify rate-limited (429); retries exhausted")
			}
			if !sleepCtx(ctx, wait) {
				return nil, ctx.Err()
			}
			continue

		case resp.StatusCode >= 400:
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
			resp.Body.Close()
			return nil, fmt.Errorf("spotify %s %s returned %d: %s", method, path, resp.StatusCode, string(raw))

		default:
			return resp.Body, nil
		}
	}
	return nil, fmt.Errorf("spotify request to %s failed after %d attempts", path, maxRetryAttempts)
}

func (c *Client) buildRequest(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.apiBase+path, reader)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	token := c.cache.AccessToken
	c.mu.Unlock()
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}

func (c *Client) ensureFreshToken(ctx context.Context) error {
	c.mu.Lock()
	expired := c.cache.Expired(c.now())
	c.mu.Unlock()
	if !expired {
		return nil
	}
	return c.refresh(ctx)
}

func (c *Client) refresh(ctx context.Context) error {
	c.mu.Lock()
	refresh := c.cache.RefreshToken
	c.mu.Unlock()

	if refresh == "" {
		return errors.New("no refresh token available; delete the token cache and re-run to re-authorize")
	}

	newTok, err := refreshToken(ctx, c.http, c.auth, refresh)
	if err != nil {
		return err
	}

	c.mu.Lock()
	c.cache = newTok
	c.mu.Unlock()

	if c.cachePath != "" {
		if err := SaveTokenCache(c.cachePath, newTok); err != nil {
			return fmt.Errorf("persisting refreshed token: %w", err)
		}
	}
	return nil
}

func parseRetryAfter(h string) time.Duration {
	if h == "" {
		return 2 * time.Second
	}
	if n, err := strconv.Atoi(h); err == nil {
		return time.Duration(n) * time.Second
	}
	return 2 * time.Second
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
