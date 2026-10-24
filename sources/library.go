package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/omifares/lastfminer/config"
)

type LibrarySource struct {
	RootDir string
}

func NewLibrary(rootDir string) *LibrarySource {
	if strings.TrimSpace(rootDir) == "" {
		rootDir = "/musics"
	}
	return &LibrarySource{RootDir: rootDir}
}

func (s *LibrarySource) Discover(
	ctx context.Context,
	mix config.Mix,
) ([]config.Track, error) {
	if err := validateMixSource(mix, config.SourceLibrary); err != nil {
		return nil, err
	}

	root := s.RootDir
	if strings.TrimSpace(root) == "" {
		root = "/musics"
	}

	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("aceder à biblioteca %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("o caminho da biblioteca não é um diretório: %q", root)
	}

	var tracks []config.Track

	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			// Não abortar a biblioteca toda por causa de um ficheiro inacessível.
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if !supportedAudioFile(path) {
			return nil
		}

		track, genre, err := readAudioTags(ctx, path)
		if err != nil {
			// Ficheiros sem tags legíveis ficam fora do mix.
			return nil
		}
		if !MatchesFilters(track, mix) {
			return nil
		}

		if mix.Genre != "" && !strings.Contains(
			strings.ToLower(genre),
			strings.ToLower(strings.TrimSpace(mix.Genre)),
		) {
			return nil
		}

		tracks = append(tracks, track)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("percorrer biblioteca: %w", err)
	}

	return LimitTracks(tracks, mix.Tracks), nil
}

func supportedAudioFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3", ".flac", ".m4a", ".ogg", ".opus", ".wav", ".aac":
		return true
	default:
		return false
	}
}

func readAudioTags(
	ctx context.Context,
	path string,
) (config.Track, string, error) {
	cmd := exec.CommandContext(
		ctx,
		"ffprobe",
		"-v", "error",
		"-show_entries", "format_tags=artist,title,genre",
		"-of", "json",
		path,
	)

	output, err := cmd.Output()
	if err != nil {
		return config.Track{}, "", err
	}

	var result struct {
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return config.Track{}, "", err
	}

	var artist, title, genre string
	for key, value := range result.Format.Tags {
		switch strings.ToLower(key) {
		case "artist":
			artist = value
		case "title":
			title = value
		case "genre":
			genre = value
		}
	}

	track := config.Track{
		Artist: strings.TrimSpace(artist),
		Title:  strings.TrimSpace(title),
	}
	if track.Artist == "" || track.Title == "" {
		return config.Track{}, "", fmt.Errorf("metadados incompletos em %q", path)
	}

	return track, strings.TrimSpace(genre), nil
}
