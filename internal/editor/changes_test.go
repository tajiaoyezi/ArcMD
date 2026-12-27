package editor

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func changesTestPageAndTheme(dark bool) (Page, *ui.Theme) {
	if dark {
		th := ui.DarkTheme()
		th.Background = s.Hex("#1F2023")
		th.Surface = s.Hex("#2A2B2F")
		th.Text = s.Hex("#E3E4E7")
		th.TextMuted = s.Hex("#A2A5AB")
		th.Border = s.Hex("#393B40")
		th.Accent = s.Hex("#4C88FF")
		th.Selection = s.Hex("#4C88FF4D")
		pg := Page{
			Marker:      s.Hex("#4C88FF"),
			Caption:     s.Hex("#A2A5AB"),
			CodeFill:    s.Hex("#16171B"),
			CodeBorder:  s.Hex("#2C2F37"),
			CodeText:    s.Hex("#E5E7EB"),
			TableLine:   s.Hex("#393B40"),
			TableHeader: s.Hex("#28292D"),
			FindMatch:   s.Hex("#FFE92859"),
			FindCurrent: s.Hex("#C9761E"),
			Changes: ChangeStyle{
				AddedSpan:    s.RGBA(74, 222, 128, 0.24),
				AddedBlock:   s.RGBA(74, 222, 128, 0.12),
				AddedBar:     s.Hex("#4ADE80"),
				RemovedSpan:  s.RGBA(248, 113, 113, 0.20),
				RemovedBlock: s.RGBA(248, 113, 113, 0.11),
				RemovedBar:   s.Hex("#FB923C"),
				RemovedText:  s.Hex("#C9A3A1"),
			},
		}
		return pg, th
	}
	th := ui.LightTheme()
	th.Background = s.Hex("#FFFFFF")
	th.Surface = s.Hex("#F5F6F7")
	th.Text = s.Hex("#1F2329")
	th.TextMuted = s.Hex("#646A73")
	th.Border = s.Hex("#DEE0E3")
	th.Accent = s.Hex("#336DF4")
	th.Selection = s.Hex("#1456F02E")
	pg := Page{
		Marker:      s.Hex("#1456F0"),
		Caption:     s.Hex("#646A73"),
		CodeFill:    s.Hex("#F8F9FB"),
		CodeBorder:  s.Hex("#E2E5EC"),
		CodeText:    s.Hex("#24292F"),
		TableLine:   s.Hex("#DEE0E3"),
		TableHeader: s.Hex("#F2F3F5"),
		FindMatch:   s.Hex("#FFF67ACC"),
		FindCurrent: s.Hex("#FFA53D"),
		Changes: ChangeStyle{
			AddedSpan:    s.RGBA(22, 163, 74, 0.18),
			AddedBlock:   s.RGBA(22, 163, 74, 0.10),
			AddedBar:     s.Hex("#15803D"),
			RemovedSpan:  s.RGBA(220, 38, 38, 0.12),
			RemovedBlock: s.RGBA(220, 38, 38, 0.075),
			RemovedBar:   s.Hex("#C2410C"),
			RemovedText:  s.Hex("#8A5A55"),
		},
	}
	return pg, th
}

func newChangesTester(doc *document.Document, dark bool, w, h float32, optsFn func(*Options)) (*Editor, *ui.Tester, Page, *ui.Theme) {
	pg, th := changesTestPageAndTheme(dark)
	e := FromDocument(doc)
	tt := ui.NewTester(func() {
		c := ui.Current()
		cw := c.Size().Get().Width
		opt := Options{Width: cw, Theme: th, Page: pg}
		if optsFn != nil {
			optsFn(&opt)
		}
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(th.Background)).Children(func() {
			View(e, opt)
		})
	}, w, h)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	return e, tt, pg, th
}

func utf16SubstrRange(t *testing.T, text, sub string) (int, int) {
	t.Helper()
	i := strings.Index(text, sub)
	if i < 0 {
		t.Fatalf("text %q does not contain %q", text, sub)
	}
	start := document.Len(text[:i])
	return start, start + document.Len(sub)
}

func countChangedPixels(before, after *image.RGBA, rc ui.Rect, filter func(b, a color.RGBA) bool) int {
	x0 := max(after.Bounds().Min.X, int(rc.X))
	x1 := min(after.Bounds().Max.X, int(rc.X+rc.W))
	y0 := max(after.Bounds().Min.Y, int(rc.Y))
	y1 := min(after.Bounds().Max.Y, int(rc.Y+rc.H))
	n := 0
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			bPix := before.RGBAAt(x, y)
			aPix := after.RGBAAt(x, y)
			if bPix != aPix && (filter == nil || filter(bPix, aPix)) {
				n++
			}
		}
	}
	return n
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func TestChangeSpansAllContainersAndKinds(t *testing.T) {
	h2 := document.NewBlock("heading", "Heading old new fmt")
	h2.Level = 2
	doc := &document.Document{
		Blocks: []*document.Block{
			h2,
			document.NewBlock("paragraph", "Paragraph old new fmt"),
			document.NewBlock("bullet", "Bullet old new fmt"),
			document.NewBlock("numbered", "Numbered old new fmt"),
			document.NewBlock("task", "Task old new fmt"),
			document.NewBlock("toggle", "Toggle old new fmt"),
			{Kind: "blockquote", ID: "bq1", Children: []*document.Block{
				document.NewBlock("paragraph", "Quote old new fmt"),
			}},
			{Kind: "callout", ID: "co1", Color: "", Runs: []document.Run{{Text: "Callout old new fmt"}}},
			{Kind: "columns", ID: "cols1", Children: []*document.Block{
				{Kind: "column", ID: "col1", Children: []*document.Block{
					document.NewBlock("paragraph", "LeftCol old new fmt"),
				}},
				{Kind: "column", ID: "col2", Children: []*document.Block{
					document.NewBlock("paragraph", "RightCol old new fmt"),
				}},
			}},
			{Kind: "table", ID: "tbl1", Children: []*document.Block{
				{Kind: "table_row", ID: "tr0", Children: []*document.Block{
					document.NewBlock("cell", "ColA"),
					document.NewBlock("cell", "ColB"),
				}},
				{Kind: "table_row", ID: "tr1", Children: []*document.Block{
					document.NewBlock("cell", "Cell old new fmt"),
					document.NewBlock("cell", "Plain"),
				}},
			}},
			{Kind: "code", ID: "code1", Language: "go", Runs: []document.Run{{Text: "val := old + new + fmt"}}},
		},
	}

	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			e, tt, pg, th := newChangesTester(doc.Clone(), dark, 920, 1200, nil)
			baseImg := cloneRGBA(tt.Image())

			// Collect every leaf containing "old new fmt" across all containers.
			var targetRows []int
			var spans []ChangeSpan
			for i, r := range e.rows {
				txt := r.leaf.Block.Text()
				if !strings.Contains(txt, "old") || !strings.Contains(txt, "new") || !strings.Contains(txt, "fmt") {
					continue
				}
				targetRows = append(targetRows, i)
				id := r.leaf.Block.ID
				s0, s1 := utf16SubstrRange(t, txt, "old")
				spans = append(spans, ChangeSpan{BlockID: id, Start: s0, End: s1, Kind: ChangeRemoved})
				a0, a1 := utf16SubstrRange(t, txt, "new")
				spans = append(spans, ChangeSpan{BlockID: id, Start: a0, End: a1, Kind: ChangeAdded})
				f0, f1 := utf16SubstrRange(t, txt, "fmt")
				spans = append(spans, ChangeSpan{BlockID: id, Start: f0, End: f1, Kind: ChangeFormat})
			}
			if len(targetRows) != 12 {
				t.Fatalf("expected 12 target container leaves, got %d", len(targetRows))
			}

			changeOptions(e, func(o *Options) {
				o.Changes = Changes{Spans: spans}
			})
			tt.Frame()
			markedImg := tt.Image()

			for _, ri := range targetRows {
				r := e.rows[ri]
				label := r.leaf.Block.Kind + ":" + r.leaf.Block.Text()

				// Added span ("new") should shift pixels toward green.
				addRc := rowSubstrRect(t, e, tt, ri, "new")
				addPx := countChangedPixels(baseImg, markedImg, addRc, func(b, a color.RGBA) bool {
					return int(a.G)-int(b.G) > int(a.R)-int(b.R)
				})
				if addPx == 0 {
					t.Errorf("%s: no green added pixels found in %+v", label, addRc)
				}

				// Removed span ("old") should shift pixels toward red/warm and draw a strikethrough band.
				remRc := rowSubstrRect(t, e, tt, ri, "old")
				remPx := countChangedPixels(baseImg, markedImg, remRc, func(b, a color.RGBA) bool {
					return int(a.R)-int(b.R) >= int(a.G)-int(b.G)
				})
				if remPx == 0 {
					t.Errorf("%s: no red removed pixels found in %+v", label, remRc)
				}
				// Verify strikethrough line hits along the middle band of the removed span.
				strikeBand := ui.Rect{X: remRc.X + 1, Y: remRc.Y + remRc.H*0.44, W: max(2, remRc.W-2), H: max(3, remRc.H*0.22)}
				strikePx := countChangedPixels(baseImg, markedImg, strikeBand, func(b, a color.RGBA) bool {
					// Strikethrough draws RemovedText over the fill.
					return closeColor(a, blendOver(s.RGB(b.R, b.G, b.B), pg.Changes.RemovedText), 45) || closeColor(a, pg.Changes.RemovedText, 45)
				})
				if strikePx == 0 {
					t.Errorf("%s: expected strikethrough pixels inside %+v", label, strikeBand)
				}

				// Format span ("fmt") should draw blue dots near the bottom edge without changing the upper background.
				fmtRc := rowSubstrRect(t, e, tt, ri, "fmt")
				dotBand := ui.Rect{X: fmtRc.X, Y: fmtRc.Y + fmtRc.H - 4, W: fmtRc.W, H: 5}
				dotPx := countChangedPixels(baseImg, markedImg, dotBand, func(b, a color.RGBA) bool {
					return int(a.B) > int(a.R)+15 && (closeColor(a, th.Accent, 95) || a.B > b.B+15)
				})
				if dotPx == 0 {
					t.Errorf("%s: expected blue format dots in %+v", label, dotBand)
				}
				upperBand := ui.Rect{X: fmtRc.X + 2, Y: fmtRc.Y + 2, W: max(1, fmtRc.W-4), H: max(1, fmtRc.H*0.35)}
				if upperChanged := countChangedPixels(baseImg, markedImg, upperBand, nil); upperChanged != 0 {
					t.Errorf("%s: format span unexpectedly painted %d pixels in upper band %+v", label, upperChanged, upperBand)
				}
			}

			// Clearing Changes must restore exact original pixels.
			changeOptions(e, func(o *Options) { o.Changes = Changes{} })
			tt.Frame()
			if !bytes.Equal(baseImg.Pix, tt.Image().Pix) {
				t.Fatal("clearing Changes did not restore exact original pixels")
			}
		})
	}
}

func TestChangeSpansCJKEmojiWrappedAndOutOfBounds(t *testing.T) {
	line := "前缀😀👨‍👩‍👧‍👦中文" + strings.Repeat("自动换行验证", 18) + "结尾"
	doc := New(line).Doc
	blockID := doc.Blocks[0].ID

	e, tt, _, _ := newChangesTester(doc, false, 520, 320, nil)
	baseImg := cloneRGBA(tt.Image())

	if len(e.rows) == 0 || len(e.rows[0].layout.Lines()) < 2 {
		t.Fatalf("expected paragraph to wrap across >= 2 lines, got %d", len(e.rows[0].layout.Lines()))
	}

	// Mark a span starting at the emoji (UTF-16 surrogate pair) and crossing the wrap boundary.
	start, end := utf16SubstrRange(t, line, "😀👨‍👩‍👧‍👦中文"+strings.Repeat("自动换行验证", 14))
	sp := ChangeSpan{BlockID: blockID, Start: start, End: end, Kind: ChangeAdded}
	rects := changeSpanRects(e.rows[0], sp)
	if len(rects) < 2 {
		t.Fatalf("expected wrapped span to produce >= 2 line rects, got %d", len(rects))
	}

	// Combine valid wrapped span with out-of-bounds, inverted, negative, and missing-block spans.
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Spans: []ChangeSpan{
				sp,
				{BlockID: "does-not-exist", Start: 0, End: 10, Kind: ChangeAdded},
				{BlockID: "", Start: 0, End: 10, Kind: ChangeRemoved},
				{BlockID: blockID, Start: -10, End: -2, Kind: ChangeRemoved},
				{BlockID: blockID, Start: 99999, End: 100010, Kind: ChangeFormat},
				{BlockID: blockID, Start: 20, End: 10, Kind: ChangeRemoved},
				{BlockID: blockID, Start: document.Len(line) - 2, End: document.Len(line) + 50, Kind: ChangeRemoved},
			},
		}
	})
	tt.Frame()
	after := tt.Image()

	bounds, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing writing surface")
	}
	r := e.rows[0]
	for idx, rc := range rects {
		screen := ui.Rect{X: bounds.X + r.x + rc.X, Y: bounds.Y + r.y + rc.Y, W: rc.W, H: rc.H}
		px := countChangedPixels(baseImg, after, screen, func(b, a color.RGBA) bool {
			return int(a.G)-int(b.G) > int(a.R)-int(b.R)
		})
		if px == 0 {
			t.Errorf("wrapped line %d had no added highlight pixels in %+v", idx, screen)
		}
	}
	// Clamped trailing removed span ("结尾") must also render.
	endRc := rowSubstrRect(t, e, tt, 0, "结尾")
	if px := countChangedPixels(baseImg, after, endRc, nil); px == 0 {
		t.Fatalf("clamped end-of-block removed span did not render in %+v", endRc)
	}
}

func TestChangeSpansCoexistWithSelectionFindAndComments(t *testing.T) {
	doc := New("Alpha   removed   added   formatted   omega").Doc
	id := doc.Blocks[0].ID
	txt := doc.Blocks[0].Text()
	r0, r1 := utf16SubstrRange(t, txt, "   removed   ")
	a0, a1 := utf16SubstrRange(t, txt, "   added   ")
	f0, f1 := utf16SubstrRange(t, txt, "   formatted   ")

	e, tt, pg, th := newChangesTester(doc, false, 900, 260, func(o *Options) {
		o.Changes = Changes{
			Spans: []ChangeSpan{
				{BlockID: id, Start: r0, End: r1, Kind: ChangeRemoved},
				{BlockID: id, Start: a0, End: a1, Kind: ChangeAdded},
				{BlockID: id, Start: f0, End: f1, Kind: ChangeFormat},
			},
		}
		o.Comments = []CommentSpan{
			{ThreadID: "t1", BlockID: id, Start: r0, End: a1},
		}
	})
	focus(e, tt)
	e.FindText("added")
	e.SetSelection(0, e.Len())
	tt.Frame()
	img := tt.Image()

	// Removed span still displays its strikethrough above selection and comment fills.
	remRc := rowSubstrRect(t, e, tt, 0, "removed")
	strikeBand := ui.Rect{X: remRc.X + 1, Y: remRc.Y + remRc.H*0.44, W: remRc.W - 2, H: max(3, remRc.H*0.22)}
	strikeHits := 0
	for y := int(strikeBand.Y); y < int(strikeBand.Y+strikeBand.H); y++ {
		for x := int(strikeBand.X); x < int(strikeBand.X+strikeBand.W); x++ {
			px := img.RGBAAt(x, y)
			if closeColor(px, pg.Changes.RemovedText, 55) {
				strikeHits++
			}
		}
	}
	if strikeHits == 0 {
		t.Fatalf("removed strikethrough was occluded under selection and comment in %+v", strikeBand)
	}

	// Format dotted underline still shows below selection.
	fmtRc := rowSubstrRect(t, e, tt, 0, "formatted")
	dotBand := ui.Rect{X: fmtRc.X, Y: fmtRc.Y + fmtRc.H - 4, W: fmtRc.W, H: 5}
	dotHits := 0
	for y := int(dotBand.Y); y < int(dotBand.Y+dotBand.H); y++ {
		for x := int(dotBand.X); x < int(dotBand.X+dotBand.W); x++ {
			px := img.RGBAAt(x, y)
			if int(px.B) > int(px.R)+20 && closeColor(px, th.Accent, 95) {
				dotHits++
			}
		}
	}
	if dotHits == 0 {
		t.Fatalf("format dotted underline was occluded under selection in %+v", dotBand)
	}
}

func TestChangeSpanProgressParameter(t *testing.T) {
	doc := New("Hello   world   testing").Doc
	id := doc.Blocks[0].ID
	a0, a1 := utf16SubstrRange(t, doc.Blocks[0].Text(), "   world   ")

	e, tt, _, _ := newChangesTester(doc, false, 800, 220, nil)
	plainImg := cloneRGBA(tt.Image())

	// Progress = 0 with HasProgress = true paints nothing.
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Spans:       []ChangeSpan{{BlockID: id, Start: a0, End: a1, Kind: ChangeAdded}},
			Progress:    0,
			HasProgress: true,
		}
	})
	tt.Frame()
	if !bytes.Equal(plainImg.Pix, tt.Image().Pix) {
		t.Fatal("progress=0 painted unexpected change pixels")
	}

	// Progress = 0.5 paints only the left half of the span.
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Spans:       []ChangeSpan{{BlockID: id, Start: a0, End: a1, Kind: ChangeAdded}},
			Progress:    0.5,
			HasProgress: true,
		}
	})
	tt.Frame()
	halfImg := cloneRGBA(tt.Image())
	rc := rowSubstrRect(t, e, tt, 0, "   world   ")
	leftHalf := ui.Rect{X: rc.X + 2, Y: rc.Y + 2, W: rc.W*0.4 - 2, H: rc.H - 4}
	rightHalf := ui.Rect{X: rc.X + rc.W*0.65, Y: rc.Y + 2, W: rc.W*0.35 - 2, H: rc.H - 4}
	if countChangedPixels(plainImg, halfImg, leftHalf, nil) == 0 {
		t.Fatal("progress=0.5 did not paint left half of span")
	}
	if countChangedPixels(plainImg, halfImg, rightHalf, nil) != 0 {
		t.Fatal("progress=0.5 painted past midpoint into right half of span")
	}

	// Default (Progress=0, HasProgress=false) equals explicit Progress=1.
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Spans: []ChangeSpan{{BlockID: id, Start: a0, End: a1, Kind: ChangeAdded}},
		}
	})
	tt.Frame()
	defaultImg := cloneRGBA(tt.Image())

	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Spans:       []ChangeSpan{{BlockID: id, Start: a0, End: a1, Kind: ChangeAdded}},
			Progress:    1,
			HasProgress: true,
		}
	})
	tt.Frame()
	if !bytes.Equal(defaultImg.Pix, tt.Image().Pix) {
		t.Fatal("default progress did not match explicit progress=1")
	}
	if countChangedPixels(plainImg, defaultImg, rightHalf, nil) == 0 {
		t.Fatal("full progress did not paint right half of span")
	}
}

func TestChangeBlocksWholeAndContinuousDocumentBar(t *testing.T) {
	doc := &document.Document{
		Blocks: []*document.Block{
			document.NewBlock("paragraph", "Added whole paragraph"),
			document.NewBlock("bullet", "Removed whole bullet"),
			document.NewBlock("paragraph", "Inline bar only paragraph"),
			{Kind: "callout", ID: "co-add", Color: "", Runs: []document.Run{{Text: "Added callout block"}}},
			{Kind: "blockquote", ID: "bq-rem", Children: []*document.Block{
				document.NewBlock("paragraph", "Removed blockquote child"),
			}},
		},
	}

	e, tt, pg, th := newChangesTester(doc, false, 900, 560, nil)
	baseImg := cloneRGBA(tt.Image())

	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Blocks: []ChangeBlock{
				{BlockID: doc.Blocks[0].ID, Kind: ChangeAdded, LeftBar: ChangeBarAccent},
				{BlockID: doc.Blocks[1].ID, Kind: ChangeRemoved, LeftBar: ChangeBarMuted},
				{BlockID: doc.Blocks[2].ID, LeftBar: ChangeBarAccent, BarOnly: true},
				{BlockID: "co-add", Kind: ChangeAdded},
				{BlockID: "bq-rem", Kind: ChangeRemoved, LeftBar: ChangeBarRemoved},
			},
		}
	})
	tt.Frame()
	markedImg := tt.Image()

	bounds, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing writing surface")
	}

	// Whole added paragraph has green fill and active blue left bar.
	r0 := e.rows[0]
	wantAddBg := blendOver(th.Background, pg.Changes.AddedBlock)
	bgProbe := ui.Rect{X: bounds.X + r0.rect.X + r0.rect.W - 30, Y: bounds.Y + r0.y + 4, W: 20, H: 14}
	if n := countMatchingPixels(markedImg, bgProbe, wantAddBg, 5); n == 0 {
		t.Fatalf("whole added paragraph missing green fill %+v in %+v", wantAddBg, bgProbe)
	}
	barProbe := ui.Rect{X: bounds.X + r0.rect.X - 16, Y: bounds.Y + r0.y + 2, W: 5, H: 16}
	if n := countChangedPixels(baseImg, markedImg, barProbe, func(_, a color.RGBA) bool {
		return closeColor(a, th.Accent, 20)
	}); n == 0 {
		t.Fatalf("whole added paragraph missing active blue left bar in %+v", barProbe)
	}

	// Whole removed bullet has red fill and strikethrough.
	r1 := e.rows[1]
	wantRemBg := blendOver(th.Background, pg.Changes.RemovedBlock)
	remBgProbe := ui.Rect{X: bounds.X + r1.rect.X + r1.rect.W - 30, Y: bounds.Y + r1.y + 4, W: 20, H: 14}
	if n := countMatchingPixels(markedImg, remBgProbe, wantRemBg, 5); n == 0 {
		t.Fatalf("whole removed bullet missing red fill %+v in %+v", wantRemBg, remBgProbe)
	}
	remTextRc := rowSubstrRect(t, e, tt, 1, "Removed whole bullet")
	strikeBand := ui.Rect{X: remTextRc.X + 2, Y: remTextRc.Y + remTextRc.H*0.44, W: remTextRc.W - 4, H: max(3, remTextRc.H*0.22)}
	if n := countChangedPixels(baseImg, markedImg, strikeBand, func(_, a color.RGBA) bool {
		return closeColor(a, pg.Changes.RemovedText, 55)
	}); n == 0 {
		t.Fatalf("whole removed bullet missing strikethrough in %+v", strikeBand)
	}

	// BarOnly paragraph has left bar and NO block background fill.
	r2 := e.rows[2]
	barOnlyBg := ui.Rect{X: bounds.X + r2.rect.X + r2.rect.W - 30, Y: bounds.Y + r2.y + 4, W: 20, H: 14}
	if n := countChangedPixels(baseImg, markedImg, barOnlyBg, nil); n != 0 {
		t.Fatalf("BarOnly block unexpectedly painted %d fill pixels in %+v", n, barOnlyBg)
	}
	barOnlyLeft := ui.Rect{X: bounds.X + r2.rect.X - 16, Y: bounds.Y + r2.y + 2, W: 5, H: 16}
	if n := countChangedPixels(baseImg, markedImg, barOnlyLeft, func(_, a color.RGBA) bool {
		return closeColor(a, th.Accent, 20)
	}); n == 0 {
		t.Fatalf("BarOnly block missing left bar in %+v", barOnlyLeft)
	}

	// Removed blockquote container strikes through its child paragraph.
	bqChildRc := rowSubstrRect(t, e, tt, 4, "Removed blockquote child")
	bqStrike := ui.Rect{X: bqChildRc.X + 2, Y: bqChildRc.Y + bqChildRc.H*0.44, W: bqChildRc.W - 4, H: max(3, bqChildRc.H*0.22)}
	if n := countChangedPixels(baseImg, markedImg, bqStrike, func(_, a color.RGBA) bool {
		return closeColor(a, pg.Changes.RemovedText, 55)
	}); n == 0 {
		t.Fatalf("removed blockquote child missing strikethrough in %+v", bqStrike)
	}

	// Whole-document continuous bar (new document) spans across inter-block gaps.
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Blocks: []ChangeBlock{
				{BlockID: "", Kind: ChangeAdded},
			},
		}
	})
	tt.Frame()
	newDocImg := tt.Image()
	gapY := (r0.rect.Y + r0.rect.H + r1.rect.Y) / 2
	gapBar := ui.Rect{X: bounds.X + e.padding - 16, Y: bounds.Y + gapY - 3, W: 5, H: 6}
	wantNewBar := blendOver(th.Background, pg.Changes.AddedBar.Alpha(0.70))
	if n := countMatchingPixels(newDocImg, gapBar, wantNewBar, 12); n == 0 {
		t.Fatalf("whole-document added bar did not span gap continuously at %+v (want %+v)", gapBar, wantNewBar)
	}

	// Whole-document removed bar spans continuously in RemovedBar color and mutes text.
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Blocks: []ChangeBlock{
				{BlockID: "", Kind: ChangeRemoved},
			},
		}
	})
	tt.Frame()
	delDocImg := tt.Image()
	wantDelBar := blendOver(th.Background, pg.Changes.RemovedBar.Alpha(0.70))
	if n := countMatchingPixels(delDocImg, gapBar, wantDelBar, 12); n == 0 {
		t.Fatalf("whole-document removed bar did not span gap continuously at %+v (want %+v)", gapBar, wantDelBar)
	}
	// Whole-document deletion should not fill paragraph background red.
	if n := countChangedPixels(baseImg, delDocImg, bgProbe, nil); n != 0 {
		t.Fatalf("whole-document deletion unexpectedly painted block fill (%d pixels)", n)
	}
}

// Text is struck through with the block it stands in, however deep that is.
func TestChangeMarksReachTextInColumns(t *testing.T) {
	doc := ImportMarkdown(`<div class="arcmd-columns">
<div class="arcmd-column">

A paragraph that stays.

> [!TIP]
> The first paragraph of a callout.
>
> > A quote in the callout.
> >
> > Its second paragraph.
>
> - An item in it.

</div>
<div class="arcmd-column">

> A quote that stays.
>
> With its second paragraph.

| Task | Status |
| --- | --- |
| Tests | Done |
| Release | Open |

</div>
</div>
`)
	left, right := doc.Blocks[0].Children[0], doc.Blocks[0].Children[1]
	e, tt, _, _ := newChangesTester(doc, false, 900, 560, nil)
	changeOptions(e, func(o *Options) {
		o.Changes = Changes{Blocks: []ChangeBlock{
			{BlockID: left.Children[1].ID, Kind: ChangeRemoved},
			{BlockID: right.Children[1].ID, Target: ChangeTableRow, Row: 1, Kind: ChangeRemoved},
		}}
	})
	tt.Frame()
	var got []string
	for _, r := range e.rows {
		if e.isWholeRowRemoved(r) {
			got = append(got, r.leaf.Block.Text())
		}
	}
	want := []string{"The first paragraph of a callout.", "A quote in the callout.", "Its second paragraph.", "An item in it.", "Tests", "Done"}
	if !slices.Equal(got, want) {
		t.Fatalf("struck through %q, want %q", got, want)
	}
}

func TestChangeTableRowsAndCells(t *testing.T) {
	doc := &document.Document{
		Blocks: []*document.Block{
			{Kind: "table", ID: "tbl", Children: []*document.Block{
				{Kind: "table_row", ID: "r0", Children: []*document.Block{
					document.NewBlock("cell", "Task"),
					document.NewBlock("cell", "Status"),
				}},
				{Kind: "table_row", ID: "r1", Children: []*document.Block{
					document.NewBlock("cell", "OldRow"),
					document.NewBlock("cell", "Idle"),
				}},
				{Kind: "table_row", ID: "r2", Children: []*document.Block{
					document.NewBlock("cell", "NewRow"),
					document.NewBlock("cell", "Ready"),
				}},
				{Kind: "table_row", ID: "r3", Children: []*document.Block{
					document.NewBlock("cell", "Mixed"),
					document.NewBlock("cell", "CellOnly"),
				}},
			}},
		},
	}
	cellOnlyID := doc.Blocks[0].Children[3].Children[1].ID

	e, tt, pg, th := newChangesTester(doc, false, 840, 360, nil)
	baseImg := cloneRGBA(tt.Image())

	changeOptions(e, func(o *Options) {
		o.Changes = Changes{
			Blocks: []ChangeBlock{
				{BlockID: "tbl", Target: ChangeTableRow, Row: 1, Kind: ChangeRemoved, LeftBar: ChangeBarAccent},
				{BlockID: "tbl", Target: ChangeTableRow, Row: 2, Kind: ChangeAdded, LeftBar: ChangeBarMuted},
				{BlockID: "tbl", Target: ChangeTableCell, Row: 3, Col: 0, Kind: ChangeRemoved},
				{BlockID: cellOnlyID, Kind: ChangeAdded},
				// Out-of-bounds rows and columns must be ignored safely.
				{BlockID: "tbl", Target: ChangeTableRow, Row: -1, Kind: ChangeAdded},
				{BlockID: "tbl", Target: ChangeTableRow, Row: 99, Kind: ChangeRemoved},
				{BlockID: "tbl", Target: ChangeTableCell, Row: 99, Col: 99, Kind: ChangeAdded},
			},
		}
	})
	tt.Frame()
	markedImg := tt.Image()

	bounds, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing writing surface")
	}

	findCellRow := func(text string) (int, row) {
		for i, r := range e.rows {
			if r.leaf.Block.Kind == "cell" && r.leaf.Block.Text() == text {
				return i, r
			}
		}
		t.Fatalf("missing cell %q", text)
		return -1, row{}
	}

	// Row 1 removed: red fill and strikethrough in both cells + left bar.
	iOld, rOld := findCellRow("OldRow")
	wantRemBg := blendOver(th.Background, pg.Changes.RemovedBlock)
	oldCellPad := ui.Rect{X: bounds.X + rOld.rect.X + rOld.rect.W - 24, Y: bounds.Y + rOld.rect.Y + 6, W: 16, H: 16}
	if n := countMatchingPixels(markedImg, oldCellPad, wantRemBg, 5); n == 0 {
		t.Fatalf("removed table row cell missing red fill %+v in %+v", wantRemBg, oldCellPad)
	}
	oldTxtRc := rowSubstrRect(t, e, tt, iOld, "OldRow")
	oldStrike := ui.Rect{X: oldTxtRc.X + 1, Y: oldTxtRc.Y + oldTxtRc.H*0.44, W: oldTxtRc.W - 2, H: max(3, oldTxtRc.H*0.22)}
	if n := countChangedPixels(baseImg, markedImg, oldStrike, func(_, a color.RGBA) bool {
		return closeColor(a, pg.Changes.RemovedText, 55)
	}); n == 0 {
		t.Fatalf("removed table row missing strikethrough in %+v", oldStrike)
	}
	rowBarProbe := ui.Rect{X: bounds.X + rOld.rect.X - 13, Y: bounds.Y + rOld.rect.Y + 8, W: 5, H: 18}
	if n := countChangedPixels(baseImg, markedImg, rowBarProbe, func(_, a color.RGBA) bool {
		return closeColor(a, th.Accent, 20)
	}); n == 0 {
		t.Fatalf("removed table row missing active left bar in %+v", rowBarProbe)
	}

	// Row 2 added: green fill.
	_, rNew := findCellRow("NewRow")
	wantAddBg := blendOver(th.Background, pg.Changes.AddedBlock)
	newCellPad := ui.Rect{X: bounds.X + rNew.rect.X + rNew.rect.W - 24, Y: bounds.Y + rNew.rect.Y + 6, W: 16, H: 16}
	if n := countMatchingPixels(markedImg, newCellPad, wantAddBg, 5); n == 0 {
		t.Fatalf("added table row cell missing green fill %+v in %+v", wantAddBg, newCellPad)
	}

	// Row 3 Col 0 marked via ChangeTableCell (removed), Row 3 Col 1 marked via cell BlockID (added).
	_, rMixed := findCellRow("Mixed")
	mixedPad := ui.Rect{X: bounds.X + rMixed.rect.X + rMixed.rect.W - 24, Y: bounds.Y + rMixed.rect.Y + 6, W: 16, H: 16}
	if n := countMatchingPixels(markedImg, mixedPad, wantRemBg, 5); n == 0 {
		t.Fatalf("ChangeTableCell(3,0) missing red fill in %+v", mixedPad)
	}
	_, rCellOnly := findCellRow("CellOnly")
	cellOnlyPad := ui.Rect{X: bounds.X + rCellOnly.rect.X + rCellOnly.rect.W - 24, Y: bounds.Y + rCellOnly.rect.Y + 6, W: 16, H: 16}
	if n := countMatchingPixels(markedImg, cellOnlyPad, wantAddBg, 5); n == 0 {
		t.Fatalf("cell BlockID mark missing green fill in %+v", cellOnlyPad)
	}
}

func TestChangeCodeLinesWrapAndHorizontalScroll(t *testing.T) {
	longLine := `  "rollout": "` + strings.Repeat("segment_", 14) + `CHANGED_TOKEN",`
	codeText := "{\n  \"channel\": \"beta\",\n" + longLine + "\n  \"notify\": true,\n}"
	doc := &document.Document{
		Blocks: []*document.Block{
			{Kind: "code", ID: "c1", Language: "json", Runs: []document.Run{{Text: codeText}}},
		},
	}
	tokStart, tokEnd := utf16SubstrRange(t, codeText, "CHANGED_TOKEN")

	// 1. Soft-wrapped code block: wrapped line fill spans all visual lines; + / - stays aligned in gutter.
	eWrap, ttWrap, pg, _ := newChangesTester(doc.Clone(), false, 640, 420, nil)
	baseWrap := cloneRGBA(ttWrap.Image())
	rWrap := eWrap.rows[0]
	starts := eWrap.codeBlockLineStarts(rWrap.leaf.Block)
	topY, botY, firstH := codeLogicalLineSpan(&rWrap, starts, 2, 22)
	if botY-topY < firstH*1.5 {
		t.Fatalf("expected logical line 2 to wrap across >= 2 visual lines, span=%.1f firstH=%.1f", botY-topY, firstH)
	}

	changeOptions(eWrap, func(o *Options) {
		o.Changes = Changes{
			Blocks: []ChangeBlock{
				{BlockID: "c1", Target: ChangeCodeLines, LineStart: 2, LineEnd: 3, Kind: ChangeRemoved},
				{BlockID: "c1", Target: ChangeCodeLines, LineStart: 3, LineEnd: 4, Kind: ChangeAdded},
				// Out-of-bounds line ranges must be ignored cleanly.
				{BlockID: "c1", Target: ChangeCodeLines, LineStart: -5, LineEnd: 0, Kind: ChangeAdded},
				{BlockID: "c1", Target: ChangeCodeLines, LineStart: 50, LineEnd: 60, Kind: ChangeRemoved},
			},
			Spans: []ChangeSpan{
				{BlockID: "c1", Start: tokStart, End: tokEnd, Kind: ChangeRemoved},
			},
		}
	})
	ttWrap.Frame()
	wrapImg := ttWrap.Image()

	bounds, ok := ttWrap.Find("文档")
	if !ok {
		t.Fatal("missing writing surface")
	}
	dc := eWrap.decorations[eWrap.decorationIDs["c1"]]
	wantCodeRem := blendOver(pg.CodeFill, pg.Changes.RemovedBlock)
	// Verify second wrapped visual line of logical line 2 also gets the removed line fill.
	secondLineProbe := ui.Rect{
		X: bounds.X + dc.rect.X + dc.rect.W - 36,
		Y: bounds.Y + rWrap.y + topY + firstH + 4,
		W: 20,
		H: 10,
	}
	if n := countMatchingPixels(wrapImg, secondLineProbe, wantCodeRem, 6); n == 0 {
		t.Fatalf("wrapped continuation line missing code line fill %+v in %+v", wantCodeRem, secondLineProbe)
	}
	// Verify '-' gutter symbol renders on the first visual line of logical line 2.
	gutterProbe := ui.Rect{
		X: bounds.X + dc.rect.X + 40,
		Y: bounds.Y + rWrap.y + topY + 2,
		W: 14,
		H: firstH - 4,
	}
	if n := countChangedPixels(baseWrap, wrapImg, gutterProbe, func(_, a color.RGBA) bool {
		return int(a.R) > int(a.B)+30
	}); n == 0 {
		t.Fatalf("expected '-' gutter symbol in %+v", gutterProbe)
	}
	// Verify '+' gutter symbol renders on logical line 3.
	top3, _, h3 := codeLogicalLineSpan(&rWrap, starts, 3, 22)
	plusProbe := ui.Rect{
		X: bounds.X + dc.rect.X + 40,
		Y: bounds.Y + rWrap.y + top3 + 2,
		W: 14,
		H: h3 - 4,
	}
	if n := countChangedPixels(baseWrap, wrapImg, plusProbe, func(_, a color.RGBA) bool {
		return int(a.G) > int(a.R)+20
	}); n == 0 {
		t.Fatalf("expected '+' gutter symbol in %+v", plusProbe)
	}

	// 2. Unwrapped code block with horizontal scrolling: gutter stays fixed while inline token highlight scrolls into view.
	eNoWrap, ttNoWrap, pg2, _ := newChangesTester(doc.Clone(), false, 640, 340, func(o *Options) {
		o.CodeNoWrap = true
		o.Changes = Changes{
			Blocks: []ChangeBlock{
				{BlockID: "c1", Target: ChangeCodeLines, LineStart: 2, LineEnd: 3, Kind: ChangeRemoved},
			},
			Spans: []ChangeSpan{
				{BlockID: "c1", Start: tokStart, End: tokEnd, Kind: ChangeRemoved},
			},
		}
	})
	rNW := eNoWrap.rows[0]
	_, _, availW, contentW, _, noWrap := eNoWrap.codeScrollFor(rNW)
	if !noWrap || contentW <= availW {
		t.Fatalf("expected horizontal overflow in unwrapped code block: noWrap=%v contentW=%.1f availW=%.1f", noWrap, contentW, availW)
	}
	// Scroll all the way right so CHANGED_TOKEN enters the visible code clip.
	eNoWrap.setCodeScrollX("c1", contentW-availW, contentW-availW)
	eNoWrap.invalidate()
	ttNoWrap.Frame()
	nwImg := ttNoWrap.Image()
	boundsNW, _ := ttNoWrap.Find("文档")
	dcNW := eNoWrap.decorations[eNoWrap.decorationIDs["c1"]]
	_, _, _, _, scrollX, _ := eNoWrap.codeScrollFor(eNoWrap.rows[0])

	// Gutter '-' symbol remains fixed on the left despite horizontal scroll.
	startsNW := eNoWrap.codeBlockLineStarts(rNW.leaf.Block)
	topNW, _, hNW := codeLogicalLineSpan(&rNW, startsNW, 2, 22)
	gutterNW := ui.Rect{X: boundsNW.X + dcNW.rect.X + 40, Y: boundsNW.Y + rNW.y + topNW + 2, W: 14, H: hNW - 4}
	if n := countMatchingPixels(nwImg, gutterNW, blendOver(blendOver(pg2.CodeFill, pg2.Changes.RemovedBlock), pg2.Changes.RemovedBar), 85); n == 0 {
		// Check any warm orange-red glyph pixel in the gutter.
		hits := 0
		for y := int(gutterNW.Y); y < int(gutterNW.Y+gutterNW.H); y++ {
			for x := int(gutterNW.X); x < int(gutterNW.X+gutterNW.W); x++ {
				px := nwImg.RGBAAt(x, y)
				if int(px.R) > int(px.B)+30 {
					hits++
				}
			}
		}
		if hits == 0 {
			t.Fatalf("horizontal scroll moved or hid '-' gutter symbol at %+v", gutterNW)
		}
	}

	// Inline CHANGED_TOKEN deeper highlight sits at its scrolled screen position.
	tokRects := rNW.layout.SelectionRects(ui.TextInputRange{Start: tokStart, End: tokEnd})
	if len(tokRects) == 0 {
		t.Fatal("missing token rect in unwrapped code")
	}
	tokScreen := ui.Rect{
		X: boundsNW.X + rNW.x - scrollX + tokRects[0].X,
		Y: boundsNW.Y + rNW.y + tokRects[0].Y,
		W: tokRects[0].W,
		H: tokRects[0].H,
	}
	wantDeeper := blendOver(blendOver(pg2.CodeFill, pg2.Changes.RemovedBlock), pg2.Changes.RemovedSpan)
	if n := countMatchingPixels(nwImg, tokScreen, wantDeeper, 10); n == 0 {
		t.Fatalf("scrolled inline code token missing deeper highlight %+v at %+v (scrollX=%.1f)", wantDeeper, tokScreen, scrollX)
	}
}

// The marks of code lines may come in any order and lie over each other: the
// last one that names a line counts.
func TestCodeLineKindTakesTheLastMark(t *testing.T) {
	rng := rand.New(rand.NewSource(14))
	for round := range 400 {
		var marks []ChangeBlock
		for range rng.Intn(9) {
			from := rng.Intn(14) - 2
			m := ChangeBlock{BlockID: "c", Target: ChangeCodeLines, LineStart: from, LineEnd: from + rng.Intn(7), Kind: ChangeKind(rng.Intn(3)), BarOnly: rng.Intn(6) == 0}
			if rng.Intn(12) == 0 {
				m.LineEnd = math.MaxInt
			}
			marks = append(marks, m)
		}
		if rng.Intn(3) == 0 {
			marks = append(marks, ChangeBlock{BlockID: "c", Kind: ChangeKind(rng.Intn(3))})
		}
		e := New("")
		e.setChanges(Changes{Blocks: marks})
		for line := -2; line < 20; line++ {
			var want ChangeKind
			found := false
			for _, m := range marks {
				if line >= 0 && !found && m.Target == ChangeBlockWhole && m.Kind != ChangeFormat {
					want, found = m.Kind, true
				}
			}
			for _, m := range marks {
				if m.Target == ChangeCodeLines && line >= max(0, m.LineStart) && line < m.LineEnd && !m.BarOnly && m.Kind != ChangeFormat {
					want, found = m.Kind, true
				}
			}
			if kind, ok := e.codeLineKind("c", line); ok != found || ok && kind != want {
				t.Fatalf("round %d, line %d: %v %v, want %v %v in %+v", round, line, kind, ok, want, found, marks)
			}
		}
	}
}

// What a frame of a long file takes must not grow with the changes above and
// below the screen.
func TestLongCodeTakesWhatShows(t *testing.T) {
	work := func(lines int) float64 {
		var old, now strings.Builder
		for i := range lines {
			fmt.Fprintf(&old, "value %d is alpha\n", i)
			fmt.Fprintf(&now, "value %d is %s\n", i, []string{"alpha", "beta"}[i%2])
		}
		c := CompareLines(old.String(), now.String(), "txt", CompareOptions{})
		e, tt, _, _ := newChangesTester(c.Doc, false, 900, 600, func(o *Options) { o.Changes = c.Changes })
		var y float32
		down := func() {
			y += 22
			e.Scroll.SetY(y)
			tt.Frame()
		}
		// Text that was drawn before, perhaps by another test, takes less. So
		// both see their lines once before they count.
		y = float32(22 * lines / 2)
		for range 6 {
			down()
		}
		y = float32(22 * lines / 2)
		return testing.AllocsPerRun(5, down)
	}
	if short, long := work(200), work(1200); long > 1.5*short {
		t.Errorf("a frame takes %.0f allocations with 1200 lines, %.0f with 200", long, short)
	}
}

func TestChangesVisualSnapshots(t *testing.T) {
	dir := os.Getenv("ARCMD_CHANGES_SNAP")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	savePNG := func(name string, img image.Image) {
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	for _, dark := range []bool{false, true} {
		suffix := "light"
		if dark {
			suffix = "dark"
		}

		// 1. Document view changes (matching shared-02-view-changes).
		h1 := document.NewBlock("heading", "周会纪要")
		h1.Level = 1
		h2a := document.NewBlock("heading", "本周进展")
		h2a.Level = 2
		p1 := document.NewBlock("paragraph", "桌面端完成了两四轮回归测试，剩下 12 5 个问题，都不影响上线。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。")
		h2b := document.NewBlock("heading", "决定")
		h2b.Level = 2
		li1 := document.NewBlock("bullet", "十月第三周开始灰度，先覆盖 10% 的用户。")
		li2 := document.NewBlock("bullet", "每天下午五点在群里同步一次数据。")
		li3 := document.NewBlock("bullet", "灰度期间暂停其他功能发布。")
		h2c := document.NewBlock("heading", "待办")
		h2c.Level = 2
		td1 := document.NewBlock("task", "补充升级失败时的回退步骤")
		td2 := document.NewBlock("task", "整理灰度名单，周三前发出")
		doc1 := &document.Document{Blocks: []*document.Block{h1, h2a, p1, h2b, li1, li2, li3, h2c, td1, td2}}

		p1t := p1.Text()
		sOld1, eOld1 := utf16SubstrRange(t, p1t, "两")
		sNew1, eNew1 := utf16SubstrRange(t, p1t, "四")
		sOld2, eOld2 := utf16SubstrRange(t, p1t, "12")
		sNew2, eNew2 := utf16SubstrRange(t, p1t, "5")
		sNew3, eNew3 := utf16SubstrRange(t, p1t, "，都不影响上线")

		_, tt1, _, _ := newChangesTester(doc1, dark, 760, 620, func(o *Options) {
			o.Changes = Changes{
				Spans: []ChangeSpan{
					{BlockID: p1.ID, Start: sOld1, End: eOld1, Kind: ChangeRemoved},
					{BlockID: p1.ID, Start: sNew1, End: eNew1, Kind: ChangeAdded},
					{BlockID: p1.ID, Start: sOld2, End: eOld2, Kind: ChangeRemoved},
					{BlockID: p1.ID, Start: sNew2, End: eNew2, Kind: ChangeAdded},
					{BlockID: p1.ID, Start: sNew3, End: eNew3, Kind: ChangeAdded},
				},
				Blocks: []ChangeBlock{
					{BlockID: p1.ID, LeftBar: ChangeBarAccent, BarOnly: true},
					{BlockID: li2.ID, Kind: ChangeAdded, LeftBar: ChangeBarMuted},
					{BlockID: li3.ID, Kind: ChangeRemoved, LeftBar: ChangeBarMuted},
					{BlockID: td2.ID, Kind: ChangeAdded, LeftBar: ChangeBarMuted},
				},
			}
		})
		savePNG("changes-doc-"+suffix, tt1.Image())

		// 2. Table, code block, format-only, callout, and quote (matching shared-03).
		cellStatus := document.NewBlock("cell", "进行中 已完成")
		tbl := &document.Block{Kind: "table", ID: "snap-tbl", Children: []*document.Block{
			{Kind: "table_row", ID: "st0", Children: []*document.Block{
				document.NewBlock("cell", "任务"),
				document.NewBlock("cell", "负责人"),
				document.NewBlock("cell", "状态"),
				document.NewBlock("cell", "截止"),
			}},
			{Kind: "table_row", ID: "st1", Children: []*document.Block{
				document.NewBlock("cell", "回归测试"),
				document.NewBlock("cell", "林夏"),
				cellStatus,
				document.NewBlock("cell", "12 月 18 日"),
			}},
			{Kind: "table_row", ID: "st2", Children: []*document.Block{
				document.NewBlock("cell", "旧版安装包"),
				document.NewBlock("cell", "周远"),
				document.NewBlock("cell", "未开始"),
				document.NewBlock("cell", "12 月 20 日"),
			}},
			{Kind: "table_row", ID: "st3", Children: []*document.Block{
				document.NewBlock("cell", "整理灰度名单"),
				document.NewBlock("cell", "林夏"),
				document.NewBlock("cell", "未开始"),
				document.NewBlock("cell", "12 月 24 日"),
			}},
			{Kind: "table_row", ID: "st4", Children: []*document.Block{
				document.NewBlock("cell", "写发布说明"),
				document.NewBlock("cell", "周远"),
				document.NewBlock("cell", "未开始"),
				document.NewBlock("cell", "12 月 26 日"),
			}},
		}}
		codeSrc := "{\n  \"channel\": \"beta\",\n  \"rollout\": 5,\n  \"rollout\": 10,\n  \"notify\": true,\n}"
		codeBlk := &document.Block{Kind: "code", ID: "snap-code", Language: "json", Runs: []document.Run{{Text: codeSrc}}}
		fmtPara := &document.Block{Kind: "paragraph", ID: "snap-fmt", Runs: []document.Run{
			{Text: "灰度范围先定为 10%，"},
			{Text: "出现严重问题立即停止", Style: document.Style{Bold: true}},
			{Text: "。"},
		}}
		coBlk := &document.Block{Kind: "callout", ID: "snap-co", Color: "", Runs: []document.Run{
			{Text: "灰度期间每天看一次崩溃率，超过 1% 就暂停 超过 0.5% 就暂停，并在群里说明原因。"},
		}}
		qChild := document.NewBlock("paragraph", "用户说启动快了很多，希望同步失败时能看到原因，也希望能一键重试，不用每次都去设置页里找。")
		bqBlk := &document.Block{Kind: "blockquote", ID: "snap-bq", Children: []*document.Block{qChild}}
		doc2 := &document.Document{Blocks: []*document.Block{tbl, codeBlk, fmtPara, coBlk, bqBlk}}

		stOld0, stOld1 := utf16SubstrRange(t, cellStatus.Text(), "进行中")
		stNew0, stNew1 := utf16SubstrRange(t, cellStatus.Text(), "已完成")
		c5s, c5e := utf16SubstrRange(t, codeSrc, "5")
		c10s, c10e := utf16SubstrRange(t, codeSrc, "10")
		fm0, fm1 := utf16SubstrRange(t, fmtPara.Text(), "出现严重问题立即停止")
		coOld0, coOld1 := utf16SubstrRange(t, coBlk.Text(), "超过 1% 就暂停")
		coNew0, coNew1 := utf16SubstrRange(t, coBlk.Text(), "超过 0.5% 就暂停，并在群里说明原因")
		qNew0, qNew1 := utf16SubstrRange(t, qChild.Text(), "，也希望能一键重试，不用每次都去设置页里找")

		_, tt2, _, _ := newChangesTester(doc2, dark, 760, 860, func(o *Options) {
			o.Changes = Changes{
				Spans: []ChangeSpan{
					{BlockID: cellStatus.ID, Start: stOld0, End: stOld1, Kind: ChangeRemoved},
					{BlockID: cellStatus.ID, Start: stNew0, End: stNew1, Kind: ChangeAdded},
					{BlockID: codeBlk.ID, Start: c5s, End: c5e, Kind: ChangeRemoved},
					{BlockID: codeBlk.ID, Start: c10s, End: c10e, Kind: ChangeAdded},
					{BlockID: fmtPara.ID, Start: fm0, End: fm1, Kind: ChangeFormat},
					{BlockID: coBlk.ID, Start: coOld0, End: coOld1, Kind: ChangeRemoved},
					{BlockID: coBlk.ID, Start: coNew0, End: coNew1, Kind: ChangeAdded},
					{BlockID: qChild.ID, Start: qNew0, End: qNew1, Kind: ChangeAdded},
				},
				Blocks: []ChangeBlock{
					{BlockID: tbl.ID, Target: ChangeTableRow, Row: 1, LeftBar: ChangeBarAccent, BarOnly: true},
					{BlockID: tbl.ID, Target: ChangeTableRow, Row: 2, Kind: ChangeRemoved, LeftBar: ChangeBarMuted},
					{BlockID: tbl.ID, Target: ChangeTableRow, Row: 3, Kind: ChangeAdded, LeftBar: ChangeBarMuted},
					{BlockID: codeBlk.ID, Target: ChangeCodeLines, LineStart: 2, LineEnd: 3, Kind: ChangeRemoved},
					{BlockID: codeBlk.ID, Target: ChangeCodeLines, LineStart: 3, LineEnd: 5, Kind: ChangeAdded},
					{BlockID: fmtPara.ID, LeftBar: ChangeBarMuted, BarOnly: true},
					{BlockID: coBlk.ID, LeftBar: ChangeBarMuted, BarOnly: true},
					{BlockID: bqBlk.ID, LeftBar: ChangeBarMuted, BarOnly: true},
				},
			}
		})
		savePNG("changes-blocks-"+suffix, tt2.Image())

		// 3. Whole-document added and whole-document deleted (matching shared-04).
		nh1 := document.NewBlock("heading", "发布清单")
		nh1.Level = 1
		docNew := &document.Document{Blocks: []*document.Block{
			nh1,
			document.NewBlock("task", "安装包签名和公证"),
			document.NewBlock("task", "更新日志和官网下载页"),
			document.NewBlock("task", "给内测用户发通知"),
		}}
		_, tt3, _, _ := newChangesTester(docNew, dark, 760, 290, func(o *Options) {
			o.Changes = Changes{
				Blocks: []ChangeBlock{{BlockID: "", Kind: ChangeAdded}},
			}
		})
		savePNG("changes-newdoc-"+suffix, tt3.Image())

		dh1 := document.NewBlock("heading", "旧版路线图草稿")
		dh1.Level = 1
		docDel := &document.Document{Blocks: []*document.Block{
			dh1,
			document.NewBlock("paragraph", "先做桌面端的编辑和空间管理，移动端放到明年。云端同步只支持坚果云，其他服务等收到反馈后再考虑。"),
			document.NewBlock("paragraph", "这份草稿已经被「Q4 产品路线图」代替。"),
		}}
		_, tt4, _, _ := newChangesTester(docDel, dark, 760, 290, func(o *Options) {
			o.Changes = Changes{
				Blocks: []ChangeBlock{{BlockID: "", Kind: ChangeRemoved}},
			}
		})
		savePNG("changes-deldoc-"+suffix, tt4.Image())

		// 4. Native slot card between changed paragraphs (inspired by shared-06 / shared-07).
		sh1 := document.NewBlock("heading", "周会纪要")
		sh1.Level = 1
		sp1 := document.NewBlock("paragraph", "十月第三周开始灰度，先覆盖 10% 的用户。")
		sp2 := document.NewBlock("paragraph", "桌面端完成了两轮回归测试，剩下 5 个问题。")
		sp3 := document.NewBlock("paragraph", "桌面端完成了四轮回归测试，剩下 5 个问题，都不影响上线。")
		sp4 := document.NewBlock("paragraph", "周四前把安装包发给内测用户。")
		docSlot := &document.Document{Blocks: []*document.Block{sh1, sp1, sp2, sp3, sp4}}
		noteVal := ui.NewSignal("合并后：四轮回归测试已完成，周四发给内测用户。")
		pgSnap, thSnap := changesTestPageAndTheme(dark)
		cardBg := s.Hex("#FFFFFF")
		cardBorder := s.Hex("#E4E4E7")
		btnBg := s.Hex("#F4F4F5")
		if dark {
			cardBg = s.Hex("#26272B")
			cardBorder = s.Hex("#393B40")
			btnBg = s.Hex("#32343A")
		}
		_, tt5, _, _ := newChangesTester(docSlot, dark, 760, 440, func(o *Options) {
			o.Changes = Changes{
				Blocks: []ChangeBlock{
					{BlockID: sp2.ID, Kind: ChangeRemoved, LeftBar: ChangeBarRemoved},
					{BlockID: sp3.ID, Kind: ChangeAdded, LeftBar: ChangeBarAdded},
				},
			}
			o.Slots = []Slot{
				{
					Key:    "conflict-controls",
					Before: sp4.ID,
					Height: 92,
					Build: func() {
						ui.Column().Style(
							s.Grow(1),
							s.Padding(10, 12, 10, 12),
							s.Gap(8),
							s.Radius(10),
							s.Background(cardBg),
							s.BorderWidth(1),
							s.BorderColor(cardBorder),
						).Children(func() {
							ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Text("版本冲突").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(thSnap.Accent))
								ui.Box().Style(s.Grow(1))
								ui.ButtonBase().Style(s.Height(26), s.Padding(0, 10, 0, 10), s.Radius(6), s.Background(btnBg), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									ui.Text("保留旧版").Style(s.FontSize(12), s.TextColor(thSnap.Text))
								})
								ui.ButtonBase().Style(s.Height(26), s.Padding(0, 10, 0, 10), s.Radius(6), s.Background(thSnap.Accent), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
									ui.Text("采用新版").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(s.Hex("#FFFFFF")))
								})
							})
							ui.TextInput(noteVal).Style(s.Height(30), s.FontSize(13), s.TextColor(thSnap.Text), s.Background(pgSnap.CodeFill), s.BorderColor(cardBorder))
						})
					},
				},
			}
		})
		savePNG("changes-slot-"+suffix, tt5.Image())
	}
}

func assertNear32(t *testing.T, label string, got, want, tol float32) {
	t.Helper()
	if diff := abs32(got - want); diff > tol {
		t.Fatalf("%s = %.3f, want %.3f (diff %.3f > tol %.3f)", label, got, want, diff, tol)
	}
}

func TestSlotsLayoutPositionsOutlineMinimapAndScroll(t *testing.T) {
	h1 := document.NewBlock("heading", "Intro Heading")
	h1.Level = 1
	p1 := document.NewBlock("paragraph", "First paragraph before middle slots.")
	h2 := document.NewBlock("heading", "Target Section")
	h2.Level = 2
	p2 := document.NewBlock("paragraph", "Click right here below the middle slots.")
	h3 := document.NewBlock("heading", "Folded Section")
	h3.Level = 2
	p3 := document.NewBlock("paragraph", "Hidden under folded heading initially.")
	doc := &document.Document{Blocks: []*document.Block{h1, p1, h2, p2, h3, p3}}

	// Baseline without slots.
	eBase, _, _, _ := newChangesTester(doc.Clone(), false, 900, 420, func(o *Options) {
		o.Minimap = true
	})
	baseContentEnd := eBase.contentEnd
	baseH1Rect, ok := eBase.BlockRect(h1.ID)
	if !ok {
		t.Fatal("missing baseline h1 rect")
	}
	baseH2Rect, ok := eBase.BlockRect(h2.ID)
	if !ok {
		t.Fatal("missing baseline h2 rect")
	}
	baseP2Rect, ok := eBase.BlockRect(p2.ID)
	if !ok {
		t.Fatal("missing baseline p2 rect")
	}

	// Same document with slots at start, two stacked slots before h2, one at end,
	// plus invalid/duplicate/negative entries that must be handled safely.
	slots := []Slot{
		{Key: "top-slot", Before: h1.ID, Height: 60},
		{Key: "mid-a", Before: h2.ID, Height: 50},
		{Key: "mid-b", Before: h2.ID, Height: 70},
		{Key: "mid-a", Before: p2.ID, Height: 999},      // duplicate key ignored
		{Key: "", Before: p2.ID, Height: 999},           // empty key ignored
		{Key: "missing", Before: "no-such", Height: 80}, // missing block ignored
		{Key: "neg-slot", Before: p2.ID, Height: -40},   // negative clamps to 0
		{Key: "end-slot", Before: "", Height: 90},
	}
	e, tt, _, _ := newChangesTester(doc, false, 900, 620, func(o *Options) {
		o.Minimap = true
		o.Slots = slots
	})

	// Check SlotRect positions and ordering.
	topRc, ok := e.SlotRect("top-slot")
	if !ok {
		t.Fatal("missing top-slot rect")
	}
	assertNear32(t, "top-slot.Y", topRc.Y, baseH1Rect.Y, 0.01)
	assertNear32(t, "top-slot.H", topRc.H, 60, 0.01)
	assertNear32(t, "top-slot.X", topRc.X, e.Padding(), 0.01)
	assertNear32(t, "top-slot.W", topRc.W, e.BodyWidth(), 0.01)

	h1Rc, ok := e.BlockRect(h1.ID)
	if !ok {
		t.Fatal("missing h1 rect")
	}
	assertNear32(t, "h1.Y shifted by top-slot", h1Rc.Y, baseH1Rect.Y+60, 0.01)

	midA, ok := e.SlotRect("mid-a")
	if !ok {
		t.Fatal("missing mid-a rect")
	}
	midB, ok := e.SlotRect("mid-b")
	if !ok {
		t.Fatal("missing mid-b rect")
	}
	assertNear32(t, "mid-a.Y", midA.Y, baseH2Rect.Y+60, 0.01)
	assertNear32(t, "mid-a.H", midA.H, 50, 0.01)
	assertNear32(t, "mid-b.Y", midB.Y, midA.Y+50, 0.01)
	assertNear32(t, "mid-b.H", midB.H, 70, 0.01)

	h2Rc, ok := e.BlockRect(h2.ID)
	if !ok {
		t.Fatal("missing h2 rect")
	}
	assertNear32(t, "h2.Y shifted by top+mid", h2Rc.Y, baseH2Rect.Y+60+50+70, 0.01)

	// BlockBand / BlockRect of p1 must stop at mid-a, not swallow mid-a + mid-b.
	_, p1Bot, ok := e.BlockBand(p1.ID)
	if !ok {
		t.Fatal("missing p1 BlockBand")
	}
	assertNear32(t, "p1 BlockBand bottom stops at mid-a", p1Bot, midA.Y, 0.01)

	p2Rc, ok := e.BlockRect(p2.ID)
	if !ok {
		t.Fatal("missing p2 rect")
	}
	assertNear32(t, "p2.Y shifted by top+mid", p2Rc.Y, baseP2Rect.Y+180, 0.01)

	negRc, ok := e.SlotRect("neg-slot")
	if !ok || negRc.H != 0 {
		t.Fatalf("neg-slot expected H=0, got ok=%v rect=%+v", ok, negRc)
	}
	if _, ok := e.SlotRect("missing"); ok {
		t.Fatal("slot with unknown Before must not be laid out")
	}

	endRc, ok := e.SlotRect("end-slot")
	if !ok {
		t.Fatal("missing end-slot rect")
	}
	assertNear32(t, "end-slot.Y", endRc.Y, baseContentEnd+180, 0.01)
	assertNear32(t, "end-slot.H", endRc.H, 90, 0.01)
	assertNear32(t, "contentEnd includes all slots", e.contentEnd, baseContentEnd+60+50+70+90, 0.01)

	// Outline heading Y must follow the shifted heading position.
	foundH2Outline := false
	for i := range e.outline {
		item := e.indexedOutline(i)
		if item.id == h2.ID {
			foundH2Outline = true
			assertNear32(t, "outline h2.Y", item.y, h2Rc.Y, 0.01)
		}
	}
	if !foundH2Outline {
		t.Fatal("h2 missing from outline")
	}

	// Minimap profile must leave empty rows across the tall middle slot gap and
	// rebuild when slot height changes.
	prof1 := *e.minimapProfile()
	builds1 := e.minimap.builds
	totalH := e.minimapTotalHeight()
	midSlotCenterRow := int(float64(midA.Y+60) / float64(totalH) * minimapRows)
	if midSlotCenterRow >= 0 && midSlotCenterRow < minimapRows && prof1.rows[midSlotCenterRow].tone != minimapToneNone {
		t.Fatalf("minimap row %d inside slot gap should be empty, got tone=%v", midSlotCenterRow, prof1.rows[midSlotCenterRow].tone)
	}
	changeOptions(e, func(o *Options) {
		o.Slots = []Slot{
			{Key: "top-slot", Before: h1.ID, Height: 60},
			{Key: "mid-a", Before: h2.ID, Height: 120},
			{Key: "mid-b", Before: h2.ID, Height: 70},
			{Key: "end-slot", Before: "", Height: 90},
		}
	})
	tt.Frame()
	_ = e.minimapProfile()
	if e.minimap.builds <= builds1 {
		t.Fatalf("minimap profile did not rebuild after slot height change (builds=%d)", e.minimap.builds)
	}

	// Clicking directly on p2 (below the slots) must place the caret inside p2.
	bounds, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing writing surface")
	}
	p2RowIdx := e.rowIDs[p2.ID]
	p2Row := e.indexedRow(p2RowIdx)
	clickPt := ui.Point{X: bounds.X + p2Row.x + 24, Y: bounds.Y + p2Row.y + 8}
	tt.ClickAt(clickPt)
	tt.Frame()
	if got := e.Engine.LeafAt(e.Caret).Block.ID; got != p2.ID {
		t.Fatalf("click below slots placed caret in block %q, want %q", got, p2.ID)
	}

	// GlideToPlace scrolls to a slot and to a block, and unfolds the section
	// that hides it.
	var tallBlocks []*document.Block
	tallBlocks = append(tallBlocks, h1, p1, h2, p2)
	for i := range 30 {
		tallBlocks = append(tallBlocks, document.NewBlock("paragraph", fmt.Sprintf("Spacer paragraph %d to make document scrollable.", i)))
	}
	tallBlocks = append(tallBlocks, h3, p3)
	docTall := &document.Document{Blocks: tallBlocks}
	e2, tt2, _, _ := newChangesTester(docTall, false, 900, 320, func(o *Options) {
		o.Slots = []Slot{
			{Key: "deep-slot", Before: h3.ID, Height: 80},
			{Key: "tail-slot", Before: "", Height: 60},
		}
	})
	tt2.SetPreferences(ui.Preferences{})
	e2.toggleFold(h3.ID)
	tt2.Frame()
	if _, visible := e2.BlockRect(p3.ID); visible {
		t.Fatal("expected p3 to be hidden while h3 is folded")
	}
	glide := func(name string, p Place) {
		t.Helper()
		e2.GlideToPlace(p)
		tt2.Frame()
		tt2.Advance(80 * time.Millisecond)
		half := e2.Scroll.Y()
		tt2.Advance(420 * time.Millisecond)
		want, ok := e2.PlaceScroll(p)
		if !ok {
			t.Fatalf("%s does not show", name)
		}
		assertNear32(t, name+" settled Scroll.Y", e2.Scroll.Y(), want, 1)
		if half <= 0 || half >= want {
			t.Fatalf("%s: at %v on the way to %v", name, half, want)
		}
	}
	e2.GlideToPlace(Place{Slots: []string{"does-not-exist"}, Blocks: []string{"neither"}})
	tt2.Advance(500 * time.Millisecond)
	if y := e2.Scroll.Y(); y != 0 {
		t.Fatalf("scrolled to %v for nothing", y)
	}
	glide("deep-slot", Place{Slots: []string{"deep-slot"}})
	if _, visible := e2.BlockRect(p3.ID); visible {
		t.Fatal("the slot stands before the folded section, which stays folded")
	}
	e2.Scroll.SetY(0)
	tt2.Frame()
	glide("p3", Place{Blocks: []string{p3.ID}})
}

func TestSlotsHeightChangeAboveViewportKeepsContentSteady(t *testing.T) {
	blocks := make([]*document.Block, 40)
	for i := range blocks {
		blocks[i] = document.NewBlock("paragraph", fmt.Sprintf("Paragraph %02d with steady visible content.", i))
	}
	doc := &document.Document{Blocks: blocks}
	e, tt, _, _ := newChangesTester(doc, false, 860, 320, func(o *Options) {
		o.Slots = []Slot{
			{Key: "above-1", Before: blocks[2].ID, Height: 60},
			{Key: "above-2", Before: blocks[5].ID, Height: 40},
			{Key: "below-1", Before: blocks[28].ID, Height: 50},
		}
	})

	// Scroll to show blocks around index 20 so above-1 and above-2 are strictly above viewport.
	b20Rc, ok := e.BlockRect(blocks[20].ID)
	if !ok {
		t.Fatal("missing block 20 rect")
	}
	e.Scroll.SetY(b20Rc.Y - 40)
	tt.Frame()

	screenY := func(id string) float32 {
		rc, ok := e.BlockRect(id)
		if !ok {
			t.Fatalf("missing rect for %s", id)
		}
		return rc.Y - e.Scroll.Y()
	}
	beforeScreenY := screenY(blocks[20].ID)
	beforeScrollY := e.Scroll.Y()

	// Grow above-viewport slots via height-only fast path.
	changeOptions(e, func(o *Options) {
		o.Slots = []Slot{
			{Key: "above-1", Before: blocks[2].ID, Height: 210}, // +150
			{Key: "above-2", Before: blocks[5].ID, Height: 90},  // +50
			{Key: "below-1", Before: blocks[28].ID, Height: 50},
		}
	})
	tt.Frame()
	assertNear32(t, "screen Y after growing above-viewport slots", screenY(blocks[20].ID), beforeScreenY, 0.5)
	assertNear32(t, "Scroll.Y compensated by +200", e.Scroll.Y(), beforeScrollY+200, 0.5)

	// Shrink above-viewport slot.
	changeOptions(e, func(o *Options) {
		o.Slots = []Slot{
			{Key: "above-1", Before: blocks[2].ID, Height: 30}, // -180
			{Key: "above-2", Before: blocks[5].ID, Height: 90},
			{Key: "below-1", Before: blocks[28].ID, Height: 50},
		}
	})
	tt.Frame()
	assertNear32(t, "screen Y after shrinking above-viewport slot", screenY(blocks[20].ID), beforeScreenY, 0.5)

	// Grow below-viewport slot: Scroll.Y must not shift.
	scrollBeforeBelow := e.Scroll.Y()
	changeOptions(e, func(o *Options) {
		o.Slots = []Slot{
			{Key: "above-1", Before: blocks[2].ID, Height: 30},
			{Key: "above-2", Before: blocks[5].ID, Height: 90},
			{Key: "below-1", Before: blocks[28].ID, Height: 180},
		}
	})
	tt.Frame()
	assertNear32(t, "Scroll.Y unchanged when below-viewport slot grows", e.Scroll.Y(), scrollBeforeBelow, 0.5)
	assertNear32(t, "screen Y unchanged when below-viewport slot grows", screenY(blocks[20].ID), beforeScreenY, 0.5)

	// Insert a brand-new slot above viewport (structural change -> full relayout).
	changeOptions(e, func(o *Options) {
		o.Slots = []Slot{
			{Key: "above-1", Before: blocks[2].ID, Height: 30},
			{Key: "above-new", Before: blocks[4].ID, Height: 110},
			{Key: "above-2", Before: blocks[5].ID, Height: 90},
			{Key: "below-1", Before: blocks[28].ID, Height: 180},
		}
	})
	tt.Frame()
	assertNear32(t, "screen Y steady after inserting new slot above viewport", screenY(blocks[20].ID), beforeScreenY, 0.5)
}

func TestSlotsZoomWidthAndFullWidth(t *testing.T) {
	p0 := document.NewBlock("paragraph", "First paragraph.")
	p1 := document.NewBlock("paragraph", "Second paragraph.")
	doc := &document.Document{Blocks: []*document.Block{p0, p1}}

	e, tt, _, _ := newChangesTester(doc, false, 1100, 460, func(o *Options) {
		o.Slots = []Slot{{Key: "s1", Before: p1.ID, Height: 80}}
	})

	for _, zoom := range []float32{0.5, 1.0, 2.0} {
		changeOptions(e, func(o *Options) {
			o.Zoom = zoom
			o.FullWidth = false
		})
		tt.Frame()
		rc, ok := e.SlotRect("s1")
		if !ok {
			t.Fatalf("missing s1 rect at zoom %.1f", zoom)
		}
		assertNear32(t, fmt.Sprintf("s1.H at zoom %.1f", zoom), rc.H, 80*zoom, 0.05)
		assertNear32(t, fmt.Sprintf("s1.X at zoom %.1f", zoom), rc.X, e.Padding(), 0.05)
		assertNear32(t, fmt.Sprintf("s1.W at zoom %.1f", zoom), rc.W, e.BodyWidth(), 0.05)
		p1Rc, ok := e.BlockRect(p1.ID)
		if !ok {
			t.Fatalf("missing p1 rect at zoom %.1f", zoom)
		}
		assertNear32(t, fmt.Sprintf("p1 starts at s1 bottom at zoom %.1f", zoom), p1Rc.Y, rc.Y+rc.H, 0.05)
	}

	// Change window width and toggle FullWidth.
	changeOptions(e, func(o *Options) {
		o.Zoom = 1.0
		o.FullWidth = false
	})
	tt.Resize(1400, 460)
	tt.Frame()
	rcNormal, ok := e.SlotRect("s1")
	if !ok {
		t.Fatal("missing s1 rect at 1400 normal")
	}
	assertNear32(t, "s1.W normal 1400", rcNormal.W, e.BodyWidth(), 0.05)

	changeOptions(e, func(o *Options) {
		o.FullWidth = true
	})
	tt.Frame()
	rcFull, ok := e.SlotRect("s1")
	if !ok {
		t.Fatal("missing s1 rect at 1400 full-width")
	}
	assertNear32(t, "s1.W full-width 1400", rcFull.W, e.BodyWidth(), 0.05)
	if rcFull.W <= rcNormal.W+100 {
		t.Fatalf("FullWidth slot width %.1f did not expand beyond normal %.1f", rcFull.W, rcNormal.W)
	}

	tt.Resize(680, 460)
	tt.Frame()
	rcNarrow, ok := e.SlotRect("s1")
	if !ok {
		t.Fatal("missing s1 rect at 680 full-width")
	}
	assertNear32(t, "s1.W narrow 680", rcNarrow.W, e.BodyWidth(), 0.05)
	if rcNarrow.W >= rcFull.W-100 {
		t.Fatalf("narrow window slot width %.1f did not shrink below %.1f", rcNarrow.W, rcFull.W)
	}
}

func TestSlotsLongDocumentVirtualizationMatchesFullLayout(t *testing.T) {
	const numBlocks = 5000
	const numSlots = 100
	blocks := make([]*document.Block, numBlocks)
	for i := range blocks {
		if i%5 == 0 {
			blocks[i] = document.NewBlock("paragraph", fmt.Sprintf("Long paragraph #%d with enough repeated prose to wrap cleanly across multiple lines inside the column.", i))
		} else {
			blocks[i] = document.NewBlock("paragraph", fmt.Sprintf("Short paragraph #%d.", i))
		}
	}
	slots := make([]Slot, 0, numSlots)
	for i := range numSlots - 1 {
		target := blocks[i*(numBlocks/(numSlots-1))].ID
		slots = append(slots, Slot{
			Key:    fmt.Sprintf("slot-%03d", i),
			Before: target,
			Height: float32(48 + (i%4)*16),
		})
	}
	slots = append(slots, Slot{Key: "slot-end", Before: "", Height: 72})

	doc := &document.Document{Blocks: blocks}
	e, tt, _, _ := newChangesTester(doc, false, 900, 500, func(o *Options) {
		o.Slots = slots
	})
	if !e.shouldVirtualize() || !e.hasLazyY {
		t.Fatalf("expected virtualized lazy layout for %d blocks (shouldVirtualize=%v hasLazyY=%v)", numBlocks, e.shouldVirtualize(), e.hasLazyY)
	}

	// Scroll to middle and tail, then materialize all remaining rows so we can
	// verify Fenwick slot shifts match an exact fresh layout with every hint exact.
	midSlot, ok := e.SlotRect("slot-050")
	if !ok {
		t.Fatal("missing slot-050")
	}
	e.Scroll.SetY(max(0, midSlot.Y-80))
	tt.Frame()
	tt.Frame()

	// While scrolled at middle, grow an earlier slot via O(log N) relayoutSlots
	// and verify the visible middle block stays rock-steady on screen.
	midBlockID := blocks[2500].ID
	midRcBefore, _ := e.BlockRect(midBlockID)
	midScreenBefore := midRcBefore.Y - e.Scroll.Y()
	updatedSlots := append([]Slot(nil), slots...)
	updatedSlots[10].Height += 90
	changeOptions(e, func(o *Options) { o.Slots = updatedSlots })
	tt.Frame()
	midRcAfter, _ := e.BlockRect(midBlockID)
	assertNear32(t, "5000-block middle stays steady after earlier slot grows", midRcAfter.Y-e.Scroll.Y(), midScreenBefore, 0.5)

	// Scroll to the end of the 5000-paragraph document.
	e.Scroll.SetY(e.outlineState.scrollMax)
	tt.Frame()
	tt.Frame()

	// Materialize all rows in the virtualized editor, then compare every slot
	// and sampled block position against a fresh complete layout of the same doc.
	allRows := make([]int, len(e.rows))
	for i := range allRows {
		allRows[i] = i
	}
	e.materializeRows(allRows, &e.cacheTheme)
	gotSlots := make([]ui.Rect, len(updatedSlots))
	for i, sl := range updatedSlots {
		rc, ok := e.SlotRect(sl.Key)
		if !ok {
			t.Fatalf("missing materialized slot %s", sl.Key)
		}
		gotSlots[i] = rc
	}
	gotEnd := e.contentEnd
	gotLastBlk, _ := e.BlockRect(blocks[numBlocks-1].ID)

	// Build a reference layout with every exact height hint already populated.
	e.ready = false
	e.layout(e.mount.options)
	allRef := make([]int, len(e.rows))
	for i := range allRef {
		allRef[i] = i
	}
	e.materializeRows(allRef, &e.cacheTheme)

	assertNear32(t, "5000-block contentEnd matches full layout", gotEnd, e.contentEnd, 1.0)
	wantLastBlk, _ := e.BlockRect(blocks[numBlocks-1].ID)
	assertNear32(t, "5000-block last block Y matches full layout", gotLastBlk.Y, wantLastBlk.Y, 1.0)
	for i, sl := range updatedSlots {
		wantRc, ok := e.SlotRect(sl.Key)
		if !ok {
			t.Fatalf("missing ref slot %s", sl.Key)
		}
		assertNear32(t, fmt.Sprintf("slot %s Y", sl.Key), gotSlots[i].Y, wantRc.Y, 1.0)
		assertNear32(t, fmt.Sprintf("slot %s H", sl.Key), gotSlots[i].H, wantRc.H, 0.01)
	}
}

func TestSlotsIncrementalEditsMatchFullRelayout(t *testing.T) {
	runCase := func(t *testing.T, count int) {
		t.Helper()
		blocks := make([]*document.Block, count)
		for i := range blocks {
			blocks[i] = document.NewBlock("paragraph", fmt.Sprintf("Paragraph %d initial line.", i))
		}
		mid := count / 2
		slots := []Slot{
			{Key: "s-head", Before: blocks[0].ID, Height: 44},
			{Key: "s-mid", Before: blocks[mid].ID, Height: 68},
			{Key: "s-tail", Before: "", Height: 52},
		}
		doc := &document.Document{Blocks: blocks}
		e, tt, _, _ := newChangesTester(doc, false, 780, 420, func(o *Options) {
			o.Slots = slots
		})

		// Edit a paragraph BEFORE s-mid so it wraps to multiple lines (incremental relayoutText).
		beforeBlk := blocks[1]
		leafBefore, ok := e.Engine.LeafByID(beforeBlk.ID)
		if !ok {
			t.Fatal("missing leafBefore")
		}
		e.SetSelection(leafBefore.End, leafBefore.End)
		e.ReplaceText(nil, " "+strings.Repeat("wrapping incremental edit text ", 12))
		tt.Frame()

		// Also edit a paragraph AFTER s-mid.
		afterBlk := blocks[mid]
		leafAfter, ok := e.Engine.LeafByID(afterBlk.ID)
		if !ok {
			t.Fatal("missing leafAfter")
		}
		e.SetSelection(leafAfter.End, leafAfter.End)
		e.ReplaceText(nil, " "+strings.Repeat("post-slot wrapping text ", 10))
		tt.Frame()

		// Snapshot incremental geometry.
		incContentEnd := e.contentEnd
		incHeight := e.height
		incSlots := make(map[string]ui.Rect, len(slots))
		for _, sl := range slots {
			rc, ok := e.SlotRect(sl.Key)
			if !ok {
				t.Fatalf("missing incremental slot %s", sl.Key)
			}
			incSlots[sl.Key] = rc
		}
		checkIDs := []string{blocks[0].ID, blocks[1].ID, blocks[2].ID, blocks[mid].ID, blocks[count-1].ID}
		incBlocks := make(map[string]ui.Rect, len(checkIDs))
		for _, id := range checkIDs {
			rc, ok := e.BlockRect(id)
			if !ok {
				t.Fatalf("missing incremental block %s", id)
			}
			incBlocks[id] = rc
		}

		// Force a full fresh layout and compare.
		e.ready = false
		e.layout(e.mount.options)
		assertNear32(t, "contentEnd matches full relayout", incContentEnd, e.contentEnd, 0.5)
		assertNear32(t, "height matches full relayout", incHeight, e.height, 0.5)
		for _, sl := range slots {
			want, ok := e.SlotRect(sl.Key)
			if !ok {
				t.Fatalf("missing full-layout slot %s", sl.Key)
			}
			assertNear32(t, "slot "+sl.Key+" Y", incSlots[sl.Key].Y, want.Y, 0.5)
			assertNear32(t, "slot "+sl.Key+" H", incSlots[sl.Key].H, want.H, 0.01)
		}
		for _, id := range checkIDs {
			want, ok := e.BlockRect(id)
			if !ok {
				t.Fatalf("missing full-layout block %s", id)
			}
			assertNear32(t, "block "+id+" Y", incBlocks[id].Y, want.Y, 0.5)
		}
	}

	t.Run("eager", func(t *testing.T) { runCase(t, 12) })
	t.Run("virtualized", func(t *testing.T) { runCase(t, 900) })
}

// A note that is wider than its cell or column goes on in the next line
// instead of over the text beside it.
func TestNotesStayInNarrowCells(t *testing.T) {
	const head = "| 任务 | 负责人 | 开始 | 结束 | 进度 | 说明 |\n| --- | --- | --- | --- | --- | --- |\n"
	column := func(text string) string {
		return "<div class=\"arcmd-column\">\n\n" + text + "\n\n</div>\n\n"
	}
	columns := func(a, b, c string) string {
		return "\n<div class=\"arcmd-columns\">\n\n" + column(a) + column(b) + column(c) + "</div>\n"
	}
	old := head + "| 内测 | 林夏 | 十月 | 十一月 | 一半 | 没有 |\n" + columns("左边的文字", "中间的文字", "右边的文字")
	new := head + "| 内测 | ***~~林夏~~*** | 十月 | <u>***~~十一月~~***</u> | 一半 | <u>***~~没有~~***</u> |\n" + columns("<u>***~~左边的文字~~***</u>", "<u>***~~中间的文字~~***</u>", "右边的文字")
	more := strings.Repeat("\n一段文字。\n", 900)
	for name, c := range map[string]*Comparison{"page": compareMarkdown(old, new), "long page": compareMarkdown(old+more, new+more)} {
		e, _, _, _ := newChangesTester(c.Doc, false, 700, 900, func(o *Options) { o.Changes = c.Changes })
		wrapped := 0
		for id := range c.Changes.Notes {
			r := e.indexedRow(e.rowIDs[id])
			note, ok := e.rowNotes[id]
			if !ok {
				t.Errorf("%s: no note for %s", name, id)
				continue
			}
			if right, end := r.x+note.rect.X+note.rect.W, r.rect.X+r.rect.W; right > end+.5 {
				t.Errorf("%s: the note of %s ends at %.1f, its cell at %.1f", name, id, right, end)
			}
			if bottom, end := r.y+note.rect.Y+note.rect.H, r.rect.Y+r.rect.H; bottom > end+.5 {
				t.Errorf("%s: the note of %s goes down to %.1f, its cell to %.1f", name, id, bottom, end)
			}
			if len(note.layout.Lines()) > 1 {
				wrapped++
			}
		}
		if wrapped < 3 {
			t.Errorf("%s: only %d notes had to wrap", name, wrapped)
		}
	}
}

// Whatever moves a page's rows down moves the embeds in them, too.
func TestEmbedsMoveWithTheirRows(t *testing.T) {
	embeds := []*document.Block{
		{Kind: "code", ID: "board", Language: "excalidraw", Runs: []document.Run{{Text: `{"type":"excalidraw","elements":[]}`}}},
		{Kind: "image", ID: "board-file", URL: "a.excalidraw.svg"},
		{Kind: "image", ID: "pdf", URL: "a.pdf"},
		{Kind: "image", ID: "book", URL: "a.epub"},
		{Kind: "image", ID: "picture", URL: "a.png"},
		{Kind: "raw", ID: "database", Runs: []document.Run{{Text: FormatDatabaseEmbed(DatabaseEmbedSpec{Target: "Tasks.db.md", Height: 300}, "")}}},
	}
	places := func(t *testing.T, e *Editor) map[string]float32 {
		t.Helper()
		out := map[string]float32{}
		for i := range e.rows {
			r := e.indexedRow(i)
			for name, box := range map[string]ui.Rect{"row": r.rect, "board": r.boardRect, "pdf": r.pdfRect, "book": r.bookRect, "database": r.dbRect} {
				if box.W > 0 {
					out[r.leaf.Block.ID+" "+name] = box.Y
				}
			}
			if r.picture != nil {
				out[r.leaf.Block.ID+" picture"] = r.picture.bounds.Y
			}
		}
		for _, name := range []string{"board board", "board-file board", "pdf pdf", "book book", "database database", "picture picture"} {
			if _, ok := out[name]; !ok {
				t.Fatalf("%s is not on the page", name)
			}
		}
		return out
	}
	for name, count := range map[string]int{"short page": 2, "long page": 900} {
		t.Run(name, func(t *testing.T) {
			first := document.NewBlock("paragraph", "first")
			blocks := append([]*document.Block{first}, embeds...)
			for i := range count {
				blocks = append(blocks, document.NewBlock("paragraph", fmt.Sprintf("Paragraph %d.", i)))
			}
			height := float32(40)
			e, tt, _, _ := newChangesTester((&document.Document{Blocks: blocks}).Clone(), false, 780, 4000, func(o *Options) {
				o.Slots = []Slot{{Key: "slot", Before: first.ID, Height: height}}
			})
			for _, step := range []struct {
				name string
				do   func()
			}{
				{"a taller slot", func() {
					height = 140
					changeOptions(e, func(o *Options) { o.Slots = []Slot{{Key: "slot", Before: first.ID, Height: height}} })
				}},
				{"a longer paragraph", func() {
					e.SetSelection(5, 5)
					e.ReplaceText(nil, strings.Repeat(" more words", 40))
				}},
			} {
				step.do()
				tt.Frame()
				got := places(t, e)
				e.ready = false
				e.layout(e.mount.options)
				for name, want := range places(t, e) {
					if y := got[name]; max(y-want, want-y) > 0.5 {
						t.Errorf("%s: %s is at %.1f, want %.1f", step.name, name, y, want)
					}
				}
			}
		})
	}
}

// A heading between two slots gets its first letter, and loses its last one. Its
// line in the outline goes with the slots around it.
func TestOutlineFollowsTheSlots(t *testing.T) {
	doc := document.New()
	empty, after, later := document.NewBlock("heading", ""), document.NewBlock("paragraph", "after"), document.NewBlock("heading", "Later")
	empty.Level, later.Level = 2, 2
	doc.Blocks = []*document.Block{document.NewBlock("paragraph", "first"), empty, after, later}
	above, below := float32(40), float32(40)
	slots := func(o *Options) {
		o.Slots = []Slot{{Key: "above", Before: empty.ID, Height: above}, {Key: "below", Before: after.ID, Height: below}}
	}
	e, tt, _, _ := newChangesTester(doc, false, 780, 600, slots)
	type line struct {
		text string
		y    float32
	}
	outline := func() (out []line) {
		for j := range e.outline {
			item := e.indexedOutline(j)
			out = append(out, line{item.text, item.y})
		}
		return out
	}
	for _, text := range []string{"New", ""} {
		leaf, _ := e.Engine.LeafByID(empty.ID)
		e.SetSelection(leaf.Start, leaf.End)
		e.ReplaceText(nil, text)
		tt.Frame()
		above, below = above+100, below+30
		changeOptions(e, slots)
		tt.Frame()
		got := outline()
		e.ready = false
		e.layout(e.mount.options)
		if want := outline(); !slices.Equal(got, want) {
			t.Errorf("with the heading %q the outline is %v, want %v", text, got, want)
		}
	}
}

// A slot that comes back below the window begins with its own height, not with
// what it once held.
func TestSlotThatComesBack(t *testing.T) {
	doc := placeTestDoc(60)
	slot := []Slot{{Key: "fit", Before: doc.Blocks[1].ID, Height: 30, Fit: true, Build: func() { ui.Box().Style(s.Height(200)) }}}
	e, tt, _, _ := newChangesTester(doc, false, 900, 300, func(o *Options) { o.Slots = slot })
	tt.Frame()
	tt.Frame()
	if rc, _ := e.SlotRect("fit"); rc.H != 200 {
		t.Fatalf("setup: the slot is %.1f high", rc.H)
	}
	changeOptions(e, func(o *Options) { o.Slots = nil })
	tt.Frame()
	slot[0].Before = doc.Blocks[59].ID
	changeOptions(e, func(o *Options) { o.Slots = slot })
	tt.Frame()
	if rc, _ := e.SlotRect("fit"); rc.H != 30 {
		t.Fatalf("the slot is %.1f high before it shows, want 30", rc.H)
	}
}

func TestSlotsExcludedFromPrintThumbnailAndDocument(t *testing.T) {
	p0 := document.NewBlock("paragraph", "Alpha paragraph above slot.")
	p1 := document.NewBlock("paragraph", "Beta paragraph below slot.")
	p2 := document.NewBlock("paragraph", "Gamma paragraph at the end.")
	doc := &document.Document{Blocks: []*document.Block{p0, p1, p2}}
	slots := []Slot{
		{Key: "slot-marker-xyz", Before: p1.ID, Height: 140},
		{Key: "slot-tail-xyz", Before: "", Height: 120},
	}

	// 1. Pagination (Print / PDF): identical with or without slots.
	pg, th := changesTestPageAndTheme(false)
	eNoSlots := FromDocument(doc.Clone())
	oNoSlots := Options{Theme: th, Page: pg, Width: 760}
	pagesBase := eNoSlots.Paginate(oNoSlots, 220)
	endBase := eNoSlots.contentEnd

	eWithSlots := FromDocument(doc.Clone())
	oWithSlots := Options{Theme: th, Page: pg, Width: 760, Slots: slots}
	pagesSlotted := eWithSlots.Paginate(oWithSlots, 220)
	if len(pagesSlotted) != len(pagesBase) {
		t.Fatalf("Paginate page count with slots = %d, want %d", len(pagesSlotted), len(pagesBase))
	}
	for i := range pagesBase {
		assertNear32(t, fmt.Sprintf("page %d top", i), pagesSlotted[i], pagesBase[i], 0.01)
	}
	assertNear32(t, "Paginate contentEnd ignores slots", eWithSlots.contentEnd, endBase, 0.01)
	if len(eWithSlots.laidSlots) != 0 {
		t.Fatalf("Paginate must not lay out slots, got %d", len(eWithSlots.laidSlots))
	}

	// 2. Thumbnail (StaticPreviewHeight > 0): identical layout and pixels.
	eThumbBase, ttThumbBase, _, _ := newChangesTester(doc.Clone(), false, 720, 320, func(o *Options) {
		o.StaticPreviewHeight = 320
	})
	eThumbSlot, ttThumbSlot, _, _ := newChangesTester(doc.Clone(), false, 720, 320, func(o *Options) {
		o.StaticPreviewHeight = 320
		o.Slots = slots
	})
	assertNear32(t, "thumbnail contentEnd ignores slots", eThumbSlot.contentEnd, eThumbBase.contentEnd, 0.01)
	if len(eThumbSlot.laidSlots) != 0 {
		t.Fatalf("thumbnail must not lay out slots, got %d", len(eThumbSlot.laidSlots))
	}
	if !bytes.Equal(ttThumbBase.Image().Pix, ttThumbSlot.Image().Pix) {
		t.Fatal("thumbnail image with slots differs from baseline without slots")
	}

	// 3. Document content, find, select-all, copy, word count, undo, export, and cross-slot selection.
	e, tt, _, _ := newChangesTester(doc.Clone(), false, 760, 460, func(o *Options) {
		o.Slots = slots
	})
	if len(e.Doc.Blocks) != 3 {
		t.Fatalf("Doc.Blocks mutated by slots: got %d", len(e.Doc.Blocks))
	}
	wantMD := ExportMarkdown(doc)
	if gotMD := ExportMarkdown(e.Doc); gotMD != wantMD {
		t.Fatalf("ExportMarkdown changed with slots:\ngot:  %q\nwant: %q", gotMD, wantMD)
	}
	if e.CanUndo() {
		t.Fatal("adding slots must not create an undo entry")
	}
	wantWords := eNoSlots.wordCount()
	if gotWords := e.wordCount(); gotWords != wantWords {
		t.Fatalf("wordCount with slots = %d, want %d", gotWords, wantWords)
	}
	e.FindText("slot-marker-xyz")
	tt.Frame()
	if total := len(e.find.matches); total != 0 {
		t.Fatalf("find matched slot key: total=%d", total)
	}
	e.closeFind()

	// Two-stage selectAll: first selects the current block, second selects the whole document.
	e.selectAll()
	e.selectAll()
	allText := e.SelectedText()
	if strings.Contains(allText, "slot-marker-xyz") || !strings.Contains(allText, "Alpha") || !strings.Contains(allText, "Gamma") {
		t.Fatalf("unexpected selectAll text: %q", allText)
	}
	var copied string
	e.copySelection(func(s string) { copied = s })
	if strings.Contains(copied, "slot-marker-xyz") || !strings.Contains(copied, "Beta") {
		t.Fatalf("unexpected copied text: %q", copied)
	}

	// Selection can span cleanly across the slot between p0 and p1.
	l0, _ := e.Engine.LeafByID(e.Doc.Blocks[0].ID)
	l1, _ := e.Engine.LeafByID(e.Doc.Blocks[1].ID)
	e.SetSelection(l0.Start+6, l1.Start+4)
	tt.Frame()
	if got := e.SelectedText(); !strings.Contains(got, "paragraph above slot.") || !strings.Contains(got, "Beta") {
		t.Fatalf("cross-slot selection text = %q", got)
	}

	// 4. Empty Changes and empty Slots produce identical layout and pixels.
	ePlain, ttPlain, _, _ := newChangesTester(doc.Clone(), false, 760, 360, nil)
	eEmpty, ttEmpty, _, _ := newChangesTester(doc.Clone(), false, 760, 360, func(o *Options) {
		o.Changes = Changes{}
		o.Slots = nil
	})
	assertNear32(t, "empty contentEnd", eEmpty.contentEnd, ePlain.contentEnd, 0.001)
	assertNear32(t, "empty height", eEmpty.height, ePlain.height, 0.001)
	if !bytes.Equal(ttPlain.Image().Pix, ttEmpty.Image().Pix) {
		t.Fatal("empty Changes and empty Slots altered rendered pixels")
	}
}

func TestSlotControlsClickTabTypeIMEAndReadOnly(t *testing.T) {
	for _, readOnly := range []bool{false, true} {
		name := "editable"
		if readOnly {
			name = "readonly"
		}
		t.Run(name, func(t *testing.T) {
			p0 := document.NewBlock("paragraph", "Top paragraph text.")
			p1 := document.NewBlock("paragraph", "Bottom paragraph text.")
			doc := &document.Document{Blocks: []*document.Block{p0, p1}}
			initialMD := ExportMarkdown(doc)

			clicks := 0
			inputVal := ui.NewSignal("")

			e, tt, _, _ := newChangesTester(doc, false, 820, 420, func(o *Options) {
				o.Slots = []Slot{
					{
						Key:    "action-slot",
						Before: p1.ID,
						Height: 72,
						Build: func() {
							ui.Row().Style(s.Grow(1), s.Gap(8), s.Align(s.Center)).Children(func() {
								ui.Button("Accept Slot").Key("slot-btn").OnClick(func() {
									clicks++
								})
								ui.TextInput(inputVal).Key("slot-input").Label("Slot Note").Style(s.Width(260), s.Height(32))
							})
						},
					},
				}
			})
			e.ReadOnly = readOnly
			tt.Frame()

			// 1. Clicking a button inside the slot invokes its handler without mutating the doc.
			if err := tt.Click("Accept Slot"); err != nil {
				t.Fatalf("click slot button: %v", err)
			}
			tt.Frame()
			if clicks != 1 {
				t.Fatalf("slot button clicks = %d, want 1", clicks)
			}

			// 2. Tab navigation reaches slot controls (from surface in read-only mode,
			// and across controls inside the slot in both modes).
			if readOnly {
				e.Focus()
				tt.Frame()
				e.refused = false
				tt.Key(0, ui.KeyTab)
				tt.Frame()
				if e.refused {
					t.Fatal("Tab in read-only editor with slots triggered read-only refusal instead of moving focus")
				}
				if !tt.Focused("Accept Slot") {
					t.Fatal("Tab from read-only surface did not focus first slot button")
				}
			} else {
				if err := tt.Focus("Accept Slot"); err != nil {
					t.Fatalf("focus slot button: %v", err)
				}
				tt.Frame()
			}

			// Tab from button to TextInput inside the slot.
			tt.Key(0, ui.KeyTab)
			tt.Frame()
			if !tt.Focused("Slot Note") {
				t.Fatal("Tab from slot button did not focus Slot Note input")
			}

			// 3. Typing, editing keys (Space/Backspace/Arrows), and Chinese IME composition
			// go straight to the slot input and are never stolen by the editor.
			e.refused = false
			tt.Type("hi ")
			tt.Compose("zhong", 5)
			tt.Frame()
			st := tt.TextInputState()
			if !st.Active || st.Client == nil {
				t.Fatalf("expected active text input client inside slot, got %+v", st)
			}
			if mr, ok := st.Client.MarkedRange(); !ok || mr.End <= mr.Start {
				t.Fatalf("expected active IME marked range inside slot input, got ok=%v range=%+v", ok, mr)
			}
			if strings.Contains(inputVal.Peek(), "zhong") {
				t.Fatalf("IME preedit committed prematurely into signal: %q", inputVal.Peek())
			}
			if e.Composing() {
				t.Fatal("editor surface unexpectedly received IME composition meant for slot input")
			}
			tt.Type("中文X")
			tt.Key(0, ui.KeyBackspace)
			tt.Key(0, ui.KeyLeft)
			tt.Type("!")
			tt.Key(0, ui.KeyEnter)
			tt.Frame()

			if got := inputVal.Peek(); got != "hi 中!文" {
				t.Fatalf("slot input text = %q, want %q", got, "hi 中!文")
			}
			if e.refused {
				t.Fatal("typing inside slot input set editor read-only refusal")
			}
			if gotMD := ExportMarkdown(e.Doc); gotMD != initialMD {
				t.Fatalf("editor document mutated by slot input:\ngot:  %q\nwant: %q", gotMD, initialMD)
			}
		})
	}
}

func TestSlotControlsStableKeyPreservesFocusTextAndCaret(t *testing.T) {
	p0 := document.NewBlock("paragraph", "Paragraph zero before slot.")
	p1 := document.NewBlock("paragraph", "Paragraph one after slot.")
	p2 := document.NewBlock("paragraph", "Paragraph two at end.")
	doc := &document.Document{Blocks: []*document.Block{p0, p1, p2}}

	buildCount := 0
	var localVal *ui.Signal[string]
	makeStableBuild := func() func() {
		return func() {
			buildCount++
			// Signal lives inside Build so any accidental rebuild wipes typed text.
			localVal = ui.NewSignal("")
			ui.Column().Style(s.Grow(1)).Children(func() {
				ui.TextInput(localVal).Key("keep-input").Label("Keep Input").Style(s.Width(280), s.Height(32))
			})
		}
	}

	e, tt, _, _ := newChangesTester(doc, false, 840, 500, func(o *Options) {
		o.Slots = []Slot{
			{Key: "stable-slot", Before: p1.ID, Height: 56, Build: makeStableBuild()},
		}
	})
	if buildCount != 1 {
		t.Fatalf("initial buildCount = %d, want 1", buildCount)
	}

	if err := tt.Click("Keep Input"); err != nil {
		t.Fatalf("click Keep Input: %v", err)
	}
	tt.Type("KeepMe")
	tt.Key(0, ui.KeyLeft)
	tt.Key(0, ui.KeyLeft) // Caret now sits between "Keep" and "Me".
	tt.Frame()

	// 1. Relayout by editing the paragraph before the slot.
	l0, _ := e.Engine.LeafByID(p0.ID)
	e.SetSelection(l0.End, l0.End)
	e.ReplaceText(nil, " Extra words forcing wrap "+strings.Repeat("word ", 20))
	tt.Frame()

	// 2. Change height with a fresh Build closure under the same Key.
	changeOptions(e, func(o *Options) {
		o.Slots = []Slot{
			{Key: "stable-slot", Before: p1.ID, Height: 112, Build: makeStableBuild()},
		}
	})
	tt.Frame()

	// 3. Insert sibling slots before and after the stable slot.
	changeOptions(e, func(o *Options) {
		o.Slots = []Slot{
			{Key: "sib-before", Before: p0.ID, Height: 40, Build: func() { ui.Text("Before Sibling") }},
			{Key: "stable-slot", Before: p1.ID, Height: 112, Build: makeStableBuild()},
			{Key: "sib-after", Before: "", Height: 40, Build: func() { ui.Text("After Sibling") }},
		}
	})
	tt.Frame()

	// 4. Remove the sibling slot before the stable slot and resize / zoom.
	changeOptions(e, func(o *Options) {
		o.Zoom = 1.5
		o.Slots = []Slot{
			{Key: "stable-slot", Before: p1.ID, Height: 84, Build: makeStableBuild()},
			{Key: "sib-after", Before: "", Height: 40, Build: func() { ui.Text("After Sibling") }},
		}
	})
	tt.Resize(980, 500)
	tt.Frame()

	if buildCount != 1 {
		t.Fatalf("stable slot rebuilt across layout/height/sibling/resize/zoom changes: buildCount=%d", buildCount)
	}
	if !tt.Focused("Keep Input") {
		t.Fatal("stable slot input lost focus after layout/height/sibling changes")
	}

	// Typing now must insert at the preserved mid-string caret position.
	tt.Type("X")
	tt.Frame()
	if got := localVal.Peek(); got != "KeepXMe" {
		t.Fatalf("preserved input text = %q, want %q (caret or text was lost)", got, "KeepXMe")
	}
}

func TestSlotControlsLongDocLazyMountAndFocusedOffscreen(t *testing.T) {
	const numBlocks = 5000
	const numSlots = 100
	blocks := make([]*document.Block, numBlocks)
	for i := range blocks {
		blocks[i] = document.NewBlock("paragraph", fmt.Sprintf("Long doc paragraph %d.", i))
	}

	buildCounts := make([]int, numSlots)
	var draftVal *ui.Signal[string]
	slots := make([]Slot, 0, numSlots)
	for i := range numSlots {
		idx := i
		before := blocks[idx*(numBlocks/numSlots)].ID
		if idx == numSlots-1 {
			before = ""
		}
		slots = append(slots, Slot{
			Key:    fmt.Sprintf("lazy-%03d", idx),
			Before: before,
			Height: 52,
			Build: func() {
				buildCounts[idx]++
				if idx == 1 {
					draftVal = ui.NewSignal("")
					ui.Column().Style(s.Grow(1)).Children(func() {
						ui.TextInput(draftVal).Key("draft-input").Label("Draft Input").Style(s.Width(260), s.Height(32))
					})
					return
				}
				ui.Text(fmt.Sprintf("Lazy Slot %03d", idx))
			},
		})
	}

	doc := &document.Document{Blocks: blocks}
	e, tt, _, _ := newChangesTester(doc, false, 860, 460, func(o *Options) {
		o.Slots = slots
	})

	countBuilt := func() int {
		n := 0
		for _, c := range buildCounts {
			if c > 0 {
				n++
			}
		}
		return n
	}
	initialBuilt := countBuilt()
	if initialBuilt == 0 || initialBuilt >= 15 {
		t.Fatalf("expected only near-viewport slots to build initially, got %d of %d", initialBuilt, numSlots)
	}
	if buildCounts[50] != 0 || buildCounts[99] != 0 {
		t.Fatalf("distant offscreen slots built eagerly: slot50=%d slot99=%d", buildCounts[50], buildCounts[99])
	}

	// Scroll briefly to slot 1 so it mounts, focus its TextInput, and type.
	s1Rc, ok := e.SlotRect("lazy-001")
	if !ok {
		t.Fatal("missing lazy-001")
	}
	e.Scroll.SetY(max(0, s1Rc.Y-60))
	tt.Frame()
	tt.Frame()
	if buildCounts[1] != 1 {
		t.Fatalf("lazy-001 buildCount = %d, want 1", buildCounts[1])
	}
	// Re-scroll to materialized slot Y if height hints refined during scroll.
	s1Rc, _ = e.SlotRect("lazy-001")
	e.Scroll.SetY(max(0, s1Rc.Y-60))
	tt.Frame()
	if err := tt.Click("Draft Input"); err != nil {
		t.Fatalf("click Draft Input (slotRc=%+v scrollY=%.1f): %v", s1Rc, e.Scroll.Y(), err)
	}
	tt.Type("OffscreenDraft")
	tt.Frame()

	// Scroll to the middle and then the very bottom (>100,000px away from slot 1).
	midRc, _ := e.SlotRect("lazy-050")
	e.Scroll.SetY(max(0, midRc.Y-80))
	tt.Frame()
	tt.Frame()
	if buildCounts[50] != 1 {
		t.Fatalf("expected lazy-050 to build when scrolled into view, got %d", buildCounts[50])
	}

	e.Scroll.SetY(e.outlineState.scrollMax)
	tt.Frame()
	tt.Frame()
	if buildCounts[99] != 1 {
		t.Fatalf("expected lazy-099 to build at bottom, got %d", buildCounts[99])
	}
	if totalBuilt := countBuilt(); totalBuilt >= 30 {
		t.Fatalf("too many slots built across jumps: %d of %d", totalBuilt, numSlots)
	}

	// Focused slot 1 must remain mounted, focused, and accept typing while far offscreen.
	if buildCounts[1] != 1 {
		t.Fatalf("focused slot lazy-001 rebuilt while offscreen: count=%d", buildCounts[1])
	}
	if !tt.Focused("Draft Input") {
		t.Fatal("focused slot lost focus when scrolled offscreen")
	}
	tt.Type("!")
	tt.Frame()
	if got := draftVal.Peek(); got != "OffscreenDraft!" {
		t.Fatalf("focused offscreen slot text = %q, want %q", got, "OffscreenDraft!")
	}

	// Blurring slot 1 while still at the bottom lets it unmount cleanly.
	e.Focus()
	tt.Frame()
	tt.Frame()
	if _, found := tt.Find("Draft Input"); found {
		t.Fatal("blurred offscreen slot should unmount once unfocused")
	}
}

func TestSlotControlsTrackScrollZoomWidthFullWidthAndThumbnail(t *testing.T) {
	p0 := document.NewBlock("paragraph", "Heading paragraph above tracked slot.")
	blocks := []*document.Block{p0}
	for i := range 20 {
		blocks = append(blocks, document.NewBlock("paragraph", fmt.Sprintf("Body paragraph %d.", i)))
	}
	doc := &document.Document{Blocks: blocks}

	e, tt, _, _ := newChangesTester(doc, false, 960, 420, func(o *Options) {
		o.Slots = []Slot{
			{
				Key:    "geom-slot",
				Before: blocks[2].ID,
				Height: 64,
				Build: func() {
					ui.Box().Key("geom-inner").Label("Tracked Slot Box").Style(s.Grow(1))
				},
			},
		}
	})

	checkBounds := func(label string) ui.Rect {
		t.Helper()
		surfBounds, ok := tt.Find("文档")
		if !ok {
			t.Fatalf("%s: missing writing surface", label)
		}
		boxBounds, ok := tt.Find("Tracked Slot Box")
		if !ok {
			t.Fatalf("%s: missing Tracked Slot Box", label)
		}
		slotRc, ok := e.SlotRect("geom-slot")
		if !ok {
			t.Fatalf("%s: missing SlotRect", label)
		}
		assertNear32(t, label+" X", boxBounds.X, surfBounds.X+slotRc.X, 1.0)
		assertNear32(t, label+" Y", boxBounds.Y, surfBounds.Y+slotRc.Y, 1.0)
		assertNear32(t, label+" W", boxBounds.W, slotRc.W, 1.0)
		assertNear32(t, label+" H", boxBounds.H, slotRc.H, 1.0)
		return boxBounds
	}

	checkBounds("initial 100%")

	// Scroll down: box moves upward on screen by the scroll amount.
	b0 := checkBounds("before scroll")
	e.Scroll.SetY(80)
	tt.Frame()
	bScrolled := checkBounds("after scroll 80")
	assertNear32(t, "scrolled Y delta", b0.Y-bScrolled.Y, 80, 1.0)
	e.Scroll.SetY(0)
	tt.Frame()

	// Zoom 50%, 100%, 200%.
	for _, z := range []float32{0.5, 1.0, 2.0} {
		changeOptions(e, func(o *Options) {
			o.Zoom = z
			o.FullWidth = false
		})
		tt.Frame()
		b := checkBounds(fmt.Sprintf("zoom %.1f", z))
		assertNear32(t, fmt.Sprintf("zoom %.1f height", z), b.H, 64*z, 1.0)
	}

	// Window resize & FullWidth mode.
	changeOptions(e, func(o *Options) {
		o.Zoom = 1.0
		o.FullWidth = false
	})
	tt.Resize(1320, 420)
	tt.Frame()
	bNorm := checkBounds("wide normal")

	changeOptions(e, func(o *Options) { o.FullWidth = true })
	tt.Frame()
	bFull := checkBounds("wide full-width")
	if bFull.W <= bNorm.W+100 {
		t.Fatalf("mounted slot box did not expand in FullWidth: normal=%.1f full=%.1f", bNorm.W, bFull.W)
	}

	tt.Resize(640, 420)
	tt.Frame()
	bNarrow := checkBounds("narrow full-width")
	if bNarrow.W >= bFull.W-100 {
		t.Fatalf("mounted slot box did not shrink on narrow resize: full=%.1f narrow=%.1f", bFull.W, bNarrow.W)
	}

	// Static thumbnail mode must never call Build.
	thumbBuilt := 0
	_, _, _, _ = newChangesTester(doc.Clone(), false, 720, 320, func(o *Options) {
		o.StaticPreviewHeight = 320
		o.Slots = []Slot{
			{
				Key:    "thumb-slot",
				Before: blocks[1].ID,
				Height: 80,
				Build:  func() { thumbBuilt++ },
			},
		}
	})
	if thumbBuilt != 0 {
		t.Fatalf("thumbnail mode built slot control %d times, want 0", thumbBuilt)
	}
}

// A diagram, a whiteboard in the text and a picture with a caption are tinted
// as a whole when they came or went.
func TestChangeMarksReachWhatIsDrawn(t *testing.T) {
	scene := whiteboard.NewScene()
	scene.Elements = append(scene.Elements, whiteboard.NewElement("rectangle", 20, 20, 120, 60))
	board, err := scene.Encode()
	if err != nil {
		t.Fatal(err)
	}
	picture := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 240, 90)))
	for _, c := range []struct{ name, text string }{
		{"diagram", "```mermaid\ngraph LR\nA --> B\n```"},
		{"whiteboard", "```excalidraw\n" + board + "\n```"},
		{"picture with a caption", "![首页截图](a.png)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := ImportMarkdown("前。\n\n" + c.text + "\n\n后。\n")
			id := doc.Blocks[1].ID
			e, tt, _, _ := newChangesTester(doc, false, 900, 700, func(o *Options) {
				o.LoadImage = func(string) ImageResource {
					return ImageResource{Bitmap: picture, Width: 240, Height: 90, Local: true}
				}
			})
			before := cloneRGBA(tt.Image())
			changeOptions(e, func(o *Options) {
				o.Changes = Changes{Blocks: []ChangeBlock{{BlockID: id, Kind: ChangeAdded}}}
			})
			tt.Frame()
			r := *e.indexedRow(e.rowIDs[id])
			top := r.rect.Y
			if r.picture != nil {
				top = r.picture.bounds.Y
			}
			// The edge of the page beside it, all the way down.
			for y := top + 4; y < r.rect.Y+r.rect.H-12; y += 8 {
				at := ui.Rect{X: r.rect.X + r.rect.W - 4, Y: y - e.Scroll.Y(), W: 2, H: 2}
				if countChangedPixels(before, tt.Image(), at, func(b, a color.RGBA) bool { return a.G > a.R }) == 0 {
					t.Fatalf("not green %.0f below its top, of %.0f", y-top, r.rect.Y+r.rect.H-top)
				}
			}
		})
	}
	t.Run("pictures in a text", func(t *testing.T) {
		doc := ImportMarkdown("看 ![](a.png) 和 ![](b.png) 两张。\n")
		id := doc.Blocks[0].ID
		e, tt, _, _ := newChangesTester(doc, false, 900, 700, func(o *Options) {
			o.LoadImage = func(string) ImageResource {
				return ImageResource{Bitmap: picture, Width: 240, Height: 90, Local: true}
			}
		})
		before := cloneRGBA(tt.Image())
		changeOptions(e, func(o *Options) {
			o.Changes = Changes{Spans: []ChangeSpan{{BlockID: id, Start: 2, End: 3, Kind: ChangeRemoved}, {BlockID: id, Start: 6, End: 7, Kind: ChangeAdded}}}
		})
		tt.Frame()
		r := *e.indexedRow(e.rowIDs[id])
		if len(r.layout.objects) != 2 {
			t.Fatalf("%d pictures", len(r.layout.objects))
		}
		for i, tinted := range []func(b, a color.RGBA) bool{
			func(b, a color.RGBA) bool { return int(a.R)-int(b.R) > int(a.G)-int(b.G)+10 },
			func(b, a color.RGBA) bool { return int(a.G)-int(b.G) > int(a.R)-int(b.R)+10 },
		} {
			at := r.layout.objects[i].imageBounds(r.x, r.y-e.Scroll.Y())
			for name, side := range map[string]ui.Rect{
				"left":   {X: at.X, Y: at.Y + at.H/3, W: 2, H: 8},
				"right":  {X: at.X + at.W - 2, Y: at.Y + at.H/3, W: 2, H: 8},
				"top":    {X: at.X + at.W/2, Y: at.Y, W: 8, H: 2},
				"bottom": {X: at.X + at.W/2, Y: at.Y + at.H - 2, W: 8, H: 2},
			} {
				if countChangedPixels(before, tt.Image(), side, tinted) == 0 {
					t.Errorf("picture %d has no colour at its %s", i, name)
				}
			}
		}
	})
}

// Rows of a long page are laid out as they come into view, which moves what is
// below them. The slots there move along, and a row has room for its note.
func TestSlotsAndNotesOfALongPageWhileScrolling(t *testing.T) {
	doc := &document.Document{}
	notes := map[string]string{}
	for i := range 900 {
		b := document.NewBlock("paragraph", strings.Repeat("一段有好几行的文字，mixed with a few words. ", 1+i%9))
		b.ID = fmt.Sprintf("b%d", i)
		doc.Blocks = append(doc.Blocks, b)
		if i%7 == 3 {
			notes[b.ID] = "说明 " + b.ID
		}
	}
	var slots []Slot
	for i := 5; i < 900; i += 10 {
		key := fmt.Sprintf("slot-%d", i)
		slots = append(slots, Slot{Key: key, Before: fmt.Sprintf("b%d", i), Height: 30, Build: func() { ui.Text(key) }})
	}
	e, tt, _, _ := newChangesTester(doc, false, 900, 700, func(o *Options) {
		o.Slots = slots
		o.Changes = Changes{Notes: notes}
	})
	if !e.shouldVirtualize() {
		t.Fatal("the page is not long enough")
	}
	seen, noted := 0, 0
	for step := range 160 {
		by := float32(260)
		if step == 80 {
			by = 30000 // over many rows nobody has seen, and then back to them
		} else if step > 80 {
			by = -260
		}
		tt.Wheel(ui.Point{X: 450, Y: 350}, 0, by, false, 0)
		if step == 80 {
			tt.Frame() // what comes into view at once is there a frame later
		}
		for _, sl := range slots {
			want, _ := e.SlotRect(sl.Key)
			want.Y -= e.Scroll.Y()
			if want.Y < 0 || want.Y+want.H > 700 {
				continue
			}
			got, ok := tt.Find(sl.Key)
			if !ok || abs32(got.Y-want.Y) > 12 {
				t.Fatalf("step %d: %s is at %v (%v), its place at %v", step, sl.Key, got.Y, ok, want.Y)
			}
			seen++
		}
		for id := range notes {
			r := e.indexedRow(e.rowIDs[id])
			if y := r.rect.Y - e.Scroll.Y(); y < 0 || y+r.rect.H > 700 {
				continue
			}
			note, ok := e.rowNotes[id]
			if !ok || r.y+note.rect.Y+note.rect.H > r.rect.Y+r.rect.H {
				t.Fatalf("step %d: the note of %s is at %+v (%v) in %+v", step, id, note.rect, ok, r.rect)
			}
			noted++
		}
		tt.Frame()
		tt.Frame()
		if got, want := e.Scroll.Track().MaxY(), e.scrollContentHeight(false)-e.viewport; abs32(got-want) > 1 {
			t.Fatalf("step %d: the page scrolls as far as %v, its end is at %v", step, got, want)
		}
	}
	if seen < 100 || noted < 100 {
		t.Fatalf("only %d slots and %d notes were in view", seen, noted)
	}
}

// Tab leaves a page that only shows what changed. A locked document keeps it.
func TestTabLeavesAPageThatOnlyShows(t *testing.T) {
	for _, shows := range []bool{true, false} {
		e := New("one\n\ntwo")
		e.ReadOnly = true
		tt := ui.NewTester(func() {
			c := ui.Current()
			View(e, Options{Width: 900, Theme: c.Theme(), HideReadOnlyNotice: shows})
			ui.Button("after")
		}, 900, 650)
		tt.Frame()
		focus(e, tt)
		if !e.focused {
			t.Fatal("the page did not take the keyboard")
		}
		tt.Key(0, ui.KeyTab)
		tt.Frame()
		if e.focused == shows {
			t.Errorf("only shows: %v, but focused after Tab: %v", shows, e.focused)
		}
	}
}
