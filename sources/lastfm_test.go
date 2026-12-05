package sources

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/omifares/lastfminer/config"
)

func newTestLastFMServer(
	t *testing.T,
	status int,
	body string,
	checkRequest func(*testing.T, *http.Request),
) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		if checkRequest != nil {
			checkRequest(t, r)
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}))

	t.Cleanup(server.Close)
	return server
}

func TestLastFMDiscoverParsesFiltersAndLimit(t *testing.T) {
	body := `{
		"playlist": [
			{"name":"Song One","artists":[{"name":"Artist A"}]},
			{"name":"Song Two","artists":[{"name":"Artist B"}]},
			{"name":"Song One","artists":[{"name":"artist a"}]},
			{"name":"Excluded Song","artists":[{"name":"Artist C"}]},
			{"name":"No Artist","artists":[]},
			{"name":"","artists":[{"name":"Artist D"}]}
		]
	}`

	server := newTestLastFMServer(t, http.StatusOK, body,
		func(t *testing.T, r *http.Request) {
			t.Helper()

			if r.Method != http.MethodGet {
				t.Errorf("método = %q; esperado GET", r.Method)
			}
			if r.URL.Path != "/player/station/user/testuser/recommended" {
				t.Errorf("path inesperado: %q", r.URL.Path)
			}
			if r.Header.Get("Accept") != "application/json" {
				t.Errorf("Accept = %q", r.Header.Get("Accept"))
			}
			if r.Header.Get("User-Agent") == "" {
				t.Error("User-Agent não foi definido")
			}
		},
	)

	source := NewLastFM(" testuser ")
	source.Client = server.Client()

	// Redireciona o endpoint HTTPS de produção para o servidor de teste.
	// O transporte customizado preserva o teste sem fazer chamadas externas.
	source.Client.Transport = rewriteTransport{
		base:   server.Client().Transport,
		target: server.URL,
	}

	mix := config.Mix{
		ID:         "test",
		Source:     config.SourceLastFM,
		Artists:    []string{"Artist A", "Artist B"},
		Exclude:    []string{"Excluded Song"},
		Tracks:     2,
		UpdateMode: config.UpdateAppend,
	}

	got, err := source.Discover(context.Background(), mix)
	if err != nil {
		t.Fatalf("Discover(): %v", err)
	}

	want := []config.Track{
		{Artist: "Artist A", Title: "Song One"},
		{Artist: "Artist B", Title: "Song Two"},
	}

	if len(got) != len(want) {
		t.Fatalf("recebeu %d faixas; esperado %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("faixa %d = %#v; esperada %#v", i, got[i], want[i])
		}
	}
}

type rewriteTransport struct {
	base   http.RoundTripper
	target string
}

func (rt rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	rewritten := req.Clone(req.Context())
	rewritten.URL.Scheme = "http"

	target, err := http.NewRequest(http.MethodGet, rt.target, nil)
	if err != nil {
		return nil, err
	}
	rewritten.URL.Host = target.URL.Host
	rewritten.Host = target.URL.Host

	if rt.base == nil {
		return http.DefaultTransport.RoundTrip(rewritten)
	}
	return rt.base.RoundTrip(rewritten)
}

func TestLastFMDiscoverRejectsInvalidSource(t *testing.T) {
	source := NewLastFM("testuser")

	_, err := source.Discover(context.Background(), config.Mix{
		ID:     "library-mix",
		Source: config.SourceLibrary,
	})
	if err == nil {
		t.Fatal("esperava erro para fonte incompatível")
	}
}

func TestLastFMDiscoverRequiresUsername(t *testing.T) {
	source := NewLastFM(" ")

	_, err := source.Discover(context.Background(), config.Mix{
		ID:     "test",
		Source: config.SourceLastFM,
	})
	if err == nil || !strings.Contains(err.Error(), "username") {
		t.Fatalf("erro inesperado: %v", err)
	}
}

func TestLastFMDiscoverHandlesHTTPError(t *testing.T) {
	server := newTestLastFMServer(t, http.StatusServiceUnavailable, `{}`,
		nil,
	)

	source := NewLastFM("testuser")
	source.Client = server.Client()
	source.Client.Transport = rewriteTransport{
		base:   server.Client().Transport,
		target: server.URL,
	}

	_, err := source.Discover(context.Background(), config.Mix{
		ID:     "test",
		Source: config.SourceLastFM,
	})
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("esperava erro HTTP 503; recebeu %v", err)
	}
}

func TestLastFMDiscoverHandlesInvalidJSON(t *testing.T) {
	server := newTestLastFMServer(t, http.StatusOK, `{invalid json`,
		nil,
	)

	source := NewLastFM("testuser")
	source.Client = server.Client()
	source.Client.Transport = rewriteTransport{
		base:   server.Client().Transport,
		target: server.URL,
	}

	_, err := source.Discover(context.Background(), config.Mix{
		ID:     "test",
		Source: config.SourceLastFM,
	})
	if err == nil {
		t.Fatal("esperava erro para JSON inválido")
	}
}
