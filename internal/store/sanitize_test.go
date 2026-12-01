package store

import (
	"strings"
	"testing"
)

func TestSanitizeText(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"ascii", "ordinary error", "ordinary error"},
		{"nul strippé", "bad\x00byte", "badbyte"},
		{"utf8 invalide remplacé", "err:\xff\xfe done", "err: done"},
		{"utf8 valide intact", "erreur: déjà échoué 🐼", "erreur: déjà échoué 🐼"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := sanitizeText(c.in)
			if got != c.want {
				t.Fatalf("sanitizeText(%q) = %q, want %q", c.in, got, c.want)
			}
			if strings.IndexByte(got, 0) >= 0 {
				t.Fatalf("NUL byte survived: %q", got)
			}
		})
	}
}
