package services

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/omifares/lastfminer/worker"
)

// These subprocess stubs test the publication gates. The Python suite checks
// actual MP3 bytes, ID3 tags, ffprobe output and audio preservation separately.
func taggerTestResult(artist, title string, overrides map[string]any) []byte {
	result := map[string]any{
		"ok": true, "embedded_cover": false, "duration": 60,
		"audio_sha256_before": strings.Repeat("a", 64),
		"audio_sha256_after":  strings.Repeat("a", 64),
		"tags":                map[string]string{"artist": artist, "title": title},
	}
	for key, value := range overrides {
		result[key] = value
	}
	data, err := json.Marshal(result)
	if err != nil {
		panic(err)
	}
	return data
}

func downloadTestMetadata(_ context.Context, artist, title, album string) (TrackMetadata, error) {
	return TrackMetadata{
		Artist: artist, Title: title, Album: album, AlbumArtist: artist,
		Year: "2024", ReleaseDate: "2024-01-02", TrackNumber: 2, DiscNumber: 1,
	}, nil
}

func stagedAudioFromArgs(t *testing.T, args []string) string {
	t.Helper()
	for i, arg := range args {
		if arg == "--parse-metadata" {
			t.Fatal("literal tags must not be interpreted as yt-dlp metadata templates")
		}
		if arg == "-o" && i+1 < len(args) {
			if filepath.Base(args[i+1]) != "audio.%(ext)s" {
				t.Fatalf("staging template contains library metadata: %q", args[i+1])
			}
			return strings.TrimSuffix(args[i+1], ".%(ext)s") + ".mp3"
		}
	}
	t.Fatal("download command omitted its staging output template")
	return ""
}

func publishedAudio(t *testing.T, root string) []string {
	t.Helper()
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(path), ".mp3") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func TestDownloadTrackPublishesOnlyAfterTagValidation(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "music")
	downloads := filepath.Join(root, "downloads")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const artist, title, album = "†††", "A: 100%", "Album: 100%"
	var staged string
	var calls []string
	deps := downloadDependencies{
		metadata: func(gotCtx context.Context, gotArtist, gotTitle, gotAlbum string) (TrackMetadata, error) {
			if gotCtx != ctx || gotArtist != artist || gotTitle != title || gotAlbum != album {
				t.Fatalf("source identity or context was lost: %q / %q / %q", gotArtist, gotTitle, gotAlbum)
			}
			return downloadTestMetadata(gotCtx, gotArtist, gotTitle, gotAlbum)
		},
		command: func(gotCtx context.Context, name string, args []string, input []byte) ([]byte, error) {
			calls = append(calls, name)
			if gotCtx != ctx {
				t.Fatal("subprocess did not receive cancellation context")
			}
			if got := publishedAudio(t, library); len(got) != 0 {
				t.Fatalf("library exposed audio before tag verification: %v", got)
			}
			switch name {
			case "yt-dlp":
				staged = stagedAudioFromArgs(t, args)
				rel, err := filepath.Rel(downloads, staged)
				if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
					t.Fatalf("download escaped the staging directory: %q", staged)
				}
				return nil, os.WriteFile(staged, []byte("verified audio payload"), 0644)
			case "python3":
				var manifest map[string]any
				if err := json.Unmarshal(input, &manifest); err != nil {
					t.Fatalf("tagger did not receive JSON: %v", err)
				}
				for key, want := range map[string]string{"path": staged, "artist": artist, "title": title, "album": album, "album_artist": artist} {
					if got := manifest[key]; got != want {
						t.Fatalf("tagger %s = %#v, want %q", key, got, want)
					}
				}
				return taggerTestResult(artist, title, nil), nil
			default:
				t.Fatalf("unexpected process %q", name)
				return nil, nil
			}
		},
		client: http.DefaultClient,
	}
	status, err := downloadTrack(ctx, artist, title, album, library, downloads, deps)
	if err != nil || status != worker.DownloadCompleted {
		t.Fatalf("download returned %q, %v", status, err)
	}
	if strings.Join(calls, ",") != "yt-dlp,python3" {
		t.Fatalf("unexpected pipeline calls: %v", calls)
	}
	paths := publishedAudio(t, library)
	if len(paths) != 1 {
		t.Fatalf("expected one published track, got %v", paths)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil || string(data) != "verified audio payload" {
		t.Fatalf("published content changed: %q, %v", data, err)
	}
	if _, err := os.Stat(staged); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("successful staging was not cleaned up: %v", err)
	}
}

func TestDownloadTrackRetainsFailedAudioOutsideLibrary(t *testing.T) {
	tests := []struct {
		name   string
		output []byte
		err    error
	}{
		{"tagger failure", nil, errors.New("invalid audio")},
		{"invalid result", []byte("not JSON"), nil},
		{"verification rejected", taggerTestResult("Artist", "Title", map[string]any{"ok": false}), nil},
		{"audio changed", taggerTestResult("Artist", "Title", map[string]any{"audio_sha256_after": strings.Repeat("b", 64)}), nil},
		{"missing audio hash", taggerTestResult("Artist", "Title", map[string]any{"audio_sha256_before": "", "audio_sha256_after": ""}), nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			library := filepath.Join(root, "music")
			var staged string
			deps := downloadDependencies{
				metadata: downloadTestMetadata,
				command: func(_ context.Context, name string, args []string, _ []byte) ([]byte, error) {
					if name == "yt-dlp" {
						staged = stagedAudioFromArgs(t, args)
						return nil, os.WriteFile(staged, []byte("retained download"), 0644)
					}
					return test.output, test.err
				},
				client: http.DefaultClient,
			}
			status, err := downloadTrack(context.Background(), "Artist", "Title", "Album", library, filepath.Join(root, "downloads"), deps)
			if err == nil || status == worker.DownloadCompleted {
				t.Fatalf("failed validation reported success: %q, %v", status, err)
			}
			if got := publishedAudio(t, library); len(got) != 0 {
				t.Fatalf("failed audio reached library: %v", got)
			}
			if data, err := os.ReadFile(staged); err != nil || string(data) != "retained download" {
				t.Fatalf("failed staging was not retained: %q, %v", data, err)
			}
		})
	}
}

func TestDownloadTrackSkipsExistingBeforeLookup(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "music")
	existing := filepath.Join(library, "Artist", "Album (2020)", "Artist - Album - 02 - Title.mp3")
	if err := os.MkdirAll(filepath.Dir(existing), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("existing audio"), 0644); err != nil {
		t.Fatal(err)
	}
	deps := downloadDependencies{
		metadata: func(context.Context, string, string, string) (TrackMetadata, error) {
			t.Fatal("existing library audio should not depend on a fresh catalog lookup")
			return TrackMetadata{}, nil
		},
		command: func(context.Context, string, []string, []byte) ([]byte, error) {
			t.Fatal("existing track was downloaded or modified")
			return nil, nil
		},
		client: http.DefaultClient,
	}
	status, err := downloadTrack(context.Background(), "Artist", "Title", "Album", library, filepath.Join(root, "downloads"), deps)
	if err != nil || status != worker.DownloadSkippedExisting {
		t.Fatalf("existing audio returned %q, %v", status, err)
	}
	if data, _ := os.ReadFile(existing); string(data) != "existing audio" {
		t.Fatal("existing track contents changed")
	}
}

func TestExistingTrackComparesWholeTitle(t *testing.T) {
	tests := []struct {
		name     string
		folder   string
		filename string
	}{
		{"numbered album", "Album (2020)", "Artist - Album - 02 - Something - Time.mp3"},
		{"album with separator", "Album - Vol. 2 (2020)", "Artist - Album - Vol. 2 - 02 - Something - Time.mp3"},
		{"multiple discs", "Album (2020)", "Artist - Album - 02-04 - Something - Time.mp3"},
		{"legacy YouTube name", "", "Artist - Something - Time [aaaaaaaaaaa].mp3"},
		{"unknown album", filepath.Join("Álbum não identificado", "Something - Time"), "Artist - Something - Time.mp3"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			artistDir := filepath.Join(t.TempDir(), "Artist")
			path := filepath.Join(artistDir, test.folder, test.filename)
			if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("existing audio"), 0644); err != nil {
				t.Fatal(err)
			}
			if got, err := existingTrack(artistDir, "Time"); err != nil || got != "" {
				t.Fatalf("a different title with the same suffix was accepted: %q, %v", got, err)
			}
			if got, err := existingTrack(artistDir, "Something - Time"); err != nil || got != path {
				t.Fatalf("the complete existing title was missed: %q, %v", got, err)
			}
		})
	}
}

func TestExistingTrackRespectsRequestedAlbum(t *testing.T) {
	artistDir := filepath.Join(t.TempDir(), "Artist")
	existing := filepath.Join(artistDir, "Album A (2020)", "Artist - Album A - 02 - Title.mp3")
	if err := os.MkdirAll(filepath.Dir(existing), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(existing, []byte("album A audio"), 0644); err != nil {
		t.Fatal(err)
	}
	// A legacy flat file carries no evidence of the requested release either.
	if err := os.WriteFile(filepath.Join(artistDir, "Artist - Title.mp3"), []byte("unknown release"), 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := existingTrackForAlbum(artistDir, "Title", "Album B"); err != nil || got != "" {
		t.Fatalf("a different or unknown album satisfied the requested release: %q, %v", got, err)
	}
	if got, err := existingTrackForAlbum(artistDir, "Title", "Album A"); err != nil || got != existing {
		t.Fatalf("the requested existing album was missed: %q, %v", got, err)
	}
}

func TestUsableExistingFileRejectsInvalidEntries(t *testing.T) {
	root := t.TempDir()
	regular := filepath.Join(root, "regular.mp3")
	empty := filepath.Join(root, "empty.mp3")
	directory := filepath.Join(root, "directory.mp3")
	symlink := filepath.Join(root, "link.mp3")
	if err := os.WriteFile(regular, []byte("existing audio"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(empty, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(directory, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(regular, symlink); err != nil {
		t.Fatal(err)
	}
	if ok, err := usableExistingFile(regular); err != nil || !ok {
		t.Fatalf("regular nonempty file rejected: %v, %v", ok, err)
	}
	for _, path := range []string{empty, directory, symlink} {
		if ok, err := usableExistingFile(path); err == nil || ok {
			t.Errorf("invalid existing entry accepted as completed audio: %q (%v, %v)", path, ok, err)
		}
	}
}

func TestDownloadTrackCancellationDoesNotPublish(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "music")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps := downloadDependencies{
		metadata: downloadTestMetadata,
		command: func(gotCtx context.Context, name string, args []string, _ []byte) ([]byte, error) {
			if name != "yt-dlp" {
				t.Fatal("tagger ran after canceled download")
			}
			cancel()
			return nil, gotCtx.Err()
		},
		client: http.DefaultClient,
	}
	status, err := downloadTrack(ctx, "Artist", "Title", "Album", library, filepath.Join(root, "downloads"), deps)
	if err == nil || status == worker.DownloadCompleted {
		t.Fatalf("canceled download returned %q, %v", status, err)
	}
	if got := publishedAudio(t, library); len(got) != 0 {
		t.Fatalf("canceled download reached library: %v", got)
	}
}

func TestDownloadTrackCancellationAfterTaggingDoesNotPublish(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "music")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deps := downloadDependencies{
		metadata: downloadTestMetadata,
		command: func(_ context.Context, name string, args []string, _ []byte) ([]byte, error) {
			if name == "yt-dlp" {
				return nil, os.WriteFile(stagedAudioFromArgs(t, args), []byte("downloaded audio"), 0644)
			}
			cancel()
			return taggerTestResult("Artist", "Title", nil), nil
		},
		client: http.DefaultClient,
	}
	status, err := downloadTrack(ctx, "Artist", "Title", "Album", library, filepath.Join(root, "downloads"), deps)
	if err == nil || status == worker.DownloadCompleted {
		t.Fatalf("cancellation before publication was ignored: %q, %v", status, err)
	}
	if got := publishedAudio(t, library); len(got) != 0 {
		t.Fatalf("canceled job published validated audio: %v", got)
	}
}

func TestDownloadTrackRejectsArtistDirectorySymlink(t *testing.T) {
	root := t.TempDir()
	library := filepath.Join(root, "music")
	outside := filepath.Join(root, "outside")
	for _, path := range []string{library, outside} {
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(library, "Artist")); err != nil {
		t.Fatal(err)
	}
	deps := downloadDependencies{
		metadata: downloadTestMetadata,
		command: func(_ context.Context, name string, args []string, _ []byte) ([]byte, error) {
			if name == "yt-dlp" {
				return nil, os.WriteFile(stagedAudioFromArgs(t, args), []byte("downloaded audio"), 0644)
			}
			return taggerTestResult("Artist", "Title", nil), nil
		},
		client: http.DefaultClient,
	}
	status, err := downloadTrack(context.Background(), "Artist", "Title", "Album", library, filepath.Join(root, "downloads"), deps)
	if err == nil || status == worker.DownloadCompleted {
		t.Fatalf("artist-directory symlink accepted: %q, %v", status, err)
	}
	if got := publishedAudio(t, outside); len(got) != 0 {
		t.Fatalf("publication escaped library through symlink: %v", got)
	}
}

func TestPublishFileDoesNotOverwriteConcurrentPublication(t *testing.T) {
	root := t.TempDir()
	sources := []string{filepath.Join(root, "first.mp3"), filepath.Join(root, "second.mp3")}
	for i, path := range sources {
		if err := os.WriteFile(path, []byte(strings.Repeat(string(rune('A'+i)), 4096)), 0644); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(root, "library")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "track.mp3")
	results := make([]error, 2)
	var wg sync.WaitGroup
	for i, source := range sources {
		wg.Add(1)
		go func(i int, source string) {
			defer wg.Done()
			results[i] = publishFile(source, dest)
		}(i, source)
	}
	wg.Wait()
	completed, refused := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			completed++
		case errors.Is(err, fs.ErrExist):
			refused++
		default:
			t.Fatalf("unexpected publication error: %v", err)
		}
	}
	if completed != 1 || refused != 1 {
		t.Fatalf("race did not preserve one winner: %v", results)
	}
	data, err := os.ReadFile(dest)
	if err != nil || (string(data) != strings.Repeat("A", 4096) && string(data) != strings.Repeat("B", 4096)) {
		t.Fatalf("destination contains partial or mixed audio: %d bytes, %v", len(data), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "track.mp3" {
		t.Fatalf("publication leaked temporary files: %v, %v", entries, err)
	}
	for _, source := range sources {
		if _, err := os.Stat(source); err != nil {
			t.Fatalf("publication removed staged source: %v", err)
		}
	}
}

type artworkTestTransport func(*http.Request) (*http.Response, error)

func (transport artworkTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestDownloadCoverValidatesHTTPAndImage(t *testing.T) {
	var imageBytes bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := png.Encode(&imageBytes, img); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name        string
		url         string
		status      int
		body        []byte
		wantOK      bool
		wantRequest bool
	}{
		{"valid PNG", "https://is1-ssl.mzstatic.com/image/thumb/Music/test/600x600bb.jpg", http.StatusOK, imageBytes.Bytes(), true, true},
		{"HTTP error", "https://is1-ssl.mzstatic.com/image/thumb/Music/test/600x600bb.jpg", http.StatusNotFound, imageBytes.Bytes(), false, true},
		{"HTML response", "https://is1-ssl.mzstatic.com/image/thumb/Music/test/600x600bb.jpg", http.StatusOK, []byte("<html>error</html>"), false, true},
		{"untrusted host", "https://example.com/image.jpg", http.StatusOK, imageBytes.Bytes(), false, false},
		{"plain HTTP", "http://is1-ssl.mzstatic.com/image.jpg", http.StatusOK, imageBytes.Bytes(), false, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requested := false
			client := &http.Client{Transport: artworkTestTransport(func(req *http.Request) (*http.Response, error) {
				requested = true
				return &http.Response{StatusCode: test.status, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(bytes.NewReader(test.body)), Request: req}, nil
			})}
			dir := t.TempDir()
			path, err := downloadCover(context.Background(), client, test.url, dir)
			if (err == nil) != test.wantOK {
				t.Fatalf("cover result %q, %v; want success=%v", path, err, test.wantOK)
			}
			if requested != test.wantRequest {
				t.Fatalf("request made=%v, want %v", requested, test.wantRequest)
			}
			entries, readErr := os.ReadDir(dir)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if !test.wantOK && len(entries) != 0 {
				t.Fatalf("failed cover was retained as an image: %v", entries)
			}
			if test.wantOK {
				data, readErr := os.ReadFile(path)
				if readErr != nil || !bytes.Equal(data, test.body) {
					t.Fatalf("valid image changed or was not saved: %v", readErr)
				}
			}
		})
	}
}
