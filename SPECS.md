# Setlist Rehearse — Project Spec

## Overview

A Go CLI tool that builds a shuffled Spotify playlist from a band's most recent representative setlist on setlist.fm. Used to rehearse songs before a live show without memorizing the setlist order.

## User workflow

```
$ setlist-rehearse "Radiohead"
→ Fetching recent setlists from setlist.fm...
→ Found 8 candidate shows. Selecting best match...
→ Selected: 2026-05-18 — O2 Arena, London (22 songs)
→ Matching tracks on Spotify...
→ 21/22 tracks matched (1 unmatched: "New Unreleased Song")
→ Created playlist "Radiohead — Rehearse (2026-05-23)" with 21 shuffled tracks.
→ https://open.spotify.com/playlist/...
```

A `--dry-run` flag should print what would happen without creating the playlist.

## Architecture

Single Go module, CLI entry point, clean separation of concerns. Hexagonal-style: domain logic in the center, external APIs (setlist.fm, Spotify, LLM) behind ports.

```
cmd/setlist-rehearse/main.go      # CLI entry, flag parsing
internal/
  domain/                         # Pure types: Setlist, Song, Track, Match
  setlistfm/                      # setlist.fm API client (adapter)
  spotify/                        # Spotify Web API client + OAuth (adapter)
  llm/                            # LLM client interface + Anthropic impl (adapter)
  selector/                       # Setlist selection logic (uses LLM port)
  matcher/                        # Spotify track matching (heuristic + LLM fallback)
  app/                            # Orchestration: wires ports, runs pipeline
config/
  config.go                       # Env var loading
```

The `domain` package has no external dependencies. `selector` and `matcher` depend only on `domain` and on port *interfaces*, not concrete clients. Concrete clients (`setlistfm`, `spotify`, `llm`) implement those interfaces and are wired in `app`.

## External dependencies

- **setlist.fm REST API** — https://api.setlist.fm/docs/1.0/index.html
  - Auth: API key in `x-api-key` header. Get one at https://api.setlist.fm/docs/1.0/index.html (free, instant).
  - Relevant endpoints:
    - `GET /1.0/search/artists?artistName={name}` — resolve artist to MBID
    - `GET /1.0/artist/{mbid}/setlists` — paginated list of setlists, newest first
- **Spotify Web API** — https://developer.spotify.com/documentation/web-api
  - Auth: OAuth2 Authorization Code flow (user-scoped — we're modifying their playlists).
  - Required scopes: `playlist-modify-private`, `playlist-modify-public`, `user-read-private`.
  - Relevant endpoints:
    - `GET /v1/search?q=...&type=track`
    - `GET /v1/me`
    - `POST /v1/users/{user_id}/playlists`
    - `POST /v1/playlists/{playlist_id}/tracks`
- **Anthropic API** — https://docs.anthropic.com/en/api/getting-started
  - Use the official Go SDK: `github.com/anthropics/anthropic-sdk-go`
  - Model: `claude-sonnet-4-6` (cheap, plenty smart for these tasks). Make the model name a config value, don't hardcode.

## Configuration

All via environment variables, loaded once at startup. Fail fast if any required var is missing.

```
SETLISTFM_API_KEY       required
SPOTIFY_CLIENT_ID       required
SPOTIFY_CLIENT_SECRET   required
SPOTIFY_REDIRECT_URI    default: http://localhost:8888/callback
ANTHROPIC_API_KEY       required
LLM_MODEL               default: claude-sonnet-4-6
```

OAuth tokens for Spotify are cached locally in `~/.config/setlist-rehearse/spotify-token.json` (refresh token persisted, access token refreshed on demand).

## Pipeline detail

### Step 1: Resolve artist

Call setlist.fm artist search. If multiple matches, pick the one with the highest `tmid`/`sortName` match to the user input. If still ambiguous, list candidates and exit with an error asking the user to be more specific. Don't prompt interactively — keep it scriptable.

### Step 2: Fetch candidate setlists

Fetch the first page (last 20 setlists) of the artist's setlists from setlist.fm. Each setlist has: `eventDate`, `venue`, `tour.name`, `sets.set[].song[].name`.

Pre-filter (cheap rules, before any LLM call):
- Discard setlists with fewer than 5 songs (likely incomplete / radio appearance / encore-only entry).
- Discard setlists older than 90 days (probably not "current tour" anymore).
- If a `tour.name` is present on most recent setlists, prefer setlists from that same tour.

If 1 candidate remains after pre-filter → use it directly, skip the LLM call.
If 0 candidates remain → relax the pre-filter (drop the date constraint) and retry. If still 0, exit with an error.
If 2+ candidates remain → LLM selection (step 3).

### Step 3: LLM setlist selection

Use Anthropic tool use with **forced tool choice** to guarantee structured output. Define a `pick_setlist` tool:

```json
{
  "name": "pick_setlist",
  "description": "Select the most representative recent headlining show",
  "input_schema": {
    "type": "object",
    "properties": {
      "index": {
        "type": "integer",
        "description": "0-based index of the chosen setlist"
      },
      "reason": {
        "type": "string",
        "description": "Brief reason for the choice (for logging)"
      }
    },
    "required": ["index", "reason"]
  }
}
```

Set `tool_choice: {"type": "tool", "name": "pick_setlist"}`. The model can ONLY respond by calling this tool.

Prompt content: a compact JSON of candidates with `{index, date, venue, tour, song_count, songs: [titles]}` and an instruction to pick the most representative recent full headlining show, avoiding festivals/radio sessions/incomplete entries.

Validate `0 <= index < len(candidates)` before using. If invalid, retry once, then fall back to "newest setlist with most songs."

### Step 4: Spotify track matching

For each song in the chosen setlist:

1. **Heuristic pass** (no LLM): Search Spotify with `track:"{title}" artist:"{artist}"`. From top 5 results, score each:
   - +10 if exact artist match (case-insensitive)
   - +5 if exact title match
   - -5 if title contains "live", "remix", "acoustic version", "demo", "karaoke", "tribute"
   - -3 if album name contains "live", "concert", "unplugged"
   - +2 per popularity decile (Spotify popularity 0-100)
   - Pick highest score if > threshold (say 10), otherwise mark as ambiguous.

2. **LLM fallback for ambiguous matches**: Batch all ambiguous songs into one call. Provide each song's setlist title and the top 5 Spotify candidates (id, title, album, artists, is_live flag). Use a forced-tool-choice schema returning `[{setlist_song_index, spotify_track_id_or_null}]`. `null` means "no good match, skip".

3. Collect successfully matched Spotify track IDs in **setlist order first**, then shuffle.

### Step 5: Shuffle

In-memory Fisher-Yates with `math/rand/v2`. No need for the copy-paste-delete dance from the original workflow — playlist order is determined by the order we POST tracks, not by date-added.

### Step 6: Create & populate playlist

- `POST /v1/users/{me}/playlists` with name `"{Artist} — Rehearse ({YYYY-MM-DD})"`, description mentioning source setlist date+venue, `public: false`.
- `POST /v1/playlists/{id}/tracks` with the shuffled track URIs (max 100 per request — for a setlist this is one request).
- Print the playlist URL.

## Error handling

- All external API calls: timeouts (10s default), retries with exponential backoff for 5xx and 429 (respect `Retry-After` header for Spotify).
- LLM calls: 1 retry on schema validation failure, then deterministic fallback.
- Surface meaningful errors to the user. No bare `err.Error()` dumps.

## Testing

- `domain` package: unit tests for any scoring/shuffling logic.
- Adapters: table-driven tests with `httptest.Server` mocking responses. Capture a few real setlist.fm and Spotify responses as fixtures (sanitize keys).
- `selector` and `matcher`: tested against mock LLM port. Don't hit real APIs in tests.
- Integration test (optional, gated behind a `-integration` flag): one end-to-end run against real APIs with a well-known artist.

## Code style / conventions

- Idiomatic Go. `gofmt`, `go vet`, `staticcheck` clean.
- Errors wrapped with `fmt.Errorf("doing X: %w", err)`.
- Context propagation everywhere (`ctx context.Context` as first arg).
- No global state except in `main`.
- Interfaces defined in the package that *consumes* them (e.g. `selector` defines the `LLM` interface it needs, `llm` package provides a concrete impl).
- Logging via `log/slog` with structured fields.

## Out of scope (for v1)

- Multiple shows in a tour blended together
- Detecting that a song is unreleased and finding a fan recording
- Web UI
- Cron / scheduled mode (just run it manually a few days before the show)
- Multi-artist playlists

## Deliverables

1. Working `setlist-rehearse` binary.
2. `README.md` with setup instructions (how to get each API key, OAuth dance walkthrough on first run).
3. Example `.env.example` file.
4. Tests passing on `go test ./...`.

## Implementation order (suggested)

1. Domain types + project skeleton.
2. setlist.fm client (easy, read-only, no auth dance).
3. Spotify OAuth + read-only endpoints (search, me).
4. Heuristic matcher with hardcoded test setlist.
5. LLM port + Anthropic adapter with one tool (start with `pick_setlist`).
6. Selector wiring.
7. Spotify playlist creation + track adding.
8. Pipeline orchestration in `app`.
9. CLI flags, config loading, error UX polish.
10. README + tests.
