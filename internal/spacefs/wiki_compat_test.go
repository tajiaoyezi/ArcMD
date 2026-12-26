package spacefs

import (
	"strings"
	"testing"
)

func TestWikiCompatibilityLinks(t *testing.T) {
	f := space(t, map[string]string{"A/Note.md": "A", "Team/B/Note.md": "B", "Team/Source.md": "[[B/Note#heading|B]]", "Bare.md": "[[Note]]"})
	for rel, expect := range map[string]string{"Team/Source.md": "[[B/Note]] → Team/B/Note.md", "Team/B/Note.md": "Team/Source.md:1:", "A/Note.md": "Bare.md:1:"} {
		out, err := f.Links(rel)
		if err != nil || !strings.Contains(out, expect) || rel == "Team/B/Note.md" && strings.Contains(out, "Bare.md:") {
			t.Errorf("%s: %v\n%s", rel, err, out)
		}
	}
}
