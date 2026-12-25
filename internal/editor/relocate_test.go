package editor

import (
	"github.com/egoist/mygo/ui"
	"strings"
	"testing"
)

func TestRelocateImagesDuringComposition(t *testing.T) {
	e, tt := newTester("# Test\n\n![picture](assets/old.png)\n\nText")
	focus(e, tt)
	e.Engine.SetCover("assets/old.png")
	end := e.Len()
	e.SetSelection(end, end)
	tt.Frame()
	tt.Compose("输入", 2)
	e.RelocateImages(map[string]string{"assets/old.png": "assets/new.png"})
	if e.Committed().Cover != "assets/new.png" {
		t.Fatal("committed composition retained old cover")
	}
	if _, ok := e.MarkedRange(); !ok {
		t.Fatal("move committed composition unexpectedly")
	}
	tt.Type("输入")
	tt.Key(ui.Cmd, ui.KeyZ)
	if e.Doc.Cover != "assets/new.png" {
		t.Fatal("composition undo restored old cover")
	}
}

// What an input method is composing stays where it is when an embed above it
// gets a longer name, and its undo step does not bring the old name back.
func TestRelocateRawDuringComposition(t *testing.T) {
	embed := func(target string) string {
		return FormatDatabaseEmbed(DatabaseEmbedSpec{Target: target, ViewID: "v1", Height: 300}, "| Name |\n| --- |")
	}
	rename := func(s string) string { return strings.ReplaceAll(s, "Tasks", "A much longer name") }
	for _, how := range []string{"in a paragraph", "over two paragraphs"} {
		t.Run(how, func(t *testing.T) {
			e, tt := newTester("---\nsee: Tasks\n---\n\n# Test\n\n" + embed("Tasks.db.md") + "\n\nText\n\nEnd")
			focus(e, tt)
			leaves := e.Doc.Leaves()
			text, end := leaves[len(leaves)-2], leaves[len(leaves)-1]
			e.SetSelection(text.End, text.End)
			want := "Text输入"
			if how == "over two paragraphs" {
				e.SetSelection(text.Start+2, end.Start+1)
				want = "Te输入nd"
			}
			tt.Frame()
			tt.Compose("输入", 2)
			if !e.RelocateRaw(rename, rename) {
				t.Fatal("nothing changed")
			}
			tt.Frame()
			mark, ok := e.MarkedRange()
			if got, _ := e.TextForRange(mark); !ok || got != "输入" || e.Caret != mark.End {
				t.Fatalf("composing %q at %+v with the caret at %d", got, mark, e.Caret)
			}
			for name, doc := range map[string]string{"committed": ExportMarkdown(e.Committed()), "shown": ExportMarkdown(e.Doc)} {
				if strings.Contains(doc, "Tasks") || strings.Count(doc, "A much longer name") != 2 {
					t.Errorf("the %s page is %q", name, doc)
				}
			}
			tt.Type("输入")
			if got := e.Doc.Leaves()[2].Block.Text(); got != want {
				t.Errorf("the paragraph is %q", got)
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			if doc := ExportMarkdown(e.Doc); strings.Contains(doc, "Tasks") || !strings.HasSuffix(strings.TrimSpace(doc), "Text\n\nEnd") {
				t.Errorf("undo gives %q", doc)
			}
			if how == "in a paragraph" && e.Caret != e.Doc.Leaves()[2].End {
				t.Errorf("the caret is at %d", e.Caret)
			}
		})
	}
}
