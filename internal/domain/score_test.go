package domain

import "testing"

func TestScoreCandidate(t *testing.T) {
	tests := []struct {
		name      string
		songTitle string
		artist    string
		candidate Track
		want      int
	}{
		{
			name:      "exact title+artist+studio with high popularity",
			songTitle: "Paranoid Android",
			artist:    "Radiohead",
			candidate: Track{
				Title:      "Paranoid Android",
				Album:      "OK Computer",
				Artists:    []string{"Radiohead"},
				Popularity: 80,
			},
			want: 10 + 5 + (80/10)*2, // 31
		},
		{
			name:      "live version is penalized in title and album",
			songTitle: "Paranoid Android",
			artist:    "Radiohead",
			candidate: Track{
				Title:      "Paranoid Android - Live at Glastonbury",
				Album:      "I Might Be Wrong: Live Recordings",
				Artists:    []string{"Radiohead"},
				Popularity: 40,
			},
			want: 10 + 0 - 5 - 3 + (40/10)*2, // 10
		},
		{
			name:      "wrong artist still gets credit for title match",
			songTitle: "Paranoid Android",
			artist:    "Radiohead",
			candidate: Track{
				Title:      "Paranoid Android",
				Album:      "Greatest Tributes",
				Artists:    []string{"Cover Band"},
				Popularity: 10,
			},
			want: 0 + 5 + 0 + 0 + (10/10)*2, // 7
		},
		{
			name:      "case-insensitive comparisons",
			songTitle: "  Karma Police  ",
			artist:    "RADIOHEAD",
			candidate: Track{
				Title:      "karma police",
				Album:      "OK Computer",
				Artists:    []string{"radiohead"},
				Popularity: 50,
			},
			want: 10 + 5 + (50/10)*2, // 25
		},
		{
			name:      "popularity below 10 contributes zero",
			songTitle: "Lucky",
			artist:    "Radiohead",
			candidate: Track{
				Title:      "Lucky",
				Album:      "OK Computer",
				Artists:    []string{"Radiohead"},
				Popularity: 5,
			},
			want: 10 + 5 + 0, // 15
		},
		{
			name:      "remastered does NOT trigger the negative title list",
			songTitle: "Creep",
			artist:    "Radiohead",
			candidate: Track{
				Title:      "Creep - Remastered",
				Album:      "Pablo Honey",
				Artists:    []string{"Radiohead"},
				Popularity: 90,
			},
			want: 10 + 0 + 0 + 0 + (90/10)*2, // 28
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ScoreCandidate(tt.songTitle, tt.candidate, tt.artist)
			if got != tt.want {
				t.Errorf("ScoreCandidate() = %d, want %d", got, tt.want)
			}
		})
	}
}
