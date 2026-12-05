package handle

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSpotifySeparateProcessingAndRecovery(t *testing.T) {
	dir := t.TempDir()
	data := SpotifyImport{ID: "test", Results: []SpotifyTrackResult{{Status: "not_found", QueueStatus: "downloading"}, {QueueStatus: "queued"}, {QueueStatus: "completed"}, {QueueStatus: "skipped_existing"}, {QueueStatus: "failed"}}}
	if err := saveSpotifyImport(dir, data); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, data.ID, "analysis.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(before, []byte("queue_status")) {
		t.Fatal("analysis contains processing")
	}
	if err := ResetInterruptedSpotifyTracks(dir); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSpotifyImport(dir, data.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"queued", "queued", "completed", "skipped_existing", "failed"} {
		if got.Results[i].QueueStatus != want {
			t.Fatalf("track %d: %s", i, got.Results[i].QueueStatus)
		}
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("analysis changed", err)
	}
}
func TestSpotifyLegacyMigration(t *testing.T) {
	dir := t.TempDir()
	data := SpotifyImport{ID: "legacy", Results: []SpotifyTrackResult{{QueueStatus: "completed"}}}
	if err := atomicJSON(dir, "legacy.json", data); err != nil {
		t.Fatal(err)
	}
	got, err := LoadSpotifyImport(dir, data.ID)
	if err != nil || got.Results[0].QueueStatus != "completed" {
		t.Fatal(got, err)
	}
	all, err := ListSpotifyImports(dir)
	if err != nil || len(all) != 1 {
		t.Fatal(all, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "legacy.json")); err != nil {
		t.Fatal(err)
	}
}
