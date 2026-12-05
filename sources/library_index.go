package sources

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/omifares/lastfminer/config"
)

type LibraryEntry struct {
	Artist string `json:"artist"`
	Title  string `json:"title"`
	Path   string `json:"path"`
}

type LibraryIndex map[string][]LibraryEntry

var remasterSuffix = regexp.MustCompile(
	`(?i)[[:space:]]*(?:[-–—:][[:space:]]*|\([[:space:]]*|\[[[:space:]]*)(?:[0-9]{4}[[:space:]]+)?remaster(?:ed)?[[:space:]]*(?:\)|\])?[[:space:]]*$`,
)

func BuildLibraryIndex(ctx context.Context, root string) (LibraryIndex, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		root = "/music"
	}

	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("aceder à biblioteca %q: %w", root, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("o caminho da biblioteca não é um diretório: %q", root)
	}

	index := make(LibraryIndex)

	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			// Um arquivo ou diretório inacessível não impede a análise
			// do restante da biblioteca.
			return nil
		}
		if entry.IsDir() || !supportedAudioFile(path) {
			return nil
		}

		track, _, err := readAudioTags(ctx, path)
		if err != nil {
			// Arquivos sem tags legíveis não entram no índice.
			return nil
		}

		key := libraryTrackKey(track.Artist, track.Title)
		if key == "" {
			return nil
		}

		index[key] = append(index[key], LibraryEntry{
			Artist: track.Artist,
			Title:  track.Title,
			Path:   path,
		})

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("indexar biblioteca: %w", err)
	}

	return index, nil
}

func MatchLibraryTrack(track config.Track, index LibraryIndex) (string, []LibraryEntry) {
	key := libraryTrackKey(track.Artist, track.Title)
	if key == "" {
		return "not_found", nil
	}

	matches := index[key]
	switch len(matches) {
	case 0:
		return "not_found", nil
	case 1:
		return "exists", matches
	default:
		return "ambiguous", matches
	}
}

func libraryTrackKey(artist, title string) string {
	artist = normalizeLibraryText(artist)
	title = normalizeLibraryTitle(title)

	if artist == "" || title == "" {
		return ""
	}

	return artist + "|" + title
}

func normalizeLibraryTitle(value string) string {
	// Remove qualificadores de remasterização no final do título.
	// Exemplos:
	// April - 2000 Remaster
	// April (2000 Remaster)
	// April [2000 Remastered]
	// April - Remastered

	value = remasterSuffix.ReplaceAllString(value, "")

	return normalizeLibraryText(value)
}

func normalizeLibraryText(value string) string {
	value = norm.NFD.String(strings.ToLower(strings.TrimSpace(value)))

	var builder strings.Builder
	lastWasSpace := true

	for _, r := range value {
		// Remove marcas diacríticas: á -> a, ç -> c, etc.
		if unicode.Is(unicode.Mn, r) {
			continue
		}

		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			builder.WriteRune(r)
			lastWasSpace = false
			continue
		}

		// Pontuação e espaços são tratados como separadores.
		if !lastWasSpace {
			builder.WriteByte(' ')
			lastWasSpace = true
		}
	}

	return strings.TrimSpace(builder.String())
}
