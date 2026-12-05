package services

import (
	"fmt"
	"github.com/omifares/lastfminer/worker"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
)

func DownloadWithYtdlp(artist string, track string, outputdir string) (worker.DownloadStatus, error) {
	album, year, coverURL, trackNum := FetchMetadata(artist, track)

	var albumFolderName string
	if year != "" {
		albumFolderName = fmt.Sprintf("%s (%s)", album, year)
	} else {
		albumFolderName = album
	}

	safeArtist := strings.ReplaceAll(artist, "/", "-")
	safeAlbum := strings.ReplaceAll(album, "/", "-")
	safeTrack := strings.ReplaceAll(track, "/", "-")

	albumFolder := fmt.Sprintf("%s/%s/%s", outputdir, safeArtist, albumFolderName)

	var finalMp3Path string
	if trackNum > 0 {
		finalMp3Path = fmt.Sprintf("%s/%s - %s - %02d - %s.mp3", albumFolder, safeArtist, safeAlbum, trackNum, safeTrack)
	} else {
		finalMp3Path = fmt.Sprintf("%s/%s - %s - %s.mp3", albumFolder, safeArtist, safeAlbum, safeTrack)
	}

	if _, err := os.Stat(finalMp3Path); err == nil {
		log.Printf("▶️ [Ignorado] A faixa já existe na biblioteca Gonic: %s", finalMp3Path)
		return worker.DownloadSkippedExisting, nil
	}

	_ = os.MkdirAll(albumFolder, 0755)

	if coverURL != "" {
		coverPath := fmt.Sprintf("%s/cover.jpg", albumFolder)
		if _, err := os.Stat(coverPath); os.IsNotExist(err) {
			if resp, err := http.Get(coverURL); err == nil {
				defer resp.Body.Close()
				if out, err := os.Create(coverPath); err == nil {
					io.Copy(out, resp.Body)
					out.Close()
				}
			}
		}
	}

	searchQuery := fmt.Sprintf("ytsearch1:%s - %s audio", artist, track)

	// Padrão: Artist - Album - Track Number - Track name.mp3
	var fileNameTemplate string
	if trackNum > 0 {
		fileNameTemplate = fmt.Sprintf("%s/%s - %s - %02d - %s.%%(ext)s", albumFolder, safeArtist, safeAlbum, trackNum, safeTrack)
	} else {
		fileNameTemplate = fmt.Sprintf("%s/%s - %s - %s.%%(ext)s", albumFolder, safeArtist, safeAlbum, safeTrack)
	}

	cmdArgs := []string{
		"--extractor-args", "youtube:player_client=ios,android,mweb",
		"-x", "--audio-format", "mp3",
		"--audio-quality", "0",
		"--add-metadata",
		"--parse-metadata", fmt.Sprintf("%s:%%(artist)s", artist),
		"--parse-metadata", fmt.Sprintf("%s:%%(album)s", album),
		"--parse-metadata", fmt.Sprintf("%s:%%(title)s", track),
	}

	if year != "" {
		cmdArgs = append(cmdArgs, "--parse-metadata", fmt.Sprintf("%s:%%(date)s", year))
	}
	if trackNum > 0 {
		cmdArgs = append(cmdArgs, "--parse-metadata", fmt.Sprintf("%d:%%(track_number)s", trackNum))
	}

	cmdArgs = append(cmdArgs, "-o", fileNameTemplate, searchQuery)
	cmd := exec.Command("yt-dlp", cmdArgs...)

	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("Erro no yt-dlp: %v | Log: %s", err, string(out))
	}

	mid3v2Args := []string{
		fmt.Sprintf("--picture=%s/cover.jpg", albumFolder),
		finalMp3Path,
	}
	cmdMid3 := exec.Command("mid3v2", mid3v2Args...)
	outMid3, errMid3 := cmdMid3.CombinedOutput()
	if errMid3 != nil {
		log.Printf("Aviso: Falha ao embutir capa com mid3v2: %v | Log: %s", errMid3, string(outMid3))
	}

	return worker.DownloadCompleted, nil
}
