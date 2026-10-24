package sources

import (
	"context"
	"fmt"
	"strings"

	"github.com/omifares/lastfminer/config"
)

// Source descobre faixas para um mix.
// Todas as fontes devolvem config.Track para manter uma interface comum.
type Source interface {
	Discover(ctx context.Context, mix config.Mix) ([]config.Track, error)
}

// LimitTracks remove duplicados e aplica o limite do mix.
// Um limite <= 0 significa que não há limite explícito.
func LimitTracks(tracks []config.Track, limit int) []config.Track {
	result := make([]config.Track, 0, len(tracks))
	seen := make(map[string]struct{})

	for _, track := range tracks {
		track.Artist = strings.TrimSpace(track.Artist)
		track.Title = strings.TrimSpace(track.Title)

		if track.Artist == "" || track.Title == "" {
			continue
		}

		key := trackKey(track)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}

		result = append(result, track)
		if limit > 0 && len(result) >= limit {
			break
		}
	}

	return result
}

// MatchesFilters aplica os filtros comuns definidos no mix.
// Genre só pode ser validado quando a fonte disponibiliza o género.
func MatchesFilters(track config.Track, mix config.Mix) bool {
	if len(mix.Artists) > 0 && !containsFold(mix.Artists, track.Artist) {
		return false
	}

	for _, excluded := range mix.Exclude {
		if strings.EqualFold(strings.TrimSpace(excluded), track.Artist) ||
			strings.EqualFold(strings.TrimSpace(excluded), track.Title) {
			return false
		}
	}

	return true
}

func trackKey(track config.Track) string {
	return strings.ToLower(strings.TrimSpace(track.Artist)) +
		"\x00" +
		strings.ToLower(strings.TrimSpace(track.Title))
}

func containsFold(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
}

func validateMixSource(mix config.Mix, expected string) error {
	if mix.Source != expected {
		return fmt.Errorf(
			"fonte incompatível para o mix %q: esperado %q, recebido %q",
			mix.ID, expected, mix.Source,
		)
	}
	return nil
}
