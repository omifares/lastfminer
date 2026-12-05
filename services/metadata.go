package services

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func FetchMetadata(artist, track string) (string, string, string, int) {
	query := url.QueryEscape(artist + " " + track)
	apiURL := fmt.Sprintf("https://itunes.apple.com/search?term=%s&entity=song&limit=1", query)

	resp, err := http.Get(apiURL)
	if err != nil {
		return "Singles", "", "", 0
	}
	defer resp.Body.Close()

	var result struct {
		Results []struct {
			CollectionName string `json:"collectionName"`
			Artwork        string `json:"artworkUrl100"`
			ReleaseDate    string `json:"releaseDate"`
			TrackNumber    int    `json:"trackNumber"`
		} `json:"results"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&result); err == nil && len(result.Results) > 0 {
		item := result.Results[0]
		album := item.CollectionName

		cover := strings.Replace(item.Artwork, "100x100bb.jpg", "600x600bb.jpg", 1)

		year := ""
		if len(item.ReleaseDate) >= 4 {
			year = item.ReleaseDate[0:4]
		}

		album = strings.ReplaceAll(album, "/", "-")
		album = strings.ReplaceAll(album, ":", "-")

		return album, year, cover, item.TrackNumber
	}

	return "Singles", "", "", 0
}
