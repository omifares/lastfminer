package sources

import (
	"context"
	"strings"
	"testing"
)

func TestParseSpotifyCSV(t *testing.T) {
	input := `Track name,Artist name,Album,Playlist name,Type,ISRC,Spotify - id
Mourn,Sentenced,Frozen,Favorite Songs,Favorite,US4E40494612,4KcNupwVIuM2AOoiKdgpRf
Tonight He Grins Again,Savatage,Streets - A Rock Opera (2011 Edition),Favorite Songs,Favorite,DEH841100023,5kl5LYhWPeKW5dgf8NO84p
`

	result, err := ParseSpotifyCSV(
		context.Background(),
		strings.NewReader(input),
	)

	if err != nil {
		t.Fatalf("erro inesperado: %v", err)
	}

	if result.Imported != 2 {
		t.Fatalf("esperava 2 faixas, recebeu %d", result.Imported)
	}

	if result.PlaylistName != "Favorite Songs" {
		t.Errorf(
			"playlist incorreta: %q",
			result.PlaylistName,
		)
	}

	track := result.Tracks[0]

	if track.Artist != "Sentenced" {
		t.Errorf("artista incorreto: %q", track.Artist)
	}

	if track.Title != "Mourn" {
		t.Errorf("título incorreto: %q", track.Title)
	}

	if track.ISRC != "US4E40494612" {
		t.Errorf("ISRC incorreto: %q", track.ISRC)
	}

	if track.SpotifyID != "4KcNupwVIuM2AOoiKdgpRf" {
		t.Errorf("Spotify ID incorreto: %q", track.SpotifyID)
	}
}

func TestParseSpotifyCSVDuplicateSpotifyID(t *testing.T) {
	input := `Track name,Artist name,Album,Playlist name,Type,ISRC,Spotify - id
Song A,Artist A,Album A,Playlist,Favorite,ISRC001,spotify001
Song B,Artist B,Album B,Playlist,Favorite,ISRC002,spotify001
Song A,Artist A,Album A,Playlist,Favorite,ISRC001,spotify003
`

	result, err := ParseSpotifyCSV(
		context.Background(),
		strings.NewReader(input),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Imported != 2 {
		t.Errorf("esperava 2 faixas, recebeu %d", result.Imported)
	}

	if result.Duplicates != 1 {
		t.Errorf("esperava 1 duplicata, recebeu %d", result.Duplicates)
	}
}

func TestParseSpotifyCSVPreservesDifferentVersions(t *testing.T) {
	input := `Track name,Artist name,Album,Playlist name,Type,ISRC,Spotify - id
Song A,Artist A,Album Original,Playlist,Favorite,ISRC001,spotify001
Song A,Artist A,Album Remastered,Playlist,Favorite,ISRC002,spotify002
`

	result, err := ParseSpotifyCSV(
		context.Background(),
		strings.NewReader(input),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Imported != 2 {
		t.Errorf(
			"as duas versões deveriam ser preservadas; recebeu %d",
			result.Imported,
		)
	}
}

func TestParseSpotifyCSVSkipsIncompleteRows(t *testing.T) {
	input := `Track name,Artist name,Album,Playlist name,Type,ISRC,Spotify - id
Song A,Artist A,Album A,Playlist,Favorite,ISRC001,spotify001
,Artist B,Album B,Playlist,Favorite,ISRC002,spotify002
Song C,,Album C,Playlist,Favorite,ISRC003,spotify003
`

	result, err := ParseSpotifyCSV(
		context.Background(),
		strings.NewReader(input),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Imported != 1 {
		t.Errorf("esperava 1 faixa, recebeu %d", result.Imported)
	}

	if result.Skipped != 2 {
		t.Errorf("esperava 2 ignoradas, recebeu %d", result.Skipped)
	}
}

func TestParseSpotifyCSVInvalidHeader(t *testing.T) {
	input := `Title,Artist,Album
Song A,Artist A,Album A
`

	_, err := ParseSpotifyCSV(
		context.Background(),
		strings.NewReader(input),
	)

	if err == nil {
		t.Fatal("esperava erro para cabeçalho inválido")
	}
}

func TestParseSpotifyCSVWithBOMAndAccents(t *testing.T) {
	input := "\uFEFFTrack name,Artist name,Album,Playlist name,Type,ISRC,Spotify - id\n" +
		"Eu Amo Você,Tim Maia,Tim Maia,Favorite Songs,Favorite,BRMCA7000087,5NKazDaAas5neT8YIJvWS8\n"

	result, err := ParseSpotifyCSV(
		context.Background(),
		strings.NewReader(input),
	)

	if err != nil {
		t.Fatal(err)
	}

	if result.Imported != 1 {
		t.Fatalf("esperava 1 faixa, recebeu %d", result.Imported)
	}

	if result.Tracks[0].Title != "Eu Amo Você" {
		t.Errorf("acentuação incorreta: %q", result.Tracks[0].Title)
	}
}

func TestParseSpotifyCSVCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	input := `Track name,Artist name,Album,Playlist name,Type,ISRC,Spotify - id
Song A,Artist A,Album A,Playlist,Favorite,ISRC001,spotify001
`

	_, err := ParseSpotifyCSV(ctx, strings.NewReader(input))

	if err == nil {
		t.Fatal("esperava erro de contexto cancelado")
	}
}
