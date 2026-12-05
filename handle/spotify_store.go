package handle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

var spotifyImportMutex sync.Mutex

func LoadSpotifyImport(dir, id string) (SpotifyImport, error) {
	spotifyImportMutex.Lock()
	defer spotifyImportMutex.Unlock()

	return loadSpotifyImportUnlocked(dir, id)
}

func loadSpotifyImportUnlocked(dir, id string) (SpotifyImport, error) {
	var data SpotifyImport

	if id == "" || filepath.Base(id) != id || id == "." || id == ".." {
		return data, fmt.Errorf("invalid import ID")
	}
	base := filepath.Join(dir, id)
	err := readJSON(filepath.Join(base, "analysis.json"), &data)
	if os.IsNotExist(err) {
		if err = readJSON(filepath.Join(dir, id+".json"), &data); err != nil {
			return data, err
		}
		if data.ID != id {
			return data, fmt.Errorf("invalid import ID")
		}
		if err = writeSpotifyImportUnlocked(dir, data); err != nil {
			return data, err
		}
	} else if err != nil {
		return data, err
	}
	if data.ID != id {
		return data, fmt.Errorf("invalid import ID")
	}
	var processing spotifyProcessing
	if err := readJSON(filepath.Join(base, "processing.json"), &processing); err != nil {
		return data, err
	}
	if processing.ImportID != id {
		return data, fmt.Errorf("invalid processing ID")
	}
	for i := range data.Results {
		state, ok := processing.Tracks[i]
		if !ok {
			state.QueueStatus = "pending"
		}
		data.Results[i].QueueStatus = state.QueueStatus
		data.Results[i].QueueError = state.QueueError
		data.Results[i].QueueUpdatedAt = state.QueueUpdatedAt
	}

	return data, nil
}

func ListSpotifyImports(dir string) ([]SpotifyImport, error) {
	spotifyImportMutex.Lock()
	defer spotifyImportMutex.Unlock()

	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return []SpotifyImport{}, nil
		}
		return nil, err
	}

	imports := []SpotifyImport{}
	seen := map[string]bool{}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() {
			if filepath.Ext(id) != ".json" {
				continue
			}
			id = id[:len(id)-5]
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		data, err := loadSpotifyImportUnlocked(dir, id)
		if err != nil {
			return nil, fmt.Errorf("import %s: %w", id, err)
		}
		imports = append(imports, data)
	}

	sort.Slice(imports, func(i, j int) bool {
		return imports[i].CreatedAt.After(imports[j].CreatedAt)
	})

	return imports, nil
}

func UpdateSpotifyImport(
	dir string,
	id string,
	update func(*SpotifyImport) error,
) error {
	spotifyImportMutex.Lock()
	defer spotifyImportMutex.Unlock()

	data, err := loadSpotifyImportUnlocked(dir, id)
	if err != nil {
		return err
	}

	if err := update(&data); err != nil {
		return err
	}

	return writeProcessing(filepath.Join(dir, id), data)
}

type spotifyTrackProcessing struct {
	SpotifyID      string     `json:"spotify_id,omitempty"`
	QueueStatus    string     `json:"queue_status"`
	QueueError     string     `json:"queue_error,omitempty"`
	QueueUpdatedAt *time.Time `json:"queue_updated_at,omitempty"`
}
type spotifyProcessing struct {
	ImportID  string                         `json:"import_id"`
	UpdatedAt time.Time                      `json:"updated_at"`
	Tracks    map[int]spotifyTrackProcessing `json:"tracks"`
}

func readJSON(path string, dest any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(content, dest)
}
func writeProcessing(base string, data SpotifyImport) error {
	state := spotifyProcessing{data.ID, time.Now().UTC(), map[int]spotifyTrackProcessing{}}
	for i, r := range data.Results {
		status := r.QueueStatus
		if status == "" {
			status = "pending"
		}
		state.Tracks[i] = spotifyTrackProcessing{r.Track.SpotifyID, status, r.QueueError, r.QueueUpdatedAt}
	}
	return atomicJSON(base, "processing.json", state)
}
func writeSpotifyImportUnlocked(dir string, data SpotifyImport) error {
	base := filepath.Join(dir, data.ID)
	if _, err := os.Stat(filepath.Join(base, "analysis.json")); err == nil {
		return fmt.Errorf("analysis already exists")
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := writeProcessing(base, data); err != nil {
		return err
	}
	data.Results = append([]SpotifyTrackResult(nil), data.Results...)
	for i := range data.Results {
		r := &data.Results[i]
		r.QueueStatus = ""
		r.QueueError = ""
		r.QueueUpdatedAt = nil
	}
	return atomicJSON(base, "analysis.json", data)
}
func atomicJSON(dir, name string, data any) error {
	content, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return fmt.Errorf("serializar importação: %w", err)
	}

	if err := os.MkdirAll(dir, 0750); err != nil {
		return err
	}

	target := filepath.Join(dir, name)

	temp, err := os.CreateTemp(dir, ".spotify-import-*.tmp")
	if err != nil {
		return err
	}

	tempName := temp.Name()
	defer os.Remove(tempName)

	if err := temp.Chmod(0600); err != nil {
		temp.Close()
		return err
	}

	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return err
	}

	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}

	if err := temp.Close(); err != nil {
		return err
	}

	if err := os.Rename(tempName, target); err != nil {
		return err
	}

	return nil
}

func ResetInterruptedSpotifyTracks(dir string) error {
	imports, err := ListSpotifyImports(dir)
	if err != nil {
		return err
	}

	for _, imported := range imports {
		err := UpdateSpotifyImport(dir, imported.ID, func(data *SpotifyImport) error {
			for i := range data.Results {
				result := &data.Results[i]

				if result.QueueStatus == "downloading" {
					result.QueueStatus = "queued"
					result.QueueError = "Download interrompido; aguardando retomada."
					now := time.Now().UTC()
					result.QueueUpdatedAt = &now
				}
			}
			return nil
		})

		if err != nil {
			return err
		}
	}

	return nil
}
