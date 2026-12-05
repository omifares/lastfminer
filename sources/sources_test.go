package sources

import (
	"reflect"
	"testing"

	"github.com/omifares/lastfminer/config"
)

func TestLimitTracksRemovesDuplicatesAndRespectsLimit(t *testing.T) {
	input := []config.Track{
		{Artist: " Artist A ", Title: " Track 1 "},
		{Artist: "artist a", Title: "track 1"},
		{Artist: "Artist B", Title: "Track 2"},
		{Artist: "Artist C", Title: "Track 3"},
		{Artist: "", Title: "Sem artista"},
	}

	got := LimitTracks(input, 2)
	want := []config.Track{
		{Artist: "Artist A", Title: "Track 1"},
		{Artist: "Artist B", Title: "Track 2"},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("LimitTracks() = %#v; esperado %#v", got, want)
	}
}

func TestLimitTracksNonPositiveLimitMeansUnlimited(t *testing.T) {
	input := []config.Track{
		{Artist: "Artist A", Title: "Track 1"},
		{Artist: "Artist B", Title: "Track 2"},
	}

	got := LimitTracks(input, 0)
	if len(got) != 2 {
		t.Errorf("recebeu %d faixas; esperava 2", len(got))
	}
}

func TestMatchesFilters(t *testing.T) {
	tests := []struct {
		name   string
		track  config.Track
		mix    config.Mix
		expect bool
	}{
		{
			name:   "sem filtros",
			track:  config.Track{Artist: "Artist A", Title: "Track 1"},
			mix:    config.Mix{},
			expect: true,
		},
		{
			name:  "artista permitido",
			track: config.Track{Artist: "Artist A", Title: "Track 1"},
			mix: config.Mix{
				Artists: []string{" artist a "},
			},
			expect: true,
		},
		{
			name:  "artista fora da lista",
			track: config.Track{Artist: "Artist B", Title: "Track 1"},
			mix: config.Mix{
				Artists: []string{"Artist A"},
			},
			expect: false,
		},
		{
			name:  "artista excluído",
			track: config.Track{Artist: "Artist A", Title: "Track 1"},
			mix: config.Mix{
				Exclude: []string{" artist a "},
			},
			expect: false,
		},
		{
			name:  "título excluído",
			track: config.Track{Artist: "Artist A", Title: "Track 1"},
			mix: config.Mix{
				Exclude: []string{"track 1"},
			},
			expect: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MatchesFilters(tt.track, tt.mix)
			if got != tt.expect {
				t.Errorf("MatchesFilters() = %v; esperado %v", got, tt.expect)
			}
		})
	}
}
