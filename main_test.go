package main

import "testing"

func TestEscapeHTML(t *testing.T) {
	input := `<script>alert("xss")</script>`
	got := escapeHTML(input)

	if got == input {
		t.Fatal("escapeHTML não escapou a marcação HTML")
	}

	if got != `&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;` {
		t.Fatalf("resultado inesperado: %q", got)
	}
}
