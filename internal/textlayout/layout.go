// Package textlayout retains shaped MyGo text in ArcMD's UTF-16 coordinate
// system. Document offsets and native input ranges use these same coordinates.
package textlayout

import (
	"math"
	"slices"
	"sort"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Font is the comparable set of font metrics used in document layout caches.
type Font struct {
	Family, Features string
	Size, LineHeight float32
	LetterSpacing    float32
	Weight           int
	Italic           bool
}

func (f Font) Style() style.Attr {
	return style.Of(style.Font(f.Family), style.FontSize(f.Size), style.LineHeight(f.LineHeight),
		style.LetterSpacing(f.LetterSpacing),
		style.FontWeight(style.Weight(f.Weight)), style.Italic(f.Italic), style.FontFeatures(f.Features))
}

type TextLine struct {
	Rect                      ui.Rect
	Baseline, Ascent, Descent float32
	Start, End                int
	RTL                       bool
}

// GlyphRun describes one positioned visual cluster on a shaped line in layout
// DIP coordinates. Start and End are UTF-16 offsets in the layout text.
type GlyphRun struct {
	Start, End int
	X, W       float32
	Baseline   float32
	RTL        bool
}

type Object struct {
	Index int
	Rect  ui.Rect
}

type caretGeometry interface {
	Caret(int) (float32, float32, float32)
	IndexAt(float32, float32) int
	PreviousBoundary(int) int
	NextBoundary(int) int
}

type spanBackground struct {
	bg            style.Color
	textBg        style.Color
	radius        float32
	pad           style.Edges
	baselineShift float32
	hugs          bool
	padded        bool
}

type TextLayout struct {
	geometry caretGeometry
	spans    []ui.Span
	units    []int // rune -> UTF-16, omitted when they coincide
	length   int   // runes
	plain    bool

	bgOnce  bool
	bgReady bool
	bgEnds  []int
	bgSpecs []spanBackground
	bgHugs  bool
	hasPadX bool
	fgSpans []ui.Span
}

// MyGo exports the shaping function but keeps the concrete result type in its
// internal text package. Infer that type once so the same cached layout can
// supply both drawing and hit testing.
func nativeResult[T caretGeometry](_ func([]ui.Span, style.Attr, ui.TextShape) T) func(*TextLayout) T {
	return func(l *TextLayout) T { return l.geometry.(T) }
}

var native = nativeResult(ui.ShapeRichTextWith)

func ShapeText(text string, font style.Attr, width float32) *TextLayout {
	return ShapeRichTextWith([]ui.Span{{Text: text}}, font, ui.TextShape{Width: width})
}

func ShapeRichText(spans []ui.Span, font style.Attr, width float32) *TextLayout {
	return ShapeRichTextWith(spans, font, ui.TextShape{Width: width})
}

func ShapeRichTextWith(spans []ui.Span, font style.Attr, shape ui.TextShape) *TextLayout {
	geometry := ui.ShapeRichTextWith(spans, font, shape)
	plain := true
	for _, sp := range spans {
		if sp.Style != (style.Attr{}) || sp.ObjectWidth > 0 {
			plain = false
			break
		}
	}
	l := &TextLayout{geometry: geometry, spans: slices.Clone(spans), length: len(geometry.Runes), plain: plain}
	for i, r := range geometry.Runes {
		if r <= 0xffff {
			continue
		}
		l.units = make([]int, len(geometry.Runes)+1)
		for j := range i {
			l.units[j] = j
		}
		offset := i
		for j, r := range geometry.Runes[i:] {
			l.units[i+j] = offset
			offset += utf16.RuneLen(r)
		}
		l.units[l.length] = offset
		break
	}
	return l
}

func (l *TextLayout) utf16Index(i int) int {
	if l.units == nil {
		return i
	}
	return l.units[i]
}

func (l *TextLayout) runeIndex(offset int, forward bool) int {
	i := max(0, min(offset, l.utf16Index(l.length)))
	if l.units != nil {
		j, exact := slices.BinarySearch(l.units, i)
		i = j
		if !exact && !forward {
			i--
		}
	}
	if i == 0 || i == l.length {
		return i
	}
	if forward {
		return l.geometry.NextBoundary(i - 1)
	}
	return l.geometry.PreviousBoundary(i + 1)
}

func (l *TextLayout) Size() (float32, float32) {
	n := native(l)
	return n.Width, n.Height
}

// FirstLinePosition returns the first line's left edge and baseline
// without allocating a slice for the other lines.
func (l *TextLayout) FirstLinePosition() (x, baseline float32) {
	lines := native(l).Lines
	if len(lines) == 0 {
		return 0, 0
	}
	first := lines[0]
	return first.X, first.Baseline
}

func (l *TextLayout) Lines() []TextLine {
	lines := native(l).Lines
	out := make([]TextLine, len(lines))
	for i, line := range lines {
		out[i] = TextLine{
			Rect:     ui.Rect{X: line.X, Y: line.Y, W: line.Width, H: line.Height},
			Baseline: line.Baseline, Ascent: line.Ascent, Descent: line.Descent, RTL: line.RTL,
			Start: l.utf16Index(line.Start), End: l.utf16Index(line.End),
		}
	}
	return out
}

// TextBetween returns the text of the lines that show between two heights.
func (l *TextLayout) TextBetween(top, bottom float32) ui.TextInputRange {
	lines := native(l).Lines
	first := sort.Search(len(lines), func(i int) bool { return lines[i].Y+lines[i].Height > top })
	end := sort.Search(len(lines), func(i int) bool { return lines[i].Y >= bottom })
	if first >= end {
		return ui.TextInputRange{}
	}
	return ui.TextInputRange{Start: l.utf16Index(lines[first].Start), End: l.utf16Index(lines[end-1].End)}
}

// LineOf returns the bounds of the line that the text at offset is on.
func (l *TextLayout) LineOf(offset int) ui.Rect {
	lines := native(l).Lines
	if len(lines) == 0 {
		return ui.Rect{}
	}
	at := l.runeOffset(offset)
	line := lines[max(0, sort.Search(len(lines), func(i int) bool { return lines[i].Start > at })-1)]
	return ui.Rect{X: line.X, Y: line.Y, W: line.Width, H: line.Height}
}

func (l *TextLayout) Caret(offset int) ui.Rect {
	x, y, h := l.geometry.Caret(l.runeIndex(offset, false))
	return ui.Rect{X: x, Y: y, W: 1, H: h}
}

func (l *TextLayout) IndexAt(pt ui.Point) int {
	return l.utf16Index(l.geometry.IndexAt(pt.X, pt.Y))
}

func (l *TextLayout) PreviousBoundary(offset int) int {
	return l.utf16Index(l.geometry.PreviousBoundary(l.runeIndex(offset, true)))
}

func (l *TextLayout) NextBoundary(offset int) int {
	return l.utf16Index(l.geometry.NextBoundary(l.runeIndex(offset, false)))
}

func (l *TextLayout) runeOffset(offset int) int {
	i := max(0, min(offset, l.utf16Index(l.length)))
	if l.units == nil {
		return i
	}
	j, exact := slices.BinarySearch(l.units, i)
	if !exact && j > 0 {
		j--
	}
	return j
}

// GlyphRuns returns the positioned visual clusters overlapping r in visual
// left-to-right order within each line. Each LTR cluster's width is clamped
// against the next visual cluster on the same line so kerning overhangs across
// styled run boundaries do not spill into the following glyph.
func (l *TextLayout) GlyphRuns(r ui.TextInputRange) []GlyphRun {
	if l == nil {
		return nil
	}
	start, end := min(r.Start, r.End), max(r.Start, r.End)
	rStart, rEnd := l.runeOffset(start), l.runeOffset(end)
	if rStart >= rEnd {
		return nil
	}
	nat := native(l)
	var out []GlyphRun
	for li := range nat.Lines {
		line := &nat.Lines[li]
		if line.Start >= rEnd {
			break
		}
		if line.End <= rStart {
			continue
		}
		gs := line.Glyphs
		for i := 0; i < len(gs); {
			g0 := gs[i]
			next := i + 1
			left, right := g0.X, g0.X+g0.Advance
			for next < len(gs) && gs[next].Cluster == g0.Cluster && gs[next].Runes == g0.Runes {
				g := gs[next]
				left = min(left, g.X)
				right = max(right, g.X+g.Advance)
				next++
			}
			if g0.Object || g0.Runes <= 0 {
				i = next
				continue
			}
			if !g0.RTL && next < len(gs) {
				nextLeft := gs[next].X
				for k := next + 1; k < len(gs) && gs[k].Cluster == gs[next].Cluster && gs[k].Runes == gs[next].Runes; k++ {
					nextLeft = min(nextLeft, gs[k].X)
				}
				if nextLeft > left && nextLeft < right {
					right = nextLeft
				}
			}
			cStart, cEnd := g0.Cluster, g0.Cluster+g0.Runes
			a, z := max(rStart, cStart), min(rEnd, cEnd)
			if a < z {
				x0, x1 := left, right
				if a != cStart || z != cEnd {
					p0 := float32(a-cStart) / float32(g0.Runes)
					p1 := float32(z-cStart) / float32(g0.Runes)
					if g0.RTL {
						p0, p1 = 1-p1, 1-p0
					}
					x0 = left + (right-left)*p0
					x1 = left + (right-left)*p1
				}
				out = append(out, GlyphRun{
					Start:    l.utf16Index(a),
					End:      l.utf16Index(z),
					X:        x0,
					W:        max(0, x1-x0),
					Baseline: g0.Y,
					RTL:      g0.RTL,
				})
			}
			i = next
		}
	}
	return out
}

func (l *TextLayout) SelectionRects(ranges ...ui.TextInputRange) []ui.Rect {
	var out []ui.Rect
	for _, r := range ranges {
		start, end := min(r.Start, r.End), max(r.Start, r.End)
		for _, box := range native(l).SelectionVisual(l.runeIndex(start, false), l.runeIndex(end, true), false) {
			out = append(out, ui.Rect{X: box.X, Y: box.Y, W: box.W, H: box.H})
		}
	}
	return out
}

// HighlightRects returns selection highlight rectangles for ranges, expanding
// across layout-reserved horizontal span padding (such as inline #tag badges)
// so a continuous selection does not leave narrow unpainted slits at padded
// span boundaries.
func (l *TextLayout) HighlightRects(ranges ...ui.TextInputRange) []ui.Rect {
	if l == nil {
		return nil
	}
	l.initBackgrounds()
	if !l.hasPadX {
		return l.SelectionRects(ranges...)
	}
	nat := native(l)
	spanAt := func(cluster int) int {
		k := sort.SearchInts(l.bgEnds, cluster+1)
		if k >= len(l.bgSpecs) {
			return -1
		}
		return k
	}
	var out []ui.Rect
	for _, r := range ranges {
		start, end := min(r.Start, r.End), max(r.Start, r.End)
		rStart, rEnd := l.runeIndex(start, false), l.runeIndex(end, true)
		if rStart >= rEnd {
			continue
		}
		var pieces []ui.Rect
		for _, box := range nat.SelectionVisual(rStart, rEnd, false) {
			pieces = append(pieces, ui.Rect{X: box.X, Y: box.Y, W: box.W, H: box.H})
		}
		for li := range nat.Lines {
			line := &nat.Lines[li]
			if line.End < rStart || line.Start >= rEnd {
				continue
			}
			gs := line.Glyphs
			for i := 0; i < len(gs); {
				k := spanAt(gs[i].Cluster)
				x0, x1 := float32(math.MaxFloat32), float32(-math.MaxFloat32)
				runStart, runEnd := math.MaxInt, -1
				j := i
				for ; j < len(gs) && spanAt(gs[j].Cluster) == k; j++ {
					x0, x1 = min(x0, gs[j].X), max(x1, gs[j].X+gs[j].Advance)
					if gs[j].Runes > 0 {
						runStart = min(runStart, gs[j].Cluster)
						runEnd = max(runEnd, gs[j].Cluster+gs[j].Runes)
					}
				}
				if k >= 0 && runEnd > runStart {
					spec := &l.bgSpecs[k]
					if spec.padded {
						pl0, pr0 := max(spec.pad.Left, 0), max(spec.pad.Right, 0)
						px, extraStart := min(pl0, pr0), max(pl0, pr0)-min(pl0, pr0)
						pl, pr := px, px
						if gs[i].RTL {
							pr += extraStart
						} else {
							pl += extraStart
						}
						coversStart := rStart <= runStart && rEnd > runStart && (rStart < runStart || rEnd >= runEnd)
						coversEnd := rStart < runEnd && rEnd >= runEnd && (rEnd > runEnd || rStart <= runStart)
						expandLeft, expandRight := coversStart, coversEnd
						if gs[i].RTL {
							expandLeft, expandRight = coversEnd, coversStart
						}
						if expandLeft && pl > 0 {
							pieces = append(pieces, ui.Rect{X: x0 - pl, Y: line.Y, W: pl, H: line.Height})
						}
						if expandRight && pr > 0 {
							pieces = append(pieces, ui.Rect{X: x1, Y: line.Y, W: pr, H: line.Height})
						}
					}
				}
				i = j
			}
		}
		sort.Slice(pieces, func(a, b int) bool {
			if pieces[a].Y != pieces[b].Y {
				return pieces[a].Y < pieces[b].Y
			}
			return pieces[a].X < pieces[b].X
		})
		rangeBase := len(out)
		for _, rc := range pieces {
			if rc.W <= 0 {
				continue
			}
			if n := len(out); n > rangeBase && out[n-1].Y == rc.Y && out[n-1].H == rc.H && out[n-1].X+out[n-1].W >= rc.X-0.5 {
				right := max(out[n-1].X+out[n-1].W, rc.X+rc.W)
				out[n-1].X = min(out[n-1].X, rc.X)
				out[n-1].W = right - out[n-1].X
			} else {
				out = append(out, rc)
			}
		}
	}
	return out
}

func (l *TextLayout) Objects() []Object {
	type box struct{ height, descent, shift float32 }
	var objects map[int]box
	i := 0
	for _, sp := range l.spans {
		n := utf8.RuneCountInString(sp.Text)
		if sp.ObjectWidth > 0 {
			if objects == nil {
				objects = make(map[int]box)
			}
			b := box{sp.ObjectHeight, sp.ObjectDescent, style.Resolve(sp.Style).BaselineShift()}
			for j := range n {
				objects[i+j] = b
			}
		}
		i += n
	}
	if len(objects) == 0 {
		return nil
	}
	var out []Object
	for _, line := range native(l).Lines {
		for _, g := range line.Glyphs {
			if g.Object {
				b := objects[g.Cluster]
				out = append(out, Object{l.utf16Index(g.Cluster), ui.Rect{X: g.X, Y: line.Baseline - b.height - b.shift, W: g.Advance, H: b.height + b.descent}})
			}
		}
	}
	return out
}

func (l *TextLayout) initBackgrounds() {
	if l == nil || l.plain || l.bgOnce {
		return
	}
	l.bgOnce = true
	var specs []spanBackground
	var ends []int
	var anyBg bool
	end := 0
	for i, sp := range l.spans {
		end += utf8.RuneCountInString(sp.Text)
		if ends != nil {
			ends[i] = end
		}
		if sp.Style == (style.Attr{}) {
			continue
		}
		res := style.Resolve(sp.Style)
		bg, textBg := res.Background(), res.TextBackground()
		pad := res.Padding()
		padX := pad.IsSet() && (pad.Left > 0 || pad.Right > 0)
		if !bg.IsSet() && !textBg.IsSet() && !padX {
			continue
		}
		if specs == nil {
			specs = make([]spanBackground, len(l.spans))
			ends = make([]int, len(l.spans))
			prev := 0
			for j := range i {
				prev += utf8.RuneCountInString(l.spans[j].Text)
				ends[j] = prev
			}
			ends[i] = end
		}
		if res.Invisible() {
			if bg.IsSet() {
				bg = bg.Alpha(0)
			}
			if textBg.IsSet() {
				textBg = textBg.Alpha(0)
			}
		} else if a, ok := res.Opacity(); ok {
			if bg.IsSet() {
				bg = bg.Alpha(a)
			}
			if textBg.IsSet() {
				textBg = textBg.Alpha(a)
			}
		}
		padded := pad.IsSet() && (pad.Top > 0 || pad.Right > 0 || pad.Bottom > 0 || pad.Left > 0)
		rad := res.Radius()
		hugs := rad > 0 || padded
		specs[i] = spanBackground{
			bg:            bg,
			textBg:        textBg,
			radius:        rad,
			pad:           pad,
			baselineShift: res.BaselineShift(),
			hugs:          hugs,
			padded:        padded,
		}
		if bg.IsSet() || textBg.IsSet() {
			anyBg = true
		}
		if bg.IsSet() && hugs {
			l.bgHugs = true
		}
		if padX {
			l.hasPadX = true
		}
	}
	if specs == nil {
		return
	}
	l.bgEnds = ends
	l.bgSpecs = specs
	if !anyBg {
		return
	}
	l.bgReady = true
	fg := make([]ui.Span, len(l.spans))
	copy(fg, l.spans)
	for i, spec := range specs {
		if !spec.bg.IsSet() && !spec.textBg.IsSet() {
			continue
		}
		st := fg[i].Style
		if spec.bg.IsSet() {
			st = style.Of(st, style.Background(style.Transparent))
		}
		if spec.textBg.IsSet() {
			st = style.Of(st, style.TextBackground(style.Transparent))
		}
		fg[i].Style = st
	}
	l.fgSpans = fg
}

// DrawBackgrounds paints only the Background and TextBackground fills of l's
// spans, matching MyGo's TextSpans geometry so callers can layer selection or
// search highlights between span backgrounds and glyphs.
func (l *TextLayout) DrawBackgrounds(p *ui.Painter, x, y float32) {
	if l == nil {
		return
	}
	l.initBackgrounds()
	if !l.bgReady {
		return
	}
	nat := native(l)
	start := 0
	for k, spec := range l.bgSpecs {
		end := l.bgEnds[k]
		if spec.textBg.IsSet() {
			for _, r := range nat.Selection(start, end) {
				p.Fill(ui.Rect{X: x + r.X, Y: y + r.Y, W: r.W, H: r.H}, spec.textBg, 0)
			}
		}
		if spec.bg.IsSet() && !spec.hugs {
			for _, r := range nat.Selection(start, end) {
				p.Fill(ui.Rect{X: x + r.X, Y: y + r.Y, W: r.W, H: r.H}, spec.bg, 0)
			}
		}
		start = end
	}
	if !l.bgHugs {
		return
	}
	spanAt := func(cluster int) int {
		k := sort.SearchInts(l.bgEnds, cluster+1)
		if k >= len(l.bgSpecs) {
			return -1
		}
		return k
	}
	canMergeHug := func(a, b int) bool {
		if a == b {
			return true
		}
		if a < 0 || b < 0 {
			return false
		}
		sa, sb := &l.bgSpecs[a], &l.bgSpecs[b]
		return sa.bg.IsSet() && sa.hugs && !sa.padded &&
			sb.bg.IsSet() && sb.hugs && !sb.padded &&
			sa.bg == sb.bg && sa.radius == sb.radius && sa.baselineShift == sb.baselineShift
	}
	for li := range nat.Lines {
		line := &nat.Lines[li]
		gs := line.Glyphs
		for i := 0; i < len(gs); {
			k := spanAt(gs[i].Cluster)
			x0, x1 := float32(math.MaxFloat32), float32(-math.MaxFloat32)
			size := gs[i].Size
			j := i
			for ; j < len(gs) && canMergeHug(k, spanAt(gs[j].Cluster)) && gs[j].RTL == gs[i].RTL; j++ {
				x0, x1 = min(x0, gs[j].X), max(x1, gs[j].X+gs[j].Advance)
				size = max(size, gs[j].Size)
			}
			if k >= 0 {
				spec := &l.bgSpecs[k]
				if spec.bg.IsSet() && spec.hugs {
					px, extraStart := min(size*0.22, spec.radius), float32(0)
					var pt, pb float32
					if spec.padded {
						pl0, pr0 := max(spec.pad.Left, 0), max(spec.pad.Right, 0)
						px, extraStart = min(pl0, pr0), max(pl0, pr0)-min(pl0, pr0)
						pt, pb = max(spec.pad.Top, 0), max(spec.pad.Bottom, 0)
					}
					pl, pr := px, px
					if gs[i].RTL {
						pr += extraStart
					} else {
						pl += extraStart
					}
					base := line.Baseline - spec.baselineShift
					p.Fill(ui.Rect{
						X: x + x0 - pl,
						Y: y + base - size*0.98 - pt,
						W: x1 - x0 + pl + pr,
						H: size*1.32 + pt + pb,
					}, spec.bg, spec.radius)
				}
			}
			i = j
		}
	}
}

// DrawForeground paints l's glyphs, effects, and decoration lines without span
// backgrounds. Pair with DrawBackgrounds when layering selection or search
// highlights between backgrounds and text.
func (l *TextLayout) DrawForeground(p *ui.Painter, x, y float32, ink style.Color) {
	if l == nil {
		return
	}
	if l.plain {
		p.Text(native(l), x, y, ink)
		return
	}
	l.initBackgrounds()
	if l.bgReady {
		p.TextSpans(native(l), l.fgSpans, x, y, ink)
		return
	}
	p.TextSpans(native(l), l.spans, x, y, ink)
}

// DrawForegroundTinted paints l's foreground glyphs like DrawForeground while
// recoloring the UTF-16 ranges (in l's coordinate space) to tint without
// reshaping the layout.
func (l *TextLayout) DrawForegroundTinted(p *ui.Painter, x, y float32, ink, tint style.Color, ranges []ui.TextInputRange) {
	if l == nil {
		return
	}
	if len(ranges) == 0 || l.length == 0 {
		l.DrawForeground(p, x, y, ink)
		return
	}
	type runeRange struct{ start, end int }
	merged := make([]runeRange, 0, len(ranges))
	for _, r := range ranges {
		a, z := min(r.Start, r.End), max(r.Start, r.End)
		r0 := l.runeIndex(a, false)
		r1 := l.runeIndex(z, true)
		if r0 < r1 {
			merged = append(merged, runeRange{r0, r1})
		}
	}
	if len(merged) == 0 {
		l.DrawForeground(p, x, y, ink)
		return
	}
	sort.Slice(merged, func(i, j int) bool {
		if merged[i].start != merged[j].start {
			return merged[i].start < merged[j].start
		}
		return merged[i].end < merged[j].end
	})
	compacted := merged[:0]
	for _, rr := range merged {
		if n := len(compacted); n > 0 && rr.start <= compacted[n-1].end {
			compacted[n-1].end = max(compacted[n-1].end, rr.end)
		} else {
			compacted = append(compacted, rr)
		}
	}
	if len(compacted) == 1 && compacted[0].start == 0 && compacted[0].end >= l.length {
		if l.plain {
			p.Text(native(l), x, y, tint)
			return
		}
		l.initBackgrounds()
		base := l.spans
		if l.bgReady {
			base = l.fgSpans
		}
		tinted := make([]ui.Span, len(base))
		for i, sp := range base {
			sp.Style = style.Of(sp.Style, style.TextColor(tint), style.DecorationColor(tint))
			tinted[i] = sp
		}
		p.TextSpans(native(l), tinted, x, y, tint)
		return
	}
	l.initBackgrounds()
	base := l.spans
	if l.bgReady {
		base = l.fgSpans
	}
	if len(base) == 0 {
		base = []ui.Span{{Text: string(native(l).Runes)}}
	}
	out := make([]ui.Span, 0, len(base)+len(compacted)*2)
	pos := 0
	ri := 0
	for _, sp := range base {
		rc := utf8.RuneCountInString(sp.Text)
		if rc == 0 {
			out = append(out, sp)
			continue
		}
		end := pos + rc
		for ri < len(compacted) && compacted[ri].end <= pos {
			ri++
		}
		if ri >= len(compacted) || compacted[ri].start >= end {
			out = append(out, sp)
			pos = end
			continue
		}
		cur := pos
		bytePos := 0
		advanceBytes := func(targetRune int) int {
			for cur < targetRune && bytePos < len(sp.Text) {
				_, sz := utf8.DecodeRuneInString(sp.Text[bytePos:])
				bytePos += sz
				cur++
			}
			return bytePos
		}
		for cur < end {
			for ri < len(compacted) && compacted[ri].end <= cur {
				ri++
			}
			if ri >= len(compacted) || compacted[ri].start >= end {
				piece := sp
				piece.Text = sp.Text[bytePos:]
				out = append(out, piece)
				break
			}
			if cur < compacted[ri].start {
				b0 := bytePos
				b1 := advanceBytes(min(end, compacted[ri].start))
				piece := sp
				piece.Text = sp.Text[b0:b1]
				out = append(out, piece)
				continue
			}
			b0 := bytePos
			b1 := advanceBytes(min(end, compacted[ri].end))
			piece := sp
			piece.Text = sp.Text[b0:b1]
			piece.Style = style.Of(piece.Style, style.TextColor(tint), style.DecorationColor(tint))
			out = append(out, piece)
		}
		pos = end
	}
	p.TextSpans(native(l), out, x, y, ink)
}

func (l *TextLayout) Draw(p *ui.Painter, x, y float32, ink style.Color) {
	if l == nil {
		return
	}
	if l.plain {
		p.Text(native(l), x, y, ink)
		return
	}
	l.initBackgrounds()
	if l.bgHugs {
		l.DrawBackgrounds(p, x, y)
		l.DrawForeground(p, x, y, ink)
		return
	}
	p.TextSpans(native(l), l.spans, x, y, ink)
}
