package spotify

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestSaveAndLoadTokenCache(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "spotify-token.json")

	expires := time.Now().Add(3500 * time.Second).UTC().Truncate(time.Second)
	in := &TokenCache{
		AccessToken:  "access-xyz",
		RefreshToken: "refresh-abc",
		TokenType:    "Bearer",
		Scope:        "playlist-modify-private",
		ExpiresAt:    expires,
	}

	if err := SaveTokenCache(path, in); err != nil {
		t.Fatalf("SaveTokenCache: %v", err)
	}

	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if perm := st.Mode().Perm(); perm != 0o600 {
		t.Errorf("file mode = %o, want 0600", perm)
	}

	out, err := LoadTokenCache(path)
	if err != nil {
		t.Fatalf("LoadTokenCache: %v", err)
	}
	if out.AccessToken != in.AccessToken || out.RefreshToken != in.RefreshToken {
		t.Errorf("roundtrip mismatch: %+v vs %+v", out, in)
	}
	if !out.ExpiresAt.Equal(expires) {
		t.Errorf("ExpiresAt mismatch: %v vs %v", out.ExpiresAt, expires)
	}
}

func TestLoadTokenCache_Missing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.json")
	_, err := LoadTokenCache(path)
	if err == nil || err.Error() != ErrNoTokenCache.Error() {
		t.Errorf("want ErrNoTokenCache, got %v", err)
	}
}

func TestTokenCacheExpired(t *testing.T) {
	now := time.Date(2026, 5, 23, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		expiresAt time.Time
		want      bool
	}{
		{"past", now.Add(-time.Second), true},
		{"exactly now", now, true},
		{"future", now.Add(time.Hour), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tk := &TokenCache{ExpiresAt: tc.expiresAt}
			if got := tk.Expired(now); got != tc.want {
				t.Errorf("Expired() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRedirectHostPort(t *testing.T) {
	cases := []struct {
		uri      string
		wantHost string
		wantPort string
		wantErr  bool
	}{
		{"http://127.0.0.1:8888/callback", "127.0.0.1", "8888", false},
		{"http://localhost:9999/callback", "localhost", "9999", false},
		{"https://127.0.0.1:8888/callback", "", "", true},
		{"http://127.0.0.1/callback", "", "", true},
		{"not a url at all", "", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.uri, func(t *testing.T) {
			host, port, err := redirectHostPort(tc.uri)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tc.wantErr)
			}
			if !tc.wantErr {
				if host != tc.wantHost || port != tc.wantPort {
					t.Errorf("got %s:%s, want %s:%s", host, port, tc.wantHost, tc.wantPort)
				}
			}
		})
	}
}

func TestBuildAuthorizeURL(t *testing.T) {
	cfg := AuthConfig{
		ClientID:    "abc",
		RedirectURI: "http://127.0.0.1:8888/callback",
	}
	u := buildAuthorizeURL(cfg, "STATE123")

	mustContain := []string{
		"client_id=abc",
		"response_type=code",
		"state=STATE123",
		"playlist-modify-private",
		"playlist-modify-public",
		"user-read-private",
	}
	for _, s := range mustContain {
		if !contains(u, s) {
			t.Errorf("authorize URL missing %q\nurl: %s", s, u)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
