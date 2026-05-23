package selector

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

func mkSetlist(id string, date time.Time, tour string, songs int) domain.Setlist {
	out := domain.Setlist{
		ID:        id,
		EventDate: date,
		TourName:  tour,
	}
	for i := 0; i < songs; i++ {
		out.Songs = append(out.Songs, domain.Song{Title: "Song " + string(rune('A'+i))})
	}
	return out
}

type fakeLLM struct {
	calls []PickInput
	out   *PickOutput
	err   error
}

func (f *fakeLLM) PickSetlist(_ context.Context, in PickInput) (*PickOutput, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	return f.out, nil
}

var today = time.Date(2026, 5, 23, 0, 0, 0, 0, time.UTC)

func clock() time.Time { return today }

func TestSelect_SingleCandidateSkipsLLM(t *testing.T) {
	llm := &fakeLLM{out: &PickOutput{Index: 99}}
	s := New(llm, clock, nil)

	candidates := []domain.Setlist{
		mkSetlist("only", today.AddDate(0, 0, -10), "", 6),
	}
	got, err := s.Select(context.Background(), candidates)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if got.ID != "only" {
		t.Errorf("ID = %q, want only", got.ID)
	}
	if len(llm.calls) != 0 {
		t.Errorf("LLM should not be called for single candidate; got %d calls", len(llm.calls))
	}
}

func TestSelect_FiltersByMinSongs(t *testing.T) {
	s := New(nil, clock, nil)

	candidates := []domain.Setlist{
		mkSetlist("short", today.AddDate(0, 0, -5), "", 3), // dropped
		mkSetlist("good", today.AddDate(0, 0, -10), "", 6),
	}
	got, err := s.Select(context.Background(), candidates)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if got.ID != "good" {
		t.Errorf("expected only viable candidate, got %q", got.ID)
	}
}

func TestSelect_FiltersByDateThenRelaxes(t *testing.T) {
	s := New(nil, clock, nil)

	// All candidates are older than 90 days → first pass yields 0 → relax →
	// fallback picks the newest.
	candidates := []domain.Setlist{
		mkSetlist("old-a", today.AddDate(0, 0, -200), "", 6),
		mkSetlist("old-b", today.AddDate(0, 0, -150), "", 6),
	}
	got, err := s.Select(context.Background(), candidates)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if got.ID != "old-b" {
		t.Errorf("expected newest after relaxation, got %q", got.ID)
	}
}

func TestSelect_PrefersDominantTour(t *testing.T) {
	s := New(nil, clock, nil)

	candidates := []domain.Setlist{
		mkSetlist("tour-1", today.AddDate(0, 0, -10), "Spring 2026", 6),
		mkSetlist("tour-2", today.AddDate(0, 0, -20), "Spring 2026", 6),
		mkSetlist("tour-3", today.AddDate(0, 0, -30), "Spring 2026", 6),
		mkSetlist("other", today.AddDate(0, 0, -5), "Festival", 6), // pruned
	}
	// After dominant-tour pruning we have 3 candidates; with nil LLM the fallback
	// picks the newest.
	got, err := s.Select(context.Background(), candidates)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if got.ID != "tour-1" {
		t.Errorf("expected newest from dominant tour, got %q", got.ID)
	}
}

func TestSelect_LLMPick(t *testing.T) {
	llm := &fakeLLM{out: &PickOutput{Index: 1, Reason: "biggest headlining show"}}
	s := New(llm, clock, nil)

	candidates := []domain.Setlist{
		mkSetlist("a", today.AddDate(0, 0, -10), "", 6),
		mkSetlist("b", today.AddDate(0, 0, -20), "", 12),
	}
	got, err := s.Select(context.Background(), candidates)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if got.ID != "b" {
		t.Errorf("expected LLM-picked b, got %q", got.ID)
	}
	if len(llm.calls) != 1 {
		t.Errorf("LLM should be called once, got %d", len(llm.calls))
	}
}

func TestSelect_LLMErrorFallsBackToNewest(t *testing.T) {
	llm := &fakeLLM{err: errors.New("boom")}
	s := New(llm, clock, nil)

	candidates := []domain.Setlist{
		mkSetlist("a", today.AddDate(0, 0, -10), "", 6),
		mkSetlist("b", today.AddDate(0, 0, -20), "", 12),
	}
	got, err := s.Select(context.Background(), candidates)
	if err != nil {
		t.Fatalf("Select should not fail on LLM error: %v", err)
	}
	if got.ID != "a" {
		t.Errorf("expected fallback to newest (a), got %q", got.ID)
	}
}

func TestSelect_LLMOutOfRangeFallsBack(t *testing.T) {
	llm := &fakeLLM{out: &PickOutput{Index: 99}}
	s := New(llm, clock, nil)

	candidates := []domain.Setlist{
		mkSetlist("a", today.AddDate(0, 0, -10), "", 6),
		mkSetlist("b", today.AddDate(0, 0, -20), "", 12),
	}
	got, err := s.Select(context.Background(), candidates)
	if err != nil {
		t.Fatalf("Select: %v", err)
	}
	if got.ID != "a" {
		t.Errorf("expected fallback (a), got %q", got.ID)
	}
}

func TestSelect_NoCandidates(t *testing.T) {
	s := New(nil, clock, nil)
	_, err := s.Select(context.Background(), nil)
	if !errors.Is(err, ErrNoCandidates) {
		t.Errorf("want ErrNoCandidates, got %v", err)
	}
}

func TestSummary(t *testing.T) {
	s := mkSetlist("x", time.Date(2026, 5, 18, 0, 0, 0, 0, time.UTC), "Spring", 7)
	s.Venue = "O2 Arena"
	s.City = "London"
	got := Summary(s)
	if got != "2026-05-18 — O2 Arena, London (7 songs)" {
		t.Errorf("Summary = %q", got)
	}
}
