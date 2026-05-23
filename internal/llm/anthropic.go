// Package llm wraps the Anthropic SDK with two narrow, schema-validated
// extraction methods: PickSetlist and ResolveMatches. Both use forced
// tool-choice so the model can only respond by calling the chosen tool.
package llm

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/kishlin/setlist-rehearse/internal/matcher"
	"github.com/kishlin/setlist-rehearse/internal/selector"
)

const maxLLMRetries = 2 // initial attempt + 1 retry on schema failure

// Anthropic implements selector.LLM and matcher.LLM.
type Anthropic struct {
	client anthropic.Client
	model  string
}

func NewAnthropic(apiKey, model string) *Anthropic {
	c := anthropic.NewClient(option.WithAPIKey(apiKey))
	return &Anthropic{client: c, model: model}
}

// Compile-time interface checks.
var (
	_ selector.LLM = (*Anthropic)(nil)
	_ matcher.LLM  = (*Anthropic)(nil)
)

// PickSetlist asks the LLM to choose the most representative setlist from a
// shortlist. Returns the 0-based index into in.Candidates and the reason.
func (a *Anthropic) PickSetlist(ctx context.Context, in selector.PickInput) (*selector.PickOutput, error) {
	tool := anthropic.ToolUnionParamOfTool(
		anthropic.ToolInputSchemaParam{
			Properties: map[string]any{
				"index":  map[string]any{"type": "integer", "description": "0-based index of the chosen setlist"},
				"reason": map[string]any{"type": "string", "description": "Brief reason for the choice"},
			},
			Required: []string{"index", "reason"},
		},
		"pick_setlist",
	)
	tool.OfTool.Description = anthropic.String("Select the most representative recent headlining show")

	prompt := buildPickSetlistPrompt(in)

	var last error
	for attempt := 1; attempt <= maxLLMRetries; attempt++ {
		raw, err := a.callTool(ctx, prompt, tool, "pick_setlist")
		if err != nil {
			last = err
			continue
		}
		var out struct {
			Index  int    `json:"index"`
			Reason string `json:"reason"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			last = fmt.Errorf("decoding pick_setlist input: %w", err)
			continue
		}
		if out.Index < 0 || out.Index >= len(in.Candidates) {
			last = fmt.Errorf("pick_setlist returned out-of-range index %d (have %d candidates)", out.Index, len(in.Candidates))
			continue
		}
		return &selector.PickOutput{Index: out.Index, Reason: out.Reason}, nil
	}
	return nil, fmt.Errorf("pick_setlist after %d attempts: %w", maxLLMRetries, last)
}

// ResolveMatches asks the LLM to resolve ambiguous Spotify search results.
func (a *Anthropic) ResolveMatches(ctx context.Context, in matcher.ResolveInput) (*matcher.ResolveOutput, error) {
	tool := anthropic.ToolUnionParamOfTool(
		anthropic.ToolInputSchemaParam{
			Properties: map[string]any{
				"matches": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"setlist_song_index": map[string]any{"type": "integer"},
							"spotify_track_id":   map[string]any{"type": []string{"string", "null"}, "description": "null if no good match"},
							"reason":             map[string]any{"type": "string"},
						},
						"required": []string{"setlist_song_index", "spotify_track_id"},
					},
				},
			},
			Required: []string{"matches"},
		},
		"resolve_matches",
	)
	tool.OfTool.Description = anthropic.String("Pick the best Spotify track for each ambiguous setlist song; return null for any song with no good match")

	prompt := buildResolveMatchesPrompt(in)

	var last error
	for attempt := 1; attempt <= maxLLMRetries; attempt++ {
		raw, err := a.callTool(ctx, prompt, tool, "resolve_matches")
		if err != nil {
			last = err
			continue
		}
		var out struct {
			Matches []struct {
				SetlistSongIndex int     `json:"setlist_song_index"`
				SpotifyTrackID   *string `json:"spotify_track_id"`
				Reason           string  `json:"reason"`
			} `json:"matches"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			last = fmt.Errorf("decoding resolve_matches input: %w", err)
			continue
		}

		decisions := make([]matcher.Decision, 0, len(out.Matches))
		for _, m := range out.Matches {
			id := ""
			if m.SpotifyTrackID != nil {
				id = *m.SpotifyTrackID
			}
			decisions = append(decisions, matcher.Decision{
				SetlistSongIndex: m.SetlistSongIndex,
				SpotifyTrackID:   id,
				Reason:           m.Reason,
			})
		}
		return &matcher.ResolveOutput{Decisions: decisions}, nil
	}
	return nil, fmt.Errorf("resolve_matches after %d attempts: %w", maxLLMRetries, last)
}

func (a *Anthropic) callTool(ctx context.Context, prompt string, tool anthropic.ToolUnionParam, expectedToolName string) (json.RawMessage, error) {
	params := anthropic.MessageNewParams{
		Model:      anthropic.Model(a.model),
		MaxTokens:  1024,
		Messages:   []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(prompt))},
		Tools:      []anthropic.ToolUnionParam{tool},
		ToolChoice: anthropic.ToolChoiceParamOfTool(expectedToolName),
	}

	resp, err := a.client.Messages.New(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("calling Anthropic API: %w", err)
	}

	for _, block := range resp.Content {
		if block.Type != "tool_use" {
			continue
		}
		tu := block.AsToolUse()
		if tu.Name != expectedToolName {
			continue
		}
		return json.RawMessage(tu.Input), nil
	}
	return nil, fmt.Errorf("response did not include a %s tool_use block (stop_reason=%s)", expectedToolName, resp.StopReason)
}
