package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/search"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

func TestWikiCompatibilityHomePending(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	writePage(t, a, "Team/B/Report.md", "# Report")
	writePage(t, a, "Team/From.md", "[[B/Report]] [[/Team/B/Report.md]] [[Missing/Report]] [[NewName]] `[[CodeOnly]]`")
	a.refreshSearch()
	data := buildSpaceHomeData(sp, a.liveIndex(), time.Now(), "")
	if !slices.Equal(data.unlinked, []string{"NewName"}) {
		t.Errorf("home offered to create %v", data.unlinked)
	}
}

func TestWikiCompatibilityBoardMentions(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	first, second := "A/Map"+vault.ExtWhiteboard, "B/Map"+vault.ExtWhiteboard
	body, err := encodeWhiteboardFile(first, whiteboard.NewScene())
	if err != nil {
		t.Fatal(err)
	}
	writePage(t, a, first, body)
	writePage(t, a, second, body)
	writePage(t, a, "A/Source.md", "[[/A/Map]]")
	writePage(t, a, "B/Source.md", "[[/A/Map]]")
	writePage(t, a, "Bare.md", "[[Map]]")
	writePage(t, a, "Longer.md", "[[Mapping]]")
	writePage(t, a, "Code.md", "`[[Map]]`")
	a.refreshSearch()
	for _, ix := range []*search.Index{nil, a.liveIndex()} {
		for _, rel := range []string{first, second} {
			names := scanBoardMentions(ix, place{sp.ID, rel}, []space.Space{*sp})
			var got []string
			for _, name := range names {
				_, src, ok := a.findNamedFrom(sp.ID, name)
				if !ok {
					t.Errorf("invalid mention %s", name)
				}
				got = append(got, src)
			}
			slices.Sort(got)
			if rel == first && !slices.Equal(got, []string{"A/Source.md", "B/Source.md", "Bare.md"}) || rel == second && len(got) != 0 {
				t.Errorf("mentions of %s: %v", rel, got)
			}
		}
	}
}

func TestWikiCompatibilityDropOnBoard(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "A/Note.md", "# Note")
	writePage(t, a, "B/Note.md", "# Note")
	a.newWhiteboard("")
	settle(tt)
	board := a.doc
	a.boardDropDocCard(board, 360, 240, board.space.ID, "B/Note.md")
	target, _, ok := board.board.Scene.Elements[0].LinkTarget()
	if !ok || target != "B/Note" {
		t.Fatalf("card link %q", target)
	}
	a.openWikiFromBoard(board, target, true)
	settle(tt)
	if a.split == nil || len(a.split.panes) != 2 || a.split.panes[1].doc.rel != "B/Note.md" {
		t.Fatal("card did not open B/Note.md in split view")
	}
}

func TestWikiCompatibilityCompletionExtension(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Report.md", "# Report")
	writePage(t, a, "From.md", "# From\n\nSee ")
	a.open("From.md")
	settle(tt)
	caretAtEnd(a, tt)
	tt.Type("[[Report.md")
	tt.Frame()
	if tt.HasText("新建文档") {
		t.Errorf("offered to create an existing file: %v", a.wikiSuggest("Report.md"))
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !strings.Contains(a.doc.ed.Text(), "[[Report.md]]") {
		t.Errorf("completion: %s", a.doc.ed.Text())
	}
}

func TestWikiCompatibilityCLIReferences(t *testing.T) {
	a, _ := newTestApp(t)
	writePage(t, a, "Notes/Report.md", "# Report")
	writePage(t, a, "Other/Ref.md", "# Ref")
	writePage(t, a, "Ref.md", "# Root")
	idx := buildSpaceDocIndex(a.state.ActiveSpace())
	if p, ok := idx.resolve("From.md", `Notes\Report`, false); !ok || p != "Notes/Report.md" {
		t.Errorf("Windows path %s, %v", p, ok)
	}
	if p, ok := idx.resolve("From.md", "Ref", true); !ok || p != "Ref.md" {
		t.Errorf("root embed %s, %v", p, ok)
	}
}
