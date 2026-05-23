// Package setlistfm is a thin client for the setlist.fm REST API.
package setlistfm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

const (
	defaultBaseURL   = "https://api.setlist.fm/rest"
	defaultUserAgent = "setlist-rehearse/0.1 (+https://github.com/kishlin/setlist-rehearse)"
	requestTimeout   = 10 * time.Second
	maxRetries       = 3
	initialBackoff   = 1 * time.Second
)

// ErrNoMatchingArtist is returned by SearchArtists when the search returns no
// candidates. Callers should surface a friendly "no artists matching '…'"
// message.
var ErrNoMatchingArtist = errors.New("no artists matched query")

type Client struct {
	apiKey    string
	baseURL   string
	userAgent string
	http      *http.Client
}

type Option func(*Client)

func WithBaseURL(u string) Option          { return func(c *Client) { c.baseURL = u } }
func WithHTTPClient(h *http.Client) Option { return func(c *Client) { c.http = h } }
func WithUserAgent(s string) Option        { return func(c *Client) { c.userAgent = s } }

func New(apiKey string, opts ...Option) *Client {
	c := &Client{
		apiKey:    apiKey,
		baseURL:   defaultBaseURL,
		userAgent: defaultUserAgent,
		http:      &http.Client{Timeout: requestTimeout},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// SearchArtists resolves a free-text artist name to candidates. If multiple
// candidates are returned the caller is responsible for disambiguation.
func (c *Client) SearchArtists(ctx context.Context, name string) ([]domain.Artist, error) {
	q := url.Values{}
	q.Set("artistName", name)
	q.Set("sort", "relevance")

	var resp artistsResponse
	if err := c.doJSON(ctx, "GET", "/1.0/search/artists?"+q.Encode(), &resp); err != nil {
		return nil, fmt.Errorf("searching artists: %w", err)
	}

	if len(resp.Artist) == 0 {
		return nil, ErrNoMatchingArtist
	}

	out := make([]domain.Artist, 0, len(resp.Artist))
	for _, a := range resp.Artist {
		if a.MBID == "" {
			continue
		}
		out = append(out, a.toDomain())
	}
	if len(out) == 0 {
		return nil, ErrNoMatchingArtist
	}
	return out, nil
}

// ArtistSetlists fetches one page of setlists for an artist. Page 1 returns the
// most recent ~20 entries.
func (c *Client) ArtistSetlists(ctx context.Context, mbid string, page int) ([]domain.Setlist, error) {
	if page < 1 {
		page = 1
	}
	q := url.Values{}
	q.Set("p", fmt.Sprintf("%d", page))

	var resp setlistsResponse
	path := fmt.Sprintf("/1.0/artist/%s/setlists?%s", url.PathEscape(mbid), q.Encode())
	if err := c.doJSON(ctx, "GET", path, &resp); err != nil {
		return nil, fmt.Errorf("fetching setlists for %s: %w", mbid, err)
	}

	out := make([]domain.Setlist, 0, len(resp.Setlist))
	for _, s := range resp.Setlist {
		d, err := s.toDomain()
		if err != nil {
			// Skip malformed entries rather than failing the whole page.
			continue
		}
		out = append(out, d)
	}
	return out, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, out any) error {
	body, err := c.do(ctx, method, path)
	if err != nil {
		return err
	}
	defer body.Close()
	if err := json.NewDecoder(body).Decode(out); err != nil {
		return fmt.Errorf("decoding response: %w", err)
	}
	return nil
}

func (c *Client) do(ctx context.Context, method, path string) (io.ReadCloser, error) {
	var lastErr error
	backoff := initialBackoff
	for attempt := 1; attempt <= maxRetries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("x-api-key", c.apiKey)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", c.userAgent)

		resp, err := c.http.Do(req)
		if err != nil {
			lastErr = err
			if !sleepWithCtx(ctx, backoff) {
				return nil, ctx.Err()
			}
			backoff *= 2
			continue
		}

		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			lastErr = fmt.Errorf("setlist.fm returned %d", resp.StatusCode)
			if attempt == maxRetries {
				break
			}
			if !sleepWithCtx(ctx, backoff) {
				return nil, ctx.Err()
			}
			backoff *= 2
			continue
		}

		if resp.StatusCode >= 400 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
			resp.Body.Close()
			return nil, fmt.Errorf("setlist.fm returned %d: %s", resp.StatusCode, string(b))
		}

		return resp.Body, nil
	}
	return nil, fmt.Errorf("setlist.fm request failed after %d attempts: %w", maxRetries, lastErr)
}

func sleepWithCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
