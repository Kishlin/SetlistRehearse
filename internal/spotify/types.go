package spotify

import (
	"regexp"
	"strings"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

type apiTrack struct {
	ID         string      `json:"id"`
	URI        string      `json:"uri"`
	Name       string      `json:"name"`
	Popularity int         `json:"popularity"`
	Album      apiAlbum    `json:"album"`
	Artists    []apiArtist `json:"artists"`
}

type apiAlbum struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	AlbumType string      `json:"album_type"`
	Artists   []apiArtist `json:"artists"`
}

type apiArtist struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type searchResponse struct {
	Tracks struct {
		Items []apiTrack `json:"items"`
	} `json:"tracks"`
}

type meResponse struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

type createPlaylistResponse struct {
	ID           string `json:"id"`
	URI          string `json:"uri"`
	ExternalURLs struct {
		Spotify string `json:"spotify"`
	} `json:"external_urls"`
}

var liveTitleRegex = regexp.MustCompile(`(?i)\b(live(\s+(at|in|from))?|in concert|unplugged)\b`)

func (t apiTrack) toDomain() domain.Track {
	artists := make([]string, 0, len(t.Artists))
	for _, a := range t.Artists {
		artists = append(artists, a.Name)
	}
	isLive := strings.EqualFold(t.Album.AlbumType, "live")
	if !isLive && liveTitleRegex.MatchString(t.Name) {
		isLive = true
	}
	return domain.Track{
		ID:         t.ID,
		URI:        t.URI,
		Title:      t.Name,
		Album:      t.Album.Name,
		Artists:    artists,
		IsLive:     isLive,
		Popularity: t.Popularity,
	}
}
