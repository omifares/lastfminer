package services

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/omifares/lastfminer/config"
	"github.com/omifares/lastfminer/worker"
)

type Recommendation = worker.Job

func FetchRecommendations(cfg config.Config) ([]Recommendation, error) {
	stationURL := fmt.Sprintf("https://www.last.fm/player/station/user/%s/recommended", cfg.Username)
	resp, err := http.Get(stationURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status HTTP %d", resp.StatusCode)
	}

	var data map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return nil, fmt.Errorf("resposta inválida do Last.fm: %w", err)
	}

	var recs []Recommendation
	if playlist, ok := data["playlist"].([]any); ok {
		for _, item := range playlist {
			trackData, ok := item.(map[string]any)
			if !ok {
				continue
			}

			trackName, _ := trackData["name"].(string)
			var artistName string

			if artists, ok := trackData["artists"].([]any); ok && len(artists) > 0 {
				if firstArtist, ok := artists[0].(map[string]any); ok {
					artistName, _ = firstArtist["name"].(string)
				}
			}

			if trackName != "" && artistName != "" {
				recs = append(recs, Recommendation{Artist: artistName, Track: trackName})
			}

			if len(recs) >= cfg.Limit {
				break
			}
		}
	}

	return recs, nil
}
