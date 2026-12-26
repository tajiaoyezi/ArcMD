package pdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
)

func TestWriterVectorStreamImagesAndValidation(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 40, 60))
	for y := range 60 {
		for x := range 40 {
			img.SetRGBA(x, y, color.RGBA{R: 20, G: 40, B: 60, A: 255})
		}
	}
	var out bytes.Buffer
	w := NewWriter(&out, "计划 🚀")
	for i := range 2 {
		before := out.Len()
		vp := w.NewVectorPage(A4Width, A4Height)
		vp.DrawImage(img, 48, 48, 120, 180, 0)
		vp.DrawText(fmt.Sprintf("Page %d 中 🚀", i+1), 48, 260, 200, 14, TextStyle{Family: FontSans}, [4]uint8{0, 0, 0, 255})
		if err := w.FinishVectorPage(vp); err != nil {
			t.Fatal(err)
		}
		if out.Len() <= before {
			t.Fatal("page was buffered until close")
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	s := out.String()
	for _, want := range []string{"%PDF-1.4", "/Count 2", "/MediaBox [0 0 595.28 841.89]", "/DCTDecode", "<FEFF8BA152120020D83DDE80>", "D83DDE80", "%%EOF"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}

	// Verify xref table integrity for every object ID.
	xref := strings.Index(s, "\nxref\n") + 1
	lines := strings.Split(s[xref:], "\n")[2:]
	for i := 1; i < len(w.offsets); i++ {
		var off int
		if _, err := fmtSscan(lines[i], &off); err != nil {
			t.Fatal(err)
		}
		if off <= 0 || !strings.HasPrefix(s[off:], itoa(i)+" 0 obj") {
			t.Errorf("object %d not at %d", i, off)
		}
	}

	// Empty writer and failing writer report errors cleanly.
	var empty bytes.Buffer
	if err := NewWriter(&empty, "").Close(); err == nil {
		t.Error("closed writer with no pages without error")
	}
	fw := NewWriter(failingWriter{}, "fail")
	vp := fw.NewVectorPage(100, 100)
	vp.FillRect(0, 0, 50, 50, 0, [4]uint8{0, 0, 0, 255})
	if err := fw.FinishVectorPage(vp); err == nil {
		t.Fatal("write failure hidden")
	}
}

func fmtSscan(s string, off *int) (int, error) {
	n, err := strconv.Atoi(strings.Fields(s)[0])
	*off = n
	return 1, err
}
func itoa(n int) string { return fmt.Sprint(n) }

type failingWriter struct{}

func TestSelectedFontFacePreservesItalicAndFallback(t *testing.T) {
	regular := &faceEntry{family: FontBody}
	italic := &faceEntry{family: FontBody, italic: true}
	fm := &fontManager{regFaces: []*faceEntry{regular, italic}}
	if got := fm.candidatesFor(TextStyle{Family: FontBody, Italic: true}); len(got) != 2 || got[0] != italic {
		t.Fatalf("italic face lost to regular: %+v", got)
	}
	fm.baseUsed = map[string]int{}
	_, name, _ := fm.base14For(TextStyle{Family: FontCode}, func() int { return 1 })
	if name != "Courier" {
		t.Fatalf("missing code font did not fall back to monospace: %s", name)
	}
}

func (failingWriter) Write([]byte) (int, error) { return 0, fmt.Errorf("disk full") }

func TestVectorPDFOutlinesLinksAndType3(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out, "Vector Spec")
	w.ReservePages(2)
	w.SetOutlines([]OutlineItem{
		{Title: "Introduction", Page: 0, Y: 48, Level: 1},
		{Title: "Details", Page: 1, Y: 72, Level: 2},
	})

	p0 := w.NewVectorPage(A4Width, A4Height)
	p0.FillRect(48, 48, 499, 32, 6, [4]uint8{240, 245, 255, 255})
	p0.StrokeRect(48, 48, 499, 32, 6, 1, [4]uint8{30, 80, 180, 255}, false)
	p0.DrawText("Introduction Title 中文测试", 58, 70, 260, 16, TextStyle{Family: FontSans, Bold: true}, [4]uint8{20, 20, 20, 255})
	p0.AddLinkURI(58, 90, 140, 18, "https://example.com/spec")
	p0.AddLinkDest(58, 120, 120, 18, 1, 72)
	if err := w.FinishVectorPage(p0); err != nil {
		t.Fatal(err)
	}

	p1 := w.NewVectorPage(A4Width, A4Height)
	p1.DrawText("Monospace code := 42", 58, 72, 200, 12, TextStyle{Family: FontMono}, [4]uint8{30, 30, 30, 255})
	p1.DrawCircle(120, 140, 20, [4]uint8{200, 220, 255, 200}, [4]uint8{20, 60, 180, 255}, 1.5)
	if err := w.FinishVectorPage(p1); err != nil {
		t.Fatal(err)
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	s := out.String()
	for _, want := range []string{"/Outlines", "/PageMode /UseOutlines", "/Subtype /Link", "/URI (https://example.com/spec)", "/Dest [", "/Filter /FlateDecode", "/Subtype /Type3", "/ToUnicode"} {
		if !strings.Contains(s, want) {
			t.Errorf("vector PDF missing %q", want)
		}
	}
	if strings.Contains(s, "/DCTDecode") {
		t.Errorf("expected no full-page JPEG raster stream on pure vector PDF pages")
	}

	// Verify xref table integrity for every object ID.
	xref := strings.Index(s, "\nxref\n") + 1
	lines := strings.Split(s[xref:], "\n")[2:]
	for i := 1; i < len(w.offsets); i++ {
		if !strings.HasPrefix(lines[i], "0") {
			t.Fatalf("invalid xref entry %d: %q", i, lines[i])
		}
		var off int
		if _, err := fmtSscan(lines[i], &off); err != nil {
			t.Fatal(err)
		}
		if off <= 0 || !strings.HasPrefix(s[off:], itoa(i)+" 0 obj") {
			t.Errorf("object %d offset %d mismatch: got %q", i, off, s[off:min(len(s), off+24)])
		}
	}
}

func TestItalicMathFallsBackToEmbeddedUprightOutline(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out, "Math fallback")
	w.fm.sysFaces = nil // No installed font may hide a missing embedded outline.
	w.RegisterFontData(FontMath, false, false, goregular.TTF)
	w.RegisterFontData(FontMath, true, false, gobold.TTF)
	for _, bold := range []bool{false, true} {
		upright, ok := w.fm.resolveRune('Ω', 'Ω', TextStyle{Family: FontMath, Bold: bold}, w.allocID)
		if !ok {
			t.Fatal("missing reference glyph")
		}
		italic, ok := w.fm.resolveRune('Ω', 'Ω', TextStyle{Family: FontMathItalic, Bold: bold, Italic: true}, w.allocID)
		if !ok || italic != upright || !bytes.Contains(italic.subset.glyphs[italic.code-1].stream, []byte("h f\n")) {
			t.Errorf("bold=%v: italic math did not embed the matching upright outline", bold)
		}
	}
}

func TestMappedGlyphSharesOutlineButNotUnicode(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out, "Mapped glyph")
	w.fm.sysFaces = nil
	w.RegisterFontData(FontMath, false, false, goregular.TTF)
	p := w.NewVectorPage(A4Width, A4Height)
	style := TextStyle{Family: FontMath}
	ink := [4]uint8{0, 0, 0, 255}
	p.DrawText("A", 50, 100, 0, 16, style, ink)
	p.DrawMappedGlyph('A', '∉', 70, 100, 16, style, ink)
	if len(w.fm.subsets) != 1 {
		t.Fatal("expected a Type 3 font subset")
	}
	glyphs := w.fm.subsets[0].glyphs
	if len(glyphs) != 2 || glyphs[0].unicode != "A" || glyphs[1].unicode != "∉" ||
		glyphs[0].width != glyphs[1].width || !bytes.Equal(glyphs[0].stream, glyphs[1].stream) {
		t.Fatalf("expected two Unicode mappings for the same outline, got %+v", glyphs)
	}
	if err := w.FinishVectorPage(p); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRegisteredBoldFontSelection(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out, "Bold Math")
	w.RegisterFontData(FontMath, false, false, goregular.TTF)
	w.RegisterFontData(FontMath, true, false, gobold.TTF)
	p := w.NewVectorPage(A4Width, A4Height)
	p.DrawText("Z", 50, 100, 0, 16, TextStyle{Family: FontMath, Bold: false}, [4]uint8{0, 0, 0, 255})
	p.DrawText("Z", 80, 100, 0, 16, TextStyle{Family: FontMath, Bold: true}, [4]uint8{0, 0, 0, 255})
	if err := w.FinishVectorPage(p); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if len(w.fm.subsets) == 0 || len(w.fm.subsets[0].glyphs) != 2 {
		t.Fatalf("expected 2 distinct Type 3 glyphs for regular and bold registered faces, got subsets=%+v", w.fm.subsets)
	}
	g0, g1 := w.fm.subsets[0].glyphs[0], w.fm.subsets[0].glyphs[1]
	if bytes.Equal(g0.stream, g1.stream) {
		t.Fatal("bold glyph reused regular outline stream")
	}
	s := out.String()
	for _, want := range []string{"/g01", "/g02"} {
		if !strings.Contains(s, want) {
			t.Fatalf("vector PDF missing Type 3 glyph %q", want)
		}
	}
}

func TestVectorPDFMathTzGuardrails(t *testing.T) {
	render := func(targetW float64) string {
		var out bytes.Buffer
		w := NewWriter(&out, "Math Tz")
		w.fm.sysFaces = nil
		w.RegisterFontData(FontMath, false, false, goregular.TTF)
		p := w.NewVectorPage(A4Width, A4Height)
		p.DrawText("x", 50, 100, targetW, 16, TextStyle{Family: FontMath}, [4]uint8{0, 0, 0, 255})
		if err := w.FinishVectorPage(p); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	// Extreme target widths should fall back to unscaled 100.00 Tz.
	if s := render(500); !strings.Contains(s, "100.00 Tz") {
		t.Fatalf("expected extreme large math targetW to stay at 100.00 Tz, got stream without it")
	}
	if s := render(0.5); !strings.Contains(s, "100.00 Tz") {
		t.Fatalf("expected extreme small math targetW to stay at 100.00 Tz, got stream without it")
	}
}

func TestBodyLatinFontPrecedesBodyFont(t *testing.T) {
	fm := &fontManager{}
	latin := &faceEntry{family: FontBodyLatin}
	body := &faceEntry{family: FontBody}
	sysCJK := &faceEntry{family: FontSans, cjk: true, score: 100}
	fm.regFaces = append(fm.regFaces, body, latin)
	fm.sysFaces = append(fm.sysFaces, sysCJK)
	gotLatin := fm.candidatesForRune(TextStyle{Family: FontBody}, 'Z')
	if len(gotLatin) != 3 || gotLatin[0] != latin || gotLatin[1] != body || gotLatin[2] != sysCJK {
		t.Fatalf("candidatesForRune FontBody Latin order = %+v, want [latin body sys]", gotLatin)
	}
	gotCJK := fm.candidatesForRune(TextStyle{Family: FontBody}, '中')
	if len(gotCJK) != 3 || gotCJK[0] != body || gotCJK[1] != sysCJK || gotCJK[2] != latin {
		t.Fatalf("candidatesForRune FontBody CJK order = %+v, want [body sys latin]", gotCJK)
	}

	renderGlyphs := func(withLatin bool, sample string) map[string][]byte {
		var buf bytes.Buffer
		w := NewWriter(&buf, "Latin Isolation")
		w.fm.sysFaces = nil
		w.RegisterFontData(FontBody, false, false, goregular.TTF)
		if withLatin {
			w.RegisterFontData(FontBodyLatin, false, false, gobold.TTF)
		}
		p := w.NewVectorPage(A4Width, A4Height)
		p.DrawText(sample, 50, 100, 0, 16, TextStyle{Family: FontBody}, [4]uint8{0, 0, 0, 255})
		if err := w.FinishVectorPage(p); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		out := map[string][]byte{}
		for _, sub := range w.fm.subsets {
			for _, g := range sub.glyphs {
				out[g.unicode] = g.stream
			}
		}
		return out
	}

	// Both goregular and gobold cover Latin 'Z' and non-Latin Cyrillic 'Ж'.
	// FontBodyLatin must override 'Z' while leaving 'Ж' on FontBody.
	withLatin := renderGlyphs(true, "ZЖ")
	bodyOnly := renderGlyphs(false, "ZЖ")
	if len(withLatin["Z"]) == 0 || len(bodyOnly["Z"]) == 0 || len(withLatin["Ж"]) == 0 || len(bodyOnly["Ж"]) == 0 {
		t.Fatalf("expected Type 3 outlines for both Z and Ж: withLatin=%d/%d bodyOnly=%d/%d",
			len(withLatin["Z"]), len(withLatin["Ж"]), len(bodyOnly["Z"]), len(bodyOnly["Ж"]))
	}
	if bytes.Equal(withLatin["Z"], bodyOnly["Z"]) {
		t.Fatal("FontBodyLatin did not override FontBody outline for Latin 'Z'")
	}
	if !bytes.Equal(withLatin["Ж"], bodyOnly["Ж"]) {
		t.Fatal("FontBodyLatin hijacked non-Latin glyph 'Ж' away from FontBody")
	}
}

func TestWindowsFontFilesKeepTheirStyle(t *testing.T) {
	files := []struct {
		name         string
		bold, italic bool
	}{
		{"segoeui.ttf", false, false}, {"segoeuib.ttf", true, false}, {"segoeuii.ttf", false, true}, {"segoeuiz.ttf", true, true},
		{"segoeuil.ttf", false, false}, {"segoeuisl.ttf", false, false},
		{"msyh.ttc", false, false}, {"msyhbd.ttc", true, false}, {"msyhl.ttc", false, false},
		{"Deng.ttf", false, false}, {"Dengb.ttf", true, false}, {"Dengl.ttf", false, false},
		{"arial.ttf", false, false}, {"arialbd.ttf", true, false}, {"ariali.ttf", false, true}, {"arialbi.ttf", true, true},
		{"times.ttf", false, false}, {"timesbd.ttf", true, false}, {"timesi.ttf", false, true}, {"timesbi.ttf", true, true},
		{"georgiab.ttf", true, false}, {"consolab.ttf", true, false}, {"consolai.ttf", false, true}, {"consolaz.ttf", true, true},
		// SimSun-ExtB is a regular face with more characters.
		{"simsun.ttc", false, false}, {"simsunb.ttf", false, false},
		{"Arial Bold.ttf", true, false}, {"Arial Bold Italic.ttf", true, true}, {"NotoSansCJK-Regular.ttc", false, false},
	}
	fm := &fontManager{}
	for _, f := range files {
		c, ok := classifyFontFile(f.name)
		if !ok {
			t.Fatalf("%s was not recognized", f.name)
		}
		if c.bold != f.bold || c.italic != f.italic {
			t.Errorf("%s: bold %v italic %v, want %v %v", f.name, c.bold, c.italic, f.bold, f.italic)
		}
		fm.sysFaces = append(fm.sysFaces, &faceEntry{path: c.path, family: c.family, bold: c.bold, italic: c.italic, cjk: c.cjk, score: c.score})
	}
	for _, style := range []TextStyle{{}, {Bold: true}, {Family: FontSerif, Bold: true}, {Family: FontMono, Bold: true}, {Italic: true}, {Bold: true, Italic: true}} {
		for _, r := range "A字" {
			if fe := fm.candidatesForRune(style, r)[0]; fe.bold != style.Bold || fe.italic != style.Italic {
				t.Errorf("%+v %c starts with %s", style, r, fe.path)
			}
		}
	}
}

func TestDrawTextProseRatioScalesDownWithoutStretchingWideBoxes(t *testing.T) {
	render := func(targetW float64) string {
		var out bytes.Buffer
		w := NewWriter(&out, "Prose Tz")
		w.fm.sysFaces = nil
		w.RegisterFontData(FontSans, false, false, goregular.TTF)
		p := w.NewVectorPage(A4Width, A4Height)
		p.DrawText("MM", 50, 100, targetW, 16, TextStyle{Family: FontSans}, [4]uint8{0, 0, 0, 255})
		if err := w.FinishVectorPage(p); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	// Measure natural width of "MM" in goregular at 16pt.
	var probe bytes.Buffer
	pw := NewWriter(&probe, "probe")
	pw.fm.sysFaces = nil
	pw.RegisterFontData(FontSans, false, false, goregular.TTF)
	ref, ok := pw.fm.resolveRune('M', 'M', TextStyle{Family: FontSans}, pw.allocID)
	if !ok {
		t.Fatal("failed to resolve M")
	}
	natW := 2 * ref.width * 16

	// Ratio ~0.59 (like squeezed CJK brackets) must scale down rather than drop to 100% and overlap.
	if s := render(natW * 0.59); strings.Contains(s, "100.00 Tz") {
		t.Fatalf("expected 0.59 ratio prose text to scale down, got unscaled 100.00 Tz")
	}
	// Container widths wider than 1.08x must stay unstretched at 100.00 Tz.
	if s := render(natW * 2.5); !strings.Contains(s, "100.00 Tz") {
		t.Fatalf("expected wide container prose text to stay at 100.00 Tz")
	}
}

func TestDrawPositionedTextFitsTightSlotsAndBridgesPadding(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out, "Positioned")
	w.fm.sysFaces = nil
	w.RegisterFontData(FontSans, false, false, goregular.TTF)
	refW, ok := w.fm.resolveRune('W', 'W', TextStyle{Family: FontSans}, w.allocID)
	if !ok {
		t.Fatal("resolve W failed")
	}
	// Reset writer cleanly for actual emission test.
	out.Reset()
	w = NewWriter(&out, "Positioned")
	w.fm.sysFaces = nil
	w.RegisterFontData(FontSans, false, false, goregular.TTF)
	p := w.NewVectorPage(A4Width, A4Height)
	const size = 16.0
	tightW := refW.width * size * 0.60
	paddedW := refW.width*size + 5.0
	p.DrawPositionedText([]TextRun{
		{Text: "W", X: 50, W: tightW, BaselineY: 100},
		{Text: "A", X: 50 + tightW, W: paddedW, BaselineY: 100},
		{Text: "B", X: 50 + tightW + paddedW, W: size, BaselineY: 100},
	}, 100, size, TextStyle{Family: FontSans}, [4]uint8{0, 0, 0, 255})

	stream := p.stream.String()
	if strings.Contains(stream, "100.00 Tz\n/VF1 16.000 Tf <01>") {
		t.Fatalf("tightly squeezed W should not render at unscaled 100.00 Tz:\n%s", stream)
	}
	if !strings.Contains(stream, " Tc\n") {
		t.Fatalf("expected Tc character spacing to bridge extra slot padding:\n%s", stream)
	}
	if err := w.FinishVectorPage(p); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

// Editor text is laid out with a Latin face, so Latin letters taken from a CJK
// face have other advances and sit unevenly in their slots.
func TestLatinRunesPreferLatinSystemFaces(t *testing.T) {
	var fm fontManager
	for _, p := range []string{"simhei.ttf", "Hiragino Sans GB.ttc", "msyh.ttc", "msyhbd.ttc", "NotoSerifCJK-Regular.ttc", "Helvetica.ttc", "Arial Bold.ttf", "Times New Roman.ttf"} {
		c, ok := classifyFontFile(p)
		if !ok {
			t.Fatalf("%s was not classified", p)
		}
		fm.sysFaces = append(fm.sysFaces, &faceEntry{path: c.path, family: c.family, bold: c.bold, italic: c.italic, cjk: c.cjk, score: c.score})
	}
	for _, style := range []TextStyle{{Family: FontSans}, {Family: FontSans, Bold: true}, {Family: FontBody}, {Family: FontSerif}} {
		for _, r := range "Wm1.é" {
			if fe := fm.candidatesForRune(style, r)[0]; fe.cjk || fe.bold != style.Bold {
				t.Errorf("%q in %+v uses %s", r, style, fe.path)
			}
		}
		if fe := fm.candidatesForRune(style, '中')[0]; !fe.cjk || fe.bold != style.Bold {
			t.Errorf("CJK in %+v uses %s", style, fe.path)
		}
	}
}

func TestSplitConsecutiveNarrowType3GlyphsForCopyExtraction(t *testing.T) {
	var buf bytes.Buffer
	w := NewWriter(&buf, "Narrow Repeat")
	w.fm.sysFaces = nil
	w.RegisterFontData(FontSans, false, false, goregular.TTF)
	p := w.NewVectorPage(A4Width, A4Height)
	const size = 12.0
	p.DrawText("will", 50, 100, 0, size, TextStyle{Family: FontSans}, [4]uint8{0, 0, 0, 255})
	streamDraw := p.stream.String()
	// In goregular, 'l' is narrow (< 0.35 em), so "ll" must split across two Tj
	// operators rather than emitting <0303> inside one Tj.
	if strings.Count(streamDraw, "> Tj\n") < 2 {
		t.Fatalf("expected DrawText to split consecutive narrow 'll' across separate Tj calls:\n%s", streamDraw)
	}

	p.stream.Reset()
	refW, _ := w.fm.resolveRune('w', 'w', TextStyle{Family: FontSans}, w.allocID)
	refI, _ := w.fm.resolveRune('i', 'i', TextStyle{Family: FontSans}, w.allocID)
	refL, _ := w.fm.resolveRune('l', 'l', TextStyle{Family: FontSans}, w.allocID)
	x := 50.0
	runs := []TextRun{
		{Text: "w", X: x, W: refW.width * size, BaselineY: 100},
	}
	x += refW.width * size
	runs = append(runs, TextRun{Text: "i", X: x, W: refI.width * size, BaselineY: 100})
	x += refI.width * size
	runs = append(runs, TextRun{Text: "l", X: x, W: refL.width * size, BaselineY: 100})
	x += refL.width * size
	runs = append(runs, TextRun{Text: "l", X: x, W: refL.width * size, BaselineY: 100})
	p.DrawPositionedText(runs, 100, size, TextStyle{Family: FontSans}, [4]uint8{0, 0, 0, 255})
	streamPos := p.stream.String()
	if strings.Count(streamPos, "> Tj\n") < 2 {
		t.Fatalf("expected DrawPositionedText to split consecutive narrow 'll' across separate Tj calls:\n%s", streamPos)
	}
	if err := w.FinishVectorPage(p); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSyntheticObliqueWhenItalicFaceMissing(t *testing.T) {
	render := func(withItalicFace bool, family FontFamily, positioned bool) string {
		var buf bytes.Buffer
		w := NewWriter(&buf, "Oblique")
		w.fm.sysFaces = nil
		w.RegisterFontData(family, false, false, goregular.TTF)
		if withItalicFace {
			w.RegisterFontData(family, false, true, gobold.TTF)
		}
		p := w.NewVectorPage(A4Width, A4Height)
		st := TextStyle{Family: family, Italic: true}
		if positioned {
			p.DrawPositionedText([]TextRun{{Text: "A", X: 50, W: 10, BaselineY: 100}}, 100, 12, st, [4]uint8{0, 0, 0, 255})
		} else {
			p.DrawText("A", 50, 100, 0, 12, st, [4]uint8{0, 0, 0, 255})
		}
		return p.stream.String()
	}

	for _, positioned := range []bool{false, true} {
		// Missing italic face for prose synthesizes a 12-degree oblique matrix.
		if s := render(false, FontBody, positioned); !strings.Contains(s, "1 0 0.2126 1 ") {
			t.Fatalf("positioned=%v: expected synthetic oblique Tm when italic face missing:\n%s", positioned, s)
		}
		// Genuine italic face uses normal upright Tm without extra shear.
		if s := render(true, FontBody, positioned); strings.Contains(s, "0.2126") {
			t.Fatalf("positioned=%v: genuine italic face must not receive extra oblique shear:\n%s", positioned, s)
		}
		// Math italic fallback to upright math (e.g. uppercase Greek) stays upright.
		if s := render(false, FontMathItalic, positioned); strings.Contains(s, "0.2126") {
			t.Fatalf("positioned=%v: FontMathItalic fallback must not apply prose oblique shear:\n%s", positioned, s)
		}
	}
}

func TestClassifyCollectionSubface(t *testing.T) {
	cases := []struct {
		full, sub    string
		bold, italic bool
		wantOK       bool
	}{
		{"Hiragino Sans GB W3", "W3", false, false, true},
		{"Hiragino Sans GB W6", "W6", true, false, true},
		{".Hiragino Sans GB Interface W6", "Bold", false, false, false},
		{"Helvetica", "Regular", false, false, true},
		{"Helvetica Bold", "Bold", true, false, true},
		{"Helvetica Oblique", "Oblique", false, true, true},
		{"Helvetica Bold Oblique", "Bold Oblique", true, true, true},
		{"Helvetica Light", "Light", false, false, false},
		{"Songti SC Black", "Black", false, false, false},
		{"Songti SC Regular", "Regular", false, false, true},
		{"Songti SC Bold", "Bold", true, false, true},
		{"Arial Hebrew", "Regular", false, false, false},
	}
	for _, tc := range cases {
		bold, italic, _, ok := classifyCollectionSubface(tc.full, tc.sub, false, false)
		if ok != tc.wantOK || (ok && (bold != tc.bold || italic != tc.italic)) {
			t.Errorf("classifyCollectionSubface(%q, %q) = (bold=%v, italic=%v, ok=%v), want (bold=%v, italic=%v, ok=%v)",
				tc.full, tc.sub, bold, italic, ok, tc.bold, tc.italic, tc.wantOK)
		}
	}
}

func TestPositionedTextReusesPaddedGlyphs(t *testing.T) {
	var out bytes.Buffer
	w := NewWriter(&out, "Positioned advances")
	w.fm.sysFaces = nil
	w.RegisterFontData(FontSans, false, false, goregular.TTF)
	style := TextStyle{Family: FontSans}
	hyphen, ok := w.fm.resolveRune('-', '-', style, w.allocID)
	if !ok {
		t.Fatal("missing hyphen")
	}
	p := w.NewVectorPage(A4Width, A4Height)
	const size = 16.0
	for _, gap := range []float64{2.25, 2.5} {
		width := hyphen.width*size + gap
		p.DrawPositionedText([]TextRun{
			{Text: "-", X: 40, W: width},
			{Text: "S", X: 40 + width, W: size},
		}, 100, size, style, [4]uint8{0, 0, 0, 255})
	}
	glyphs := hyphen.subset.glyphs
	if len(glyphs) != 3 {
		t.Fatalf("want two outlines and a shared padded hyphen, got %d glyphs", len(glyphs))
	}
	original, padded := glyphs[0], glyphs[2]
	if padded.unicode != "-" || !bytes.Equal(original.stream, padded.stream) || padded.width-original.width != 125 {
		t.Fatal("padding should change only the advance by 1/8 em")
	}
	stream := p.stream.String()
	for _, tc := range []string{"0.250 Tc", "0.500 Tc"} {
		if !strings.Contains(stream, tc) {
			t.Errorf("missing residual spacing %q:\n%s", tc, stream)
		}
	}
	if err := w.FinishVectorPage(p); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestCJKFontPickPrefersRegular(t *testing.T) {
	for _, family := range []string{"MiSans", "SourceHanSansSC", "SourceHanSerifSC"} {
		regular, ok := classifyFontFile(family + "-Regular.otf")
		if !ok || !regular.cjk {
			t.Fatalf("%s is not recognized as a CJK font", family)
		}
		if serif := family == "SourceHanSerifSC"; (regular.family == FontSerif) != serif {
			t.Errorf("%s: family %v", family, regular.family)
		}
		// These sort ahead of Regular by file name, so they must score lower.
		for _, weight := range []string{"ExtraLight", "Light", "Normal", "Thin"} {
			c, ok := classifyFontFile(family + "-" + weight + ".otf")
			if !ok || c.score >= regular.score {
				t.Errorf("%s-%s: score %d, Regular %d", family, weight, c.score, regular.score)
			}
		}
	}
}
