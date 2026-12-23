package editor

import (
	"bytes"
	"image"
	"image/color"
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
