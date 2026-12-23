package merge

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func TestFrontMatter(t *testing.T) {
	for text, want := range map[string]int{
		"":                                  0,
		"# T\n":                             0,
		"---\n":                             0,
		"---\na: 1\n":                       0,
		"---\n---\n":                        2,
		"---\na: 1\n---\n\n# T\n":           3,
		"---\na:\n  - b\n...\ntext\n---\n":  4,
		"text\n---\na: 1\n---\n":            0,
		"---\r\na: 1\r\nb: 2\r\n---\r\nx\n": 4,
	} {
		if got := FrontMatter(SplitLines(text)); got != want {
			t.Errorf("%q: %d lines of YAML, want %d", text, got, want)
		}
	}
}

func TestProperties(t *testing.T) {
	props, ok := Properties([]string{"# mine", "tags:", "- a", "- b: c", "note: |", "  x: 1", "", "# more", "url: http://a"})
	want := []Property{{"", []string{"# mine"}}, {"tags", []string{"tags:", "- a", "- b: c"}}, {"note", []string{"note: |", "  x: 1", "", "# more"}}, {"url", []string{"url: http://a"}}}
	if !ok || fmt.Sprint(props) != fmt.Sprint(want) {
		t.Fatalf("got %v %q", ok, props)
	}
	if _, ok := Properties([]string{"a: 1", "b: 2", "a: 3"}); ok {
		t.Fatal("a name stands for two properties")
	}
}

// Two people who changed different properties did not meet, however near they
// stand. Who changed the same one did.
func TestThreeWayProperties(t *testing.T) {
	doc := func(yaml string) string {
		if yaml == "" {
			return "# T\n\ntext\n"
		}
		return "---\n" + yaml + "\n---\n\n# T\n\ntext\n"
	}
	for _, c := range []struct{ name, base, local, remote, want, conflict string }{
		{"neighbours", "owner: a\nstatus: 1", "owner: b\nstatus: 1", "owner: a\nstatus: 2", "owner: b\nstatus: 2", ""},
		{"the same one", "owner: a\nstatus: 1\ndue: x", "owner: b\nstatus: 2\ndue: x", "owner: a\nstatus: 3\ndue: y", "owner: b\nstatus: 1\ndue: y", "status: 2 | status: 3"},
		{"both are the same", "status: 1", "status: 2", "status: 2", "status: 2", ""},
		{"a new one each", "a: 1\nz: 1", "a: 1\nb: 1\nz: 1", "a: 1\nc: 1\nz: 1", "a: 1\nb: 1\nc: 1\nz: 1", ""},
		{"the same new one", "a: 1", "a: 1\nb: 1", "a: 1\nb: 2", "a: 1", "b: 1 | b: 2"},
		{"deleted and changed", "a: 1\nb: 1", "a: 1", "a: 1\nb: 2", "a: 1\nb: 1", " | b: 2"},
		{"deleted here, added there", "a: 1\nb: 1", "b: 1", "a: 1\nb: 1\nc: 1", "b: 1\nc: 1", ""},
		{"lists stay whole", "tags:\n- a\nb: 1", "tags:\n- a\n- c\nb: 1", "tags:\n- d\n- a\nb: 1", "tags:\n- a\nb: 1", "tags:\n- a\n- c | tags:\n- d\n- a"},
		{"another order", "a: 1\nb: 1", "b: 1\na: 1", "a: 2\nb: 1", "", "---\nb: 1\na: 1\n--- | ---\na: 2\nb: 1\n---"},
		{"another order here only", "a: 1\nb: 1", "b: 1\na: 1", "a: 1\nb: 1", "b: 1\na: 1", ""},
		{"none before", "", "a: 1", "b: 2", "a: 1\nb: 2", ""},
		{"none before and the same one", "", "a: 1\nb: 1", "a: 2", "b: 1", "a: 1 | a: 2"},
		{"none any more", "a: 1", "", "a: 2", "", " | ---\na: 2\n---"},
		{"a name twice", "a: 1\na: 2", "a: 1\na: 3", "a: 1\na: 2", "a: 1\na: 3", ""},
	} {
		s := NewSession(doc(c.base), doc(c.local), doc(c.remote))
		s.ApplyNonConflicting()
		var met []string
		for _, ch := range s.Chunks {
			if ch.Kind == ChunkConflict {
				met = append(met, strings.Join(ch.LeftLines, "\n")+" | "+strings.Join(ch.RightLines, "\n"))
			}
		}
		if got := strings.Join(met, "; "); got != c.conflict {
			t.Errorf("%s: the sides meet in %q, want %q", c.name, got, c.conflict)
		}
		if got := s.ResultText(); c.want != "" && got != doc(c.want) {
			t.Errorf("%s: merged %q, want %q", c.name, got, doc(c.want))
		}
	}
	// The text below is merged on its own.
	s := NewSession(doc("a: 1"), strings.Replace(doc("a: 2"), "# T", "# Mine", 1), strings.Replace(doc("a: 3"), "text", "theirs", 1))
	s.ApplyNonConflicting()
	if got := s.ResultText(); s.UnresolvedConflicts() != 1 || got != "---\na: 1\n---\n\n# Mine\n\ntheirs\n" {
		t.Fatalf("%d conflicts in %q", s.UnresolvedConflicts(), got)
	}
	// Without an older version only what differs is asked about, and a value
	// that both have under other names is no reason to leave it out.
	s = NewSession("", doc("owner: a\nstatus: 1"), doc("owner: a\nstatus: 2"))
	if got := s.UnresolvedConflicts(); got != 1 {
		t.Fatalf("%d conflicts: %+v", got, s.Chunks)
	}
	s = NewSession("", doc("tags:\n- a"), doc("tags:\n- b\ntopics:\n- a"))
	s.ApplyNonConflicting()
	if got := s.UnresolvedConflicts(); got != 1 || !slices.Equal(s.Chunks[1].LeftLines, []string{"tags:", "- a"}) || !slices.Equal(s.Chunks[1].RightLines, []string{"tags:", "- b"}) {
		t.Fatalf("%d conflicts: %+v", got, s.Chunks)
	}
}

func TestPlacesRandomizedFrontMatter(t *testing.T) {
	rng := rand.New(rand.NewSource(20261224))
	head := func(props []Property) []string {
		if props == nil {
			return nil
		}
		lines := []string{"---"}
		for _, p := range props {
			lines = append(lines, p.Lines...)
		}
		return append(lines, "---")
	}
	property := func() Property {
		name := string(rune('a' + rng.Intn(6)))
		lines := []string{fmt.Sprintf("%s: %d", name, rng.Intn(4))}
		for range rng.Intn(3) {
			lines = append(lines, fmt.Sprintf("  - %d", rng.Intn(3)))
		}
		return Property{name, lines}
	}
	change := func(props []Property) []Property {
		props = slices.Clone(props)
		for range rng.Intn(4) {
			at := rng.Intn(len(props) + 1)
			switch op := rng.Intn(12); {
			case op == 0:
				return nil
			case op < 5 && at < len(props):
				props[at] = Property{props[at].Name, append([]string{props[at].Name + ": new" + fmt.Sprint(rng.Intn(3))}, props[at].Lines[1:]...)}
			case op < 7 && at < len(props):
				props = slices.Delete(props, at, at+1)
			case op == 7 && at < len(props):
				props[0], props[at] = props[at], props[0]
			default:
				props = slices.Insert(props, at, property())
			}
		}
		return props
	}
	for trial := range 400 {
		var props []Property
		if rng.Intn(6) > 0 {
			props = []Property{}
			for range rng.Intn(5) {
				props = append(props, property())
			}
		}
		text := generateRandomMarkdown(rng, 1+rng.Intn(4))
		version := func(props []Property, text []string) string {
			return JoinLines(slices.Concat(head(props), []string{""}, text), true)
		}
		base, local, remote := version(props, text), version(change(props), mutateMarkdown(rng, text)), version(change(props), mutateMarkdown(rng, text))
		if rng.Intn(8) == 0 {
			base = ""
		}
		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		t.Run(fmt.Sprintf("trial_%03d", trial), func(t *testing.T) {
			checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)
		})
	}
}
