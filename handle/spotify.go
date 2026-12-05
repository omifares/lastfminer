package handle

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/omifares/lastfminer/config"
	"github.com/omifares/lastfminer/sources"
)

const maxSpotifyUploadSize = 10 << 20 // 10 MB

type SpotifyTrackResult struct {
	Track          config.Track           `json:"track"`
	Status         string                 `json:"status"`
	Matches        []sources.LibraryEntry `json:"matches,omitempty"`
	QueueStatus    string                 `json:"queue_status,omitempty"`
	QueueError     string                 `json:"queue_error,omitempty"`
	QueueUpdatedAt *time.Time             `json:"queue_updated_at,omitempty"`
}

type SpotifyImport struct {
	ID               string               `json:"id"`
	OriginalFilename string               `json:"original_filename"`
	CreatedAt        time.Time            `json:"created_at"`
	PlaylistName     string               `json:"playlist_name"`
	Type             string               `json:"type"`
	RowsRead         int                  `json:"rows_read"`
	Imported         int                  `json:"imported"`
	Skipped          int                  `json:"skipped"`
	Duplicates       int                  `json:"duplicates"`
	Existing         int                  `json:"existing"`
	NotFound         int                  `json:"not_found"`
	Ambiguous        int                  `json:"ambiguous"`
	Tracks           []config.Track       `json:"tracks"`
	Results          []SpotifyTrackResult `json:"results"`
}

func (h *Handler) HandleSpotifyUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Método não permitido.", http.StatusMethodNotAllowed)
		return
	}

	if h.SpotifyImportDir == "" || h.SpotifyLibraryDir == "" {
		http.Error(w, "Diretórios da importação ou biblioteca não configurados.", http.StatusInternalServerError)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxSpotifyUploadSize)

	if err := r.ParseMultipartForm(maxSpotifyUploadSize); err != nil {
		http.Error(w, "Não foi possível processar o upload. Verifique se o arquivo não ultrapassa 10 MB.", http.StatusBadRequest)
		return
	}

	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "Selecione um arquivo CSV.", http.StatusBadRequest)
		return
	}
	defer file.Close()

	if !strings.EqualFold(filepath.Ext(header.Filename), ".csv") {
		http.Error(w, "O arquivo precisa ter a extensão .csv.", http.StatusBadRequest)
		return
	}

	parsed, err := sources.ParseSpotifyCSV(r.Context(), file)
	if err != nil {
		if r.Context().Err() != nil {
			http.Error(w, "Importação cancelada.", http.StatusRequestTimeout)
			return
		}
		http.Error(w, "CSV inválido: "+err.Error(), http.StatusBadRequest)
		return
	}

	if parsed.Imported == 0 {
		http.Error(w, "O CSV não contém faixas válidas para importar.", http.StatusBadRequest)
		return
	}

	index, err := sources.BuildLibraryIndex(r.Context(), h.SpotifyLibraryDir)
	if err != nil {
		if r.Context().Err() != nil {
			http.Error(w, "Análise cancelada.", http.StatusRequestTimeout)
			return
		}
		http.Error(w, "Não foi possível analisar a biblioteca: "+err.Error(), http.StatusInternalServerError)
		return
	}

	results := make([]SpotifyTrackResult, 0, len(parsed.Tracks))
	var existing, notFound, ambiguous int

	for _, track := range parsed.Tracks {
		if err := r.Context().Err(); err != nil {
			http.Error(w, "Análise cancelada.", http.StatusRequestTimeout)
			return
		}

		status, matches := sources.MatchLibraryTrack(track, index)

		switch status {
		case "exists":
			existing++
		case "not_found":
			notFound++
		case "ambiguous":
			ambiguous++
		}

		results = append(results, SpotifyTrackResult{
			Track:   track,
			Status:  status,
			Matches: matches,
		})
	}

	id, err := newSpotifyImportID()
	if err != nil {
		http.Error(w, "Não foi possível gerar o identificador da importação.", http.StatusInternalServerError)
		return
	}

	importData := SpotifyImport{
		ID:               id,
		OriginalFilename: filepath.Base(header.Filename),
		CreatedAt:        time.Now().UTC(),
		PlaylistName:     parsed.PlaylistName,
		Type:             parsed.Type,
		RowsRead:         parsed.RowsRead,
		Imported:         parsed.Imported,
		Skipped:          parsed.Skipped,
		Duplicates:       parsed.Duplicates,
		Existing:         existing,
		NotFound:         notFound,
		Ambiguous:        ambiguous,
		Tracks:           parsed.Tracks,
		Results:          results,
	}

	if err := saveSpotifyImport(h.SpotifyImportDir, importData); err != nil {
		http.Error(w, "Não foi possível salvar a importação.", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusCreated)

	_ = json.NewEncoder(w).Encode(importData)
}

func newSpotifyImportID() (string, error) {
	value := make([]byte, 16)

	if _, err := rand.Read(value); err != nil {
		return "", err
	}

	return hex.EncodeToString(value), nil
}

func saveSpotifyImport(dir string, data SpotifyImport) error {
	spotifyImportMutex.Lock()
	defer spotifyImportMutex.Unlock()

	return writeSpotifyImportUnlocked(dir, data)
}
