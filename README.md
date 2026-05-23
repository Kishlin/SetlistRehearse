# setlist-rehearse

A small Go CLI that builds a **shuffled** Spotify playlist from a band's most
recent representative setlist on setlist.fm. Use it to rehearse the songs
before a show without memorizing the setlist order.

```
$ setlist-rehearse "Radiohead"
→ Fetching recent setlists from setlist.fm…
→ Found 8 candidate shows. Selecting best match…
→ Selected: 2026-05-18 — O2 Arena, London (22 songs)
→ Matching tracks on Spotify…
→ 21/22 tracks matched (1 unmatched: "New Unreleased Song")
→ Created playlist "Radiohead — Rehearse (2026-05-23)" with 21 shuffled tracks.
→ https://open.spotify.com/playlist/…
```

## Install

```sh
go install github.com/kishlin/setlist-rehearse/cmd/setlist-rehearse@latest
```

Or from a local checkout:

```sh
go build -o setlist-rehearse ./cmd/setlist-rehearse
```

## Setup

Copy `.env.example` to `.env` and fill it in, then source it (`set -a;
source .env; set +a`) — or export the variables your usual way.

### setlist.fm

1. Create an account at <https://www.setlist.fm/signup>.
2. Apply for an API key at <https://www.setlist.fm/settings/api>. Approval
   is instant for personal use.
3. Set `SETLISTFM_API_KEY`.

### Spotify

1. Create an app in the [Spotify Developer Dashboard](https://developer.spotify.com/dashboard).
2. Open the app's **Settings** and add `http://127.0.0.1:8888/callback` to the
   **Redirect URIs** list. **The match must be byte-exact**, including the
   trailing `/callback`. `localhost` and `127.0.0.1` are NOT interchangeable as
   far as Spotify's validator is concerned — use whichever one you put in
   `SPOTIFY_REDIRECT_URI`.
3. Save the Client ID and Client Secret into `SPOTIFY_CLIENT_ID` and
   `SPOTIFY_CLIENT_SECRET`.

The first time you run `setlist-rehearse`, it prints an authorize URL to your
terminal. Open it in a browser, click "Agree", and Spotify will redirect to
your local callback. The tool captures the code, exchanges it for an access +
refresh token, and stores them at:

```
~/.config/setlist-rehearse/spotify-token.json   (chmod 600)
```

Subsequent runs reuse the refresh token transparently. If the token cache
becomes invalid (you revoke the app, change your password, etc.), delete that
file and re-run.

### Anthropic

1. Create an API key at <https://console.anthropic.com/>.
2. Set `ANTHROPIC_API_KEY`.

The LLM is used for two narrow tasks: choosing among multiple recent setlists,
and resolving ambiguous Spotify search results. Both calls use **forced tool
use** so the model can only respond with structured JSON. Total LLM cost per
run is a few cents at most.

## Usage

```sh
setlist-rehearse "Radiohead"               # creates the playlist
setlist-rehearse --dry-run "Radiohead"     # prints what would happen
setlist-rehearse -v "Radiohead"            # verbose (debug) logging
```

The artist name must be quoted if it contains spaces. If setlist.fm finds
multiple artists matching your query, the tool prints the candidates and
exits — re-run with a more specific name.

## Development

```sh
go build ./...
go vet ./...
go test ./...
```

All tests use synthetic fixtures (no live API calls in CI). The setlist.fm
retry-backoff tests take a few seconds because they exercise real timer-based
retries.
