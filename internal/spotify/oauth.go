// Package spotify implements OAuth2 authorization-code flow and a minimal
// Spotify Web API client.
package spotify

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	accountsBaseURL      = "https://accounts.spotify.com"
	oauthCallbackTimeout = 5 * time.Minute
	tokenExpirySafety    = 60 * time.Second
)

// DefaultScopes are the OAuth scopes the CLI requests.
var DefaultScopes = []string{
	"playlist-modify-private",
	"playlist-modify-public",
	"user-read-private",
}

// ErrNoTokenCache is returned by LoadTokenCache when the cache file does not
// exist. Callers should trigger an InitialAuthFlow.
var ErrNoTokenCache = errors.New("spotify token cache not found")

// TokenCache is what we persist to disk. ExpiresAt is the absolute wall-clock
// time at which the access token becomes invalid (already adjusted for a small
// safety margin).
type TokenCache struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	TokenType    string    `json:"token_type"`
	Scope        string    `json:"scope"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func (t *TokenCache) Expired(now time.Time) bool {
	return !now.Before(t.ExpiresAt)
}

func LoadTokenCache(path string) (*TokenCache, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoTokenCache
		}
		return nil, fmt.Errorf("reading token cache: %w", err)
	}
	var t TokenCache
	if err := json.Unmarshal(b, &t); err != nil {
		return nil, fmt.Errorf("parsing token cache: %w", err)
	}
	return &t, nil
}

func SaveTokenCache(path string, t *TokenCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating token cache directory: %w", err)
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding token cache: %w", err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return fmt.Errorf("writing token cache: %w", err)
	}
	return nil
}

// AuthConfig captures everything needed to drive the OAuth dance.
type AuthConfig struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
	Scopes       []string
}

// InitialAuthFlow runs the Authorization Code flow: prints an authorize URL,
// listens on the redirect URI's port, captures the code, exchanges it for a
// token, and returns the resulting cache.
//
// The function prints user-facing instructions to stderr. It exits when the
// user completes the redirect, the context cancels, or oauthCallbackTimeout
// elapses.
func InitialAuthFlow(ctx context.Context, cfg AuthConfig) (*TokenCache, error) {
	host, port, err := redirectHostPort(cfg.RedirectURI)
	if err != nil {
		return nil, err
	}

	state, err := randomState()
	if err != nil {
		return nil, fmt.Errorf("generating state: %w", err)
	}

	codeCh := make(chan string, 1)
	errCh := make(chan error, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("state"); got != state {
			http.Error(w, "state mismatch", http.StatusBadRequest)
			errCh <- errors.New("oauth callback: state mismatch")
			return
		}
		if e := q.Get("error"); e != "" {
			http.Error(w, "auth error: "+e, http.StatusBadRequest)
			errCh <- fmt.Errorf("spotify returned error: %s", e)
			return
		}
		code := q.Get("code")
		if code == "" {
			http.Error(w, "no code in callback", http.StatusBadRequest)
			errCh <- errors.New("oauth callback: no code")
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintln(w, "<html><body><h1>setlist-rehearse</h1><p>Authorization complete. You can close this tab.</p></body></html>")
		codeCh <- code
	})

	listener, err := net.Listen("tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, fmt.Errorf("listening on %s:%s (set SPOTIFY_REDIRECT_URI to an available port): %w", host, port, err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(listener)
	defer srv.Shutdown(context.Background())

	authURL := buildAuthorizeURL(cfg, state)
	fmt.Fprintln(os.Stderr, "→ Open this URL in your browser to authorize setlist-rehearse:")
	fmt.Fprintln(os.Stderr, "  "+authURL)
	fmt.Fprintln(os.Stderr, "→ Waiting for redirect to "+cfg.RedirectURI+" …")

	timeoutCtx, cancel := context.WithTimeout(ctx, oauthCallbackTimeout)
	defer cancel()

	var code string
	select {
	case code = <-codeCh:
	case err := <-errCh:
		return nil, err
	case <-timeoutCtx.Done():
		return nil, fmt.Errorf("oauth callback timed out: %w", timeoutCtx.Err())
	}

	return exchangeCode(ctx, nil, cfg, code)
}

func buildAuthorizeURL(cfg AuthConfig, state string) string {
	scopes := cfg.Scopes
	if len(scopes) == 0 {
		scopes = DefaultScopes
	}
	q := url.Values{}
	q.Set("client_id", cfg.ClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", cfg.RedirectURI)
	q.Set("scope", strings.Join(scopes, " "))
	q.Set("state", state)
	return accountsBaseURL + "/authorize?" + q.Encode()
}

func exchangeCode(ctx context.Context, hc *http.Client, cfg AuthConfig, code string) (*TokenCache, error) {
	body := url.Values{}
	body.Set("grant_type", "authorization_code")
	body.Set("code", code)
	body.Set("redirect_uri", cfg.RedirectURI)

	tok, err := postToken(ctx, hc, cfg.ClientID, cfg.ClientSecret, body)
	if err != nil {
		return nil, fmt.Errorf("exchanging authorization code: %w", err)
	}
	return tok, nil
}

// refreshToken hits the /api/token endpoint with the refresh_token grant. If
// Spotify omits a new refresh_token, the caller should preserve the old one.
func refreshToken(ctx context.Context, hc *http.Client, cfg AuthConfig, refresh string) (*TokenCache, error) {
	body := url.Values{}
	body.Set("grant_type", "refresh_token")
	body.Set("refresh_token", refresh)

	tok, err := postToken(ctx, hc, cfg.ClientID, cfg.ClientSecret, body)
	if err != nil {
		return nil, fmt.Errorf("refreshing token: %w", err)
	}
	if tok.RefreshToken == "" {
		tok.RefreshToken = refresh
	}
	return tok, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token,omitempty"`
}

type tokenErrorResponse struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

func postToken(ctx context.Context, hc *http.Client, clientID, clientSecret string, body url.Values) (*TokenCache, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", accountsBaseURL+"/api/token", strings.NewReader(body.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	creds := base64.StdEncoding.EncodeToString([]byte(clientID + ":" + clientSecret))
	req.Header.Set("Authorization", "Basic "+creds)

	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	if resp.StatusCode >= 400 {
		var er tokenErrorResponse
		_ = json.Unmarshal(raw, &er)
		if er.Error == "invalid_grant" {
			return nil, fmt.Errorf("spotify rejected token (invalid_grant): %s — delete your token cache and re-run to re-authorize", er.ErrorDescription)
		}
		return nil, fmt.Errorf("spotify token endpoint returned %d: %s", resp.StatusCode, string(raw))
	}

	var tr tokenResponse
	if err := json.Unmarshal(raw, &tr); err != nil {
		return nil, fmt.Errorf("decoding token response: %w", err)
	}
	expiresAt := time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second).Add(-tokenExpirySafety)
	return &TokenCache{
		AccessToken:  tr.AccessToken,
		RefreshToken: tr.RefreshToken,
		TokenType:    tr.TokenType,
		Scope:        tr.Scope,
		ExpiresAt:    expiresAt,
	}, nil
}

func randomState() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func redirectHostPort(raw string) (host, port string, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", fmt.Errorf("parsing SPOTIFY_REDIRECT_URI %q: %w", raw, err)
	}
	if u.Scheme != "http" {
		return "", "", fmt.Errorf("SPOTIFY_REDIRECT_URI must use http (got %q); Spotify requires http for localhost callbacks", u.Scheme)
	}
	host = u.Hostname()
	port = u.Port()
	if port == "" {
		return "", "", fmt.Errorf("SPOTIFY_REDIRECT_URI %q must include a port", raw)
	}
	if _, err := strconv.Atoi(port); err != nil {
		return "", "", fmt.Errorf("SPOTIFY_REDIRECT_URI port %q is not numeric", port)
	}
	return host, port, nil
}
