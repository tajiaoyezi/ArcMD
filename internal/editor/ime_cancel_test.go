package editor

import (
	"testing"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/egoist/mygo/ui"
)

func TestCancelPreedit(t *testing.T) {
	for _, mode := range []string{"menu", "shortcut", "escape", "selection", "cell", "deletedRow", "empty", "commit", "system", "redo"} {
		t.Run(mode, func(t *testing.T) {
			const table = "text\n\n| A | B |\n|---|---|\n| a | b |\n| c | d |"
			md := "text"
			switch mode {
			case "cell", "deletedRow":
				md = table
			case "empty":
				md = ""
			}
			e, tt := newTester(md)
			focus(e, tt)
			e.SetSelection(0, 0)
			switch mode {
			case "selection":
				e.SetSelection(3, 1)
			case "cell":
				e.Engine.FocusBlock(e.Doc.Blocks[1].Children[1].Children[0].ID)
			case "deletedRow":
				id := e.Doc.Blocks[1].ID
				clickInputLine(t, e, tt, id, true, 1, 0)
				tt.Key(0, ui.KeyBackspace)
				tt.Frame()
				if len(e.Doc.Blocks[1].Children) != 2 {
					t.Fatal("row not deleted")
				}
				b, _ := tt.Find("文档")
				r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 1, End: 1})
				if !ok {
					t.Fatal("no paragraph")
				}
				tt.ClickAt(ui.Point{X: b.X + r.X + 1, Y: b.Y + r.Y + r.H/2})
			case "menu", "shortcut", "commit", "redo":
				tt.Type("!")
				if mode == "redo" {
					e.Undo()
				}
			}
			tt.Frame()
			before, anchor, caret := e.Doc.PlainText(), e.Anchor, e.Caret
			undo, redo := e.CanUndo(), e.CanRedo()
			calls := 0
			old := dismissCanceledIME
			t.Cleanup(func() { dismissCanceledIME = old })
			dismissCanceledIME = func() {
				calls++
				if _, active := e.MarkedRange(); active || e.Composing() || e.Doc.PlainText() != before {
					t.Error("native dismissal before restoring text and clearing mark")
				}
			}
			tt.Compose("pin", 3)
			if !e.Composing() {
				t.Fatal("no preedit")
			}
			switch mode {
			case "escape":
				// The native IME normally consumes Escape. Exercise the fallback when it reaches the editor.
				e.key(canvasinput.Event{Key: ui.KeyEscape}, nil, nil)
			case "shortcut":
				tt.Key(ui.Cmd, ui.KeyZ)
			case "system":
				tt.Compose("", 0)
			case "commit":
				tt.Type("拼")
				if !e.Command("undo", true) {
					t.Fatal("cannot undo committed text")
				}
			default:
				if !e.Command("undo", false) || !e.Composing() || calls != 0 {
					t.Fatal("menu query must enable undo without ending preedit")
				}
				if !e.Command("undo", true) {
					t.Fatal("undo not handled")
				}
			}
			tt.Frame()
			if e.Composing() || e.Doc.PlainText() != before || e.Anchor != anchor || e.Caret != caret || e.tableHint.ok {
				t.Fatalf("unexpected cancellation state: %q %d:%d composing=%v", e.Doc.PlainText(), e.Anchor, e.Caret, e.Composing())
			}
			want := 1
			if mode == "system" || mode == "commit" {
				want = 0
			}
			if calls != want {
				t.Fatalf("native dismissals = %d, want %d", calls, want)
			}
			if mode != "commit" && (e.CanUndo() != undo || e.CanRedo() != redo) {
				t.Fatal("preedit cancellation changed history")
			}
			switch mode {
			case "deletedRow":
				if !e.Command("undo", true) || len(e.Doc.Blocks[1].Children) != 3 || calls != 1 {
					t.Fatal("second undo should restore only the row")
				}
			case "redo":
				if !e.Command("redo", true) || e.Doc.PlainText() != "!text" || calls != 1 {
					t.Fatal("redo lost after cancellation")
				}
			case "empty":
				if e.Command("undo", false) {
					t.Fatal("empty history enabled after cancellation")
				}
			case "cell":
				tt.Type("X")
				if got := e.Doc.Blocks[1].Children[1].Children[0].Text(); got != "Xa" {
					t.Fatalf("cell: %q", got)
				}
			case "shortcut", "menu":
				tt.Compose("xin", 3)
				tt.Type("新")
				if got := e.Doc.PlainText(); got != "!新text" {
					t.Fatalf("fresh composition: %q", got)
				}
			}
		})
	}
}

// A press while an input method composes keeps the letters where they are, and
// ends the composition there too: it would put them in again at the new place.
func TestPressEndsPreedit(t *testing.T) {
	for _, button := range []string{"left", "right"} {
		t.Run(button, func(t *testing.T) {
			e, tt := newTester("one\n\ntwo")
			focus(e, tt)
			e.SetSelection(7, 7)
			tt.Frame()
			calls := 0
			old := dismissCanceledIME
			t.Cleanup(func() { dismissCanceledIME = old })
			dismissCanceledIME = func() {
				calls++
				if _, active := e.MarkedRange(); active || e.Doc.PlainText() != "one\ntwoce'shi" {
					t.Errorf("told before the text was left: %q", e.Doc.PlainText())
				}
			}
			tt.Compose("ce'shi", 6)
			b, _ := tt.Find("文档")
			r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: 0, End: 0})
			if !ok {
				t.Fatal("no paragraph")
			}
			at := ui.Point{X: b.X + r.X + 1, Y: b.Y + r.Y + r.H/2}
			press := func() {
				if button == "left" {
					tt.ClickAt(at)
				} else {
					e.handleContextMenuPress(at.X-b.X, at.Y-b.Y)
				}
				tt.Frame()
			}
			press()
			if calls != 1 || e.Doc.PlainText() != "one\ntwoce'shi" || e.Caret != 0 {
				t.Fatalf("told %d times, text %q, caret %d", calls, e.Doc.PlainText(), e.Caret)
			}
			press()
			if calls != 1 {
				t.Fatal("told again with nothing composed")
			}
		})
	}
}

// A command of the native menus, as Command-B is, keeps the letters an input
// method composes and ends the composition: it would put its word in after them.
func TestMenuCommandEndsPreedit(t *testing.T) {
	for _, name := range []string{"bold", "selectAll"} {
		e, tt := newTester("one")
		focus(e, tt)
		e.SetSelection(3, 3)
		tt.Frame()
		calls := 0
		t.Cleanup(StubIMEDismissal(func() { calls++ }))
		tt.Compose("jia", 3)
		if !e.Command(name, false) || !e.Composing() || calls != 0 {
			t.Fatalf("%s: asking about the command ended the composition", name)
		}
		e.Command(name, true)
		if e.Composing() || e.Doc.PlainText() != "onejia" || calls != 1 {
			t.Fatalf("%s: composing %v, text %q, told %d times", name, e.Composing(), e.Doc.PlainText(), calls)
		}
	}
}
