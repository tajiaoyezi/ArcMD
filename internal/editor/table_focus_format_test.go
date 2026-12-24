package editor

import (
	"reflect"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

func formatCell(t *testing.T, state, text string) (*Editor, *ui.Tester, string) {
	t.Helper()
	e, tt := newTester("| A | B |\n|---|---|\n| a | " + text + " |\n| b | remove |")
	focus(e, tt)
	table := e.Doc.Blocks[0]
	id := table.Children[1].Children[1].ID
	l, _ := e.Engine.LeafByID(id)
	e.SetSelection(l.Start+2, l.Start+2)
	tt.Frame()
	switch state {
	case "focus":
		e.SelectTableLine(table.ID, true, 2)
		tt.Key(0, ui.KeyBackspace)
		tt.Frame()
		checkTableFocus(t, e, id)
	case "selected":
		if !e.SelectTableCell(table.ID, id) {
			t.Fatal("cell missing")
		}
	}
	tt.Frame()
	return e, tt, id
}

func TestTableFocusFormat(t *testing.T) {
	for _, name := range []string{"bold", "italic", "underline", "strike", "highlight", "code", "color", "clear-format", "menuClear", "menuBold"} {
		t.Run(name, func(t *testing.T) {
			var expected []document.Run
			for _, state := range []string{"caret", "focus", "selected"} {
				text := "keep"
				clear := name == "clear-format" || name == "menuClear"
				if clear {
					text = "kee[p](https://example.org)"
				}
				e, tt, id := formatCell(t, state, text)
				cell := func() *document.Block { return e.Engine.BlockByID(id) }
				if clear && cell().Runs[len(cell().Runs)-1].Style.Link == "" {
					t.Fatal("missing link")
				}
				switch name {
				case "color":
					changeOptions(e, func(o *Options) { o.Bindings = map[string]Combo{"inline-color-1": {ui.Cmd | ui.Alt, ui.KeyY}} })
					tt.Frame()
					tt.Key(ui.Cmd|ui.Alt, ui.KeyY)
				case "menuClear", "menuBold":
					cmd := "bold"
					if clear {
						cmd = "clearFormatting"
					}
					if !e.Command(cmd, true) {
						t.Fatalf("%s disabled", cmd)
					}
				default:
					combo := defaultBindings[name]
					tt.Key(combo.Mods, combo.Key)
				}
				tt.Frame()
				if state == "selected" {
					if clear {
						if len(cell().Runs) != 1 || cell().Runs[0].Style.Link != "" {
							t.Error("explicit selection retained link")
						}
					} else if cell().Runs[0].Style == (document.Style{}) {
						t.Error("explicit selection was not formatted")
					}
					continue
				}
				tt.Type("X")
				tt.Frame()
				if cell().Text() != "keXep" {
					t.Fatalf("%s changed caret: %q", state, cell().Text())
				}
				if state == "caret" {
					expected = cell().Runs
				} else if !reflect.DeepEqual(expected, cell().Runs) {
					t.Errorf("focus formatting differs from caret: %+v", cell().Runs)
				}
			}
		})
	}
}

func TestTableFocusWikiHistory(t *testing.T) {
	for _, action := range []string{"wiki", "history", "historyWiki"} {
		t.Run(action, func(t *testing.T) {
			e, tt, id := formatCell(t, "focus", "keep")
			changeOptions(e, func(o *Options) { o.WikiSuggest = func(string) []WikiItem { return []WikiItem{{Name: "Example"}} } })
			tt.Frame()
			if action != "wiki" {
				for range 2 {
					tt.Key(ui.Cmd, ui.KeyZ)
					tt.Frame()
					if len(e.Doc.Blocks[0].Children) != 3 {
						t.Fatal("undo")
					}
					tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
					tt.Advance(time.Second)
					if len(e.Doc.Blocks[0].Children) != 2 {
						t.Fatal("redo")
					}
					checkTableFocus(t, e, id)
				}
			}
			want := "keXep"
			if action == "history" {
				tt.Type("X")
			} else {
				tt.Type("[")
				tt.Type("[")
				tt.Frame()
				if !e.wiki.open {
					t.Fatal("no wiki suggestions")
				}
				tt.Key(0, ui.KeyEnter)
				want = "ke[[Example]]ep"
			}
			tt.Frame()
			if got := e.Engine.BlockByID(id).Text(); got != want {
				t.Fatalf("got %q want %q", got, want)
			}
		})
	}
}
