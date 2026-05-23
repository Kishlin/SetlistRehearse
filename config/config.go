// Package config loads runtime configuration from environment variables.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultRedirectURI = "http://127.0.0.1:8888/callback"
	defaultLLMModel    = "claude-sonnet-4-6"
	tokenCacheFile     = "spotify-token.json"
	appConfigDir       = "setlist-rehearse"
)

type Config struct {
	SetlistFMAPIKey     string
	SpotifyClientID     string
	SpotifyClientSecret string
	SpotifyRedirectURI  string
	AnthropicAPIKey     string
	LLMModel            string
	TokenCachePath      string
}

func Load() (*Config, error) {
	var missing []string
	required := map[string]*string{
		"SETLISTFM_API_KEY":     nil,
		"SPOTIFY_CLIENT_ID":     nil,
		"SPOTIFY_CLIENT_SECRET": nil,
		"ANTHROPIC_API_KEY":     nil,
	}
	values := make(map[string]string, len(required))
	for name := range required {
		v := os.Getenv(name)
		if v == "" {
			missing = append(missing, name)
		}
		values[name] = v
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}

	redirect := os.Getenv("SPOTIFY_REDIRECT_URI")
	if redirect == "" {
		redirect = defaultRedirectURI
	}

	model := os.Getenv("LLM_MODEL")
	if model == "" {
		model = defaultLLMModel
	}

	cachePath, err := defaultTokenCachePath()
	if err != nil {
		return nil, fmt.Errorf("resolving token cache path: %w", err)
	}

	return &Config{
		SetlistFMAPIKey:     values["SETLISTFM_API_KEY"],
		SpotifyClientID:     values["SPOTIFY_CLIENT_ID"],
		SpotifyClientSecret: values["SPOTIFY_CLIENT_SECRET"],
		SpotifyRedirectURI:  redirect,
		AnthropicAPIKey:     values["ANTHROPIC_API_KEY"],
		LLMModel:            model,
		TokenCachePath:      cachePath,
	}, nil
}

func defaultTokenCachePath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", errors.New("UserConfigDir returned empty path")
	}
	return filepath.Join(dir, appConfigDir, tokenCacheFile), nil
}
