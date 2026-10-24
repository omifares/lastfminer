package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/omifares/lastfminer/config"
)

type LastFMSource struct {
	Username string
	Client   *http.Client
}

func NewLastFM(username string) *LastFMSource {
	return &LastFMSource{
		Username: strings.TrimSpace(username),
		Client: &http.Client{
			Timeout: 20 * time.Second,
		},
	}
}

func (s *LastFMSource) Discover(
	ctx context.Context,
	mix config.Mix,
) ([]config.Track, error) {
	if err := validateMixSource(mix, config.SourceLastFM); err != nil {
		return nil, err
	}
	if s.Username == "" {
		return nil, fmt.Errorf("username do Last.fm não configurado")
	}

	username := url.PathEscape(s.Username)
	endpoint := fmt.Sprintf(
		"https://www.last.fm/player/station/user/%s/recommended",
		username,
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "lastfm-miner/1.0")

	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("consultar Last.fm: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Last.fm respondeu HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Playlist []struct {
			Name    string `json:"name"`
			Artists []struct {
				Name string `json:"name"`
			} `json:"artists"`
		} `json:"playlist"`
	}

	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, fmt.Errorf("interpretar resposta do Last.fm: %w", err)
	}

	tracks := make([]config.Track, 0, len(payload.Playlist))

	for _, item := range payload.Playlist {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if item.Name == "" || len(item.Artists) == 0 {
			continue
		}

		track := config.Track{
			Artist: strings.TrimSpace(item.Artists[0].Name),
			Title:  strings.TrimSpace(item.Name),
		}

		if track.Artist == "" || track.Title == "" {
			continue
		}
		if !MatchesFilters(track, mix) {
			continue
		}

		tracks = append(tracks, track)
	}

	// O limite pertence ao mix; se não estiver definido, usa o limite global.
	limit := mix.Tracks
	return LimitTracks(tracks, limit), nil
}
