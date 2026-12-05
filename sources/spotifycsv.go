package sources

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strings"

	"github.com/omifares/lastfminer/config"
)

type SpotifyCSVImport struct {
	PlaylistName string
	Type         string
	Tracks       []config.Track

	RowsRead   int
	Imported   int
	Skipped    int
	Duplicates int
}

type spotifyCSVColumns struct {
	title        int
	artist       int
	album        int
	playlistName int
	trackType    int
	isrc         int
	spotifyID    int
}

func ParseSpotifyCSV(
	ctx context.Context,
	reader io.Reader,
) (*SpotifyCSVImport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	csvReader := csv.NewReader(reader)

	// Permite registros com quantidade variável de colunas.
	csvReader.FieldsPerRecord = -1
	csvReader.TrimLeadingSpace = true

	header, err := csvReader.Read()
	if err != nil {
		if err == io.EOF {
			return nil, fmt.Errorf("arquivo CSV vazio")
		}
		return nil, fmt.Errorf("ler cabeçalho CSV: %w", err)
	}

	columns, err := findSpotifyCSVColumns(header)
	if err != nil {
		return nil, err
	}

	result := &SpotifyCSVImport{
		Tracks: make([]config.Track, 0),
	}

	seenSpotifyIDs := make(map[string]struct{})

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		record, err := csvReader.Read()

		if err == io.EOF {
			break
		}

		result.RowsRead++

		if err != nil {
			if parseErr, ok := err.(*csv.ParseError); ok {
				return nil, fmt.Errorf(
					"erro no CSV próximo da linha %d: %w",
					parseErr.Line,
					err,
				)
			}

			return nil, fmt.Errorf("ler registro CSV: %w", err)
		}

		// Ignora registros sem os campos obrigatórios.
		title := csvValue(record, columns.title)
		artist := csvValue(record, columns.artist)
		spotifyID := csvValue(record, columns.spotifyID)

		if title == "" || artist == "" || spotifyID == "" {
			result.Skipped++
			continue
		}

		// O Spotify ID identifica a entrada original.
		// Não deduplicamos apenas por artista e título.
		if _, exists := seenSpotifyIDs[spotifyID]; exists {
			result.Duplicates++
			continue
		}

		seenSpotifyIDs[spotifyID] = struct{}{}

		track := config.Track{
			Title:     title,
			Artist:    artist,
			Album:     csvValue(record, columns.album),
			ISRC:      csvValue(record, columns.isrc),
			SpotifyID: spotifyID,
			Source:    "spotify",
		}

		if result.PlaylistName == "" {
			result.PlaylistName = csvValue(record, columns.playlistName)
		}

		if result.Type == "" {
			result.Type = csvValue(record, columns.trackType)
		}

		result.Tracks = append(result.Tracks, track)
		result.Imported++
	}

	return result, nil
}

func findSpotifyCSVColumns(
	header []string,
) (spotifyCSVColumns, error) {
	index := make(map[string]int, len(header))

	for i, column := range header {
		name := normalizeCSVHeader(column)
		index[name] = i
	}

	columns := spotifyCSVColumns{
		title:        -1,
		artist:       -1,
		album:        -1,
		playlistName: -1,
		trackType:    -1,
		isrc:         -1,
		spotifyID:    -1,
	}

	getIndex := func(name string) int {
		if i, ok := index[name]; ok {
			return i
		}
		return -1
	}

	columns.title = getIndex("track name")
	columns.artist = getIndex("artist name")
	columns.album = getIndex("album")
	columns.playlistName = getIndex("playlist name")
	columns.trackType = getIndex("type")
	columns.isrc = getIndex("isrc")
	columns.spotifyID = getIndex("spotify - id")

	required := []struct {
		name  string
		index int
	}{
		{"Track name", columns.title},
		{"Artist name", columns.artist},
		{"Album", columns.album},
		{"Playlist name", columns.playlistName},
		{"Type", columns.trackType},
		{"ISRC", columns.isrc},
		{"Spotify - id", columns.spotifyID},
	}

	for _, column := range required {
		if column.index < 0 {
			return columns, fmt.Errorf(
				"coluna obrigatória ausente no CSV: %s",
				column.name,
			)
		}
	}

	return columns, nil
}

func normalizeCSVHeader(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(value, "\uFEFF")

	return strings.ToLower(value)
}

func csvValue(record []string, index int) string {
	if index < 0 || index >= len(record) {
		return ""
	}

	return strings.TrimSpace(record[index])
}
