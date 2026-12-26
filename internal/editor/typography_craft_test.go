package editor

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestVisualAutoSpaceLosslessAndTagIntact(t *testing.T) {
	src := "已导出3个PNG文件 #前端React"
	edOn := New(src)
	edOff := New(src)

	theme := ui.LightTheme()
	edOn.layout(Options{Width: 900, Theme: theme, FontSize: 16})
	edOff.layout(Options{Width: 900, Theme: theme, FontSize: 16, NoVisualAutoSpace: true})

	wOn, _ := edOn.rows[0].layout.Size()
	wOff, _ := edOff.rows[0].layout.Size()
	// "已导出|3|个|PNG|文件" has 4 CJK-Latin boundaries -> 4 * (0.125 * 16) = 8 DIP wider.
	// "#前端React" is a padded tag badge and must not split mid-pill.
	if diff := wOn - wOff; diff < 7.5 || diff > 8.5 {
		t.Fatalf("visual autospace width delta = %v (on=%v, off=%v); want ~8", diff, wOn, wOff)
	}
	if got := strings.TrimSpace(ExportMarkdown(edOn.Doc)); got != src {
		t.Fatalf("Markdown mutated by visual autospace: got %q, want %q", got, src)
	}
}

func TestJustifyRoundTripAndParagraphIndent(t *testing.T) {
	para := "Keep a copy of this folder on your device. Changes will sync automatically when you go online and stay available offline across every workspace."
	ed := New(para)
	ed.Engine.Align("justify")

	md := ExportMarkdown(ed.Doc)
	if !strings.Contains(md, `align="justify"`) {
		t.Fatalf("expected align=\"justify\" in Markdown, got: %s", md)
	}
	reloaded := New(md)
	if len(reloaded.Doc.Blocks) != 1 || reloaded.Doc.Blocks[0].Align != "justify" {
		t.Fatalf("justify did not round-trip: %+v", reloaded.Doc.Blocks)
	}
	htmlOut := ExportHTML(reloaded.Doc)
	if !strings.Contains(htmlOut, "text-align:justify") {
		t.Fatalf("expected text-align:justify in HTML export, got: %s", htmlOut)
	}

	theme := ui.LightTheme()
	reloaded.layout(Options{Width: 520, Theme: theme, FontSize: 16, ParagraphIndent: true})
	lines := reloaded.rows[0].layout.Lines()
	if len(lines) < 2 {
		t.Fatalf("expected wrapped lines, got %d", len(lines))
	}
	if lines[0].Rect.X < 31.5 || lines[0].Rect.X > 32.5 {
		t.Fatalf("first line indent X = %v; want 32 (2em at 16px)", lines[0].Rect.X)
	}
	if lines[1].Rect.X != 0 {
		t.Fatalf("second line X = %v; want 0", lines[1].Rect.X)
	}
	shapeW := reloaded.bodyWidth()
	if firstEnd := lines[0].Rect.X + lines[0].Rect.W; firstEnd < shapeW-1.5 {
		t.Fatalf("justified indented first line right edge = %v; want ~%v", firstEnd, shapeW)
	}
}

func TestDynamicColumnScalesWithFontSize(t *testing.T) {
	ed := New("正文四十汉字阅读版心随字号等比呼吸。")
	theme := ui.LightTheme()

	ed.layout(Options{Width: 1600, Column: 640, FontSize: 16, Theme: theme})
	if got := ed.BodyWidth(); got != 640 {
		t.Fatalf("16px narrow BodyWidth = %v; want 640", got)
	}

	ed.layout(Options{Width: 1600, Column: 640, FontSize: 20, Theme: theme})
	if got := ed.BodyWidth(); got != 800 {
		t.Fatalf("20px narrow BodyWidth = %v; want 800 (40ic)", got)
	}
}

func TestOpticalTrackingTableTnumAndCenteredPunctuationShift(t *testing.T) {
	ed := New("# 排版本身就是结构。\n\n## 「对称引号标题」\n\n正文段落\n\n| 指标 | 数值 |\n| --- | --- |\n| 延迟 | 128 ms |")
	ed.Doc.Blocks[0].Align = "center"
	ed.Doc.Blocks[1].Align = "center"

	pg := Page{BodyWeight: 450, LetterSpacing: -0.01, LatinWeight: 420, InlineCodeScale: 0.85}
	theme := ui.LightTheme()
	ed.layout(Options{
		Width:           1000,
		Theme:           theme,
		Page:            pg,
		FontSize:        16,
		LatinFontFamily: `"Newsreader", system-ui`,
	})

	// 1. Page title (34px) gets negative optical tracking and +0.25em (+8.5px) right optical center shift.
	titleMetrics := ed.blockMetrics(ed.Doc.Blocks[0], ed.bodyWidth(), false)
	if titleMetrics.font.LetterSpacing >= 0 {
		t.Fatalf("expected negative optical tracking on 34px page title, got %v", titleMetrics.font.LetterSpacing)
	}
	wantShift := float32(0.25 * 34)
	gotShift := ed.rows[0].x - ed.padding
	if gotShift < wantShift-0.5 || gotShift > wantShift+0.5 {
		t.Fatalf("centered trailing fullwidth period optical shift = %v; want %v", gotShift, wantShift)
	}

	// 2. Symmetric fullwidth quotes "「...」" cancel out to 0 shift.
	if symShift := ed.rows[1].x - ed.padding; symShift != 0 {
		t.Fatalf("symmetric fullwidth brackets optical shift = %v; want 0", symShift)
	}

	// 3. Body prose receives BodyWeight 450, chws feature, and custom letterSpacing.
	bodyMetrics := ed.blockMetrics(ed.Doc.Blocks[2], ed.bodyWidth(), false)
	if bodyMetrics.font.Weight != 450 || bodyMetrics.font.Features != "chws" || bodyMetrics.font.LetterSpacing >= 0 {
		t.Fatalf("unexpected body metrics: %+v", bodyMetrics.font)
	}

	// 4. Table cells receive tabular numbers ("tnum, chws").
	cellBlock := ed.Doc.Blocks[3].Children[1].Children[1]
	cellMetrics := ed.blockMetrics(cellBlock, 120, false)
	if !strings.Contains(cellMetrics.font.Features, "tnum") || !strings.Contains(cellMetrics.font.Features, "chws") {
		t.Fatalf("table cell features = %q; want tnum and chws", cellMetrics.font.Features)
	}

	// 5. Newsreader Latin x-height calibration automatically enlarges Latin runs (>1.08x).
	if scale := ed.effectiveLatinScale(); scale <= 1.08 {
		t.Fatalf("Newsreader effectiveLatinScale = %v; want > 1.08", scale)
	}
}

func TestSmartWrapSuspendsOnlyOnActivelyTypedBlock(t *testing.T) {
	e := New("# A home for your favorite photos\n\nSecond paragraph stays pretty wrapped.")
	tt := ui.NewTester(func() {
		c := ui.Current()
		View(e, Options{Width: 680, Theme: c.Theme(), FontSize: 16})
	}, 680, 500)
	tt.Frame()

	hKeyBefore := e.blockShapeKey(e.Doc.Blocks[0], e.blockMetrics(e.Doc.Blocks[0], e.bodyWidth(), false).font, false)
	pKeyBefore := e.blockShapeKey(e.Doc.Blocks[1], e.blockMetrics(e.Doc.Blocks[1], e.bodyWidth(), false).font, false)
	if !hKeyBefore.smartWrap || !pKeyBefore.smartWrap {
		t.Fatalf("expected smartWrap active initially: h=%v p=%v", hKeyBefore.smartWrap, pKeyBefore.smartWrap)
	}

	// Typing in block 0 suspends smartWrap on block 0 only, keeping block 1 smart-wrapped.
	e.SetSelection(2, 2)
	e.focused = true
	e.ReplaceText(nil, "X")
	tt.Frame()
	if e.typingBlockID != e.Doc.Blocks[0].ID {
		t.Fatalf("typingBlockID = %q; want %q", e.typingBlockID, e.Doc.Blocks[0].ID)
	}
	hKeyTyping := e.blockShapeKey(e.Doc.Blocks[0], e.blockMetrics(e.Doc.Blocks[0], e.bodyWidth(), false).font, false)
	pKeyTyping := e.blockShapeKey(e.Doc.Blocks[1], e.blockMetrics(e.Doc.Blocks[1], e.bodyWidth(), false).font, false)
	if hKeyTyping.smartWrap || !pKeyTyping.smartWrap {
		t.Fatalf("during typing in block 0: h.smartWrap=%v (want false), p.smartWrap=%v (want true)", hKeyTyping.smartWrap, pKeyTyping.smartWrap)
	}

	// Moving caret to block 1 restores smartWrap on block 0.
	leaf1 := e.Doc.Leaves()[1]
	e.SetSelection(leaf1.Start, leaf1.Start)
	e.invalidate()
	tt.Frame()
	if e.typingBlockID != "" {
		t.Fatalf("expected typingBlockID cleared after leaving block 0, got %q", e.typingBlockID)
	}
	hKeyAfter := e.blockShapeKey(e.Doc.Blocks[0], e.blockMetrics(e.Doc.Blocks[0], e.bodyWidth(), false).font, false)
	if !hKeyAfter.smartWrap {
		t.Fatal("expected smartWrap restored on block 0 after caret moved away")
	}
}
