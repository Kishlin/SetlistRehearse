package spotify

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

// SearchTrack runs a Spotify track search. It first tries the structured
// `track:"…" artist:"…"` syntax for precision, then falls back to a plain
// concatenated query if zero results come back (the structured syntax is
// brittle around parens and dashes).
func (c *Client) SearchTrack(ctx context.Context, artist, title string) ([]domain.Track, error) {
	structured := fmt.Sprintf(`track:"%s" artist:"%s"`, sanitizeForQuery(title), sanitizeForQuery(artist))
	tracks, err := c.searchRaw(ctx, structured)
	if err != nil {
		return nil, err
	}
	if len(tracks) > 0 {
		return tracks, nil
	}

	plain := strings.TrimSpace(title + " " + artist)
	return c.searchRaw(ctx, plain)
}

func (c *Client) searchRaw(ctx context.Context, q string) ([]domain.Track, error) {
	v := url.Values{}
	v.Set("q", q)
	v.Set("type", "track")
	v.Set("limit", "5")

	var resp searchResponse
	if err := c.getJSON(ctx, "/v1/search?"+v.Encode(), &resp); err != nil {
		return nil, fmt.Errorf("spotify search: %w", err)
	}

	out := make([]domain.Track, 0, len(resp.Tracks.Items))
	for _, t := range resp.Tracks.Items {
		out = append(out, t.toDomain())
	}
	return out, nil
}

// sanitizeForQuery strips characters that confuse the structured search parser.
// We keep it conservative — only removing double-quotes, which would break the
// surrounding quoting.
func sanitizeForQuery(s string) string {
	return strings.ReplaceAll(s, `"`, ``)
}
