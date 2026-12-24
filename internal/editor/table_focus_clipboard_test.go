package editor

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTableFocusClipboard(t *testing.T) {
	for _, state := range []string{"focus", "selected"} {
		for _, action := range []string{"cut", "copy", "copyPlain", "paste", "pasteAndMatchStyle", "menuPaste", "menuCut"} {
			t.Run(state+"/"+action, func(t *testing.T) {
				e, tt := newTester("| A | B |\n|---|---|\n| a | keep |\n| b | remove |")
				focus(e, tt)
				table := e.Doc.Blocks[0]
				id := table.Children[1].Children[1].ID
				leaf, _ := e.Engine.LeafByID(id)
				e.SetSelection(leaf.Start+2, leaf.Start+2)
				tt.Frame()
				b, _ := tt.Find("文档")
				d, _ := e.tableDecoration(table.ID)
				if state == "focus" {
					r := rowBar(d, 2)
					p := ui.Point{X: b.X + r.X + r.W/2, Y: b.Y + r.Y + r.H/2}
					tt.MoveTo(p)
					tt.Frame()
					tt.ClickAt(p)
					tt.Key(0, ui.KeyBackspace)
					tt.Frame()
					checkTableFocus(t, e, id)
				} else if !e.SelectTableCell(table.ID, id) {
					t.Fatal("missing cell")
				}
				tt.Frame()
				tt.SetClipboard("X")
				want, clip := "keep", "X"
				if state == "selected" {
					switch action {
					case "cut", "menuCut":
						want, clip = "", "keep"
					case "copy", "copyPlain":
						clip = "keep"
					default:
						want = "X"
					}
				} else if action == "paste" || action == "pasteAndMatchStyle" || action == "menuPaste" {
					want = "keXep"
				}
				switch action {
				case "cut":
					tt.Key(ui.Cmd, ui.KeyX)
				case "copy":
					tt.Key(ui.Cmd, ui.KeyC)
				case "copyPlain":
					e.command(action, tt.Clipboard, tt.SetClipboard)
				case "paste":
					tt.Key(ui.Cmd, ui.KeyV)
				case "pasteAndMatchStyle":
					tt.Key(ui.Cmd|ui.Shift, ui.KeyV)
				default:
					r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: leaf.Start + 2, End: leaf.Start + 2})
					if !ok {
						t.Fatal("missing caret")
					}
					tt.RightClickAt(ui.Point{X: b.X + r.X, Y: b.Y + r.Y + r.H/2})
					tt.Frame()
					label := "粘贴为纯文本"
					if action == "menuCut" {
						label = "剪切"
					}
					if err := tt.Click(label); err != nil {
						t.Fatal(err)
					}
				}
				tt.Frame()
				leaf, _ = e.Engine.LeafByID(id)
				if leaf.Block.Text() != want || tt.Clipboard() != clip {
					t.Fatalf("cell=%q clipboard=%q, want %q and %q", leaf.Block.Text(), tt.Clipboard(), want, clip)
				}
			})
		}
	}
}
