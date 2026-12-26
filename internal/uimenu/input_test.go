package uimenu

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestInlineInput(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		key                         ui.Key
		mods                        ui.Modifiers
		commits, cancels, direction int
	}{
		{"submit", ui.KeyEnter, 0, 1, 0, 0},
		{"cancel", ui.KeyEscape, 0, 0, 1, 0},
		{"forward", ui.KeyTab, 0, 1, 0, 1},
		{"backward", ui.KeyTab, ui.Shift, 1, 0, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var draft string
			var commits, cancels, direction int
			tt := ui.NewTester(func() {
				ui.Column().Children(func() {
					InlineInput(&draft, func() { commits++ }, func() { cancels++ }, func(d int) { direction = d }).Label("Title")
					ui.Button("Other")
				})
			}, 350, 300)
			tt.Frame()
			if err := tt.Focus("Title"); err != nil {
				t.Fatal(err)
			}
			tt.Compose("zhong", 5)
			if draft != "" {
				t.Fatalf("preedit changed the draft to %q", draft)
			}
			tt.Type("中")
			tt.Key(tc.mods, tc.key)
			if err := tt.Focus("Other"); err != nil {
				t.Fatal(err)
			}
			if draft != "中" || commits != tc.commits || cancels != tc.cancels || direction != tc.direction {
				t.Fatalf("draft %q, commits %d, cancels %d, direction %d", draft, commits, cancels, direction)
			}
		})
	}
}

func TestInlineInputContextMenuFocus(t *testing.T) {
	var draft string
	var commits int
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Gap(10)).Children(func() {
			InlineInput(&draft, func() { commits++ }, func() { t.Error("unexpected cancellation") }, nil).Label("Title")
			ui.Button("Other")
		})
	}, 400, 340)
	tt.Frame()
	if err := tt.Focus("Title"); err != nil {
		t.Fatal(err)
	}
	tt.Type("one")
	if err := tt.RightClick("Title"); err != nil {
		t.Fatal(err)
	}
	if tt.Focused("Title") || commits != 0 {
		t.Fatalf("menu took focus, commits=%d", commits)
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused("Title") || commits != 0 {
		t.Fatalf("menu did not return focus, commits=%d", commits)
	}
	tt.Type("two")
	if err := tt.Focus("Other"); err != nil {
		t.Fatal(err)
	}
	if draft != "onetwo" || commits != 1 {
		t.Fatalf("after blur: draft %q, commits %d", draft, commits)
	}
}

func TestInlineInputUnfocusedRightClickReturnsFocusAndCommits(t *testing.T) {
	draft := "hello"
	var commits int
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Gap(10)).Children(func() {
			InlineInput(&draft, func() { commits++ }, func() { t.Error("unexpected cancellation") }, nil).Label("Title")
			ui.Button("Other")
		})
	}, 400, 340)
	tt.Frame()
	// Right-click while unfocused -> focuses Title first, opens menu, Escape returns focus to Title.
	if err := tt.RightClick("Title"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused("Title") || commits != 0 {
		t.Fatalf("expected Title focused after closing menu, focused=%v commits=%d", tt.Focused("Title"), commits)
	}
	if err := tt.Focus("Other"); err != nil {
		t.Fatal(err)
	}
	if commits != 1 {
		t.Fatalf("expected blur commit after moving focus away, commits=%d", commits)
	}
}

func TestCellInputSubmitVsBlur(t *testing.T) {
	t.Run("enter calls submit only", func(t *testing.T) {
		draft := "init"
		var submits, blurs, cancels int
		tt := ui.NewTester(func() {
			ui.Column().Children(func() {
				CellInput(&draft, func() { submits++ }, func() { blurs++ }, func() { cancels++ }, func(int) {}).Label("Cell")
				ui.Button("Other")
			})
		}, 350, 260)
		tt.Frame()
		if err := tt.Focus("Cell"); err != nil {
			t.Fatal(err)
		}
		tt.Type("!")
		tt.Key(0, ui.KeyEnter)
		if err := tt.Focus("Other"); err != nil {
			t.Fatal(err)
		}
		if submits != 1 || blurs != 0 || cancels != 0 {
			t.Fatalf("got submits=%d blurs=%d cancels=%d, want 1/0/0", submits, blurs, cancels)
		}
	})

	t.Run("outside focus calls blur only", func(t *testing.T) {
		draft := "init"
		var submits, blurs, cancels int
		tt := ui.NewTester(func() {
			ui.Column().Children(func() {
				CellInput(&draft, func() { submits++ }, func() { blurs++ }, func() { cancels++ }, func(int) {}).Label("Cell")
				ui.Button("Other")
			})
		}, 350, 260)
		tt.Frame()
		if err := tt.Focus("Cell"); err != nil {
			t.Fatal(err)
		}
		tt.Type("!")
		if err := tt.Focus("Other"); err != nil {
			t.Fatal(err)
		}
		if submits != 0 || blurs != 1 || cancels != 0 {
			t.Fatalf("got submits=%d blurs=%d cancels=%d, want 0/1/0", submits, blurs, cancels)
		}
	})
}

// A field that goes together with its page does not hear that it lost the
// focus. FinishEdit keeps what is typed before that, once, and only in the
// window it is asked for.
func TestFinishEdit(t *testing.T) {
	type window struct {
		*ui.Tester
		c       *ui.Context
		shown   *ui.Signal[bool]
		draft   string
		commits int
	}
	open := func() *window {
		w := &window{shown: ui.NewSignal(true)}
		w.Tester = ui.NewTester(func() {
			w.c = ui.Current()
			ui.Column().Children(func() {
				ui.Show(w.shown.Get, func() {
					InlineInput(&w.draft, func() { w.commits++ }, func() {}, nil).Label("Title")
				})
				ui.Button("Other")
			})
		}, 350, 300)
		w.Frame()
		if err := w.Focus("Title"); err != nil {
			t.Fatal(err)
		}
		w.Type("typed")
		return w
	}
	a, b := open(), open()
	FinishEdit(a.c)
	FinishEdit(a.c)
	if a.commits != 1 || b.commits != 0 {
		t.Fatalf("commits %d and %d", a.commits, b.commits)
	}
	if err := a.Focus("Other"); err != nil {
		t.Fatal(err)
	}
	if a.commits != 1 {
		t.Fatalf("%d commits after the focus left", a.commits)
	}
	b.shown.Set(false)
	b.Frame()
	FinishEdit(b.c)
	if b.commits != 0 {
		t.Fatal("a field that is gone is finished")
	}
}
