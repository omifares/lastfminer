package services

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/omifares/lastfminer/worker"
)

// This crosses the Go/Python boundary using only generated audio and in-memory
// catalog/artwork responses. No yt-dlp binary, network or music library is used.
func TestDownloadTrackWithRealTagger(t *testing.T) {
	for _, binary := range []string{"python3", "ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(binary); err != nil {
			t.Skipf("offline tagging integration requires %s: %v", binary, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := runDownloadCommand(ctx, "python3", []string{"-c", "import mutagen.id3"}, nil); err != nil {
		t.Skipf("offline tagging integration requires Python Mutagen: %v", err)
	}
	run := func(name string, args ...string) []byte {
		t.Helper()
		output, err := runDownloadCommand(ctx, name, args, nil)
		if err != nil {
			t.Fatal(err)
		}
		return output
	}

	root := t.TempDir()
	library := filepath.Join(root, "music")
	downloads := filepath.Join(root, "downloads")
	fixture := filepath.Join(root, "synthetic.mp3")
	_, err := runDownloadCommand(ctx, "ffmpeg", []string{
		"-nostdin", "-v", "error", "-f", "lavfi", "-i", "sine=frequency=440:duration=0.4",
		"-c:a", "libmp3lame", "-id3v2_version", "3", fixture,
	}, nil)
	if err != nil {
		if strings.Contains(err.Error(), "Unknown encoder") || strings.Contains(err.Error(), "No such filter") {
			t.Skipf("synthetic fixture requires FFmpeg sine and libmp3lame: %v", err)
		}
		t.Fatal(err)
	}
	run("python3", "-c", `
import sys
from mutagen.id3 import COMM, ID3, TALB, TDRC, TIT2, TPE1, TPE2, TXXX
tags = ID3(sys.argv[1])
for cls in (TIT2, TPE1, TPE2, TALB):
    tags.add(cls(encoding=3, text=["NA"]))
tags.add(TDRC(encoding=3, text=["2026-05-02"]))
tags.add(TXXX(encoding=3, desc="misc", text=["NA"]))
tags.add(COMM(encoding=3, lang="eng", desc="source", text=["https://example.test/video"]))
tags.save(sys.argv[1], v1=2, v2_version=4)
`, fixture)
	fixtureBytes, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if len(fixtureBytes) < 128 || string(fixtureBytes[len(fixtureBytes)-128:len(fixtureBytes)-125]) != "TAG" {
		t.Fatal("fixture did not include legacy ID3v1 tags")
	}
	packetHash := func(path string) string {
		t.Helper()
		return strings.TrimSpace(string(run("ffmpeg", "-nostdin", "-v", "error", "-i", path,
			"-map", "0:a:0", "-c:a", "copy", "-f", "hash", "-hash", "sha256", "-")))
	}
	before := packetHash(fixture)

	var cover bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 51, G: 136, B: 187, A: 255})
	if err := png.Encode(&cover, img); err != nil {
		t.Fatal(err)
	}
	const artist, title = "†††", "任務: 100% / %(artist)s"
	const album, albumArtist = "Álbum: %(title)s", "††† & Convidados"
	const coverURL = "https://is1-ssl.mzstatic.com/image/thumb/test/600x600bb.jpg"
	var staged string
	var calls []string
	metadataCalls, coverCalls := 0, 0
	deps := downloadDependencies{
		metadata: func(gotCtx context.Context, gotArtist, gotTitle, gotAlbum string) (TrackMetadata, error) {
			metadataCalls++
			if gotCtx != ctx || gotArtist != artist || gotTitle != title || gotAlbum != album {
				t.Fatalf("catalog request lost literal identity: %q / %q / %q", gotArtist, gotTitle, gotAlbum)
			}
			return TrackMetadata{
				Artist: artist, Title: title, Album: album, AlbumArtist: albumArtist,
				Year: "2024", ReleaseDate: "2024-01-02", TrackNumber: 2, DiscNumber: 1,
				ReleaseType: "album", CoverURL: coverURL, DurationMS: 400, Matched: true,
			}, nil
		},
		client: &http.Client{Transport: artworkTestTransport(func(req *http.Request) (*http.Response, error) {
			coverCalls++
			if req.URL.String() != coverURL {
				t.Fatalf("unexpected artwork request: %s", req.URL)
			}
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header),
				Body: io.NopCloser(bytes.NewReader(cover.Bytes())), Request: req}, nil
		})},
		command: func(gotCtx context.Context, name string, args []string, input []byte) ([]byte, error) {
			calls = append(calls, name)
			if gotCtx != ctx {
				t.Fatal("subprocess lost cancellation context")
			}
			if paths := publishedAudio(t, library); len(paths) != 0 {
				t.Fatalf("audio was published before verification: %v", paths)
			}
			switch name {
			case "yt-dlp":
				staged = strings.ReplaceAll(stagedAudioFromArgs(t, args), "%%", "%")
				return nil, os.WriteFile(staged, fixtureBytes, 0644)
			case "python3":
				if len(args) != 2 || args[0] != "-c" || args[1] != taggerScript {
					t.Fatal("downloader did not execute the embedded tagger")
				}
				output, err := runDownloadCommand(gotCtx, name, args, input)
				if err != nil {
					return nil, err
				}
				if paths := publishedAudio(t, library); len(paths) != 0 {
					t.Fatalf("tagger exposed staged audio in the library: %v", paths)
				}
				var verified taggerResult
				if err := json.Unmarshal(output, &verified); err != nil {
					t.Fatalf("real tagger returned invalid JSON: %v", err)
				}
				if !verified.OK || !verified.EmbeddedCover || len(verified.AudioSHA256Before) != 64 ||
					verified.AudioSHA256Before != verified.AudioSHA256After {
					t.Fatalf("real tagger verification failed: %+v", verified)
				}
				return output, nil
			default:
				t.Fatalf("unexpected external command: %s", name)
				return nil, nil
			}
		},
	}
	status, err := downloadTrack(ctx, artist, title, album, library, downloads, deps)
	if err != nil || status != worker.DownloadCompleted {
		t.Fatalf("download returned %q, %v", status, err)
	}
	if metadataCalls != 1 || coverCalls != 1 || strings.Join(calls, ",") != "yt-dlp,python3" {
		t.Fatalf("unexpected pipeline: catalog=%d, artwork=%d, commands=%v", metadataCalls, coverCalls, calls)
	}
	paths := publishedAudio(t, library)
	if len(paths) != 1 {
		t.Fatalf("expected one published MP3, got %v", paths)
	}
	final := paths[0]
	if after := packetHash(final); before != after {
		t.Fatalf("encoded audio changed: before=%s, after=%s", before, after)
	}
	var probe struct {
		Format struct {
			Tags map[string]string `json:"tags"`
		} `json:"format"`
		Streams []struct {
			CodecType   string `json:"codec_type"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			} `json:"disposition"`
		} `json:"streams"`
	}
	if err := json.Unmarshal(run("ffprobe", "-v", "error", "-show_format", "-show_streams", "-of", "json", final), &probe); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{
		"artist": artist, "title": title, "album": album, "album_artist": albumArtist,
		"date": "2024-01-02", "track": "2", "disc": "1", "MusicBrainz Album Type": "album",
	} {
		if got := probe.Format.Tags[field]; got != want {
			t.Errorf("published %s = %q, want %q", field, got, want)
		}
	}
	for field, value := range probe.Format.Tags {
		if strings.EqualFold(strings.TrimSpace(value), "NA") {
			t.Errorf("published placeholder remains in %s", field)
		}
	}
	attached := 0
	for _, stream := range probe.Streams {
		if stream.CodecType == "video" && stream.Disposition.AttachedPic == 1 {
			attached++
		}
	}
	if attached != 1 {
		t.Errorf("expected one embedded cover, got %d", attached)
	}
	finalBytes, err := os.ReadFile(final)
	if err != nil {
		t.Fatal(err)
	}
	if len(finalBytes) >= 128 && string(finalBytes[len(finalBytes)-128:len(finalBytes)-125]) == "TAG" {
		t.Error("published file retained legacy ID3v1 tags")
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Errorf("successful staging was not cleaned up: %v", err)
	}
	if _, err := os.Stat(final + ".metadata.json"); err != nil {
		t.Errorf("published track has no verification receipt: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(final), "cover.png")); err != nil || !bytes.Equal(data, cover.Bytes()) {
		t.Errorf("catalog cover was not published intact: %v", err)
	}
}
