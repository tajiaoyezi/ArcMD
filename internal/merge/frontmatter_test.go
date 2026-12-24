package merge

import (
	"fmt"
	"math/rand"
	"reflect"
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
	props, ok := Properties([]string{
		"", "# mine", "", "tags:", "- a", "", "# in the list", "- b: c", "note: |", "  # text", "", "#", "#",
		"url : http://a", "http://goes.on", "'at': 12:30",
	})
	want := []Property{
		{"", []string{""}, false}, {"# mine", []string{"# mine", ""}, true},
		{"tags", []string{"tags:", "- a", "", "# in the list", "- b: c"}, false},
		{"note", []string{"note: |", "  # text", ""}, false}, {"#", []string{"#"}, true}, {"#\x00", []string{"#"}, true},
		{"url", []string{"url : http://a", "http://goes.on"}, false}, {"at", []string{"'at': 12:30"}, false},
	}
	if !ok || !reflect.DeepEqual(props, want) {
		t.Fatalf("got %v %+v\nwant %+v", ok, props, want)
	}
	for _, second := range []string{"a: 3", "a : 3", `"a": 3`} {
		if _, ok := Properties([]string{"a: 1", "b: 2", second}); ok {
			t.Fatalf("a name stands for two properties: %s", second)
		}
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
		{"none any more", "a: 1", "", "a: 2", "", " | ---\na: 2\n---\n"}, // with the blank line below
		{"a name twice", "a: 1\na: 2", "a: 1\na: 3", "a: 1\na: 2", "a: 1\na: 3", ""},
		{"a comment below", "a: 1\n# b\nb: 1", "# b\nb: 1", "a: 2\n# b\nb: 1", "a: 1\n# b\nb: 1", " | a: 2"},
		{"a comment above", "a: 1\n# b\nb: 1", "a: 1\n# b", "a: 1\n# b\nb: 2", "a: 1\n# b\nb: 1", " | b: 2"},
		{"written in another way", "a: 1", "a: 1\nb : 1", "a: 1\nb: 2", "a: 1", "b : 1 | b: 2"},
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
	if got := s.UnresolvedConflicts(); got != 2 || !slices.Equal(s.Chunks[1].LeftLines, []string{"tags:", "- a"}) || !slices.Equal(s.Chunks[1].RightLines, []string{"tags:", "- b"}) ||
		len(s.Chunks[2].LeftLines) > 0 || !slices.Equal(s.Chunks[2].RightLines, []string{"topics:", "- a"}) {
		t.Fatalf("%d conflicts: %+v", got, s.Chunks)
	}
}

// The YAML that one side deleted is told of by itself, though both changed what
// stands right below. Its blank line goes with it, and comes with new YAML.
func TestPlacesBelowDeletedFrontMatter(t *testing.T) {
	const yaml = "---\nicon: a\n---\n\n"
	parts, _ := Places(yaml+"# Title\n\nEnd.\n", yaml+"# Title here\n\nEnd.\n", "# Title there\n\nEnd.\n", testMarkdownBlocks)
	if len(parts) != 3 || len(parts[0].Lines) > 0 || len(parts[0].Merged) != 1 || JoinLines(parts[0].Merged[0].Base, true) != yaml || !parts[1].Conflict || !slices.Equal(parts[1].Local, []string{"# Title here"}) {
		t.Errorf("deleted: %+v", parts)
	}
	parts, _ = Places("# Title\n\nEnd.\n", yaml+"# Title here\n\nEnd.\n", "# Title there\n\nEnd.\n", testMarkdownBlocks)
	if len(parts) != 3 || JoinLines(parts[0].Lines, true) != yaml || !parts[1].Conflict || !slices.Equal(parts[1].Local, []string{"# Title here"}) {
		t.Errorf("added: %+v", parts)
	}
}

// What was deleted between two properties that both changed is told of, too.
func TestPlacesBetweenProperties(t *testing.T) {
	parts, _ := Places("---\na: 1\nb: 1\nc: 1\n---\n", "---\na: 2\nc: 2\n---\n", "---\na: 3\nb: 1\nc: 3\n---\n", testPageBlocks)
	if len(parts) != 5 || !parts[1].Conflict || !parts[3].Conflict || len(parts[2].Lines) > 0 ||
		!reflect.DeepEqual(parts[2].Merged, []MergedChange{{Origin: OriginLocal, Base: []string{"b: 1"}}}) {
		t.Fatalf("got %+v", parts)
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
		if rng.Intn(5) == 0 {
			return Property{"", []string{"# " + name}, true}
		}
		lines := []string{fmt.Sprintf("%s: %d", name, rng.Intn(4))}
		for range rng.Intn(3) {
			lines = append(lines, fmt.Sprintf("  - %d", rng.Intn(3)))
		}
		return Property{name, lines, false}
	}
	change := func(props []Property) []Property {
		props = slices.Clone(props)
		for range rng.Intn(4) {
			at := rng.Intn(len(props) + 1)
			switch op := rng.Intn(12); {
			case op == 0:
				return nil
			case op < 5 && at < len(props) && !props[at].Comment:
				props[at] = Property{props[at].Name, append([]string{props[at].Name + ": new" + fmt.Sprint(rng.Intn(3))}, props[at].Lines[1:]...), false}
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
		blocks := testMarkdownBlocks
		if trial%2 == 0 {
			blocks = testPageBlocks
		}
		parts, nl := Places(base, local, remote, blocks)
		t.Run(fmt.Sprintf("trial_%03d", trial), func(t *testing.T) {
			checkPlacesInvariants(t, base, local, remote, blocks, parts, nl)
		})
	}
}
