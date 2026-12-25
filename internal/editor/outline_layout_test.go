package editor

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// A section moves with its heading in the outline, but not on a page that
// cannot change: there the heading stays where it is.
func TestOutlineOfAReadOnlyPageStays(t *testing.T) {
	e := New("# 标题\n\n## 甲\n\n一\n\n## 乙\n\n二\n\n## 丙\n\n三\n")
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{Width: c.Size().Get().Width, Theme: c.Theme(), Outline: true, SetOutline: func(bool) {}})
	}, 1300, 650)
	tt.Frame()
	row := func(title string) ui.Point {
		t.Helper()
		r, ok := tt.Find("跳到 " + title)
		if !ok {
			t.Fatalf("no row %q", title)
		}
		return r.Center()
	}
	drag := func() (lifted bool) {
		from, to := row("丙"), row("乙")
		tt.PressButton(from, 0, 1)
		tt.MoveTo(ui.Point{X: from.X, Y: from.Y - 12})
		tt.MoveTo(to)
		tt.Frame()
		lifted = e.outlineState.dragging != ""
		tt.ReleaseButton(to, 0)
		tt.Frame()
		return lifted
	}
	order := func() string {
		var out []string
		for _, item := range e.outline {
			out = append(out, item.text)
		}
		return strings.Join(out, " ")
	}
	e.SetReadOnly(true)
	tt.Frame()
	if drag() || order() != "标题 甲 乙 丙" {
		t.Fatalf("a heading of a page that cannot change was lifted: %s", order())
	}
	e.SetReadOnly(false)
	tt.Frame()
	if !drag() || order() != "标题 甲 丙 乙" {
		t.Fatalf("the section did not move: %s", order())
	}
	e.SetReadOnly(true)
	tt.Frame()
	if drag() || order() != "标题 甲 丙 乙" {
		t.Fatalf("a heading was lifted once the page was locked again: %s", order())
	}
}

func TestOutlineDensityMetricsAndMathCache(t *testing.T) {
	if err := loadMathFonts(); err != nil {
		t.Fatal(err)
	}
	const mathHeading = `公式 $a_{ij} = \dfrac{1}{2}$`
	md := "# Title\n\n## Alpha\n\n### Beta\n\n#### " + mathHeading + "\n\ntext\n"
	e := New(md)
	open := true
	density := ""
	tt := ui.NewTester(func() {
		c := ui.Current()

		w := c.Size().Get().Width
		View(e, Options{
			Width:          w,
			Theme:          c.Theme(),
			Outline:        open,
			SetOutline:     func(o bool) { open = o },
			OutlineDensity: density,
		})
	}, 1300, 650)
	tt.Frame()

	rowOf := func(title string) ui.Rect {
		t.Helper()
		r, ok := tt.Find("跳到 " + title)
		if !ok {
			t.Fatalf("outline row %q not found", title)
		}
		return r
	}
	textOf := func(title string) ui.Rect {
		t.Helper()
		r, ok := tt.Find(title)
		if !ok {
			t.Fatalf("outline text %q not found", title)
		}
		return r
	}

	// Standard: row 28, indent 12 per level.
	if r := rowOf("Alpha"); r.H != 28 {
		t.Fatalf("standard row height = %v; want 28", r.H)
	}
	if r := rowOf(mathHeading); r.H != 28 {
		t.Fatalf("standard math row height = %v; want 28", r.H)
	}
	stdStep := textOf("Beta").X - textOf("Alpha").X
	if math.Abs(float64(stdStep-12)) > 0.5 {
		t.Fatalf("standard indent step = %v; want 12", stdStep)
	}
	omStd := e.outlineMathRow(e.outline[3], 400)
	if omStd == nil {
		t.Fatal("missing standard math layout")
	}

	// Compact: row 24, indent 8 per level, math cache re-laid out for new size.
	density = "compact"
	changeOptions(e, func(o *Options) { o.OutlineDensity = density })
	tt.Frame()
	if r := rowOf("Alpha"); r.H != 24 {
		t.Fatalf("compact row height = %v; want 24", r.H)
	}
	if r := rowOf(mathHeading); r.H != 24 {
		t.Fatalf("compact math row height = %v; want 24", r.H)
	}
	compactStep := textOf("Beta").X - textOf("Alpha").X
	if math.Abs(float64(compactStep-8)) > 0.5 {
		t.Fatalf("compact indent step = %v; want 8", compactStep)
	}
	omCompact := e.outlineMathRow(e.outline[3], 400)
	if omCompact == nil || omCompact == omStd {
		t.Fatal("compact math layout reused stale standard cache entry")
	}

	// Comfortable: row 34, indent 14 per level.
	density = "comfortable"
	changeOptions(e, func(o *Options) { o.OutlineDensity = density })
	tt.Frame()
	if r := rowOf("Alpha"); r.H != 34 {
		t.Fatalf("comfortable row height = %v; want 34", r.H)
	}
	comfyStep := textOf("Beta").X - textOf("Alpha").X
	if math.Abs(float64(comfyStep-14)) > 0.5 {
		t.Fatalf("comfortable indent step = %v; want 14", comfyStep)
	}

	// Virtualized long outline scales its spacer scroll height with density.
	var longMD strings.Builder
	longMD.WriteString("# Long\n\n")
	for i := 1; i <= 200; i++ {
		fmt.Fprintf(&longMD, "## Item %d\n\nbody\n\n", i)
	}
	longEd := New(longMD.String())
	density = "compact"
	ttLong := ui.NewTester(func() {
		c := ui.Current()

		w := c.Size().Get().Width
		View(longEd, Options{
			Width:          w,
			Theme:          c.Theme(),
			Outline:        true,
			SetOutline:     func(bool) {},
			OutlineDensity: density,
		})
	}, 1300, 650)
	ttLong.Frame()
	compactMaxY := longEd.outlineState.list.MaxY()
	density = "comfortable"
	changeOptions(longEd, func(o *Options) { o.OutlineDensity = density })
	ttLong.Frame()
	comfyMaxY := longEd.outlineState.list.MaxY()
	if comfyMaxY <= compactMaxY+150*(34-24) {
		t.Fatalf("expected comfortable MaxY (%v) significantly larger than compact MaxY (%v)", comfyMaxY, compactMaxY)
	}
}

func TestOutlineRightPlacementAndFindBox(t *testing.T) {
	e := outlineDoc()
	open := true
	right := true
	tt := ui.NewTester(func() {
		c := ui.Current()

		w := c.Size().Get().Width
		View(e, Options{
			Width:        w,
			Theme:        c.Theme(),
			Outline:      open,
			SetOutline:   func(o bool) { open = o },
			OutlineRight: right,
		})
	}, 1200, 650)
	tt.Frame()

	docRect, ok := tt.Find("文档")
	if !ok || docRect.X != 0 || docRect.W != 1200-outlineWidth {
		t.Fatalf("right outline should keep surface on left: doc=%+v", docRect)
	}
	alphaRow, ok := tt.Find("跳到 Alpha")
	if !ok || alphaRow.X < 1200-outlineWidth {
		t.Fatalf("expected outline row on right side, got %+v", alphaRow)
	}
	closeAt, ok := tt.Find("收起目录")
	if !ok || closeAt.X != 1200-16-28 {
		t.Fatalf("unexpected right collapse button rect: %+v", closeAt)
	}

	// Find box shifts left of the open right outline instead of covering it.
	e.OpenFind(false)
	tt.Frame()
	findClose, ok := tt.Find("关闭查找 (Esc)")
	if !ok || findClose.X+findClose.W+8 > 1200-outlineWidth {
		t.Fatalf("find box overlapped right outline: close=%+v", findClose)
	}

	// Collapsing on the right keeps open and close buttons at identical coordinates.
	if err := tt.Click("收起目录"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(outlineSlide)
	tt.Frame()
	tt.Frame()
	openAt, ok := tt.Find("展开目录")
	if !ok || openAt != closeAt {
		t.Fatalf("right open and collapse buttons apart: open=%+v close=%+v", openAt, closeAt)
	}
	// With find box open while right outline is collapsed, find box still leaves room for ≡.
	// The close button sits one padding inset inside the find box's right edge.
	findClose, ok = tt.Find("关闭查找 (Esc)")
	if !ok || findClose.X+findClose.W+8 > openAt.X {
		t.Fatalf("find box covered collapsed right outline button: close=%+v open=%+v", findClose, openAt)
	}

	// Narrow floating mode on the right side.
	open = true
	tt.Resize(700, 650)
	tt.Frame()
	if e.outlineState.mode != outlineFloating || e.OutlineOpen() {
		t.Fatalf("expected narrow floating mode, got mode=%v open=%v", e.outlineState.mode, e.OutlineOpen())
	}
	if err := tt.Click("展开目录"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	tt.Frame()
	alphaRow, ok = tt.Find("跳到 Alpha")
	if !ok || alphaRow.X < 700-outlineWidth {
		t.Fatalf("expected floating outline on right edge, got %+v", alphaRow)
	}
}

func TestOutlineDragResizeAndDoubleClickReset(t *testing.T) {
	for _, right := range []bool{false, true} {
		name := "left"
		if right {
			name = "right"
		}
		t.Run(name, func(t *testing.T) {
			e := outlineDoc()
			width := float32(outlineWidth)
			var saved []float32
			tt := ui.NewTester(func() {
				c := ui.Current()

				w := c.Size().Get().Width
				View(e, Options{
					Width:        w,
					Theme:        c.Theme(),
					Outline:      true,
					SetOutline:   func(bool) {},
					OutlineWidth: width,
					SetOutlineWidth: func(w float32) {
						width = w
						saved = append(saved, w)
					},
					OutlineRight: right,
				})
			}, 1100, 650)
			tt.Frame()

			div, ok := tt.Find("调整目录宽度")
			if !ok {
				t.Fatal("missing outline resize splitter")
			}
			cx, cy := div.X+div.W/2, div.Y+div.H/2
			dragSign := float32(1)
			if right {
				dragSign = -1
			}

			// Drag narrower by 52 DIP -> 196 DIP.
			tt.MoveTo(ui.Point{X: cx, Y: cy})
			tt.Press(ui.Point{X: cx, Y: cy}, 0)
			tt.MoveTo(ui.Point{X: cx - 52*dragSign, Y: cy})
			tt.Frame()
			// Not persisted mid-drag, but live layout reflects new width.
			if len(saved) != 0 {
				t.Fatalf("expected no save mid-drag, got %v", saved)
			}
			docMid, _ := tt.Find("文档")
			if docMid.W != 1100-196 {
				t.Fatalf("live resize did not update page width: got %v, want %v", docMid.W, 1100-196)
			}
			tt.Release(ui.Point{X: cx - 52*dragSign, Y: cy})
			tt.Frame()
			if width != 196 || len(saved) != 1 {
				t.Fatalf("expected saved width 196 once on release, got width=%v saved=%v", width, saved)
			}

			// Dragging wildly wide caps at paneW - outlineMinPage (1100 - 600 = 500 -> capped at 400)
			// and on a 920 pane caps at 320 without collapsing into floating mode.
			tt.Resize(920, 650)
			tt.Frame()
			div, _ = tt.Find("调整目录宽度")
			cx, cy = div.X+div.W/2, div.Y+div.H/2
			tt.Press(ui.Point{X: cx, Y: cy}, 0)
			tt.MoveTo(ui.Point{X: cx + 300*dragSign, Y: cy})
			tt.Release(ui.Point{X: cx + 300*dragSign, Y: cy})
			tt.Frame()
			if width != 320 || e.outlineState.mode != outlineBeside {
				t.Fatalf("expected drag capped at 320 beside page, got width=%v mode=%v", width, e.outlineState.mode)
			}

			// Double-click resets back to default 248.
			div, _ = tt.Find("调整目录宽度")
			cx, cy = div.X+div.W/2, div.Y+div.H/2
			tt.ClickCount(ui.Point{X: cx, Y: cy}, 2)
			tt.Frame()
			if width != outlineWidth {
				t.Fatalf("double-click did not reset width to %v: got %v", outlineWidth, width)
			}
		})
	}
}
