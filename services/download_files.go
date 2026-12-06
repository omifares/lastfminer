package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

const maxCoverBytes = 12 << 20

var (
	youtubeIDSuffix  = regexp.MustCompile(` \[[A-Za-z0-9_-]{11}\]$`)
	albumYearSuffix  = regexp.MustCompile(` \([0-9]{4}\)$`)
	trackIndexPrefix = regexp.MustCompile(`^[0-9]{1,3}(?:-[0-9]{1,3})? - `)
)

func safePathComponent(value string) string {
	value = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || unicode.IsControl(r) {
			return '-'
		}
		return r
	}, strings.TrimSpace(value))
	if value == "" || value == "." || value == ".." {
		return "_"
	}
	return value
}

func trackDestination(root string, m TrackMetadata) string {
	artist, title := safePathComponent(m.Artist), safePathComponent(m.Title)
	if m.Album == "" {
		// Each unidentified release has its own folder, rather than grouping
		// unrelated songs under an invented shared album called "Singles".
		return filepath.Join(root, artist, "Álbum não identificado", title, artist+" - "+title+".mp3")
	}
	album := safePathComponent(m.Album)
	folder := album
	if m.Year != "" {
		folder += " (" + safePathComponent(m.Year) + ")"
	}
	prefix := artist + " - " + album + " - "
	if m.TrackNumber > 0 {
		if m.DiscNumber > 1 {
			prefix += fmt.Sprintf("%02d-%02d - ", m.DiscNumber, m.TrackNumber)
		} else {
			prefix += fmt.Sprintf("%02d - ", m.TrackNumber)
		}
	}
	return filepath.Join(root, artist, folder, prefix+title+".mp3")
}

func pathWithin(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))
}

// Inspect every ancestor before creating descendants. A pre-existing symlink
// must not redirect a library or staging write outside the configured paths.
func ensureSafeDirectory(path string) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if parent := filepath.Dir(path); parent != path {
		if err := ensureSafeDirectory(parent); err != nil {
			return err
		}
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.Mkdir(path, 0755); err != nil && !errors.Is(err, fs.ErrExist) {
			return err
		}
		info, err = os.Lstat(path)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("diretório inválido ou link simbólico: %s", path)
	}
	return nil
}

func usableExistingFile(path string) (bool, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 {
		return false, fmt.Errorf("arquivo existente não é regular e não vazio: %s", path)
	}
	return true, nil
}

func existingTrack(artistDir, title string) (string, error) {
	return existingTrackForAlbum(artistDir, title, "")
}

func existingTrackForAlbum(artistDir, title, albumHint string) (string, error) {
	info, err := os.Lstat(artistDir)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("diretório de artista inválido: %s", artistDir)
	}
	wanted := metadataName(safePathComponent(title))
	artist := metadataName(filepath.Base(artistDir))
	found := ""
	err = filepath.WalkDir(artistDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if usableMetadataText(albumHint) {
			relative, err := filepath.Rel(artistDir, filepath.Dir(path))
			if err != nil || relative == "." {
				return nil
			}
			albumFolder := metadataName(strings.Split(relative, string(os.PathSeparator))[0])
			wantedAlbum := metadataName(safePathComponent(albumHint))
			if wantedAlbum != albumFolder && wantedAlbum != albumYearSuffix.ReplaceAllString(albumFolder, "") {
				return nil
			}
		}
		ext := strings.ToLower(filepath.Ext(path))
		switch ext {
		case ".mp3", ".flac", ".m4a", ".ogg", ".opus":
		default:
			return nil
		}
		stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		stem = metadataName(youtubeIDSuffix.ReplaceAllString(stem, ""))
		matches := stem == wanted || stem == artist+" - "+wanted
		folder := metadataName(filepath.Base(filepath.Dir(path)))
		for _, album := range []string{folder, albumYearSuffix.ReplaceAllString(folder, "")} {
			prefix := artist + " - " + album + " - "
			if strings.HasPrefix(stem, prefix) {
				candidate := strings.TrimPrefix(stem, prefix)
				// Compare the entire title. A suffix alone would confuse
				// "Something - Time" with an unrelated song named "Time".
				matches = matches || candidate == wanted || trackIndexPrefix.ReplaceAllString(candidate, "") == wanted
			}
		}
		if !matches {
			return nil
		}
		if ok, err := usableExistingFile(path); err != nil {
			return err
		} else if ok {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	return found, err
}

func artworkClient() *http.Client {
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: checkArtworkRedirect}
}

func checkArtworkRedirect(req *http.Request, via []*http.Request) error {
	if _, ok := appleArtworkURL(req.URL.String()); !ok || len(via) >= 3 {
		return fmt.Errorf("redirecionamento inesperado na capa")
	}
	return nil
}

func downloadCover(ctx context.Context, client *http.Client, rawURL, stage string) (string, error) {
	u, ok := appleArtworkURL(rawURL)
	if !ok {
		return "", fmt.Errorf("URL de capa não permitida")
	}
	if client == nil {
		client = artworkClient()
	}
	checkedClient := *client
	priorRedirect := client.CheckRedirect
	checkedClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if err := checkArtworkRedirect(req, via); err != nil {
			return err
		}
		if priorRedirect != nil {
			return priorRedirect(req, via)
		}
		return nil
	}
	if checkedClient.Timeout == 0 {
		checkedClient.Timeout = 30 * time.Second
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	resp, err := checkedClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("capa respondeu HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxCoverBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) == 0 || len(data) > maxCoverBytes {
		return "", fmt.Errorf("capa vazia ou maior que 12 MiB")
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || config.Width <= 0 || config.Height <= 0 || config.Width > 8000 || config.Height > 8000 || int64(config.Width)*int64(config.Height) > 20_000_000 {
		return "", fmt.Errorf("capa inválida ou dimensões excessivas")
	}
	if _, _, err := image.Decode(bytes.NewReader(data)); err != nil {
		return "", fmt.Errorf("imagem de capa incompleta: %w", err)
	}
	ext := ".jpg"
	if format == "png" {
		ext = ".png"
	}
	path := filepath.Join(stage, "cover"+ext)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return "", err
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil {
		return "", writeErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return path, nil
}

// Copy first, then link within the destination filesystem: /downloads and
// /music may be separate mounts. Link publishes atomically without overwriting.
func publishFile(source, destination string) error {
	if exists, err := usableExistingFile(destination); err != nil {
		return err
	} else if exists {
		return os.ErrExist
	}
	if exists, err := usableExistingFile(source); err != nil {
		return err
	} else if !exists {
		return os.ErrNotExist
	}
	if err := ensureSafeDirectory(filepath.Dir(destination)); err != nil {
		return err
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.CreateTemp(filepath.Dir(destination), ".lastfminer-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(out.Name())
	defer out.Close()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, hash), in); err != nil {
		return err
	}
	if err := out.Chmod(0644); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	copied, err := os.Open(out.Name())
	if err != nil {
		return err
	}
	check := sha256.New()
	_, copyErr := io.Copy(check, copied)
	closeErr := copied.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if !bytes.Equal(hash.Sum(nil), check.Sum(nil)) {
		return fmt.Errorf("a cópia para a biblioteca não passou na verificação SHA-256")
	}
	if err := os.Link(out.Name(), destination); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(destination))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func writeDownloadJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".metadata-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Link(file.Name(), path)
}
