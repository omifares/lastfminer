package services

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/omifares/lastfminer/worker"
)

//go:embed tagger.py
var taggerScript string

type downloadDependencies struct {
	metadata func(context.Context, string, string, string) (TrackMetadata, error)
	command  func(context.Context, string, []string, []byte) ([]byte, error)
	client   *http.Client
}

type taggerResult struct {
	OK                bool              `json:"ok"`
	Tags              map[string]string `json:"tags"`
	EmbeddedCover     bool              `json:"embedded_cover"`
	Duration          float64           `json:"duration"`
	AudioSHA256Before string            `json:"audio_sha256_before"`
	AudioSHA256After  string            `json:"audio_sha256_after"`
	Issues            []struct {
		Field  string `json:"field"`
		Reason string `json:"reason"`
	} `json:"issues"`
}

// DownloadWithYtdlp preserves the original API for callers without a job context.
func DownloadWithYtdlp(artist, track, outputdir string) (worker.DownloadStatus, error) {
	return DownloadTrackWithYtdlp(context.Background(), artist, track, "", outputdir, os.TempDir())
}

func DownloadTrackWithYtdlp(ctx context.Context, artist, track, albumHint, outputdir, downloaddir string) (worker.DownloadStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	return downloadTrack(ctx, artist, track, albumHint, outputdir, downloaddir, downloadDependencies{
		metadata: FetchTrackMetadataForAlbum,
		command:  runDownloadCommand,
		client:   artworkClient(),
	})
}

func downloadTrack(ctx context.Context, artist, track, albumHint, outputdir, downloaddir string, deps downloadDependencies) (worker.DownloadStatus, error) {
	artist, track = strings.TrimSpace(artist), strings.TrimSpace(track)
	if !usableMetadataText(artist) || !usableMetadataText(track) {
		return "", fmt.Errorf("artista e título são obrigatórios e não podem ser NA")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	root, err := filepath.Abs(outputdir)
	if err != nil {
		return "", err
	}
	if err := ensureSafeDirectory(root); err != nil {
		return "", err
	}
	if existing, err := existingTrackForAlbum(filepath.Join(root, safePathComponent(artist)), track, albumHint); err != nil {
		return "", err
	} else if existing != "" {
		log.Printf("▶️ [Ignorado] A faixa já existe: %s", existing)
		return worker.DownloadSkippedExisting, nil
	}
	m, lookupErr := deps.metadata(ctx, artist, track, albumHint)
	if err := ctx.Err(); err != nil {
		return "", err
	}
	// Source identity is literal data, never a yt-dlp field/template expression.
	m.Artist, m.Title = artist, track
	if m.Album == "" && usableMetadataText(albumHint) {
		m.Album = strings.TrimSpace(albumHint)
		m.ReleaseType = explicitReleaseType(m.Album)
	}
	if lookupErr != nil {
		log.Printf("⚠️ [Metadados] %s - %s: %v", artist, track, lookupErr)
	}
	for _, issue := range m.Issues {
		log.Printf("⚠️ [Metadados] %s - %s: %s", artist, track, issue)
	}
	finalPath := trackDestination(root, m)
	if exists, err := usableExistingFile(finalPath); err != nil {
		return "", err
	} else if exists {
		return worker.DownloadSkippedExisting, nil
	}
	stagingRoot, err := filepath.Abs(downloaddir)
	if err != nil {
		return "", err
	}
	if pathWithin(root, stagingRoot) {
		return "", fmt.Errorf("o diretório de downloads temporários deve ficar fora da biblioteca")
	}
	if err := ensureSafeDirectory(stagingRoot); err != nil {
		return "", err
	}
	stage, err := os.MkdirTemp(stagingRoot, "lastfminer-")
	if err != nil {
		return "", err
	}
	finished := false
	defer func() {
		if finished {
			if err := os.RemoveAll(stage); err != nil {
				log.Printf("⚠️ Limpar temporários %s: %v", stage, err)
			}
		}
	}()
	fail := func(err error) (worker.DownloadStatus, error) {
		return "", fmt.Errorf("%w; arquivos para diagnóstico em %s", err, stage)
	}
	if err := writeDownloadJSON(filepath.Join(stage, "request.json"), m); err != nil {
		return fail(err)
	}
	// Fixed basename: %, :, quotes and Unicode in track names cannot become
	// output-template syntax. Renaming happens only after tagging and validation.
	outputTemplate := filepath.Join(strings.ReplaceAll(stage, "%", "%%"), "audio.%(ext)s")
	args := []string{
		"--extractor-args", "youtube:player_client=ios,android,mweb",
		"--no-playlist", "--no-simulate",
		"-x", "--audio-format", "mp3", "--audio-quality", "0",
		"--embed-metadata", "-o", outputTemplate,
		fmt.Sprintf("ytsearch1:%s - %s audio", artist, track),
	}
	if _, err := deps.command(ctx, "yt-dlp", args, nil); err != nil {
		return fail(fmt.Errorf("yt-dlp: %w", err))
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	stagedAudio := filepath.Join(stage, "audio.mp3")
	if exists, err := usableExistingFile(stagedAudio); err != nil {
		return fail(err)
	} else if !exists {
		return fail(fmt.Errorf("yt-dlp não produziu o MP3 esperado"))
	}
	coverPath := ""
	if m.CoverURL != "" {
		coverPath, err = downloadCover(ctx, deps.client, m.CoverURL, stage)
		if err != nil {
			log.Printf("⚠️ [Capa pendente] %s - %s: %v", artist, track, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	date := m.ReleaseDate
	if date == "" {
		date = m.Year
	}
	manifest := map[string]any{
		"path": stagedAudio, "artist": artist, "title": track,
		"album": m.Album, "album_artist": m.AlbumArtist, "date": date,
		"track_number": m.TrackNumber, "disc_number": m.DiscNumber,
		"release_type": m.ReleaseType, "cover_path": coverPath,
	}
	input, err := json.Marshal(manifest)
	if err != nil {
		return fail(err)
	}
	result, err := deps.command(ctx, "python3", []string{"-c", taggerScript}, input)
	if err != nil {
		return fail(fmt.Errorf("gravar e verificar tags: %w", err))
	}
	var verified taggerResult
	if err := json.Unmarshal(result, &verified); err != nil {
		return fail(fmt.Errorf("resposta inválida do gravador de tags: %w", err))
	}
	if !verified.OK || len(verified.AudioSHA256Before) != 64 || verified.AudioSHA256Before != verified.AudioSHA256After ||
		verified.Tags["artist"] != artist || verified.Tags["title"] != track || (coverPath != "" && !verified.EmbeddedCover) {
		return fail(fmt.Errorf("a verificação das tags ou da preservação do áudio falhou"))
	}
	// This catches grossly wrong search results, not the identity of a recording.
	if m.DurationMS > 0 {
		wanted := float64(m.DurationMS) / 1000
		if math.IsNaN(verified.Duration) || math.IsInf(verified.Duration, 0) || verified.Duration <= 0 || math.Abs(verified.Duration-wanted) > math.Max(30, wanted*0.20) {
			return fail(fmt.Errorf("duração incompatível com o catálogo: áudio %.1fs, catálogo %.1fs", verified.Duration, wanted))
		}
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if err := publishFile(stagedAudio, finalPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			if exists, checkErr := usableExistingFile(finalPath); checkErr == nil && exists {
				finished = true
				return worker.DownloadSkippedExisting, nil
			}
		}
		return fail(fmt.Errorf("publicar arquivo validado: %w", err))
	}
	if coverPath != "" {
		if err := publishFile(coverPath, filepath.Join(filepath.Dir(finalPath), filepath.Base(coverPath))); err != nil && !errors.Is(err, os.ErrExist) {
			log.Printf("⚠️ [Capa da pasta] %v; a capa continua embutida no MP3", err)
		}
	}
	for _, issue := range verified.Issues {
		log.Printf("⚠️ [Metadados pendentes] %s - %s: %s (%s)", artist, track, issue.Field, issue.Reason)
	}
	receipt := map[string]any{"version": 1, "path": finalPath, "metadata": m, "verification": verified}
	if err := writeDownloadJSON(finalPath+".metadata.json", receipt); err != nil {
		log.Printf("⚠️ Salvar recibo de metadados: %v", err)
	}
	finished = true
	return worker.DownloadCompleted, nil
}

func runDownloadCommand(ctx context.Context, name string, args []string, input []byte) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		message := stderr.String()
		if len(message) > 4096 {
			message = message[len(message)-4096:]
		}
		return nil, fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(message))
	}
	return stdout.Bytes(), nil
}
