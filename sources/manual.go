package sources

import (
	"context"

	"github.com/omifares/lastfminer/config"
)

type ManualSource struct{}

func NewManual() *ManualSource {
	return &ManualSource{}
}

func (s *ManualSource) Discover(
	ctx context.Context,
	mix config.Mix,
) ([]config.Track, error) {
	if err := validateMixSource(mix, config.SourceManual); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	tracks := make([]config.Track, 0, len(mix.ManualTracks))

	for _, track := range mix.ManualTracks {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !MatchesFilters(track, mix) {
			continue
		}
		tracks = append(tracks, track)
	}

	return LimitTracks(tracks, mix.Tracks), nil
}
