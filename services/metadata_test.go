package services

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func metadataSong() catalogItem {
	return catalogItem{
		WrapperType: "track", Kind: "song", ArtistID: 10,
		CollectionID: 20, TrackID: 30, CollectionArtistID: 10,
		ArtistName: "Opeth", TrackName: "Burden", CollectionName: "Watershed",
		Artwork:     "https://is1-ssl.mzstatic.com/image/thumb/Music/cover/100x100bb.jpg",
		ReleaseDate: "2008-06-03T07:00:00Z", TrackNumber: 4, DiscNumber: 1,
		DurationMS: 426000, TrackViewURL: "https://music.apple.com/album/watershed/20?i=30",
	}
}

func metadataFixture(t *testing.T, songs []catalogItem, albums []catalogItem) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/search":
			if r.URL.Query().Get("limit") != "25" || r.URL.Query().Get("entity") != "song" || r.URL.Query().Get("media") != "music" {
				t.Errorf("unexpected search: %s", r.URL.String())
			}
			json.NewEncoder(w).Encode(catalogResponse{Results: songs})
		case "/lookup":
			if r.URL.Query().Get("id") != "20" {
				t.Errorf("unexpected collection lookup: %s", r.URL.String())
			}
			json.NewEncoder(w).Encode(catalogResponse{Results: albums})
		default:
			http.NotFound(w, r)
		}
	}))
}

func hasMetadataIssue(m TrackMetadata, issue string) bool {
	for _, s := range m.Issues {
		if s == issue {
			return true
		}
	}
	return false
}

func TestMetadataUsesExactIdentityAndLeavesPathPunctuationInTags(t *testing.T) {
	wrong := metadataSong()
	wrong.ArtistName = "Cover Band"
	wrong.CollectionID = 21
	good := metadataSong()
	good.CollectionName = "Vol.1: Live / Studio"
	s := metadataFixture(t, []catalogItem{wrong, good}, nil)
	defer s.Close()
	m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
	if err != nil {
		t.Fatal(err)
	}
	if !m.Matched || m.Artist != "Opeth" || m.Title != "Burden" || m.Album != good.CollectionName || m.AlbumArtist != "Opeth" || m.ReleaseDate != "2008-06-03" || m.Year != "2008" || m.TrackNumber != 4 || m.DiscNumber != 1 || m.DurationMS != 426000 {
		t.Fatalf("unexpected metadata: %#v", m)
	}
	if !strings.HasSuffix(m.CoverURL, "/600x600bb.jpg") || m.SourceURL != good.TrackViewURL || m.ReleaseType != "" {
		t.Fatalf("unexpected cover/type/source: %#v", m)
	}
}

func TestMetadataDoesNotMatchDifferentVersionsOrArtists(t *testing.T) {
	for _, tc := range []struct{ name, artist, title string }{
		{"live", "Opeth", "Burden (Live)"}, {"remix", "Opeth", "Burden - Remix"},
		{"remaster", "Opeth", "Burden (Remastered)"}, {"different artist", "Other Opeth", "Burden"},
		{"feature", "Opeth", "Burden (feat. Guest)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			song := metadataSong()
			song.ArtistName, song.TrackName = tc.artist, tc.title
			s := metadataFixture(t, []catalogItem{song}, nil)
			defer s.Close()
			m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
			if err != nil {
				t.Fatal(err)
			}
			if m.Matched || m.Album != "" || m.ReleaseType != "" || m.CoverURL != "" || !hasMetadataIssue(m, "metadata_no_exact_match") {
				t.Fatalf("unsafe result: %#v", m)
			}
		})
	}
}

func TestMetadataAmbiguousReleaseIsNotChosenByResultOrder(t *testing.T) {
	a, b := metadataSong(), metadataSong()
	b.CollectionID = 99
	b.TrackID = 100
	b.CollectionName = "Greatest Hits"
	for _, songs := range [][]catalogItem{{a, b}, {b, a}} {
		s := metadataFixture(t, songs, nil)
		m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
		s.Close()
		if err != nil {
			t.Fatal(err)
		}
		if m.Matched || m.Album != "" || m.ReleaseType != "" || !hasMetadataIssue(m, "metadata_ambiguous_release") {
			t.Fatalf("unsafe selection: %#v", m)
		}
	}
}

func TestMetadataSameAlbumDifferentTrackIDRemainsAmbiguous(t *testing.T) {
	a, b := metadataSong(), metadataSong()
	b.TrackID++
	s := metadataFixture(t, []catalogItem{a, b}, nil)
	defer s.Close()
	m, err := fetchTrackMetadataForAlbum(context.Background(), s.Client(), s.URL, "Opeth", "Burden", "Watershed")
	if err != nil {
		t.Fatal(err)
	}
	if m.Matched || m.Album != "Watershed" || m.CoverURL != "" || !hasMetadataIssue(m, "metadata_ambiguous_release") {
		t.Fatalf("unsafe selection: %#v", m)
	}
}

func TestMetadataExactDuplicateResultsDoNotCreateFalseAmbiguity(t *testing.T) {
	a := metadataSong()
	s := metadataFixture(t, []catalogItem{a, a}, nil)
	defer s.Close()
	m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
	if err != nil || !m.Matched {
		t.Fatalf("duplicate mismatch: %#v %v", m, err)
	}
}

func TestMetadataAlbumHintDisambiguatesAndPreservesDeclaredFallback(t *testing.T) {
	a, b := metadataSong(), metadataSong()
	b.CollectionID = 99
	b.TrackID = 100
	b.CollectionName = "Greatest Hits"
	s := metadataFixture(t, []catalogItem{b, a}, nil)
	defer s.Close()
	m, err := fetchTrackMetadataForAlbum(context.Background(), s.Client(), s.URL, "Opeth", "Burden", "  watershed  ")
	if err != nil || !m.Matched || m.Album != "Watershed" {
		t.Fatalf("hint not used: %#v %v", m, err)
	}
	m, err = fetchTrackMetadataForAlbum(context.Background(), s.Client(), s.URL, "Opeth", "Burden", "User-known Album - Single")
	if err != nil || m.Matched || m.Album != "User-known Album - Single" || m.ReleaseType != "single" || m.CoverURL != "" || m.TrackNumber != 0 {
		t.Fatalf("hint fallback lost: %#v %v", m, err)
	}
}

func TestMetadataExplicitCollectionArtistWinsForCompilation(t *testing.T) {
	song := metadataSong()
	song.CollectionArtistName = "Various Artists"
	song.CollectionArtistID = 987
	s := metadataFixture(t, []catalogItem{song}, nil)
	defer s.Close()
	m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
	if err != nil || m.AlbumArtist != "Various Artists" || m.Artist != "Opeth" {
		t.Fatalf("bad compilation credit: %#v %v", m, err)
	}
}

func TestMetadataAlbumLookupSuppliesCompilationArtist(t *testing.T) {
	song := metadataSong()
	song.CollectionArtistID = 0
	album := catalogItem{WrapperType: "collection", CollectionID: 20, CollectionName: "Watershed", ArtistName: "Various Artists"}
	s := metadataFixture(t, []catalogItem{song}, []catalogItem{album})
	defer s.Close()
	m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
	if err != nil || m.AlbumArtist != "Various Artists" || !m.Matched {
		t.Fatalf("lookup ownership lost: %#v %v", m, err)
	}
}

func TestMetadataUnknownAlbumArtistIsNotCopiedFromPerformer(t *testing.T) {
	song := metadataSong()
	song.CollectionArtistID = 0
	s := metadataFixture(t, []catalogItem{song}, []catalogItem{})
	defer s.Close()
	m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
	if err != nil || !m.Matched || m.AlbumArtist != "" || !hasMetadataIssue(m, "metadata_album_artist_unknown") {
		t.Fatalf("invented album artist: %#v %v", m, err)
	}
}

func TestMetadataConflictingAlbumLookupRemainsUnknown(t *testing.T) {
	song := metadataSong()
	song.CollectionArtistID = 0
	a := catalogItem{WrapperType: "collection", CollectionID: 20, CollectionName: "Watershed", ArtistName: "Opeth"}
	b := a
	b.ArtistName = "Various Artists"
	s := metadataFixture(t, []catalogItem{song}, []catalogItem{a, b})
	defer s.Close()
	m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
	if err != nil || m.AlbumArtist != "" || !hasMetadataIssue(m, "metadata_album_artist_unknown") {
		t.Fatalf("arbitrary album artist: %#v %v", m, err)
	}
}

func TestMetadataTypographyUnicodeAndSymbols(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		equal bool
	}{
		{"†††", "†††", true}, {"†††", "", false}, {"†††", "!!!", false},
		{"Piñata", "Pin\u0303ata", true}, {"Piñata", "Pinata", false},
		{"Don’t", "Don't", true}, {"Sci‐Fi", "Sci-Fi", true},
		{"АЛЬБОМ", "альбом", true}, {"Opeth", "OPETH", true},
		{"NA", "na", false}, {"Song (live)", "Song", false},
	} {
		if got := sameMetadataName(tc.a, tc.b); got != tc.equal {
			t.Errorf("sameMetadataName(%q,%q)=%v", tc.a, tc.b, got)
		}
	}
}

func TestMetadataSingleAndEPRequireExplicitSuffix(t *testing.T) {
	for _, tc := range []struct{ album, kind string }{
		{"Song - Single", "single"}, {"Demo - EP", "ep"}, {"Singles", ""}, {"Song", ""}, {"EPIC", ""}, {"Song (Live)", ""},
	} {
		if got := explicitReleaseType(tc.album); got != tc.kind {
			t.Errorf("%q => %q", tc.album, got)
		}
	}
}

func TestMetadataDoesNotInventSinglesWhenCatalogEmpty(t *testing.T) {
	s := metadataFixture(t, []catalogItem{}, nil)
	defer s.Close()
	m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "†††", "Invisible Hand")
	if err != nil || m.Album != "" || m.ReleaseType != "" || m.Artist != "†††" || m.Title != "Invisible Hand" {
		t.Fatalf("bad unknown result: %#v %v", m, err)
	}
}

func TestMetadataHTTPAndMalformedResponsesLeaveProvidedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
	}{
		{"status", 503, `{"results":[]}`}, {"malformed", 200, `{"results":`},
		{"null", 200, `null`}, {"missing", 200, `{}`},
		{"oversize", 200, strings.Repeat(" ", metadataResponseLimit+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); ioString(w, tc.body) }))
			defer s.Close()
			m, err := fetchTrackMetadataForAlbum(context.Background(), s.Client(), s.URL, "Opeth", "Burden", "Watershed")
			if err == nil || m.Artist != "Opeth" || m.Title != "Burden" || m.Album != "Watershed" || m.Matched || !hasMetadataIssue(m, "metadata_lookup_failed") {
				t.Fatalf("bad failure behavior: %#v %v", m, err)
			}
		})
	}
}

func ioString(w http.ResponseWriter, s string) { _, _ = w.Write([]byte(s)) }

func TestMetadataContextCanceledBeforeRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m, err := fetchTrackMetadata(ctx, http.DefaultClient, "http://127.0.0.1:1", "Opeth", "Burden")
	if !errors.Is(err, context.Canceled) || m.Artist != "Opeth" || m.Matched {
		t.Fatalf("cancellation lost: %#v %v", m, err)
	}
}

func TestMetadataInvalidDatesAndUnsafeCoversAreOmitted(t *testing.T) {
	song := metadataSong()
	song.ReleaseDate = "2024-02-31T00:00:00Z"
	song.Artwork = "https://mzstatic.com.evil.example/cover.jpg"
	s := metadataFixture(t, []catalogItem{song}, nil)
	defer s.Close()
	m, err := fetchTrackMetadata(context.Background(), s.Client(), s.URL, "Opeth", "Burden")
	if err != nil || m.Year != "" || m.ReleaseDate != "" || m.CoverURL != "" || !hasMetadataIssue(m, "metadata_invalid_release_date") || !hasMetadataIssue(m, "metadata_untrusted_artwork_url") {
		t.Fatalf("invalid data accepted: %#v %v", m, err)
	}
}

func TestMetadataArtworkHostValidation(t *testing.T) {
	for _, raw := range []string{"http://is1.mzstatic.com/a.jpg", "https://mzstatic.com.evil/a.jpg", "https://user@is1.mzstatic.com/a.jpg", "https://is1.mzstatic.com:444/a.jpg", "file:///tmp/a.jpg", "https://127.0.0.1/a.jpg", "https://is1.mzstatic.com/a.jpg#x"} {
		if got, ok := appleArtworkURL(raw); ok {
			t.Errorf("accepted %q as %q", raw, got)
		}
	}
	for _, raw := range []string{"https://is1-ssl.mzstatic.com/a.jpg", "https://a1.itunes.apple.com/a.jpg"} {
		if _, ok := appleArtworkURL(raw); !ok {
			t.Errorf("rejected official host %q", raw)
		}
	}
}

func TestMetadataRejectsMissingPlaceholdersAndControlsBeforeRequest(t *testing.T) {
	for _, artist := range []string{"", "NA", "na", "Artist\x00Name"} {
		m, err := fetchTrackMetadata(context.Background(), http.DefaultClient, "http://127.0.0.1:1", artist, "Title")
		if err == nil || m.Matched || !reflect.DeepEqual(m.Issues, []string(nil)) {
			t.Fatalf("bad input accepted: %#v %v", m, err)
		}
	}
}
