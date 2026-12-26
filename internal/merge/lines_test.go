package merge

import (
	"fmt"
	"math/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// paragraphsOf counts the paragraphs of a text by the names in them, such as
// "P3;", which they keep whatever else is written.
func paragraphsOf(text string) map[string]int {
	n := map[string]int{}
	for _, name := range regexp.MustCompile(`P\d+;`).FindAllString(text, -1) {
		n[name]++
	}
	return n
}

// notKept tells which paragraphs that both sides have are not there once when
// one side is taken everywhere, or each in turn.
func notKept(base, local, remote string) (wrong []string) {
	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	here, there := paragraphsOf(local), paragraphsOf(remote)
	for way := range 4 {
		var lines []string
		first := way%2 == 0
		for _, p := range parts {
			switch {
			case !p.Conflict:
				lines = append(lines, p.Lines...)
				continue
			case first:
				lines = append(lines, p.Local...)
			default:
				lines = append(lines, p.Remote...)
			}
			first = first != (way > 1)
		}
		text := JoinLines(lines, nl)
		got := paragraphsOf(text)
		for name := range here {
			if there[name] > 0 && got[name] != 1 {
				wrong = append(wrong, fmt.Sprintf("%s is there %d times in %q", name, got[name], text))
			}
		}
		for name, n := range got {
			if n > 1 && there[name]*here[name] == 0 {
				wrong = append(wrong, fmt.Sprintf("%s is there %d times in %q", name, n, text))
			}
		}
	}
	slices.Sort(wrong)
	return slices.Compact(wrong)
}

// An empty line, or one that begins or ends a formula, says nothing about which
// of them it is. A paragraph that one side changed or joined to another one is
// not taken for the one above it.
func TestParagraphsAreNotTakenForOthers(t *testing.T) {
	page := func(paragraphs ...string) string { return "# Plan\n\n" + strings.Join(paragraphs, "\n\n") + "\n" }
	for name, c := range map[string][3]string{
		"joined to the one above, which the other side changed": {
			page("One P1;", "Two P2;", "Three P3;", "Four P4;"), page("One, changed P1;", "Two P2;", "Three P3;", "Four P4;"), page("One P1; Two P2;", "Three P3;", "Four, changed P4;"),
		},
		"changed below one that is deleted": {
			page("One P1;", "Two P2;", "Three P3;", "Four P4;"), page("Two, changed P2;", "Three P3;", "Four, changed P4;"), page("One, changed P1;", "Two P2;", "Three P3;", "Four P4;"),
		},
		"changed with one more": {
			page("One P1;", "Two P2;", "Three P3;"), page("One, changed P1;", "Two, changed P2;", "New P4;", "Three P3;"), page("One P1;", "New P5;", "Two P2;", "Three P3;"),
		},
		"formulas": {
			page("One P1;", "$$\nx P2;\n$$", "$$\ny P3;\n$$", "Four P4;"), page("One, changed P1;", "$$\ny + 1 P3;\n$$", "Four P4;"), page("One P1;", "$$\nx + 1 P2;\n$$", "$$\ny P3;\n$$", "Four P4;"),
		},
	} {
		for _, sides := range [][2]string{{c[1], c[2]}, {c[2], c[1]}} {
			if wrong := notKept(c[0], sides[0], sides[1]); len(wrong) > 0 {
				t.Errorf("%s: %s", name, strings.Join(wrong, "\n"))
			}
		}
	}

	// One side deleted a paragraph and changed the next, which the other deleted.
	base := page("One P1;", "Two P2;", "Three P3;", "Four P4;")
	for _, sides := range [][2]string{
		{page("Two, changed P2;", "Three P3;", "Four P4;", "New P5;"), page("One P1;", "Three P3;", "Four, changed P4;")},
		{page("Two, changed P2;", "Three P3;", "Four, changed P4;"), page("One P1;", "Three P3;", "Four P4;")},
	} {
		if s := NewSession(base, sides[0], sides[1]); !slices.ContainsFunc(s.Chunks, func(ch Chunk) bool {
			return ch.Kind == ChunkConflict && slices.Contains(ch.LeftLines, "Two, changed P2;")
		}) {
			t.Errorf("nobody is asked about a paragraph that one side changed and the other deleted: %+v", s.Chunks)
		}
	}
	// Paragraphs in a row that one side changed stay changes of their own.
	s := NewSession(page("One P1;", "Two P2;", "Three P3;"), page("One, changed P1;", "Two, changed P2;", "Three, changed P3;"), page("One P1;", "Two, by them P2;", "Three P3;"))
	if s.ApplyNonConflicting() != 2 || s.UnresolvedConflicts() != 1 {
		t.Errorf("got %+v", s.Chunks)
	}
}

func TestParagraphsAreNotTakenForOthersAtRandom(t *testing.T) {
	asked := 0
	for seed := range 6000 {
		rng := rand.New(rand.NewSource(int64(seed)))
		names := 0
		block := func(text string) string {
			names++
			text = fmt.Sprintf("%s P%d;", text, names)
			switch rng.Intn(8) {
			case 0:
				return "$$\n" + text + "\n$$"
			case 1:
				return "```go\n" + text + "\n```"
			case 2:
				names++
				return "<details open>\n<summary>" + text + "</summary>\n\n" + fmt.Sprintf("inside P%d;", names) + "\n\n</details>"
			}
			return text
		}
		var base []string
		for range 3 + rng.Intn(5) {
			base = append(base, block("text"))
		}
		edit := func(who string) string {
			blocks := slices.Clone(base)
			for range 1 + rng.Intn(4) {
				at := rng.Intn(len(blocks))
				switch rng.Intn(4) {
				case 0:
					blocks[at] = strings.Replace(blocks[at], "text", who, 1)
				case 1:
					if len(blocks) > 1 {
						blocks = slices.Delete(blocks, at, at+1)
					}
				case 2:
					blocks = slices.Insert(blocks, at, block("new"))
				default:
					if at+1 < len(blocks) && !strings.Contains(blocks[at]+blocks[at+1], "\n") {
						blocks[at] += " " + blocks[at+1]
						blocks = slices.Delete(blocks, at+1, at+2)
					}
				}
			}
			return "# Plan\n\n" + strings.Join(blocks, "\n\n") + "\n"
		}
		was, local, remote := "# Plan\n\n"+strings.Join(base, "\n\n")+"\n", edit("here"), edit("there")
		if NewSession(was, local, remote).UnresolvedConflicts() > 0 {
			asked++
		}
		if wrong := notKept(was, local, remote); len(wrong) > 0 {
			t.Fatalf("seed %d: %s\nbase %q\nlocal %q\nremote %q", seed, strings.Join(wrong, "\n"), was, local, remote)
		}
	}
	if asked < 2000 {
		t.Fatalf("only %d merges with a conflict", asked)
	}
}
