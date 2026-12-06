package services

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	metadataEndpoint      = "https://itunes.apple.com"
	metadataResponseLimit = 2 << 20
)

// TrackMetadata contains only metadata supported by the requested track and a
// matching catalog entry. Empty album/type fields mean that they are unknown.
// The download request supplies Artist and Title even when lookup is unavailable.
type TrackMetadata struct {
	Artist      string   `json:"artist"`
	Title       string   `json:"title"`
	Album       string   `json:"album,omitempty"`
	AlbumArtist string   `json:"album_artist,omitempty"`
	Year        string   `json:"year,omitempty"`
	ReleaseDate string   `json:"release_date,omitempty"`
	ReleaseType string   `json:"release_type,omitempty"`
	CoverURL    string   `json:"cover_url,omitempty"`
	TrackNumber int      `json:"track_number,omitempty"`
	DiscNumber  int      `json:"disc_number,omitempty"`
	DurationMS  int      `json:"duration_ms,omitempty"`
	Matched     bool     `json:"matched"`
	SourceURL   string   `json:"source_url,omitempty"`
	Issues      []string `json:"issues,omitempty"`
}

type catalogItem struct {
	WrapperType          string `json:"wrapperType"`
	Kind                 string `json:"kind"`
	ArtistID             int64  `json:"artistId"`
	CollectionID         int64  `json:"collectionId"`
	CollectionArtistID   int64  `json:"collectionArtistId"`
	TrackID              int64  `json:"trackId"`
	ArtistName           string `json:"artistName"`
	CollectionArtistName string `json:"collectionArtistName"`
	CollectionName       string `json:"collectionName"`
	TrackName            string `json:"trackName"`
	Artwork              string `json:"artworkUrl100"`
	ReleaseDate          string `json:"releaseDate"`
	TrackNumber          int    `json:"trackNumber"`
	DiscNumber           int    `json:"discNumber"`
	DurationMS           int    `json:"trackTimeMillis"`
	TrackViewURL         string `json:"trackViewUrl"`
	CollectionViewURL    string `json:"collectionViewUrl"`
	TrackExplicitness    string `json:"trackExplicitness"`
}

type catalogResponse struct {
	Results []catalogItem `json:"results"`
}

func metadataClient() *http.Client {
	return &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 || req.URL.Scheme != "https" || !strings.EqualFold(req.URL.Hostname(), "itunes.apple.com") || req.URL.User != nil || (req.URL.Port() != "" && req.URL.Port() != "443") {
				return fmt.Errorf("redirecionamento inesperado na consulta de metadados")
			}
			return nil
		},
	}
}

// FetchTrackMetadata avoids the old limit=1 behavior: the first search result
// is not proof that the artist, title, version or release matches the request.
func FetchTrackMetadata(ctx context.Context, artist, title string) (TrackMetadata, error) {
	return FetchTrackMetadataForAlbum(ctx, artist, title, "")
}

// FetchTrackMetadataForAlbum keeps a supplied source album even if the catalog
// is unavailable, and uses it to disambiguate otherwise identical song names.
func FetchTrackMetadataForAlbum(ctx context.Context, artist, title, albumHint string) (TrackMetadata, error) {
	return fetchTrackMetadataForAlbum(ctx, metadataClient(), metadataEndpoint, artist, title, albumHint)
}

// FetchMetadata keeps the old call shape for external callers. An empty album
// now means unknown; "Singles" is not fabricated as musical metadata.
func FetchMetadata(artist, title string) (string, string, string, int) {
	m, _ := FetchTrackMetadata(context.Background(), artist, title)
	return m.Album, m.Year, m.CoverURL, m.TrackNumber
}

func fetchTrackMetadata(ctx context.Context, client *http.Client, endpoint, artist, title string) (TrackMetadata, error) {
	return fetchTrackMetadataForAlbum(ctx, client, endpoint, artist, title, "")
}

func fetchTrackMetadataForAlbum(ctx context.Context, client *http.Client, endpoint, artist, title, albumHint string) (TrackMetadata, error) {
	m := TrackMetadata{Artist: strings.TrimSpace(artist), Title: strings.TrimSpace(title)}
	if usableMetadataText(albumHint) {
		m.Album = strings.TrimSpace(albumHint)
		m.ReleaseType = explicitReleaseType(m.Album)
	} else if strings.TrimSpace(albumHint) != "" {
		m.Issues = append(m.Issues, "metadata_invalid_album_hint")
	}
	if !usableMetadataText(m.Artist) || !usableMetadataText(m.Title) {
		return m, fmt.Errorf("artista e título precisam conter texto válido")
	}
	if err := ctx.Err(); err != nil {
		return m, err
	}
	query := url.Values{"term": {m.Artist + " " + m.Title}, "media": {"music"}, "entity": {"song"}, "limit": {"25"}}
	searchURL := strings.TrimRight(endpoint, "/") + "/search?" + query.Encode()
	result, err := readCatalog(ctx, client, searchURL)
	if err != nil {
		m.Issues = append(m.Issues, "metadata_lookup_failed")
		return m, err
	}
	var matches []catalogItem
	for _, candidate := range result.Results {
		if candidate.WrapperType != "track" || candidate.Kind != "song" || candidate.CollectionID <= 0 || candidate.TrackID <= 0 ||
			!usableMetadataText(candidate.CollectionName) || !sameMetadataName(m.Artist, candidate.ArtistName) || !sameMetadataName(m.Title, candidate.TrackName) {
			continue
		}
		if m.Album != "" && !sameMetadataName(m.Album, candidate.CollectionName) {
			continue
		}
		matches = append(matches, candidate)
	}
	if len(matches) == 0 {
		m.Issues = append(m.Issues, "metadata_no_exact_match")
		return m, nil
	}
	item := matches[0]
	for _, other := range matches[1:] {
		// Distinct track IDs can denote clean/explicit or alternate recordings,
		// even inside the same album. Keep the decision reviewable, not positional.
		if !sameCatalogTrack(item, other) {
			m.Issues = append(m.Issues, "metadata_ambiguous_release")
			return m, nil
		}
	}
	m.Matched = true
	m.Album = strings.TrimSpace(item.CollectionName)
	m.ReleaseType = explicitReleaseType(m.Album)
	m.TrackNumber = positiveNumber(item.TrackNumber)
	m.DiscNumber = positiveNumber(item.DiscNumber)
	m.DurationMS = positiveNumber(item.DurationMS)
	if date, ok := parseReleaseDate(item.ReleaseDate); ok {
		m.ReleaseDate = date
		m.Year = date[:4]
	} else if strings.TrimSpace(item.ReleaseDate) != "" {
		m.Issues = append(m.Issues, "metadata_invalid_release_date")
	}
	if artwork, ok := appleArtworkURL(item.Artwork); ok {
		m.CoverURL = artwork
	} else if item.Artwork != "" {
		m.Issues = append(m.Issues, "metadata_untrusted_artwork_url")
	}
	for _, candidateURL := range []string{item.TrackViewURL, item.CollectionViewURL} {
		if u, ok := appleCatalogURL(candidateURL); ok {
			m.SourceURL = u
			break
		}
	}
	if m.SourceURL == "" {
		m.SourceURL = searchURL
	}
	switch {
	case usableMetadataText(item.CollectionArtistName):
		m.AlbumArtist = strings.TrimSpace(item.CollectionArtistName)
	case item.ArtistID > 0 && item.CollectionArtistID == item.ArtistID:
		m.AlbumArtist = strings.TrimSpace(item.ArtistName)
	default:
		lookupURL := strings.TrimRight(endpoint, "/") + "/lookup?id=" + strconv.FormatInt(item.CollectionID, 10)
		albumResult, lookupErr := readCatalog(ctx, client, lookupURL)
		if lookupErr != nil {
			if ctx.Err() != nil {
				return m, ctx.Err()
			}
			m.Issues = append(m.Issues, "metadata_album_artist_lookup_failed")
			break
		}
		var albumArtist string
		ambiguous := false
		for _, album := range albumResult.Results {
			if album.WrapperType != "collection" || album.CollectionID != item.CollectionID ||
				!sameMetadataName(album.CollectionName, item.CollectionName) || !usableMetadataText(album.ArtistName) {
				continue
			}
			if albumArtist != "" && !sameMetadataName(albumArtist, album.ArtistName) {
				ambiguous = true
			}
			albumArtist = strings.TrimSpace(album.ArtistName)
		}
		if !ambiguous && albumArtist != "" {
			m.AlbumArtist = albumArtist
		} else {
			m.Issues = append(m.Issues, "metadata_album_artist_unknown")
		}
	}
	return m, nil
}

func readCatalog(ctx context.Context, client *http.Client, endpoint string) (catalogResponse, error) {
	var result catalogResponse
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return result, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "lastfminer/metadata")
	resp, err := client.Do(req)
	if err != nil {
		return result, fmt.Errorf("consultar catálogo: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result, fmt.Errorf("catálogo respondeu HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, metadataResponseLimit+1))
	if err != nil {
		return result, fmt.Errorf("ler catálogo: %w", err)
	}
	if len(data) > metadataResponseLimit {
		return result, fmt.Errorf("resposta do catálogo excede o limite de tamanho")
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return result, fmt.Errorf("interpretar catálogo: %w", err)
	}
	if result.Results == nil {
		return result, fmt.Errorf("resposta do catálogo não contém uma lista de resultados")
	}
	return result, nil
}

func usableMetadataText(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || strings.EqualFold(s, "NA") || len(s) > 4096 {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func metadataName(s string) string {
	// Typography/case/Unicode equivalence only. In particular, do not remove
	// live, remix, remaster or feature annotations, accents, symbols or words.
	s = norm.NFKC.String(strings.TrimSpace(s))
	s = strings.NewReplacer("’", "'", "‘", "'", "ʼ", "'", "‐", "-", "‑", "-", "–", "-", "—", "-", "…", "...").Replace(s)
	return strings.Join(strings.Fields(cases.Fold().String(s)), " ")
}

func sameMetadataName(a, b string) bool {
	return usableMetadataText(a) && usableMetadataText(b) && metadataName(a) == metadataName(b)
}

func sameCatalogTrack(a, b catalogItem) bool {
	return a.CollectionID == b.CollectionID && a.TrackID == b.TrackID &&
		sameMetadataName(a.ArtistName, b.ArtistName) && sameMetadataName(a.TrackName, b.TrackName) &&
		sameMetadataName(a.CollectionName, b.CollectionName) && a.TrackNumber == b.TrackNumber &&
		a.DiscNumber == b.DiscNumber && a.DurationMS == b.DurationMS && a.ReleaseDate == b.ReleaseDate &&
		a.ArtistID == b.ArtistID && a.CollectionArtistID == b.CollectionArtistID &&
		metadataName(a.CollectionArtistName) == metadataName(b.CollectionArtistName) &&
		a.TrackExplicitness == b.TrackExplicitness
}

func positiveNumber(n int) int {
	if n > 0 {
		return n
	}
	return 0
}

func parseReleaseDate(s string) (string, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if date, err := time.Parse(layout, strings.TrimSpace(s)); err == nil && date.Year() >= 1000 {
			return date.Format("2006-01-02"), true
		}
	}
	return "", false
}

func explicitReleaseType(album string) string {
	album = strings.ToLower(strings.TrimSpace(album))
	if strings.HasSuffix(album, " - single") {
		return "single"
	}
	if strings.HasSuffix(album, " - ep") {
		return "ep"
	}
	return ""
}

func appleArtworkURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || (u.Port() != "" && u.Port() != "443") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if !(host == "mzstatic.com" || strings.HasSuffix(host, ".mzstatic.com") || host == "itunes.apple.com" || strings.HasSuffix(host, ".itunes.apple.com")) {
		return "", false
	}
	if strings.HasSuffix(u.Path, "/100x100bb.jpg") {
		u.Path = strings.TrimSuffix(u.Path, "100x100bb.jpg") + "600x600bb.jpg"
	}
	return u.String(), true
}

func appleCatalogURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host != "itunes.apple.com" && host != "music.apple.com" {
		return "", false
	}
	return u.String(), true
}
