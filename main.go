package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/omifares/lastfminer/config"
	"github.com/omifares/lastfminer/handle"
	"github.com/omifares/lastfminer/mixes"
	"github.com/omifares/lastfminer/services"
	"github.com/omifares/lastfminer/sources"
	"github.com/omifares/lastfminer/worker"
)

const MAX_QUEUE = 500
const SpotifyImportDir = "/app/data/spotify/imports"

var (
	appConfig   config.Config
	configMutex sync.RWMutex

	lastRecs  []services.Recommendation
	recsMutex sync.RWMutex

	mixEngine *mixes.Engine

	queue        = make(chan worker.Job, MAX_QUEUE)
	OutputDir    = "/music"
	DownloadDir  = "/downloads"
	PlaylistDir  = "/playlists"
	tmpl         = template.Must(template.ParseGlob("templates/*.html"))
	clients      = make(map[chan string]bool)
	clientsMutex sync.Mutex

	spotifyDispatchMu sync.Mutex
	spotifyDispatched = make(map[string]bool)
)

func loadTemplates() (*template.Template, error) {
	return template.ParseGlob("templates/*.html")
}

func executeMix(
	ctx context.Context,
	cfg config.Config,
	mix config.Mix,
) (int, int, error) {
	var source sources.Source

	switch mix.Source {
	case config.SourceLastFM:
		source = sources.NewLastFM(cfg.Username)
	case config.SourceLibrary:
		source = sources.NewLibrary(OutputDir)
	case config.SourceManual:
		source = sources.NewManual()
	default:
		return 0, 0, fmt.Errorf("fonte desconhecida: %q", mix.Source)
	}

	discovered, err := source.Discover(ctx, mix)
	if err != nil {
		return 0, 0, err
	}

	stateTracks := make([]mixes.Track, 0, len(discovered))
	for _, track := range discovered {
		stateTracks = append(stateTracks, mixes.Track{
			Artist: track.Artist,
			Title:  track.Title,
			Album:  track.Album,
		})
	}

	if err := mixEngine.Update(mix, stateTracks); err != nil {
		return len(discovered), 0, err
	}

	if err := services.SaveMixPlaylist(
		mix.Name,
		mix.ID,
		stateTracks,
		OutputDir,
		PlaylistDir,
	); err != nil {
		log.Printf("Erro ao salvar playlist do mix %q: %v", mix.Name, err)
	}

	added := 0
	for _, track := range discovered {
		if err := ctx.Err(); err != nil {
			return len(discovered), added, err
		}

		if !enqueue(services.Recommendation{
			Artist: track.Artist,
			Track:  track.Title,
			Album:  track.Album,
		}) {
			break
		}
		added++
	}

	return len(discovered), added, nil
}

func getConfig() config.Config {
	configMutex.RLock()
	defer configMutex.RUnlock()

	return appConfig
}

func enqueue(rec services.Recommendation) bool {
	select {
	case queue <- rec:
		return true
	default:
		return false
	}
}

func broadcast(msg string) {
	clientsMutex.Lock()
	defer clientsMutex.Unlock()

	for client := range clients {
		select {
		case client <- msg:
		default:
		}
	}
}

func escapeHTML(s string) string {
	return template.HTMLEscapeString(s)
}

func init() {
	var err error

	tmpl, err = loadTemplates()
	if err != nil {
		log.Fatalf("[WEB] Erro ao carregar templates: %v", err)
	}

	appConfig, err = config.LoadConfig()
	if err != nil {
		log.Fatal(err)
	}

	mixEngine, err = mixes.NewEngine(mixes.DefaultStatePath)
	if err != nil {
		log.Fatal(err)
	}

	workerCtx := context.Background()

	if err := handle.ResetInterruptedSpotifyTracks(SpotifyImportDir); err != nil {
		log.Fatalf("[SPOTIFY QUEUE] Erro ao recuperar fila: %v", err)
	}

	go worker.Run(
		workerCtx,
		queue,
		func(ctx context.Context, rec worker.Job) (worker.DownloadStatus, error) {
			if err := updateSpotifyJob(rec, "downloading", ""); err != nil {
				return "", fmt.Errorf("atualizar estado do download: %w", err)
			}

			log.Printf(
				"⬇️ [Fila] Iniciando download: %s - %s",
				rec.Artist,
				rec.Track,
			)

			broadcast(fmt.Sprintf(
				`A transferir: %s - %s...`,
				escapeHTML(rec.Artist),
				escapeHTML(rec.Track),
			))

			return services.DownloadTrackWithYtdlp(ctx, rec.Artist, rec.Track, rec.Album, OutputDir, DownloadDir)
		},
		func(result worker.Result) {
			rec := result.Job

			defer func() {
				spotifyDispatchMu.Lock()
				delete(spotifyDispatched, spotifyJobKey(rec))
				spotifyDispatchMu.Unlock()
			}()

			if result.Err != nil {
				if err := updateSpotifyJob(rec, "failed", result.Err.Error()); err != nil {
					log.Printf("[SPOTIFY QUEUE] Erro ao persistir falha: %v", err)
				}

				log.Printf(
					"❌ [Fila Erro] %s - %s: %v",
					rec.Artist,
					rec.Track,
					result.Err,
				)

				broadcast(fmt.Sprintf(
					`<div class="text-red-500 border-l-2 border-red-500 pl-2 mb-2">Erro: %s - %s</div>`,
					escapeHTML(rec.Artist),
					escapeHTML(rec.Track),
				))
				return
			}

			if err := updateSpotifyJob(rec, string(result.Status), ""); err != nil {
				log.Printf("[SPOTIFY QUEUE] Erro ao persistir conclusão: %v", err)
			}

			if result.Status == worker.DownloadSkippedExisting {
				log.Printf("[Fila Ignorado] %s - %s", rec.Artist, rec.Track)
				broadcast("Faixa já existente: " + escapeHTML(rec.Artist) + " - " + escapeHTML(rec.Track))
				return
			}
			log.Printf(
				"✅ [Fila Sucesso] Baixado: %s - %s",
				rec.Artist,
				rec.Track,
			)

			broadcast(fmt.Sprintf(
				`<div class="text-emerald-500 border-l-2 border-emerald-500 pl-2 mb-2">Sucesso: %s - %s</div>`,
				escapeHTML(rec.Artist),
				escapeHTML(rec.Track),
			))
		},
	)

	go startSpotifyQueueDispatcher(workerCtx)

	go startWeeklyCron()
}

func startWeeklyCron() {
	ticker := time.NewTicker(7 * 24 * time.Hour)
	defer ticker.Stop()

	for range ticker.C {
		cfg := getConfig()

		for _, mix := range cfg.Mixes {
			if !mix.Enabled || mix.Schedule != "weekly" {
				continue
			}

			log.Printf("[CRON] A executar mix %q...", mix.Name)

			discovered, added, err := executeMix(
				context.Background(),
				cfg,
				mix,
			)
			if err != nil {
				log.Printf("[CRON] Erro no mix %q: %v", mix.Name, err)
				continue
			}

			log.Printf(
				"[CRON] Mix %q: %d descobertas, %d na fila.",
				mix.Name,
				discovered,
				added,
			)
		}
	}
}

// Handles e web-server

func main() {

	mixHandler := &handle.Handler{
		GetConfig: getConfig,

		UpdateConfig: func(update func(*config.Config) error) error {
			configMutex.Lock()
			defer configMutex.Unlock()

			next := appConfig
			next.Mixes = append([]config.Mix(nil), appConfig.Mixes...)

			if err := update(&next); err != nil {
				return err
			}

			if err := config.SaveConfig(next); err != nil {
				return err
			}

			appConfig = next
			return nil
		},

		ExecuteMix: executeMix,

		SpotifyLibraryDir: "/music",
		SpotifyImportDir:  SpotifyImportDir,
	}

	http.Handle(
		"/static/",
		http.StripPrefix(
			"/static/",
			http.FileServer(http.Dir("./templates/static")),
		),
	)

	http.HandleFunc("/mix/save", mixHandler.HandleSaveMix)
	http.HandleFunc("/mix/delete", mixHandler.HandleDeleteMix)
	http.HandleFunc("/mix/run", mixHandler.HandleRunMix)

	http.HandleFunc("/", handleIndex)
	http.HandleFunc("/settings", handleSettings)
	http.HandleFunc("/sync", handleSync)
	http.HandleFunc("/download", handleDownload)
	http.HandleFunc("/download-all", handleDownloadAll)
	http.HandleFunc("/events", handleEvents)

	http.HandleFunc("/spotify/import", mixHandler.HandleSpotifyUpload)
	http.HandleFunc("/spotify/queue", handleSpotifyQueue)
	http.HandleFunc("/spotify/imports/latest", handleSpotifyLatestImport)
	http.HandleFunc("/spotify/imports/", handleSpotifyGetImport)

	log.Println("Servidor lastfm-miner em http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}

func handleEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming não suportado!", http.StatusInternalServerError)
		return
	}

	messageChan := make(chan string, 32)
	clientsMutex.Lock()
	clients[messageChan] = true
	clientsMutex.Unlock()

	defer func() {
		clientsMutex.Lock()
		delete(clients, messageChan)
		close(messageChan)
		clientsMutex.Unlock()
	}()

	for {
		select {
		case msg := <-messageChan:
			fmt.Fprintf(w, "data: %s\n\n", msg)
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	cfg := getConfig()
	state := mixEngine.Snapshot()

	data := services.MixPageData{
		Config:    cfg,
		MixStates: state.Mixes,
	}

	if err := tmpl.ExecuteTemplate(w, "index.html", data); err != nil {
		log.Printf("[WEB] Erro ao renderizar página: %v", err)
	}
}

func handleSettings(w http.ResponseWriter, r *http.Request) {
	username := strings.TrimSpace(r.FormValue("username"))
	limitStr := r.FormValue("limit")

	configMutex.Lock()

	oldConfig := appConfig
	appConfig.Username = username

	if limit, err := strconv.Atoi(limitStr); err == nil && limit > 0 {
		appConfig.Limit = limit
	}

	err := config.SaveConfig(appConfig)
	if err != nil {
		appConfig = oldConfig
	}

	cfg := appConfig
	configMutex.Unlock()

	if err != nil {
		http.Error(w, "Erro ao guardar configuração", http.StatusInternalServerError)
		return
	}

	log.Printf("[CONFIG] Username: %s, Limit: %d", cfg.Username, cfg.Limit)
	fmt.Fprintln(w, "Configurações guardadas!")
}

func handleSync(w http.ResponseWriter, r *http.Request) {
	cfg := getConfig()
	if cfg.Username == "" {
		http.Error(w, "Configure o username do Last.fm primeiro.", http.StatusBadRequest)
		return
	}

	recs, err := services.FetchRecommendations(cfg)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(
			w,
			"<div class='text-red-500 text-sm'>Erro: %s</div>",
			escapeHTML(err.Error()),
		)
		return
	}

	recsMutex.Lock()
	lastRecs = append([]services.Recommendation(nil), recs...)
	recsMutex.Unlock()
	var rendered bytes.Buffer
	if err := tmpl.ExecuteTemplate(&rendered, "recs_list", recs); err != nil {
		log.Printf("[WEB] Erro ao renderizar recomendações: %v", err)
		http.Error(w, "Erro ao renderizar recomendações.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(rendered.Bytes())
}

func handleDownload(w http.ResponseWriter, r *http.Request) {
	artist := strings.TrimSpace(r.FormValue("artist"))
	track := strings.TrimSpace(r.FormValue("track"))
	album := strings.TrimSpace(r.FormValue("album"))

	if artist == "" || track == "" {
		http.Error(w, "Artista e faixa são obrigatórios.", http.StatusBadRequest)
		return
	}

	if !enqueue(services.Recommendation{Artist: artist, Track: track, Album: album}) {
		http.Error(w, "Fila cheia. Tente novamente mais tarde.", http.StatusServiceUnavailable)
		return
	}

	fmt.Fprintf(w, "✓ '%s' adicionada à fila!", escapeHTML(track))
}

func handleSpotifyLatestImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Método não permitido.", http.StatusMethodNotAllowed)
		return
	}

	imports, err := handle.ListSpotifyImports(SpotifyImportDir)
	if err != nil {
		http.Error(w, "Erro ao consultar importações.", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")

	if len(imports) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	json.NewEncoder(w).Encode(imports[0])
}

func handleSpotifyGetImport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Método não permitido.", http.StatusMethodNotAllowed)
		return
	}

	id := strings.TrimPrefix(r.URL.Path, "/spotify/imports/")

	if len(id) != 32 {
		http.Error(w, "Identificador inválido.", http.StatusBadRequest)
		return
	}

	if _, err := hex.DecodeString(id); err != nil {
		http.Error(w, "Identificador inválido.", http.StatusBadRequest)
		return
	}

	data, err := handle.LoadSpotifyImport(SpotifyImportDir, id)
	if err != nil {
		http.Error(w, "Importação não encontrada.", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(data)
}

func handleDownloadAll(w http.ResponseWriter, r *http.Request) {
	recsMutex.RLock()
	recs := append([]services.Recommendation(nil), lastRecs...)
	recsMutex.RUnlock()

	if len(recs) == 0 {
		http.Error(w, "Nenhuma recomendação disponível.", http.StatusBadRequest)
		return
	}

	added := 0
	for _, rec := range recs {
		if !enqueue(rec) {
			break
		}
		added++
	}

	if added < len(recs) {
		http.Error(
			w,
			fmt.Sprintf(
				"Fila cheia: %d de %d faixas adicionadas. Tente novamente para as restantes.",
				added,
				len(recs),
			),
			http.StatusServiceUnavailable,
		)
		return
	}

	fmt.Fprintf(w, "%d faixas adicionadas à fila.", added)
}

type spotifyQueueRequest struct {
	ImportID string `json:"import_id"`
	Indexes  []int  `json:"indexes"`
}

type spotifyQueueResponse struct {
	Accepted         int   `json:"accepted"`
	Rejected         int   `json:"rejected"`
	AcceptedIndexes  []int `json:"accepted_indexes"`
	ProcessedIndexes []int `json:"processed_indexes"`
}

func handleSpotifyQueue(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Método não permitido.", http.StatusMethodNotAllowed)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)

	var req spotifyQueueRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Requisição inválida.", http.StatusBadRequest)
		return
	}

	if len(req.ImportID) != 32 {
		http.Error(w, "Identificador de importação inválido.", http.StatusBadRequest)
		return
	}

	if _, err := hex.DecodeString(req.ImportID); err != nil {
		http.Error(w, "Identificador de importação inválido.", http.StatusBadRequest)
		return
	}

	if len(req.Indexes) == 0 {
		http.Error(w, "Nenhuma faixa selecionada.", http.StatusBadRequest)
		return
	}

	result := spotifyQueueResponse{
		AcceptedIndexes:  []int{},
		ProcessedIndexes: []int{},
	}

	seen := make(map[int]bool)

	err := handle.UpdateSpotifyImport(
		SpotifyImportDir,
		req.ImportID,
		func(data *handle.SpotifyImport) error {
			for _, index := range req.Indexes {
				if seen[index] {
					result.Rejected++
					continue
				}
				seen[index] = true

				if index < 0 || index >= len(data.Results) {
					result.Rejected++
					continue
				}

				entry := &data.Results[index]

				if entry.Status != "not_found" {
					result.Rejected++
					continue
				}

				if strings.TrimSpace(entry.Track.Artist) == "" ||
					strings.TrimSpace(entry.Track.Title) == "" {
					result.Rejected++
					continue
				}

				// Evita adicionar novamente faixas já processadas
				// ou que já estão aguardando processamento.
				switch entry.QueueStatus {
				case "queued", "downloading", "completed", "skipped_existing":
					result.Rejected++
					result.ProcessedIndexes = append(
						result.ProcessedIndexes,
						index,
					)
					continue
				}

				entry.QueueStatus = "queued"
				entry.QueueError = ""

				now := time.Now().UTC()
				entry.QueueUpdatedAt = &now

				result.Accepted++
				result.AcceptedIndexes = append(
					result.AcceptedIndexes,
					index,
				)
				result.ProcessedIndexes = append(
					result.ProcessedIndexes,
					index,
				)
			}

			return nil
		},
	)

	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "Importação não encontrada.", http.StatusNotFound)
			return
		}

		http.Error(w, "Não foi possível atualizar a importação.", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(result)
}

func spotifyJobKey(job worker.Job) string {
	return fmt.Sprintf("%s:%d", job.ImportID, job.TrackIndex)
}

func startSpotifyQueueDispatcher(ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		dispatchSpotifyPending()

		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func dispatchSpotifyPending() {
	imports, err := handle.ListSpotifyImports(SpotifyImportDir)
	if err != nil {
		log.Printf("[SPOTIFY QUEUE] Erro ao listar importações: %v", err)
		return
	}

	for _, imported := range imports {
		for index, result := range imported.Results {
			if result.QueueStatus != "queued" {
				continue
			}

			job := worker.Job{
				Artist:     result.Track.Artist,
				Track:      result.Track.Title,
				Album:      result.Track.Album,
				ImportID:   imported.ID,
				TrackIndex: index,
			}

			key := spotifyJobKey(job)

			spotifyDispatchMu.Lock()
			alreadyDispatched := spotifyDispatched[key]
			if alreadyDispatched {
				spotifyDispatchMu.Unlock()
				continue
			}

			select {
			case queue <- job:
				spotifyDispatched[key] = true
				spotifyDispatchMu.Unlock()

			default:
				spotifyDispatchMu.Unlock()
				return
			}
		}
	}
}

func updateSpotifyJob(job worker.Job, statusValue, message string) error {
	if job.ImportID == "" {
		return nil
	}

	return handle.UpdateSpotifyImport(
		SpotifyImportDir,
		job.ImportID,
		func(data *handle.SpotifyImport) error {
			if job.TrackIndex < 0 || job.TrackIndex >= len(data.Results) {
				return fmt.Errorf("índice da faixa inválido")
			}

			result := &data.Results[job.TrackIndex]

			result.QueueStatus = statusValue
			result.QueueError = message

			now := time.Now().UTC()
			result.QueueUpdatedAt = &now

			return nil
		},
	)
}
