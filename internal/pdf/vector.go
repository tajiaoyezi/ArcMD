package pdf

import (
	"bytes"
	"fmt"
	"image"
	"image/jpeg"
	"sort"
	"strings"
)

// OutlineItem describes a hierarchical bookmark in the exported PDF outline tree.
type OutlineItem struct {
	Title string
	Page  int
	Y     float64 // Top-down Y in PDF points
	Level int
}

// LinkAnnot describes a clickable hyperlink or intra-document destination.
type LinkAnnot struct {
	X, Y, W, H float64
	URI        string // External URL when non-empty
	TargetPage int    // 0-based page index when URI == ""
	TargetY    float64
}

type vectorImageObj struct {
	alias string
	objID int
}

// VectorPage records scalable paths, filled shapes, Type 3 vector text,
// links, and raster images in top-down PDF points before flushing to disk.
type VectorPage struct {
	writer    *Writer
	pageIdx   int
	objID     int
	Width     float64
	Height    float64
	stream    bytes.Buffer
	fonts     map[string]int
	gsByAlpha map[uint16]string
	images    []vectorImageObj
	links     []LinkAnnot
	nextImg   int
}

// NewVectorPage begins a vector PDF page (using page index len(w.pages)).
func (w *Writer) NewVectorPage(width, height float64) *VectorPage {
	idx := len(w.pages)
	id := w.pageObjID(idx)
	return &VectorPage{
		writer:    w,
		pageIdx:   idx,
		objID:     id,
		Width:     width,
		Height:    height,
		fonts:     make(map[string]int),
		gsByAlpha: make(map[uint16]string),
	}
}

func (vp *VectorPage) py(y float64) float64 { return vp.Height - y }

func (vp *VectorPage) setAlpha(a uint8) {
	if a == 255 {
		vp.stream.WriteString("/GS_O gs ")
		vp.gsByAlpha[255] = "/GS_O"
		return
	}
	name, ok := vp.gsByAlpha[uint16(a)]
	if !ok {
		name = fmt.Sprintf("/GS%d", a)
		vp.gsByAlpha[uint16(a)] = name
	}
	vp.stream.WriteString(name + " gs ")
}

func (vp *VectorPage) setFillRGB(c [4]uint8) {
	vp.setAlpha(c[3])
	fmt.Fprintf(&vp.stream, "%.4f %.4f %.4f rg\n", float64(c[0])/255, float64(c[1])/255, float64(c[2])/255)
}

func (vp *VectorPage) setStrokeRGB(c [4]uint8) {
	vp.setAlpha(c[3])
	fmt.Fprintf(&vp.stream, "%.4f %.4f %.4f RG\n", float64(c[0])/255, float64(c[1])/255, float64(c[2])/255)
}

func (vp *VectorPage) Save()    { vp.stream.WriteString("q\n") }
func (vp *VectorPage) Restore() { vp.stream.WriteString("Q\n") }

func (vp *VectorPage) PushClip(x, y, w, h, radius float64) {
	vp.stream.WriteString("q\n")
	vp.appendRoundRectPath(x, y, w, h, radius)
	vp.stream.WriteString("W n\n")
}

func (vp *VectorPage) PopClip() { vp.stream.WriteString("Q\n") }

func (vp *VectorPage) appendRoundRectPath(x, y, w, h, r float64) {
	if w <= 0 || h <= 0 {
		return
	}
	r = min(r, min(w/2, h/2))
	y0 := vp.py(y + h)
	if r <= 0.1 {
		fmt.Fprintf(&vp.stream, "%.3f %.3f %.3f %.3f re\n", x, y0, w, h)
		return
	}
	// Top-left (x, vp.py(y)), bottom-right (x+w, vp.py(y+h)) in PDF +Y up.
	const k = 0.55228475
	kr := r * k
	xl, xr := x, x+w
	yb, yt := vp.py(y+h), vp.py(y)

	fmt.Fprintf(&vp.stream, "%.3f %.3f m\n", xl+r, yt)
	fmt.Fprintf(&vp.stream, "%.3f %.3f l\n", xr-r, yt)
	fmt.Fprintf(&vp.stream, "%.3f %.3f %.3f %.3f %.3f %.3f c\n", xr-r+kr, yt, xr, yt-r+kr, xr, yt-r)
	fmt.Fprintf(&vp.stream, "%.3f %.3f l\n", xr, yb+r)
	fmt.Fprintf(&vp.stream, "%.3f %.3f %.3f %.3f %.3f %.3f c\n", xr, yb+r-kr, xr-r+kr, yb, xr-r, yb)
	fmt.Fprintf(&vp.stream, "%.3f %.3f l\n", xl+r, yb)
	fmt.Fprintf(&vp.stream, "%.3f %.3f %.3f %.3f %.3f %.3f c\n", xl+r-kr, yb, xl, yb+r-kr, xl, yb+r)
	fmt.Fprintf(&vp.stream, "%.3f %.3f l\n", xl, yt-r)
	fmt.Fprintf(&vp.stream, "%.3f %.3f %.3f %.3f %.3f %.3f c\n", xl, yt-r+kr, xl+r-kr, yt, xl+r, yt)
	vp.stream.WriteString("h\n")
}

// FillRect draws a filled rectangle with optional rounded corners.
func (vp *VectorPage) FillRect(x, y, w, h, radius float64, c [4]uint8) {
	if c[3] == 0 || w <= 0 || h <= 0 {
		return
	}
	vp.setFillRGB(c)
	vp.appendRoundRectPath(x, y, w, h, radius)
	vp.stream.WriteString("f\n")
}

// StrokeRect draws a stroked rectangle outline with optional dash pattern.
func (vp *VectorPage) StrokeRect(x, y, w, h, radius, lineWidth float64, c [4]uint8, dashed bool) {
	if c[3] == 0 || w <= 0 || h <= 0 || lineWidth <= 0 {
		return
	}
	vp.Save()
	vp.setStrokeRGB(c)
	fmt.Fprintf(&vp.stream, "%.3f w 1 J 1 j\n", lineWidth)
	if dashed {
		vp.stream.WriteString("[4 3] 0 d\n")
	}
	vp.appendRoundRectPath(x, y, w, h, radius)
	vp.stream.WriteString("S\n")
	vp.Restore()
}

// Line draws a line segment in vector coordinates.
func (vp *VectorPage) Line(x1, y1, x2, y2, lineWidth float64, c [4]uint8, dashed bool) {
	if c[3] == 0 || lineWidth <= 0 {
		return
	}
	vp.Save()
	vp.setStrokeRGB(c)
	fmt.Fprintf(&vp.stream, "%.3f w 1 J\n", lineWidth)
	if dashed {
		vp.stream.WriteString("[4 3] 0 d\n")
	}
	fmt.Fprintf(&vp.stream, "%.3f %.3f m %.3f %.3f l S\n", x1, vp.py(y1), x2, vp.py(y2))
	vp.Restore()
}

// PathSegment describes an operator in top-down PDF coordinates.
type PathSegment struct {
	Op int // 0 move, 1 line, 2 quad, 3 cube, 4 close
	X0 float64
	Y0 float64
	X1 float64
	Y1 float64
	X2 float64
	Y2 float64
}

// DrawPath fills and/or strokes a custom vector path.
func (vp *VectorPage) DrawPath(segs []PathSegment, fill, stroke [4]uint8, lineWidth float64, dashed bool) {
	if len(segs) == 0 || (fill[3] == 0 && (stroke[3] == 0 || lineWidth <= 0)) {
		return
	}
	doFill := fill[3] > 0
	doStroke := stroke[3] > 0 && lineWidth > 0

	emit := func() {
		var curX, curY float64
		for _, s := range segs {
			switch s.Op {
			case 0:
				curX, curY = s.X0, s.Y0
				fmt.Fprintf(&vp.stream, "%.3f %.3f m\n", curX, vp.py(curY))
			case 1:
				curX, curY = s.X0, s.Y0
				fmt.Fprintf(&vp.stream, "%.3f %.3f l\n", curX, vp.py(curY))
			case 2:
				// Quadratic Bezier (cur, (X0,Y0), (X1,Y1)) -> cubic in top-down coords, then convert Y.
				c1x := curX + (2.0/3.0)*(s.X0-curX)
				c1y := curY + (2.0/3.0)*(s.Y0-curY)
				c2x := s.X1 + (2.0/3.0)*(s.X0-s.X1)
				c2y := s.Y1 + (2.0/3.0)*(s.Y0-s.Y1)
				fmt.Fprintf(&vp.stream, "%.3f %.3f %.3f %.3f %.3f %.3f c\n",
					c1x, vp.py(c1y), c2x, vp.py(c2y), s.X1, vp.py(s.Y1))
				curX, curY = s.X1, s.Y1
			case 3:
				fmt.Fprintf(&vp.stream, "%.3f %.3f %.3f %.3f %.3f %.3f c\n",
					s.X0, vp.py(s.Y0), s.X1, vp.py(s.Y1), s.X2, vp.py(s.Y2))
				curX, curY = s.X2, s.Y2
			case 4:
				vp.stream.WriteString("h\n")
			}
		}
	}

	if doFill {
		vp.Save()
		vp.setFillRGB(fill)
		emit()
		vp.stream.WriteString("f\n")
		vp.Restore()
	}
	if doStroke {
		vp.Save()
		vp.setStrokeRGB(stroke)
		fmt.Fprintf(&vp.stream, "%.3f w 1 J 1 j\n", lineWidth)
		if dashed {
			vp.stream.WriteString("[4 3] 0 d\n")
		}
		emit()
		vp.stream.WriteString("S\n")
		vp.Restore()
	}
}

// DrawCircle draws a filled and/or stroked vector circle.
func (vp *VectorPage) DrawCircle(cx, cy, r float64, fill, stroke [4]uint8, lineWidth float64) {
	if r <= 0 {
		return
	}
	const k = 0.55228475
	kr := r * k
	segs := []PathSegment{
		{Op: 0, X0: cx, Y0: cy - r},
		{Op: 3, X0: cx + kr, Y0: cy - r, X1: cx + r, Y1: cy - kr, X2: cx + r, Y2: cy},
		{Op: 3, X0: cx + r, Y0: cy + kr, X1: cx + kr, Y1: cy + r, X2: cx, Y2: cy + r},
		{Op: 3, X0: cx - kr, Y0: cy + r, X1: cx - r, Y1: cy + kr, X2: cx - r, Y2: cy},
		{Op: 3, X0: cx - r, Y0: cy - kr, X1: cx - kr, Y1: cy - r, X2: cx, Y2: cy - r},
		{Op: 4},
	}
	vp.DrawPath(segs, fill, stroke, lineWidth, false)
}

// TextRun describes one positioned text cluster in top-down PDF points.
type TextRun struct {
	Text      string
	X         float64 // left edge of the cluster's layout slot
	W         float64 // available slot width in PDF points
	BaselineY float64 // top-down baseline Y; <= 0 falls back to default baselineY
}

// DrawText draws vector outlined glyphs (with /ToUnicode support) positioned
// from (x, baselineY). A positive targetW fits math runs to their measured
// advance. Prose uses horizontal scaling to stay within targetW without
// stretching narrow text across wider containers.
func (vp *VectorPage) DrawText(text string, x, baselineY, targetW, size float64, style TextStyle, c [4]uint8) {
	vp.drawText(text, 0, x, baselineY, targetW, size, style, c)
}

// DrawPositionedText draws shaped text clusters at their laid-out positions.
// When a glyph from the PDF font is wider than its layout slot (for example,
// full-width CJK punctuation compressed by the native shaper), empty
// sidebearings are trimmed first so the ink fits without overlap or distortion;
// small advance differences are fitted uniformly to keep text runs together.
func (vp *VectorPage) DrawPositionedText(runs []TextRun, baselineY, size float64, style TextStyle, c [4]uint8) {
	if len(runs) == 0 || size <= 0 || c[3] == 0 {
		return
	}
	type placedPiece struct {
		subset  *type3Subset
		alias   string
		objID   int
		code    byte
		ascii   byte
		x, y    float64
		advW    float64 // effective advance in PDF points after Tz
		tz      float64
		tc      float64 // extra character spacing (PDF Tc) to bridge CoreText inter-glyph padding
		oblique bool    // synthetic oblique shear when italic was requested on an upright face
	}
	isMath := style.Family == FontMath || style.Family == FontMathItalic || style.Family == FontMathAMS
	wantOblique := style.Italic && !isMath
	pieces := make([]placedPiece, 0, len(runs))
	var rs []rune
	for _, run := range runs {
		rs = rs[:0]
		for _, r := range run.Text {
			if r == '\u200b' || r == '\ufeff' || r == '\r' || r == '\n' {
				continue
			}
			rs = append(rs, r)
		}
		if len(rs) == 0 {
			continue
		}
		by := run.BaselineY
		if by <= 0 {
			by = baselineY
		}
		if len(rs) == 1 {
			r := rs[0]
			if ref, ok := vp.writer.fm.resolveRune(r, r, style, vp.writer.allocID); ok {
				useRef := ref
				drawX := run.X
				tz := 100.0
				glyphW := ref.width * size
				// A sub-percent difference between shaper and PDF advances is
				// common in full-width text. Fit it uniformly so adjacent glyphs
				// (especially synthetic italics) can stay in a single Tj string.
				if run.W > 0.1 && glyphW > run.W && glyphW-run.W <= 0.01*glyphW {
					tz = 100 * run.W / glyphW
				} else if run.W > 0.1 && glyphW > run.W+0.05 && ref.hasInk {
					lsb := max(0.0, ref.minX*size)
					rsb := max(0.0, glyphW-ref.maxX*size)
					minPad := 0.03 * size
					keepL := min(lsb, minPad)
					keepR := min(rsb, minPad)
					availL := lsb - keepL
					availR := rsb - keepR
					avail := availL + availR
					if avail > 0.15*glyphW {
						if cref, cok := vp.writer.fm.resolveCompactRune(r, r, style, vp.writer.allocID); cok {
							useRef = cref
						}
						cw := useRef.width * size
						if cw <= run.W+0.05 {
							drawX = run.X + (run.W-cw)*(availL/avail)
						} else {
							drawX = run.X
							tz = max(35.0, 100.0*(run.W/cw))
						}
					} else {
						excess := glyphW - run.W
						trim := min(excess, avail)
						if avail > 0 && trim > 0 {
							drawX = run.X - trim*(availL/avail)
						}
						if remW := glyphW - trim; remW > run.W+0.05 {
							tz = max(35.0, 100.0*(run.W/remW))
						}
					}
				}
				advW := useRef.width * size * (tz / 100.0)
				tc := 0.0
				if run.W > advW+0.15 && r != ' ' && r != '\t' && r != '\u00a0' {
					tc = (run.W - (drawX - run.X) - advW) / (tz / 100.0)
					if tc < 0.15 {
						tc = 0
					} else {
						tc = min(tc, 0.8*size)
						advW += tc * (tz / 100.0)
					}
				}
				pieces = append(pieces, placedPiece{
					subset:  useRef.subset,
					alias:   useRef.subset.alias,
					objID:   useRef.subset.objID,
					code:    useRef.code,
					x:       drawX,
					y:       by,
					advW:    advW,
					tz:      tz,
					tc:      tc,
					oblique: wantOblique && !useRef.italic,
				})
				continue
			}
			if r >= 0x20 && r <= 0x7e {
				alias, _, objID := vp.writer.fm.base14For(style, vp.writer.allocID)
				w := 0.55 * size
				tz := 100.0
				if run.W > 0.1 && w > run.W+0.05 {
					tz = max(35.0, 100.0*(run.W/w))
				}
				advW := w * (tz / 100.0)
				tc := 0.0
				if run.W > advW+0.15 && r != ' ' {
					tc = min((run.W-advW)/(tz/100.0), 0.8*size)
					advW += tc * (tz / 100.0)
				}
				pieces = append(pieces, placedPiece{
					alias: alias,
					objID: objID,
					ascii: byte(r),
					x:     run.X,
					y:     by,
					advW:  advW,
					tz:    tz,
					tc:    tc,
				})
			}
			continue
		}

		// Multi-rune cluster (e.g. combining sequence or ligature).
		startIdx := len(pieces)
		totalW := 0.0
		for _, r := range rs {
			if ref, ok := vp.writer.fm.resolveRune(r, r, style, vp.writer.allocID); ok {
				w := ref.width * size
				pieces = append(pieces, placedPiece{
					subset:  ref.subset,
					alias:   ref.subset.alias,
					objID:   ref.subset.objID,
					code:    ref.code,
					y:       by,
					advW:    w,
					tz:      100.0,
					oblique: wantOblique && !ref.italic,
				})
				totalW += w
				continue
			}
			if r >= 0x20 && r <= 0x7e {
				alias, _, objID := vp.writer.fm.base14For(style, vp.writer.allocID)
				w := 0.55 * size
				pieces = append(pieces, placedPiece{
					alias: alias,
					objID: objID,
					ascii: byte(r),
					y:     by,
					advW:  w,
					tz:    100.0,
				})
				totalW += w
			}
		}
		tz := 100.0
		if run.W > 0.1 && totalW > run.W+0.05 {
			tz = max(35.0, 100.0*(run.W/totalW))
		}
		cx := run.X
		for k := startIdx; k < len(pieces); k++ {
			pieces[k].x = cx
			pieces[k].tz = tz
			pieces[k].advW *= tz / 100.0
			cx += pieces[k].advW
		}
	}
	if len(pieces) == 0 {
		return
	}

	vp.Save()
	vp.setFillRGB(c)
	vp.stream.WriteString("BT\n")

	var (
		hasPen, hasTz bool
		penX, penY    float64
		curTz, curTc  float64
		curOblique    bool
		curAlias      string
	)
	near := func(a, b, tol float64) bool {
		d := a - b
		return d >= -tol && d <= tol
	}

	// PDFKit can infer a word break from the gap between a glyph's declared
	// advance and the next origin, even when Tc accounts for it. Move the
	// coarse part of that gap into the Type 3 width and subtract it from Tc.
	// This preserves both the outline and every glyph's position.
	for i := 0; i+1 < len(pieces); i++ {
		p, next := &pieces[i], pieces[i+1]
		if p.subset == nil || !near(p.y, next.y, 0.05) {
			continue
		}
		g := p.subset.glyphs[p.code-1]
		advance := g.width / 1000
		extra := (next.x-p.x)/(size*p.tz/100) - advance
		if extra < glyphPadStep || extra > 0.8 {
			continue
		}
		ref := vp.writer.fm.paddedGlyph(g, uint8(extra/glyphPadStep), vp.writer.allocID)
		p.tc -= (ref.width - advance) * size
		p.subset, p.code = ref.subset, ref.code
		p.alias, p.objID = ref.subset.alias, ref.subset.objID
	}

	for i := 0; i < len(pieces); {
		p0 := pieces[i]
		if !hasPen || p0.oblique != curOblique || !near(p0.x, penX, 0.05) || !near(p0.y, penY, 0.05) {
			if p0.oblique {
				fmt.Fprintf(&vp.stream, "1 0 0.2126 1 %.3f %.3f Tm\n", p0.x, vp.py(p0.y))
			} else {
				fmt.Fprintf(&vp.stream, "1 0 0 1 %.3f %.3f Tm\n", p0.x, vp.py(p0.y))
			}
			penX, penY, hasPen, curOblique = p0.x, p0.y, true, p0.oblique
		}
		if !hasTz || !near(p0.tz, curTz, 0.01) {
			fmt.Fprintf(&vp.stream, "%.2f Tz\n", p0.tz)
			curTz, hasTz = p0.tz, true
		}
		if !near(p0.tc, curTc, 0.01) {
			fmt.Fprintf(&vp.stream, "%.3f Tc\n", p0.tc)
			curTc = p0.tc
		}
		if p0.alias != curAlias {
			vp.fonts[p0.alias] = p0.objID
			fmt.Fprintf(&vp.stream, "%s %.3f Tf ", p0.alias, size)
			curAlias = p0.alias
		}
		j := i + 1
		expectX := p0.x + p0.advW
		for j < len(pieces) &&
			pieces[j].subset == p0.subset &&
			pieces[j].alias == p0.alias &&
			pieces[j].oblique == p0.oblique &&
			near(pieces[j].tz, p0.tz, 0.01) &&
			near(pieces[j].tc, p0.tc, 0.01) &&
			near(pieces[j].y, p0.y, 0.05) &&
			near(pieces[j].x, expectX, 0.05) {
			// Split consecutive identical narrow Type 3 glyphs (such as "ll" in
			// Hiragino Sans GB) into separate Tj calls so macOS PDFKit does not
			// collapse the second glyph as a fake-bold overstrike duplicate.
			if p0.subset != nil && pieces[j].code == pieces[j-1].code && pieces[j-1].advW < 0.35*size {
				break
			}
			expectX += pieces[j].advW
			j++
		}
		if p0.subset != nil {
			vp.stream.WriteByte('<')
			for k := i; k < j; k++ {
				fmt.Fprintf(&vp.stream, "%02X", pieces[k].code)
			}
			vp.stream.WriteString("> Tj\n")
		} else {
			vp.stream.WriteByte('(')
			for k := i; k < j; k++ {
				b := pieces[k].ascii
				if b == '\\' || b == '(' || b == ')' {
					vp.stream.WriteByte('\\')
				}
				vp.stream.WriteByte(b)
			}
			vp.stream.WriteString(") Tj\n")
		}
		penX = expectX
		i = j
	}
	vp.stream.WriteString("ET\n")
	vp.Restore()
}

// DrawMappedGlyph draws a glyph but maps it to a different rune for extraction.
func (vp *VectorPage) DrawMappedGlyph(glyph, unicode rune, x, baselineY, size float64, style TextStyle, c [4]uint8) {
	vp.drawText(string(unicode), glyph, x, baselineY, 0, size, style, c)
}

func (vp *VectorPage) drawText(text string, glyph rune, x, baselineY, targetW, size float64, style TextStyle, c [4]uint8) {
	if text == "" || size <= 0 || c[3] == 0 {
		return
	}
	type piece struct {
		isType3 bool
		alias   string
		objID   int
		code    byte
		ascii   byte
		w       float64
		oblique bool
	}
	isMath := style.Family == FontMath || style.Family == FontMathItalic || style.Family == FontMathAMS
	wantOblique := style.Italic && !isMath
	var parts []piece
	totalW := 0.0
	for _, r := range text {
		if r == '\u200b' || r == '\ufeff' || r == '\r' || r == '\n' {
			continue
		}
		display := r
		if glyph != 0 {
			display = glyph
		}
		if ref, ok := vp.writer.fm.resolveRune(r, display, style, vp.writer.allocID); ok {
			parts = append(parts, piece{
				isType3: true,
				alias:   ref.subset.alias,
				objID:   ref.subset.objID,
				code:    ref.code,
				w:       ref.width * size,
				oblique: wantOblique && !ref.italic,
			})
			totalW += ref.width * size
			continue
		}
		if r >= 0x20 && r <= 0x7e {
			alias, _, objID := vp.writer.fm.base14For(style, vp.writer.allocID)
			w := 0.55 * size
			parts = append(parts, piece{
				alias: alias,
				objID: objID,
				ascii: byte(r),
				w:     w,
			})
			totalW += w
		}
	}
	if len(parts) == 0 {
		return
	}

	tz := 100.0
	if targetW > 0 && totalW > 0.1 {
		ratio := targetW / totalW
		if isMath {
			if ratio >= 0.5 && ratio <= 2.0 {
				tz = 100.0 * ratio
			}
		} else if ratio >= 0.35 && ratio <= 1.08 {
			tz = 100.0 * ratio
		}
	}

	vp.Save()
	vp.setFillRGB(c)
	penX := x
	scale := tz / 100.0
	curOblique := parts[0].oblique
	if curOblique {
		fmt.Fprintf(&vp.stream, "BT 1 0 0.2126 1 %.3f %.3f Tm %.2f Tz\n", penX, vp.py(baselineY), tz)
	} else {
		fmt.Fprintf(&vp.stream, "BT 1 0 0 1 %.3f %.3f Tm %.2f Tz\n", penX, vp.py(baselineY), tz)
	}

	// Coalesce consecutive bytes targeting the same font subset/Base-14 dictionary.
	curAlias := ""
	for i := 0; i < len(parts); {
		p0 := parts[i]
		if p0.oblique != curOblique {
			if p0.oblique {
				fmt.Fprintf(&vp.stream, "1 0 0.2126 1 %.3f %.3f Tm\n", penX, vp.py(baselineY))
			} else {
				fmt.Fprintf(&vp.stream, "1 0 0 1 %.3f %.3f Tm\n", penX, vp.py(baselineY))
			}
			curOblique = p0.oblique
		}
		if p0.alias != curAlias {
			vp.fonts[p0.alias] = p0.objID
			fmt.Fprintf(&vp.stream, "%s %.3f Tf ", p0.alias, size)
			curAlias = p0.alias
		}
		j := i
		if p0.isType3 {
			vp.stream.WriteByte('<')
			for j < len(parts) && parts[j].isType3 && parts[j].alias == p0.alias && parts[j].oblique == p0.oblique {
				if j > i && parts[j].code == parts[j-1].code && parts[j-1].w*scale < 0.35*size {
					break
				}
				fmt.Fprintf(&vp.stream, "%02X", parts[j].code)
				penX += parts[j].w * scale
				j++
			}
			vp.stream.WriteString("> Tj\n")
		} else {
			vp.stream.WriteByte('(')
			for j < len(parts) && !parts[j].isType3 && parts[j].alias == p0.alias && parts[j].oblique == p0.oblique {
				b := parts[j].ascii
				if b == '\\' || b == '(' || b == ')' {
					vp.stream.WriteByte('\\')
				}
				vp.stream.WriteByte(b)
				penX += parts[j].w * scale
				j++
			}
			vp.stream.WriteString(") Tj\n")
		}
		i = j
	}
	vp.stream.WriteString("ET\n")
	vp.Restore()
}

// DrawImage embeds a bitmap image (opaque JPEG or RGBA Flate + /SMask) on the page.
func (vp *VectorPage) DrawImage(img image.Image, x, y, w, h, radius float64) {
	if img == nil || w <= 0 || h <= 0 {
		return
	}
	b := img.Bounds()
	pw, ph := b.Dx(), b.Dy()
	if pw <= 0 || ph <= 0 {
		return
	}

	hasAlpha := false
	rgb := make([]byte, pw*ph*3)
	alpha := make([]byte, pw*ph)
	offRGB, offA := 0, 0
	for yy := b.Min.Y; yy < b.Max.Y; yy++ {
		for xx := b.Min.X; xx < b.Max.X; xx++ {
			r32, g32, b32, a32 := img.At(xx, yy).RGBA()
			a8 := uint8(a32 >> 8)
			if a8 != 255 {
				hasAlpha = true
			}
			// Convert Go's alpha-premultiplied RGBA() back to straight RGB for PDF /SMask compositing.
			if a32 > 0 && a32 < 0xffff {
				rgb[offRGB] = uint8(min(255, (r32*255+a32/2)/a32))
				rgb[offRGB+1] = uint8(min(255, (g32*255+a32/2)/a32))
				rgb[offRGB+2] = uint8(min(255, (b32*255+a32/2)/a32))
			} else {
				rgb[offRGB] = uint8(r32 >> 8)
				rgb[offRGB+1] = uint8(g32 >> 8)
				rgb[offRGB+2] = uint8(b32 >> 8)
			}
			alpha[offA] = a8
			offRGB += 3
			offA++
		}
	}

	imgID := vp.writer.allocID()
	if !hasAlpha {
		var jbuf bytes.Buffer
		if err := jpeg.Encode(&jbuf, img, &jpeg.Options{Quality: 90}); err == nil {
			vp.writer.object(imgID, fmt.Sprintf(
				"<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>",
				pw, ph, jbuf.Len()), jbuf.Bytes())
		} else {
			comp := flateCompress(rgb)
			vp.writer.object(imgID, fmt.Sprintf(
				"<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>",
				pw, ph, len(comp)), comp)
		}
	} else {
		smaskID := vp.writer.allocID()
		compA := flateCompress(alpha)
		vp.writer.object(smaskID, fmt.Sprintf(
			"<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /FlateDecode /Length %d >>",
			pw, ph, len(compA)), compA)
		compRGB := flateCompress(rgb)
		vp.writer.object(imgID, fmt.Sprintf(
			"<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceRGB /BitsPerComponent 8 /SMask %d 0 R /Filter /FlateDecode /Length %d >>",
			pw, ph, smaskID, len(compRGB)), compRGB)
	}

	vp.nextImg++
	alias := fmt.Sprintf("/Im%d", vp.nextImg)
	vp.images = append(vp.images, vectorImageObj{alias: alias, objID: imgID})

	if radius > 0.1 {
		vp.PushClip(x, y, w, h, radius)
	} else {
		vp.Save()
	}
	fmt.Fprintf(&vp.stream, "%.4f 0 0 %.4f %.4f %.4f cm %s Do\n", w, h, x, vp.py(y+h), alias)
	vp.Restore()
}

// AddLinkURI adds a clickable external hyperlink over rect (x, y, w, h).
func (vp *VectorPage) AddLinkURI(x, y, w, h float64, uri string) {
	if uri == "" || w <= 0 || h <= 0 {
		return
	}
	vp.links = append(vp.links, LinkAnnot{X: x, Y: y, W: w, H: h, URI: uri})
}

// AddLinkDest adds a clickable internal jump to targetPage (0-based) at top-down targetY.
func (vp *VectorPage) AddLinkDest(x, y, w, h float64, targetPage int, targetY float64) {
	if targetPage < 0 || w <= 0 || h <= 0 {
		return
	}
	vp.links = append(vp.links, LinkAnnot{X: x, Y: y, W: w, H: h, TargetPage: targetPage, TargetY: targetY})
}

// FinishVectorPage compresses the page's content stream and writes its /Page
// and /Annot objects to disk immediately.
func (w *Writer) FinishVectorPage(vp *VectorPage) error {
	if w.closed {
		return fmt.Errorf("pdf: writer is closed")
	}
	if w.err != nil {
		return w.err
	}
	if vp == nil {
		return fmt.Errorf("pdf: nil page")
	}

	w.pages = append(w.pages, vp.objID)
	w.lastHeight = vp.Height

	var extGS strings.Builder
	if len(vp.gsByAlpha) > 0 {
		extGS.WriteString("/ExtGState << ")
		alphas := make([]int, 0, len(vp.gsByAlpha))
		for a := range vp.gsByAlpha {
			alphas = append(alphas, int(a))
		}
		sort.Ints(alphas)
		for _, a := range alphas {
			name := vp.gsByAlpha[uint16(a)]
			alphaVal := float64(a) / 255.0
			gsID := w.ensureAlphaGS(uint16(a), alphaVal)
			fmt.Fprintf(&extGS, "%s %d 0 R ", name, gsID)
		}
		extGS.WriteString(">> ")
	}

	var fontDict strings.Builder
	if len(vp.fonts) > 0 {
		fontDict.WriteString("/Font << ")
		aliases := make([]string, 0, len(vp.fonts))
		for alias := range vp.fonts {
			aliases = append(aliases, alias)
		}
		sort.Strings(aliases)
		for _, alias := range aliases {
			fmt.Fprintf(&fontDict, "%s %d 0 R ", alias, vp.fonts[alias])
		}
		fontDict.WriteString(">> ")
	}

	var xobjDict strings.Builder
	if len(vp.images) > 0 {
		xobjDict.WriteString("/XObject << ")
		for _, im := range vp.images {
			fmt.Fprintf(&xobjDict, "%s %d 0 R ", im.alias, im.objID)
		}
		xobjDict.WriteString(">> ")
	}

	var annotDict strings.Builder
	if len(vp.links) > 0 {
		annotDict.WriteString("/Annots [ ")
		for _, lnk := range vp.links {
			annID := w.allocID()
			llx, lly := lnk.X, vp.Height-(lnk.Y+lnk.H)
			urx, ury := lnk.X+lnk.W, vp.Height-lnk.Y
			if lnk.URI != "" {
				w.object(annID, fmt.Sprintf(
					"<< /Type /Annot /Subtype /Link /Rect [%.2f %.2f %.2f %.2f] /Border [0 0 0] /A << /S /URI /URI %s >> >>",
					llx, lly, urx, ury, literalString(lnk.URI)), nil)
			} else {
				targetID := w.pageObjID(lnk.TargetPage)
				pdfTargetY := max(0, vp.Height-lnk.TargetY)
				w.object(annID, fmt.Sprintf(
					"<< /Type /Annot /Subtype /Link /Rect [%.2f %.2f %.2f %.2f] /Border [0 0 0] /Dest [%d 0 R /XYZ 0 %.2f null] >>",
					llx, lly, urx, ury, targetID, pdfTargetY), nil)
			}
			fmt.Fprintf(&annotDict, "%d 0 R ", annID)
		}
		annotDict.WriteString("] ")
	}

	comp := flateCompress(vp.stream.Bytes())
	contentID := w.allocID()
	w.object(contentID, fmt.Sprintf("<< /Filter /FlateDecode /Length %d >>", len(comp)), comp)

	w.object(vp.objID, fmt.Sprintf(
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %.2f %.2f] /Resources << %s%s%s>> %s/Contents %d 0 R >>",
		vp.Width, vp.Height, fontDict.String(), extGS.String(), xobjDict.String(), annotDict.String(), contentID,
	), nil)
	return w.err
}

func literalString(s string) string {
	var b strings.Builder
	b.WriteByte('(')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '(' || c == ')' || c == '\\' {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	b.WriteByte(')')
	return b.String()
}

func (w *Writer) writeOutlines(rootID int) {
	items := w.outlines
	if len(items) == 0 {
		return
	}
	type oNode struct {
		objID    int
		item     OutlineItem
		parent   int
		children []int
	}
	nodes := make([]oNode, len(items))
	for i, it := range items {
		nodes[i] = oNode{objID: w.allocID(), item: it, parent: -1}
	}
	var top []int
	var stack []int
	for i := range nodes {
		lvl := max(1, nodes[i].item.Level)
		for len(stack) > 0 && max(1, nodes[stack[len(stack)-1]].item.Level) >= lvl {
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			nodes[i].parent = -1
			top = append(top, i)
		} else {
			p := stack[len(stack)-1]
			nodes[i].parent = p
			nodes[p].children = append(nodes[p].children, i)
		}
		stack = append(stack, i)
	}

	// Sibling chains for parent -> siblings slice.
	prevOf := make([]int, len(nodes))
	nextOf := make([]int, len(nodes))
	for i := range nodes {
		prevOf[i], nextOf[i] = -1, -1
	}
	linkSiblings := func(list []int) {
		for k, idx := range list {
			if k > 0 {
				prevOf[idx] = list[k-1]
			}
			if k+1 < len(list) {
				nextOf[idx] = list[k+1]
			}
		}
	}
	linkSiblings(top)
	for i := range nodes {
		linkSiblings(nodes[i].children)
	}

	defaultH := A4Height
	if w.lastHeight > 0 {
		defaultH = w.lastHeight
	}

	w.object(rootID, fmt.Sprintf("<< /Type /Outlines /First %d 0 R /Last %d 0 R /Count %d >>",
		nodes[top[0]].objID, nodes[top[len(top)-1]].objID, len(top)), nil)

	for i, n := range nodes {
		var sb strings.Builder
		parentID := rootID
		if n.parent >= 0 {
			parentID = nodes[n.parent].objID
		}
		pageIdx := min(max(0, n.item.Page), max(0, len(w.pages)-1))
		pageID := w.pageObjID(pageIdx)
		pdfY := max(0, defaultH-n.item.Y)
		fmt.Fprintf(&sb, "<< /Title %s /Parent %d 0 R /Dest [%d 0 R /XYZ 0 %.2f null]",
			textString(n.item.Title), parentID, pageID, pdfY)
		if prevOf[i] >= 0 {
			fmt.Fprintf(&sb, " /Prev %d 0 R", nodes[prevOf[i]].objID)
		}
		if nextOf[i] >= 0 {
			fmt.Fprintf(&sb, " /Next %d 0 R", nodes[nextOf[i]].objID)
		}
		if len(n.children) > 0 {
			fmt.Fprintf(&sb, " /First %d 0 R /Last %d 0 R /Count %d",
				nodes[n.children[0]].objID, nodes[n.children[len(n.children)-1]].objID, len(n.children))
		}
		sb.WriteString(" >>")
		w.object(n.objID, sb.String(), nil)
	}
}
