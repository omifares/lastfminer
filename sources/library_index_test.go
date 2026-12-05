package sources

import (
	"testing"

	"github.com/omifares/lastfminer/config"
)

func TestLibraryTrackKeyNormalizesText(t *testing.T) {
	first := libraryTrackKey("Beyoncé", "Déjà Vu!")
	second := libraryTrackKey("BEYONCE", "Deja Vu")

	if first != second {
		t.Fatalf("esperava chaves iguais, recebeu %q e %q", first, second)
	}
}

func TestMatchLibraryTrack(t *testing.T) {
	index := LibraryIndex{
		libraryTrackKey("Radiohead", "No Surprises"): {
			{
				Artist: "Radiohead",
				Title:  "No Surprises",
				Path:   "/music/Radiohead/OK Computer/05 - No Surprises.flac",
			},
		},
	}

	track := config.Track{
		Artist: "RADIOHEAD",
		Title:  "No Surprises",
	}

	status, matches := MatchLibraryTrack(track, index)

	if status != "exists" {
		t.Fatalf("esperava exists, recebeu %q", status)
	}
	if len(matches) != 1 {
		t.Fatalf("esperava 1 correspondência, recebeu %d", len(matches))
	}
}

func TestMatchLibraryTrackNotFound(t *testing.T) {
	index := LibraryIndex{}

	track := config.Track{
		Artist: "Pink Floyd",
		Title:  "Echoes",
	}

	status, matches := MatchLibraryTrack(track, index)

	if status != "not_found" {
		t.Fatalf("esperava not_found, recebeu %q", status)
	}
	if len(matches) != 0 {
		t.Fatalf("esperava zero correspondências, recebeu %d", len(matches))
	}
}

func TestMatchLibraryTrackAmbiguous(t *testing.T) {
	key := libraryTrackKey("The Cure", "Pictures of You")

	index := LibraryIndex{
		key: {
			{
				Artist: "The Cure",
				Title:  "Pictures of You",
				Path:   "/music/The Cure/Disintegration/04 - Pictures of You.flac",
			},
			{
				Artist: "The Cure",
				Title:  "Pictures of You",
				Path:   "/music/The Cure/Greatest Hits/02 - Pictures of You.mp3",
			},
		},
	}

	track := config.Track{
		Artist: "The Cure",
		Title:  "Pictures of You",
	}

	status, matches := MatchLibraryTrack(track, index)

	if status != "ambiguous" {
		t.Fatalf("esperava ambiguous, recebeu %q", status)
	}
	if len(matches) != 2 {
		t.Fatalf("esperava 2 correspondências, recebeu %d", len(matches))
	}
}

func TestLibraryTrackKeyRemasterNormalization(t *testing.T) {
	tests := []struct {
		name  string
		title string
	}{
		{"Remaster com hífen", "April - 2000 Remaster"},
		{"Remaster entre parênteses", "April (2000 Remaster)"},
		{"Remastered com colchetes", "April [2000 Remastered]"},
		{"Remastered sem ano", "April - Remastered"},
	}

	expected := libraryTrackKey("Deep Purple", "April")

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := libraryTrackKey("Deep Purple", tt.title)

			if got != expected {
				t.Errorf("esperado %q, recebido %q", expected, got)
			}
		})
	}
}

func TestLibraryTrackKeyPreservesAlternateVersions(t *testing.T) {
	versions := []string{
		"April - Live",
		"April - Acoustic",
		"April - Remix",
		"April - Demo",
		"April - Radio Edit",
	}

	expected := libraryTrackKey("Deep Purple", "April")

	for _, title := range versions {
		got := libraryTrackKey("Deep Purple", title)

		if got == expected {
			t.Errorf("versão alternativa foi normalizada indevidamente: %q", title)
		}
	}
}
