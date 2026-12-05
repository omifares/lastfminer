package handle

import (
	"context"

	"github.com/omifares/lastfminer/config"
)

type Handler struct {
	GetConfig func() config.Config

	UpdateConfig func(func(*config.Config) error) error

	ExecuteMix func(
		context.Context,
		config.Config,
		config.Mix,
	) (int, int, error)

	SpotifyImportDir  string
	SpotifyLibraryDir string
}
