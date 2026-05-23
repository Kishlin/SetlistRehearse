package setlistfm

import (
	"fmt"
	"time"

	"github.com/kishlin/setlist-rehearse/internal/domain"
)

// setlist.fm reports dates as dd-MM-yyyy, NOT ISO 8601. This is the only place
// in the codebase that knows about that format.
const setlistFMDateLayout = "02-01-2006"

type artistsResponse struct {
	ItemsPerPage int         `json:"itemsPerPage"`
	Page         int         `json:"page"`
	Total        int         `json:"total"`
	Type         string      `json:"type"`
	Artist       []apiArtist `json:"artist"`
}

type apiArtist struct {
	MBID           string `json:"mbid"`
	Name           string `json:"name"`
	SortName       string `json:"sortName"`
	Disambiguation string `json:"disambiguation"`
	URL            string `json:"url"`
}

type setlistsResponse struct {
	ItemsPerPage int          `json:"itemsPerPage"`
	Page         int          `json:"page"`
	Total        int          `json:"total"`
	Type         string       `json:"type"`
	Setlist      []apiSetlist `json:"setlist"`
}

type apiSetlist struct {
	ID        string    `json:"id"`
	VersionID string    `json:"versionId"`
	EventDate string    `json:"eventDate"`
	Artist    apiArtist `json:"artist"`
	Venue     apiVenue  `json:"venue"`
	Tour      *apiTour  `json:"tour,omitempty"`
	Sets      apiSets   `json:"sets"`
	Info      string    `json:"info"`
	URL       string    `json:"url"`
}

type apiVenue struct {
	ID   string  `json:"id"`
	Name string  `json:"name"`
	City apiCity `json:"city"`
	URL  string  `json:"url"`
}

type apiCity struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Country apiCountry `json:"country"`
}

type apiCountry struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

type apiTour struct {
	Name string `json:"name"`
}

type apiSets struct {
	Set []apiSet `json:"set"`
}

type apiSet struct {
	Name   string    `json:"name,omitempty"`
	Encore int       `json:"encore,omitempty"`
	Song   []apiSong `json:"song"`
}

type apiSong struct {
	Name  string    `json:"name"`
	Tape  bool      `json:"tape,omitempty"`
	Cover *apiCover `json:"cover,omitempty"`
	Info  string    `json:"info,omitempty"`
}

type apiCover struct {
	MBID     string `json:"mbid"`
	Name     string `json:"name"`
	SortName string `json:"sortName"`
}

func (a apiArtist) toDomain() domain.Artist {
	return domain.Artist{
		Name:     a.Name,
		MBID:     a.MBID,
		SortName: a.SortName,
	}
}

func (s apiSetlist) toDomain() (domain.Setlist, error) {
	eventDate, err := time.ParseInLocation(setlistFMDateLayout, s.EventDate, time.UTC)
	if err != nil {
		return domain.Setlist{}, fmt.Errorf("parsing eventDate %q: %w", s.EventDate, err)
	}

	var songs []domain.Song
	for _, set := range s.Sets.Set {
		for _, song := range set.Song {
			d := domain.Song{
				Title: song.Name,
				Tape:  song.Tape,
			}
			if song.Cover != nil {
				d.Cover = &domain.Cover{OriginalArtist: song.Cover.Name}
			}
			songs = append(songs, d)
		}
	}

	tour := ""
	if s.Tour != nil {
		tour = s.Tour.Name
	}

	return domain.Setlist{
		ID:         s.ID,
		ArtistName: s.Artist.Name,
		EventDate:  eventDate,
		Venue:      s.Venue.Name,
		City:       s.Venue.City.Name,
		Country:    s.Venue.City.Country.Name,
		TourName:   tour,
		Songs:      songs,
	}, nil
}
