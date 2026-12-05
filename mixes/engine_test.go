package mixes

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestUpdateReplaceAndAppend(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")

	engine, err := NewEngine(path)
	if err != nil {
		t.Fatalf("NewEngine(): %v", err)
	}

	mix := Mix{
		ID:         "favorites",
		UpdateMode: UpdateReplace,
		Preserve:   true,
	}

	initial := []Track{
		{Artist: "Artist A", Title: "Track 1"},
		{Artist: "Artist B", Title: "Track 2"},
	}

	if err := engine.Update(mix, initial); err != nil {
		t.Fatalf("Update replace: %v", err)
	}

	mix.UpdateMode = UpdateAppend
	additional := []Track{
		{Artist: " artist a ", Title: " TRACK 1 "},
		{Artist: "Artist C", Title: "Track 3"},
	}

	if err := engine.Update(mix, additional); err != nil {
		t.Fatalf("Update append: %v", err)
	}

	got, ok := engine.Get("favorites")
	if !ok {
		t.Fatal("mix não encontrado")
	}

	want := []Track{
		{Artist: "Artist A", Title: "Track 1"},
		{Artist: "Artist B", Title: "Track 2"},
		{Artist: "Artist C", Title: "Track 3"},
	}

	if !reflect.DeepEqual(got.Tracks, want) {
		t.Errorf("faixas = %#v; esperado %#v", got.Tracks, want)
	}

	if !got.Preserve {
		t.Error("Preserve deveria continuar true")
	}
	if got.UpdateMode != UpdateAppend {
		t.Errorf("UpdateMode = %q; esperado append", got.UpdateMode)
	}

	// Verifica que o estado sobrevive a uma recarga do disco.
	reloaded, err := NewEngine(path)
	if err != nil {
		t.Fatalf("recarregar engine: %v", err)
	}

	persisted, ok := reloaded.Get("favorites")
	if !ok {
		t.Fatal("mix não encontrado após recarga")
	}
	if !reflect.DeepEqual(persisted.Tracks, want) {
		t.Errorf("estado persistido = %#v; esperado %#v", persisted.Tracks, want)
	}
}

func TestReplaceWithEmptyDiscoveryPreservesPreviousTracks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")

	engine, err := NewEngine(path)
	if err != nil {
		t.Fatal(err)
	}

	mix := Mix{ID: "rock", UpdateMode: UpdateReplace}
	original := []Track{
		{Artist: "Artist A", Title: "Track 1"},
	}

	if err := engine.Update(mix, original); err != nil {
		t.Fatal(err)
	}

	err = engine.Update(mix, nil)
	if err == nil {
		t.Fatal("esperava erro ao substituir por descoberta vazia")
	}
	if !strings.Contains(err.Error(), "descoberta vazia") {
		t.Errorf("erro inesperado: %v", err)
	}

	got, ok := engine.Get("rock")
	if !ok {
		t.Fatal("mix não encontrado")
	}
	if !reflect.DeepEqual(got.Tracks, original) {
		t.Errorf("faixas foram alteradas: %#v", got.Tracks)
	}
}

func TestUpdateRejectsInvalidInput(t *testing.T) {
	engine, err := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		mix  Mix
	}{
		{
			name: "ID vazio",
			mix:  Mix{UpdateMode: UpdateAppend},
		},
		{
			name: "modo inválido",
			mix:  Mix{ID: "rock", UpdateMode: "unknown"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := engine.Update(tt.mix, []Track{
				{Artist: "Artist A", Title: "Track 1"},
			}); err == nil {
				t.Fatal("esperava erro")
			}
		})
	}

	if _, err := os.Stat(filepath.Join(filepath.Dir(engine.path), "state.json")); err != nil &&
		!os.IsNotExist(err) {
		t.Fatalf("erro inesperado ao verificar estado: %v", err)
	}
}

func TestDeduplicateTrimsAndIgnoresInvalidTracks(t *testing.T) {
	input := []Track{
		{Artist: " Artist A ", Title: " Track 1 "},
		{Artist: "artist a", Title: "track 1"},
		{Artist: "", Title: "Sem artista"},
		{Artist: "Sem título", Title: "  "},
		{Artist: "Artist B", Title: "Track 2"},
	}

	got := deduplicate(input)
	want := []Track{
		{Artist: "Artist A", Title: "Track 1"},
		{Artist: "Artist B", Title: "Track 2"},
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("deduplicate() = %#v; esperado %#v", got, want)
	}
}

func TestSnapshotDoesNotExposeInternalTracks(t *testing.T) {
	engine, err := NewEngine(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}

	err = engine.Update(
		Mix{ID: "test", UpdateMode: UpdateAppend},
		[]Track{{Artist: "Artist A", Title: "Track 1"}},
	)
	if err != nil {
		t.Fatal(err)
	}

	snapshot := engine.Snapshot()
	state := snapshot.Mixes["test"]
	state.Tracks[0].Title = "Alterado"
	snapshot.Mixes["test"] = state

	got, _ := engine.Get("test")
	if got.Tracks[0].Title != "Track 1" {
		t.Fatal("Snapshot expôs o estado interno do engine")
	}
}
