package services

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/omifares/lastfminer/config"
	"github.com/omifares/lastfminer/mixes"
)

type MixPageData struct {
	config.Config
	MixStates map[string]mixes.MixState
}

func SaveMixPlaylist(
	mixName string,
	mixID string,
	tracks []mixes.Track,
	outputDir string,
	playlistDir string,
) error {
	if err := os.MkdirAll(playlistDir, 0755); err != nil {
		return err
	}

	var b strings.Builder
	b.WriteString("#EXTM3U\n")

	fmt.Printf("[PLAYLIST] Faixas recebidas: %d\n", len(tracks))

	for _, track := range tracks {
		artistDir := strings.NewReplacer(
			"/", "-",
			"\\", "-",
		).Replace(track.Artist)

		artistPath := filepath.Join(outputDir, artistDir)
		title := strings.ToLower(strings.TrimSpace(track.Title))

		var foundPath string
		var exactPath string

		fmt.Printf(
			"[PLAYLIST] Procurando: artista=%q título=%q pasta=%q\n",
			track.Artist,
			track.Title,
			artistPath,
		)

		err := filepath.WalkDir(artistPath, func(
			path string,
			entry os.DirEntry,
			err error,
		) error {
			if err != nil {
				if path == artistPath {
					return err
				}
				return nil
			}

			if entry.IsDir() ||
				!strings.EqualFold(filepath.Ext(entry.Name()), ".mp3") {
				return nil
			}

			filename := strings.ToLower(strings.TrimSuffix(
				entry.Name(),
				filepath.Ext(entry.Name()),
			))

			if filename == title ||
				strings.HasSuffix(filename, " - "+title) {
				exactPath = path
				return filepath.SkipAll
			}

			if foundPath == "" && strings.Contains(filename, title) {
				foundPath = path
			}

			return nil
		})

		if err != nil {
			continue
		}

		if exactPath != "" {
			foundPath = exactPath
		}

		if foundPath == "" {
			fmt.Printf(
				"[PLAYLIST] NÃO ENCONTRADA: %s - %s\n",
				track.Artist,
				track.Title,
			)
			continue
		}

		fmt.Printf("[PLAYLIST] ENCONTRADA: %s\n", foundPath)

		relativePath, err := filepath.Rel(playlistDir, foundPath)
		if err != nil {
			return err
		}

		b.WriteString(filepath.ToSlash(relativePath))
		b.WriteByte('\n')
	}

	name := strings.TrimSpace(mixName)
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-', r == '_', r == ' ':
			return r
		default:
			return '-'
		}
	}, name)

	name = strings.ReplaceAll(name, " ", "-")
	name = strings.Trim(name, "-")
	if name == "" {
		name = mixID
	}

	path := filepath.Join(playlistDir, name+".m3u")
	return os.WriteFile(path, []byte(b.String()), 0644)
}

func NewMixID(name string, existing []config.Mix) string {
	var b strings.Builder
	lastHyphen := false

	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastHyphen = false
		default:
			if b.Len() > 0 && !lastHyphen {
				b.WriteByte('-')
				lastHyphen = true
			}
		}
	}

	id := strings.Trim(b.String(), "-")
	if id == "" {
		id = "mix"
	}

	used := make(map[string]bool, len(existing))
	for _, mix := range existing {
		used[mix.ID] = true
	}

	candidate := id
	for suffix := 2; used[candidate]; suffix++ {
		candidate = fmt.Sprintf("%s-%d", id, suffix)
	}
	return candidate
}

func SplitValues(value string) []string {
	parts := strings.FieldsFunc(value, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r'
	})

	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

func ParseManualTracks(value string) ([]config.Track, error) {
	var tracks []config.Track

	for lineNo, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		artist, title, ok := strings.Cut(line, " - ")
		if !ok || strings.TrimSpace(artist) == "" || strings.TrimSpace(title) == "" {
			return nil, fmt.Errorf(
				"linha %d inválida: use Artista - Faixa",
				lineNo+1,
			)
		}

		tracks = append(tracks, config.Track{
			Artist: strings.TrimSpace(artist),
			Title:  strings.TrimSpace(title),
		})
	}

	return tracks, nil
}
