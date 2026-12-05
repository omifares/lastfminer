package mixes

type Track struct {
	Artist    string `json:"artist"`
	Title     string `json:"title"`
	Album     string `json:"album,omitempty"`
	ISRC      string `json:"isrc,omitempty"`
	SpotifyID string `json:"spotify_id,omitempty"`
	Source    string `json:"source,omitempty"`
}

type Mix struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Enabled      bool     `json:"enabled"`
	Source       string   `json:"source"`
	Genre        string   `json:"genre,omitempty"`
	Artists      []string `json:"artists,omitempty"`
	Exclude      []string `json:"exclude,omitempty"`
	ManualTracks []Track  `json:"manual_tracks,omitempty"`
	Tracks       int      `json:"tracks"`
	Schedule     string   `json:"schedule"`
	UpdateMode   string   `json:"update_mode"`
	Preserve     bool     `json:"preserve"`
}
