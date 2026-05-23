package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/kishlin/setlist-rehearse/config"
	"github.com/kishlin/setlist-rehearse/internal/app"
	"github.com/kishlin/setlist-rehearse/internal/llm"
	"github.com/kishlin/setlist-rehearse/internal/matcher"
	"github.com/kishlin/setlist-rehearse/internal/selector"
	"github.com/kishlin/setlist-rehearse/internal/setlistfm"
	"github.com/kishlin/setlist-rehearse/internal/spotify"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error: "+err.Error())
		os.Exit(1)
	}
}

func run() error {
	dryRun := flag.Bool("dry-run", false, "print what would happen without creating the playlist")
	verbose := flag.Bool("v", false, "enable verbose (debug) logging")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "usage: %s [flags] \"Artist Name\"\n\nFlags:\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()

	if flag.NArg() != 1 {
		flag.Usage()
		return errors.New("expected exactly one artist argument")
	}
	artist := flag.Arg(0)

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	setlistClient := setlistfm.New(cfg.SetlistFMAPIKey)

	spotifyClient, err := spotify.Open(ctx, spotify.AuthConfig{
		ClientID:     cfg.SpotifyClientID,
		ClientSecret: cfg.SpotifyClientSecret,
		RedirectURI:  cfg.SpotifyRedirectURI,
		Scopes:       spotify.DefaultScopes,
	}, cfg.TokenCachePath)
	if err != nil {
		return err
	}

	llmClient := llm.NewAnthropic(cfg.AnthropicAPIKey, cfg.LLMModel)

	sel := selector.New(llmClient, time.Now, logger.With("component", "selector"))
	mat := matcher.New(spotifyClient, llmClient, logger.With("component", "matcher"))

	res, err := app.Run(ctx, app.Deps{
		SetlistFM: setlistClient,
		Spotify:   spotifyClient,
		Selector:  sel,
		Matcher:   mat,
		Logger:    logger,
		Clock:     time.Now,
		Rand:      rand.New(rand.NewPCG(uint64(time.Now().UnixNano()), uint64(os.Getpid()))),
		Progress:  os.Stderr,
	}, app.Options{
		Artist: artist,
		DryRun: *dryRun,
	})
	if err != nil {
		return err
	}

	if res.PlaylistURL != "" {
		fmt.Println(res.PlaylistURL)
	}
	return nil
}
