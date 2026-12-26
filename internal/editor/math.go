package editor

import (
	"math"
	"runtime"
	"strings"
	"sync"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/tex"
	"github.com/Ciao1019/ArcMD/internal/textlayout"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Display math renders as a centered formula at rest, and while editing opens
// a unified card with the live centered formula on top and a rounded monospace
// TeX input bar directly below.
const (
	mathSize       = 16 * 1.21 // KaTeX's size relative to the document body.
	mathMargin     = 18
	mathPaddingX   = 12
	mathSourcePadX = 20 // 10px card→well inset + 10px inner padding, aligned with "$$".
	mathPaddingY   = 8
	mathFenceH     = 20
	mathPreviewY   = 16
	mathPreviewW   = 520
)

// mathFont is the family formulas are set in: a book face, as TeX's.
const mathFont = "KaTeX_Main, KaTeX_AMS, KaTeX_Size1, Times New Roman, STIX Two Text, Noto Serif, serif"

// mathShape is a math block's formula, laid out for its TeX.
type mathShape struct {
	src   string
	width float32
	zoom  float32
	box   tex.Box
	err   error
}

func (e *Editor) watchMath() { e.mathEditing = e.activeDisplayMath() }

func (e *Editor) activeDisplayMath() string {
	if b := e.activeSourceBlock(e.mathEditing); b != nil && b.Kind == "math" {
		return b.ID
	}
	return ""
}

// exitDisplayMath jumps out of a display math block onto the block below (or
// inserts a new paragraph below if at the end of the parent list).
func (e *Editor) exitDisplayMath() bool {
	if e.ReadOnly || e.Anchor != e.Caret {
		return false
	}
	leaf := e.Engine.LeafAt(e.Caret)
	if leaf.Block.Kind != "math" || leaf.Parent == nil {
		return false
	}
	if leaf.Index+1 < len(*leaf.Parent) {
		next := (*leaf.Parent)[leaf.Index+1]
		for _, l := range e.Doc.Leaves() {
			if l.Block.ID == next.ID || l.Owner == next.ID {
				e.SetSelection(l.Start, l.Start)
				e.reveal = true
				return true
			}
		}
	}
	e.Engine.Edit(func() {
		next := document.NewBlock("paragraph", "")
		next.Indent = leaf.Block.Indent
		*leaf.Parent = append((*leaf.Parent)[:leaf.Index+1], append([]*document.Block{next}, (*leaf.Parent)[leaf.Index+1:]...)...)
		e.Engine.FocusBlock(next.ID)
	})
	e.sync()
	e.reveal = true
	return true
}

type mathGlyphKey struct {
	text         string
	size         float32
	face         tex.Face
	italic, bold bool
}

type mathGlyph struct {
	layout                           *textlayout.TextLayout
	width, ascent, descent, baseline float32
}

func shapeMathGlyph(face tex.Face, text string, size float32, italic, bold bool) mathGlyph {
	// A registration failure still leaves the system serif fallbacks usable.
	_ = loadMathFonts()
	family := mathFont
	if face == tex.FaceAMS {
		family = mathAMSFamily + ", " + family
	} else if italic {
		family = "KaTeX_Math, " + family
	}
	weight := 400
	if bold {
		weight = 700
	}
	layout := textlayout.ShapeText(text, style.Of(style.Font(family), style.FontSize(size), style.Italic(italic), style.FontWeight(weight)), 0)
	w, h := layout.Size()
	glyph := mathGlyph{layout: layout, width: w, ascent: h * .8, descent: h * .2}
	if lines := layout.Lines(); len(lines) > 0 {
		glyph.ascent, glyph.descent, glyph.baseline = lines[0].Ascent, lines[0].Descent, lines[0].Baseline
	}
	return glyph
}

var (
	sharedMathGlyphsMu sync.Mutex
	sharedMathGlyphs   = map[mathGlyphKey]mathGlyph{}
)

func cachedSharedMathGlyph(face tex.Face, text string, size float32, italic, bold bool) mathGlyph {
	if size > 0 {
		size = float32(math.Round(float64(size)*20)) / 20
	}
	key := mathGlyphKey{text, size, face, italic, bold}
	sharedMathGlyphsMu.Lock()
	if g, ok := sharedMathGlyphs[key]; ok {
		sharedMathGlyphsMu.Unlock()
		return g
	}
	sharedMathGlyphsMu.Unlock()

	g := shapeMathGlyph(face, text, size, italic, bold)
	sharedMathGlyphsMu.Lock()
	if len(sharedMathGlyphs) > 4096 {
		clear(sharedMathGlyphs)
	}
	sharedMathGlyphs[key] = g
	sharedMathGlyphsMu.Unlock()
	return g
}

func sharedMathMeasurer() tex.Measure {
	return tex.Measure{
		Text: func(face tex.Face, text string, sz float32, italic, bold bool) (w, ascent, descent float32) {
			g := cachedSharedMathGlyph(face, text, sz, italic, bold)
			return g.width, g.ascent, g.descent
		},
		Ink:        mathGlyphInk,
		GlyphRight: mathGlyphRight,
	}
}

// LayoutMath lays out TeX math source using ArcMD's embedded KaTeX fonts and
// shared glyph metrics so non-editor views (such as the AI assistant sidebar)
// match the main document renderer without duplicating font or layout code.
func LayoutMath(src string, size, lineWidth float32) (tex.Box, error) {
	return tex.LayoutWidth(src, size, lineWidth, sharedMathMeasurer())
}

// PaintMathScaled draws a laid-out tex.Box directly at the target scale using
// shared KaTeX glyph layouts and crisp hairline rules.
func PaintMathScaled(p *ui.Painter, box tex.Box, x, y, scale float32, textColor, errColor style.Color) {
	paintMathOps(p, box, x, y, scale, textColor, errColor, cachedSharedMathGlyph)
}

// glyphs keeps a formula run's layout and line metrics for both measurement
// and painting, which would otherwise each copy the layout's lines.
func (e *Editor) glyphs(face tex.Face, text string, size float32, italic, bold bool) mathGlyph {
	if size > 0 {
		size = float32(math.Round(float64(size)*20)) / 20
	}
	key := mathGlyphKey{text, size, face, italic, bold}
	if glyph, ok := e.mathGlyphs[key]; ok {
		return glyph
	}
	if e.mathGlyphs == nil || len(e.mathGlyphs) > 4096 {
		e.mathGlyphs = map[mathGlyphKey]mathGlyph{}
	}
	glyph := shapeMathGlyph(face, text, size, italic, bold)
	e.mathGlyphs[key] = glyph
	return glyph
}

func (e *Editor) measureMath(face tex.Face, text string, size float32, italic, bold bool) (w, ascent, descent float32) {
	glyph := e.glyphs(face, text, size, italic, bold)
	return glyph.width, glyph.ascent, glyph.descent
}

func (e *Editor) mathMeasurer() tex.Measure {
	return tex.Measure{Text: e.measureMath, Ink: mathGlyphInk, GlyphRight: mathGlyphRight}
}

// formula lays out the formula of a math block, kept while its TeX is
// unchanged.
func (e *Editor) formula(id, src string) mathShape {
	return e.formulaWidth(id, src, 0)
}

func (e *Editor) formulaWidth(id, src string, lineWidth float32) mathShape {
	z := e.zoomFactor()
	if s, ok := e.maths[id]; ok && s.src == src && s.width == lineWidth && s.zoom == z {
		return s
	}
	if e.maths == nil {
		e.maths = map[string]mathShape{}
	}
	box, err := tex.LayoutWidth(src, mathSize*z, lineWidth, e.mathMeasurer())
	s := mathShape{src: src, width: lineWidth, zoom: z, box: box, err: err}
	e.maths[id] = s
	return s
}

// mathRow reserves room for the unified card (live formula preview on top and
// monospace TeX bar below) while editing, or just the clean formula at rest.
func (e *Editor) mathRow(r *row, textH float32) float32 {
	z := e.zoomFactor()
	b := r.leaf.Block
	src := strings.TrimSpace(b.Text())
	r.mathScale = 1
	r.mathHidden = e.mathEditing != b.ID
	r.mathTop = mathMargin
	r.y = r.rect.Y + mathMargin

	previewH := float32(26) * z
	if src != "" {
		width := r.rect.W
		if !r.mathHidden || e.hasTexBlockFill() {
			width = max(24, width-2*mathPaddingX)
		}
		lineW := width
		if e.mapMathPreview {
			lineW = 0
		}
		shape := e.formulaWidth(b.ID, src, lineW)
		if shape.err != nil {
			r.mathErr = i18n.T("公式有误：") + strings.TrimPrefix(shape.err.Error(), "tex: ")
			r.mathError = textlayout.ShapeText(r.mathErr, style.Of(style.Font("system-ui"), style.FontSize(12)), max(24, r.rect.W-2*mathPaddingX))
			_, errorH := r.mathError.Size()
			previewH = max(20, errorH)
			if r.mathHidden {
				r.mathHidden = false // Malformed TeX always remains editable and visible.
			}
		} else {
			box := shape.box
			r.math = &box
			if box.W > width {
				r.mathScale = max(1, width) / box.W
			}
			previewH = max(26, (box.Ascent+box.Descent)*r.mathScale)
		}
	}

	if r.mathHidden {
		r.mathPanel = 0
		return 2*mathMargin + previewH
	}

	r.mathTop = mathMargin + mathPreviewY
	wellTop := r.mathTop + previewH + 14
	r.y = r.rect.Y + wellTop + mathFenceH + mathPaddingY
	wellH := mathFenceH + mathPaddingY + textH + mathPaddingY
	r.mathPanel = (wellTop - mathMargin) + wellH + 10
	return mathMargin + r.mathPanel + mathMargin
}

func (e *Editor) hasTexBlockFill() bool {
	return !e.printing && e.page.TexBlockFill.A != 0
}

func (e *Editor) paintInlineTexBackgrounds(p *ui.Painter, bounds ui.Rect, r row) {
	if e.printing || e.page.InlineTexFill.A == 0 || r.layout == nil {
		return
	}
	fill := e.page.InlineTexFill
	if !e.reduceMotion && e.motion.foldFade != nil {
		if op, ok := e.motion.foldFade[r.leaf.Owner]; ok && op < 1 {
			fill = fill.Alpha(float32(fill.A) / 255 * op)
		}
	}
	for _, obj := range r.layout.objects {
		if obj.box == nil || obj.editing || obj.rect.W <= 0 || obj.rect.H <= 0 {
			continue
		}
		frame := obj.rect
		frame.X += bounds.X + r.x
		frame.Y += bounds.Y + r.y - 1
		frame.H += 2
		p.Fill(frame, fill, 4)
	}
}

// paintMath draws the formula preview and its editing card, when shown.
func (e *Editor) paintMath(p *ui.Painter, bounds ui.Rect, r row, t *ui.Theme) {
	dx, dy := e.visualOffset(r)
	x, y := bounds.X+r.rect.X+dx, bounds.Y+r.rect.Y+dy

	if !r.mathHidden && r.mathPanel > 0 {
		card := ui.Rect{X: x, Y: y + mathMargin, W: r.rect.W, H: r.mathPanel}
		p.Shadow(card, 12, 0, 4, 16, 0, e.page.MathShadow)
		p.Fill(card, e.page.Popover, 12)
		border := e.page.MathBorder
		if r.mathError != nil {
			border = t.Danger.Alpha(0.5)
		}
		p.Border(card, border, 1, 12)

		wellY := bounds.Y + r.y + dy - mathFenceH - mathPaddingY
		wellH := (card.Y + card.H - 10) - wellY
		if r.rect.W > 24 && wellH > 12 {
			well := ui.Rect{X: x + 10, Y: wellY, W: r.rect.W - 20, H: wellH}
			p.Fill(well, e.page.CodeFill, 8)
			fence := textlayout.ShapeText("$$", style.Of(style.Font("monospace"), style.FontSize(11.5), style.FontWeight(600)), 0)
			_, fh := fence.Size()
			fence.Draw(p, well.X+10, well.Y+(mathFenceH-fh)/2+2, e.page.Caption)
			if !e.printing && well.W >= 150 {
				hint := textlayout.ShapeText("↵↵ · ⇥", style.Of(style.Font("system-ui"), style.FontSize(11), style.FontWeight(500)), 0)
				hw, hh := hint.Size()
				pill := ui.Rect{X: well.X + well.W - hw - 18, Y: well.Y + 4, W: hw + 10, H: max(15, hh+2)}
				p.Fill(pill, t.Accent.Alpha(0.10), 4)
				hint.Draw(p, pill.X+5, pill.Y+(pill.H-hh)/2, t.Accent.Alpha(0.85))
			}
		}
	}

	if r.mathError != nil {
		ew, _ := r.mathError.Size()
		r.mathError.Draw(p, x+(r.rect.W-ew)/2, y+r.mathTop, t.Danger)
		return
	}
	if r.math == nil {
		if !e.printing {
			hint := textlayout.ShapeText(i18n.T("输入 LaTeX 公式"), style.Of(style.Font("system-ui"), style.FontSize(14)), 0)
			hw, hh := hint.Size()
			hint.Draw(p, x+(r.rect.W-hw)/2, y+r.mathTop+(26-hh)/2, e.page.Placeholder)
		}
		return
	}
	box, scale := r.math, r.mathScale
	w := box.W * scale
	fx := x + (r.rect.W-w)/2
	fy := y + r.mathTop
	e.paintFormulaScaled(p, *box, fx, fy+box.Ascent*scale, scale, t)
}

func (e *Editor) paintFormula(p *ui.Painter, box tex.Box, x, y float32, t *ui.Theme) {
	e.paintFormulaScaled(p, box, x, y, 1, t)
}

// paintFormulaScaled draws a formula directly at its target font size instead
// of scaling pre-shaped glyphs through a painter transform, keeping multiple
// formulas on the same surface crisp on whole screen pixels and preventing
// fraction rules or radical strokes from thinning below a readable hairline.
func (e *Editor) paintFormulaScaled(p *ui.Painter, box tex.Box, x, y, scale float32, t *ui.Theme) {
	paintMathOps(p, box, x, y, scale, t.Text, t.Danger, e.glyphs)
}

// textBaseline returns where the system draws text whose baseline is at y: on
// a whole pixel, the one above on Linux, below on macOS, the nearest elsewhere.
func textBaseline(y, pixels float32) float32 {
	at := float64(y) * float64(pixels)
	switch runtime.GOOS {
	case "linux":
		at = math.Floor(at + 1e-3)
	case "darwin":
		at = math.Ceil(at - 1e-3)
	default:
		at = math.Floor(at + 0.5 + 1e-3)
	}
	return float32(at) / pixels
}

func paintMathOps(p *ui.Painter, box tex.Box, x, y, scale float32, textColor, errColor style.Color, getGlyph func(tex.Face, string, float32, bool, bool) mathGlyph) {
	if scale <= 0 {
		return
	}
	// Text goes to a whole pixel, rules to the nearest one. So measure both from
	// the pixel the formula's own baseline goes to, and raise and lower glyphs by
	// whole pixels, or a numerator or denominator could touch its bar.
	pixels := p.Scale()
	textY := y
	y = textBaseline(y, pixels)
	nearest := func(v float32) float32 {
		return float32(math.Floor(float64(v)*float64(pixels)+0.5)) / pixels
	}
	hairline := func(v float32) float32 {
		sv := v * scale
		if v > 0 && scale < 1 {
			return max(min(v, 0.85), sv)
		}
		return sv
	}
	for _, op := range box.Ops {
		switch op.Kind {
		case "text":
			glyph := getGlyph(op.Face, op.Text, max(4, op.Size*scale), op.Italic, op.Bold)
			color := textColor
			if op.Error {
				color = errColor
			}
			glyph.layout.Draw(p, x+op.X*scale, textY+nearest(op.Y*scale)-glyph.baseline, color)
		case "rule":
			w, h := op.W*scale, op.H*scale
			if op.H > op.W {
				w = hairline(op.W)
			} else {
				h = hairline(op.H)
			}
			p.Fill(ui.Rect{X: x + op.X*scale, Y: y + op.Y*scale, W: w, H: h}, textColor, 0)
		case "dash-h":
			op.DashRects(func(rx, ry, w, h float32) {
				p.Fill(ui.Rect{X: x + rx*scale, Y: y + ry*scale, W: w * scale, H: hairline(h)}, textColor, 0)
			})
		case "dash-v":
			op.DashRects(func(rx, ry, w, h float32) {
				p.Fill(ui.Rect{X: x + rx*scale, Y: y + ry*scale, W: hairline(w), H: h * scale}, textColor, 0)
			})
		case "frame":
			p.Border(ui.Rect{X: x + op.X*scale, Y: y + op.Y*scale, W: op.W * scale, H: op.H * scale}, textColor, op.Width*scale, 0)
		case "outline":
			var path ui.Path
			px := func(u float32) float32 { return x + (op.X+u)*scale }
			py := func(v float32) float32 { return y + (op.Y+v)*scale }
			for _, step := range op.Outline {
				switch step.Verb {
				case tex.PathMove:
					path.MoveTo(px(step.P[0]), py(step.P[1]))
				case tex.PathLine:
					path.LineTo(px(step.P[0]), py(step.P[1]))
				case tex.PathCurve:
					path.CubeTo(px(step.C1[0]), py(step.C1[1]), px(step.C2[0]), py(step.C2[1]), px(step.P[0]), py(step.P[1]))
				case tex.PathClose:
					path.Close()
				}
			}
			p.FillPath(&path, textColor)
		case "path":
			pts := make([][2]float32, len(op.Points))
			for i, pt := range op.Points {
				pts[i] = [2]float32{x + pt[0]*scale, y + pt[1]*scale}
			}
			sw := op.Width * scale
			if op.Width > 0 && scale < 1 {
				sw = max(min(op.Width, 0.85), sw)
			}
			p.StrokePolyline(pts, sw, textColor)
		}
	}
}
