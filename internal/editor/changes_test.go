package editor

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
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
	topY, botY, firstH := codeLogicalLineSpan(&rWrap, starts, rWrap.layout.Lines(), 2, 22)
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
	top3, _, h3 := codeLogicalLineSpan(&rWrap, starts, rWrap.layout.Lines(), 3, 22)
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
	topNW, _, hNW := codeLogicalLineSpan(&rNW, startsNW, rNW.layout.Lines(), 2, 22)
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
	}
}
