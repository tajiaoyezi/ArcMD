package editor

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func placeTestDoc(n int) *document.Document {
	doc := &document.Document{}
	for i := range n {
		b := document.NewBlock("paragraph", "Paragraph number "+string(rune('A'+i%26))+" of the page.")
		b.ID = "p" + string(rune('A'+i/26)) + string(rune('a'+i%26))
		doc.Blocks = append(doc.Blocks, b)
	}
	return doc
}

func TestChangeNoteStandsAfterTheTextOrBelowIt(t *testing.T) {
	doc := placeTestDoc(2)
	id := doc.Blocks[0].ID
	e, tt, _, th := newChangesTester(doc, false, 900, 300, nil)
	base := cloneRGBA(tt.Image())
	second := e.rows[1].y
	changeOptions(e, func(o *Options) { o.Changes = Changes{Notes: map[string]string{id: "加粗"}} })
	tt.Frame()
	bounds, _ := tt.Find("文档")
	r, note := e.rows[0], e.rowNotes[id].rect
	lines := r.layout.Lines()
	end := lines[0].Rect.X + lines[0].Rect.W
	if note.X < end+11 || note.X > end+13 {
		t.Fatalf("the note starts at %.1f, 12 after the text would be %.1f", note.X, end+12)
	}
	if e.rows[1].y != second {
		t.Fatalf("a note beside the text moved the next block from %.1f to %.1f", second, e.rows[1].y)
	}
	box := ui.Rect{X: bounds.X + r.x + note.X, Y: bounds.Y + r.y + note.Y, W: note.W, H: note.H}
	if n := countChangedPixels(base, tt.Image(), box, func(_, a color.RGBA) bool { return closeColor(a, th.Accent, 60) }); n == 0 {
		t.Fatal("the note's text is not drawn")
	}

	// It takes a line of its own when the text leaves no room for it.
	long := document.NewBlock("paragraph", strings.Repeat("字", 50))
	long.ID = "long"
	after := document.NewBlock("paragraph", "After.")
	e, tt, _, _ = newChangesTester(&document.Document{Blocks: []*document.Block{long, after}}, false, 900, 400, nil)
	lines = e.rows[0].layout.Lines()
	for lines[len(lines)-1].Rect.W < e.BodyWidth()-40 {
		e.Doc.Blocks[0].Runs[0].Text += "字"
		e.Engine.InvalidateIndex()
		e.invalidate()
		e.ready = false
		tt.Frame()
		lines = e.rows[0].layout.Lines()
	}
	second = e.rows[1].y
	changeOptions(e, func(o *Options) { o.Changes = Changes{Notes: map[string]string{"long": "标题 3 → 标题 2"}} })
	tt.Frame()
	if note := e.rowNotes["long"].rect; note.X != 0 || note.Y < lines[len(lines)-1].Rect.Y+20 {
		t.Fatalf("the note is at %+v", note)
	}
	if got := e.rows[1].y - second; got < 23 || got > 25 {
		t.Fatalf("the next block moved by %.1f, want 24", got)
	}
	changeOptions(e, func(o *Options) { o.Changes = Changes{} })
	tt.Frame()
	if e.rows[1].y != second || len(e.rowNotes) != 0 {
		t.Fatalf("without the note the next block is at %.1f, want %.1f", e.rows[1].y, second)
	}
}

func TestCodeKeepsTheNumbersOfItsVersion(t *testing.T) {
	code := document.NewBlock("code", "a\nb\nb2\nc")
	e, tt, _, _ := newChangesTester(&document.Document{Blocks: []*document.Block{code}}, false, 900, 300, nil)
	if got := e.codeLineLabel(code.ID, 2); got != "3" {
		t.Fatalf("line label = %q", got)
	}
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{CodeNumbers: map[string][]int{code.ID: {12, 13, 13, 0}}}
	})
	tt.Frame()
	var got []string
	for i := range 5 {
		got = append(got, e.codeLineLabel(code.ID, i))
	}
	if strings.Join(got, ",") != "12,13,13,," {
		t.Fatalf("labels = %q", got)
	}
}

func TestPlaceBarRunsAlongBlocksAndSlots(t *testing.T) {
	doc := placeTestDoc(4)
	place := Place{Blocks: []string{doc.Blocks[1].ID}, Slots: []string{"below"}}
	e, tt, pg, th := newChangesTester(doc, false, 900, 400, func(o *Options) {
		o.Slots = []Slot{{Key: "below", Before: doc.Blocks[2].ID, Height: 60, Tail: 20, Build: func() { ui.Box() }}}
	})
	pg.Changes.PendingBar = s.Hex("#D97706")
	base := cloneRGBA(tt.Image())
	changeOptions(e, func(o *Options) {
		o.Page = pg
		o.Changes = Changes{Bars: []PlaceBar{{Place: place, Bar: ChangeBarPending}}}
	})
	tt.Frame()
	bounds, _ := tt.Find("文档")
	slot, _ := e.SlotRect("below")
	x := bounds.X + e.padding - 15
	probe := func(y float32) int {
		return countChangedPixels(base, tt.Image(), ui.Rect{X: x, Y: bounds.Y + y, W: 3, H: 2}, func(_, a color.RGBA) bool {
			return closeColor(a, s.Hex("#D97706"), 20)
		})
	}
	first := e.rows[1]
	for name, y := range map[string]float32{"block": first.y + 10, "gap": slot.Y - 3, "slot": slot.Y + 38} {
		if probe(y) == 0 {
			t.Errorf("no bar beside the %s", name)
		}
	}
	for name, y := range map[string]float32{"block before": e.rows[0].y + 10, "room below the slot": slot.Y + 45, "block after": e.rows[2].y + 10} {
		if probe(y) != 0 {
			t.Errorf("a bar beside the %s", name)
		}
	}
	_ = th
	top, height, viewport, ok := e.PlaceView(place)
	if !ok || top > first.y || height < slot.Y+40-first.y-4 || height > slot.Y+40-first.y+8 || viewport != 400 {
		t.Fatalf("PlaceView = %.1f %.1f %.1f %v", top, height, viewport, ok)
	}
	if _, _, _, ok := e.PlaceView(Place{Blocks: []string{"nowhere"}}); ok {
		t.Fatal("a place that is not on the page has a view")
	}
}

func TestMarksDrawThemselvesInOneAfterAnother(t *testing.T) {
	doc := placeTestDoc(3)
	first, last := doc.Blocks[0].ID, doc.Blocks[2].ID
	var c *ui.Context
	e, tt, pg, th := newChangesTester(doc, false, 900, 300, func(*Options) { c = ui.Current() })
	tt.SetPreferences(ui.Preferences{})
	tt.Frame()
	base := cloneRGBA(tt.Image())
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Blocks: []ChangeBlock{{BlockID: first}, {BlockID: last}},
			Since:  c.Now().Add(16 * time.Millisecond),
			Delays: map[string]time.Duration{last: 180 * time.Millisecond},
		}
	})
	tt.Frame()
	bounds, _ := tt.Find("文档")
	full := blendOver(th.Background, pg.Changes.AddedBlock)
	// A fill grows from the left.
	shown := func(i int) (some, all bool) {
		r := e.rows[i]
		left := ui.Rect{X: bounds.X + r.rect.X - 4, Y: bounds.Y + r.y + 6, W: 3, H: 8}
		right := ui.Rect{X: bounds.X + r.rect.X + r.rect.W - 30, Y: left.Y, W: 10, H: 8}
		return countChangedPixels(base, tt.Image(), left, nil) > 0, countMatchingPixels(tt.Image(), right, full, 1) > 0
	}
	tt.Advance(120 * time.Millisecond)
	if some, all := shown(0); !some || all {
		t.Fatalf("the first mark is under way: some %v, all %v", some, all)
	}
	if some, _ := shown(2); some {
		t.Fatal("the last mark started too early")
	}
	tt.Advance(280 * time.Millisecond)
	if _, all := shown(0); !all {
		t.Fatal("the first mark is not complete")
	}
	tt.Advance(200 * time.Millisecond)
	if _, all := shown(2); !all {
		t.Fatal("the last mark is not complete")
	}
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	changeOptions(e, func(o *Options) { o.Changes.Since = c.Now() })
	tt.Frame()
	if _, all := shown(2); !all {
		t.Fatal("reduced motion still draws the marks in")
	}
}

func TestGlideToPlaceAndFlash(t *testing.T) {
	doc := placeTestDoc(60)
	place := Place{Blocks: []string{doc.Blocks[40].ID, doc.Blocks[41].ID}}
	e, tt, pg, _ := newChangesTester(doc, false, 900, 400, nil)
	tt.SetPreferences(ui.Preferences{})
	tt.Frame()
	e.GlideToPlace(place)
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	if y := e.Scroll.Y(); y <= 0 {
		t.Fatal("the page does not move")
	}
	tt.Advance(400 * time.Millisecond)
	top, height, viewport, ok := e.PlaceView(place)
	if !ok || abs32(top-.24*viewport) > 2 {
		t.Fatalf("the place stands at %.1f of %.1f", top, viewport)
	}
	base := cloneRGBA(tt.Image())
	e.FlashPlace(place)
	tt.Frame()
	bounds, _ := tt.Find("文档")
	probe := ui.Rect{X: bounds.X + e.padding + e.BodyWidth() - 20, Y: top + 8 + max(0, bounds.Y+e.Scroll.Y()), W: 10, H: height - 16}
	lit := func() int {
		return countChangedPixels(base, tt.Image(), probe, nil)
	}
	if lit() == 0 {
		t.Fatalf("the place is not lit (%v)", pg.FindMatch)
	}
	tt.Advance(1500 * time.Millisecond)
	if lit() != 0 {
		t.Fatal("the light stays on")
	}
	// A place taller than the page starts near the top.
	tall := Place{}
	for _, b := range doc.Blocks[5:30] {
		tall.Blocks = append(tall.Blocks, b.ID)
	}
	e.GlideToPlace(tall)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	if top, _, _, _ := e.PlaceView(tall); abs32(top-12) > 2 {
		t.Fatalf("a tall place stands at %.1f, want 12", top)
	}
}

func TestContentHeightMatchesTheMountedPage(t *testing.T) {
	pg, th := changesTestPageAndTheme(false)
	picture := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 600, 900)))
	plain := Options{Theme: th, Page: pg, CompactMargins: true, HideHeader: true, HideReadOnlyNotice: true, DisableFind: true,
		LoadImage: func(string) ImageResource {
			return ImageResource{Bitmap: picture, Width: 600, Height: 900, Local: true}
		}}
	set := func(change func(*Options)) Options { o := plain; change(&o); return o }
	code := "```bash\n" + strings.Repeat("echo "+strings.Repeat("很长的一行 ", 20)+"\n", 12) + "```\n"
	for _, c := range []struct {
		name, text string
		o          Options
	}{
		{"text", "第一段，足够长，会在窄的地方换行，所以高度随宽度变化。\n\n- 一\n- 二\n\n| 甲 | 乙 |\n| --- | --- |\n| 1 | 2 |\n", plain},
		{"code on one line", code, set(func(o *Options) { o.CodeNoWrap = true })},
		{"code of some height", code, set(func(o *Options) { o.CodeMaxHeight = 160 })},
		{"picture of some height", "![](a.png)\n", set(func(o *Options) { o.ImageMaxHeight = 200 })},
	} {
		doc := ImportMarkdown(c.text)
		for _, width := range []float32{240, 420, 700} {
			measured := FromDocument(doc.Clone())
			measured.SetReadOnly(true)
			want := measured.ContentHeight(c.o, width)
			e := FromDocument(doc.Clone())
			e.SetReadOnly(true)
			var heard float32
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Width(s.Px(width)), s.Height(s.Fill)).Children(func() {
					o := c.o
					o.Width = width
					o.OnHeight = func(h float32) { heard = h }
					View(e, o)
				})
			}, width, 900)
			tt.Frame()
			if got := e.scrollContentHeight(false); got != want || heard != want || want < 100 {
				t.Fatalf("%s at %.0f: measured %.1f, laid out %.1f, told %.1f", c.name, width, want, got, heard)
			}
			if i := len(e.rows) - 1; !e.rows[i].codeExpandable {
				continue
			}
			e.ToggleCodeExpand(doc.Blocks[0].ID)
			e.invalidate()
			tt.Frame()
			if heard < want+100 || heard != e.scrollContentHeight(false) {
				t.Fatalf("%s at %.0f: %.1f high, now unfolded, told %.1f", c.name, width, want, heard)
			}
		}
	}
}

func TestFitSlotTakesTheHeightOfItsContent(t *testing.T) {
	doc := placeTestDoc(3)
	tall := ui.NewSignal(false)
	e, tt, _, _ := newChangesTester(doc, false, 900, 500, func(o *Options) {
		o.Slots = []Slot{{Key: "fit", Before: doc.Blocks[1].ID, Height: 30, Fit: true, Build: func() {
			ui.Box().Style(s.Dynamic(func() s.Attr {
				if tall.Get() {
					return s.Height(140)
				}
				return s.Height(50)
			}))
		}}}
	})
	settle := func() {
		for range 4 {
			tt.Frame()
		}
	}
	settle()
	if rc, ok := e.SlotRect("fit"); !ok || rc.H != 50 {
		t.Fatalf("slot = %+v, want 50 high", rc)
	}
	y := e.rows[1].y
	tall.Set(true)
	settle()
	if rc, _ := e.SlotRect("fit"); rc.H != 140 {
		t.Fatalf("slot = %+v, want 140 high", rc)
	}
	if got := e.rows[1].y - y; got != 90 {
		t.Fatalf("the next block moved by %.1f, want 90", got)
	}
	// What is mounted does not grow with the page.
	for _, zoom := range []float32{1.5, .75, 1} {
		changeOptions(e, func(o *Options) { o.Zoom, o.Slots[0].Lead, o.Slots[0].Tail = zoom, 10, 20 })
		settle()
		if rc, _ := e.SlotRect("fit"); abs32(rc.H-140) > .01 {
			t.Fatalf("at %.0f%% the slot is %.1f high, want 140", zoom*100, rc.H)
		}
		if _, h, _, _ := e.PlaceView(Place{Slots: []string{"fit"}}); abs32(h-110) > .01 {
			t.Fatalf("at %.0f%% its place is %.1f high, want 110", zoom*100, h)
		}
	}
}

func TestPlaceholderOfAnEmptyPage(t *testing.T) {
	page := func(text, hint string, focus bool) *image.RGBA {
		e, tt, _, _ := newChangesTester(ImportMarkdown(text), false, 640, 200, func(o *Options) { o.Placeholder = hint })
		if focus {
			e.Focus()
		}
		tt.Frame()
		tt.Frame()
		return tt.Image()
	}
	same := func(a, b *image.RGBA) bool { return bytes.Equal(a.Pix, b.Pix) }
	for _, focus := range []bool{false, true} {
		if same(page("", "写下这一段", focus), page("", "写下别的话", focus)) {
			t.Errorf("focus %v: an empty page does not say what to write", focus)
		}
		if !same(page("有字了", "写下这一段", focus), page("有字了", "", focus)) {
			t.Errorf("focus %v: the hint stays beside a text", focus)
		}
	}
}

// A place taller than the view is shown in stops, which together show every
// change in it, also in a code block that scrolls by itself.
func TestStopsInATallPlace(t *testing.T) {
	code := func(word string) string {
		var b strings.Builder
		b.WriteString("# Setup\n\nFirst.\n\n```yaml\n")
		for i := range 160 {
			if i%16 == 8 {
				fmt.Fprintf(&b, "state: %s%d\n", word, i)
			} else {
				fmt.Fprintf(&b, "key%d: value\n", i)
			}
		}
		return b.String() + "```\n\nLast.\n"
	}
	quote := func(word string) string {
		var b strings.Builder
		b.WriteString("# Said\n\n")
		for i := range 80 {
			if i == 30 || i == 70 {
				fmt.Fprintf(&b, "> It is %s%d.\n>\n", word, i)
			} else {
				fmt.Fprintf(&b, "> Line %d.\n>\n", i)
			}
		}
		return b.String() + "> End.\n"
	}
	for _, c := range []struct {
		name, old, new string
		codeHeight     float32
		changes        int
		one            bool
	}{
		{"code", code("one"), code("other"), 0, 10, false},
		{"code that scrolls by itself", code("one"), code("other"), 300, 10, false},
		{"quote", quote("one"), quote("other"), 0, 2, false},
		{"a section that is new as a whole", "# Setup\n\nFirst.\n", strings.Replace(code("other"), "Last.", strings.Repeat("New.\n\n", 60), 1), 0, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			cmp := compareMarkdown(c.old, c.new)
			e, tt, _, _ := newChangesTester(cmp.Doc, false, 900, 600, func(o *Options) {
				o.Changes, o.CodeMaxHeight = cmp.Changes, c.codeHeight
			})
			tt.Frame()
			p := cmp.Places[0]
			stops := e.PlaceStops(p)
			if (stops == 1) != c.one {
				t.Fatalf("%d stops", stops)
			}
			seen := map[string]bool{}
			for p.Stop = range stops {
				e.GlideToPlace(p)
				tt.Frame()
				tt.Advance(time.Second)
				if e.PlaceHidden(Place{Blocks: p.Blocks}) != (c.codeHeight > 0 && p.Stop > 0) {
					t.Fatalf("PlaceHidden is wrong at stop %d", p.Stop)
				}
				for i := range e.rows {
					r := *e.indexedRow(i)
					text := r.leaf.Block.Text()
					_, _, view, _, inner, compact := e.codeVScrollFor(r)
					for at := range text {
						if !strings.HasPrefix(text[at:], "other") {
							continue
						}
						line := r.layout.LineOf(len([]rune(text[:at])))
						y := r.y + line.Y - e.Scroll.Y() - inner
						if y >= 0 && y+line.H <= e.viewport && (!compact || line.Y >= inner && line.Y+line.H <= inner+view) {
							seen[strings.Fields(text[at:])[0]] = true
						}
					}
				}
			}
			if c.changes > 0 && len(seen) != c.changes {
				t.Fatalf("%d stops show %v, and not all of the %d changes", stops, seen, c.changes)
			}
		})
	}
}
