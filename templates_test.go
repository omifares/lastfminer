package main

import (
	"bytes"
	"github.com/omifares/lastfminer/services"
	"strings"
	"testing"
)

func TestRecommendationTemplate(t *testing.T) {
	templates, err := loadTemplates()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := templates.ExecuteTemplate(&out, "recs_list", []services.Recommendation{{Artist: "Yes", Track: "Roundabout"}}); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{"Yes", "Roundabout", "data-download-track"} {
		if !strings.Contains(out.String(), expected) {
			t.Fatalf("missing %q", expected)
		}
	}
	out.Reset()
	if err := templates.ExecuteTemplate(&out, "recs_list", nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Nenhuma") {
		t.Fatal("missing empty state")
	}
}

func TestManualSearchTemplate(t *testing.T) {
	templates, err := loadTemplates()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := templates.ExecuteTemplate(&out, "page-search", nil); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`id="page-search"`, `id="download-form"`, `action="/download"`, `name="artist"`, `name="track"`} {
		if !strings.Contains(out.String(), expected) {
			t.Fatalf("missing %q", expected)
		}
	}
}
