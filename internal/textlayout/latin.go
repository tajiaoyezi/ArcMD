package textlayout

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// LatinSegment is a contiguous byte range of text that either prefers the
// body Latin font (Latin == true) or stays on the primary body font.
type LatinSegment struct {
	Start, End int
	Latin      bool
}

// IsBodyLatinRune reports whether r belongs to the Latin/ASCII/digit set that
// should prefer the body Latin font over the primary body font. Fullwidth East
// Asian forms (U+FF00..U+FFEF) and non-Latin scripts stay on the body font.
func IsBodyLatinRune(r rune) bool {
	if r <= 0x007F {
		return r >= 0x0021 && r <= 0x007E
	}
	if r >= 0xFF00 && r <= 0xFFEF {
		return false
	}
	return unicode.Is(unicode.Latin, r)
}

func isLatinExtender(r rune) bool {
	return r == 0x200D || r == 0xFE0E || r == 0xFE0F ||
		unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Me, r)
}

func isInlineBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == '\u2028'
}

func isInlineSpace(r rune) bool {
	return r == ' ' || r == '\u00A0' || r == '\t'
}

// isKeycapBase reports whether text[i:] starts a Unicode emoji keycap sequence
// such as "1\uFE0F\u20E3" or "#\u20E3", which should stay on the body/emoji
// fallback path rather than using a Latin font.
func isKeycapBase(text string, i int, r rune, n int) bool {
	if !(r >= '0' && r <= '9' || r == '#' || r == '*') {
		return false
	}
	rest := text[i+n:]
	next, m := utf8.DecodeRuneInString(rest)
	if next == 0x20E3 {
		return true
	}
	if next == 0xFE0F {
		after, _ := utf8.DecodeRuneInString(rest[m:])
		return after == 0x20E3
	}
	return false
}

// SplitLatinSegments partitions text into contiguous runs for body Latin font
// isolation. Combining marks and joiners stay attached to their base rune.
// Inline spaces stay on the Latin font only when not adjacent to a non-Latin
// rune within the same line, keeping CJK-Latin boundaries symmetric while
// keeping pure-Latin or pure-CJK lines unsplit.
func SplitLatinSegments(text string) []LatinSegment {
	if text == "" {
		return nil
	}

	const (
		clsBody uint8 = iota
		clsLatin
		clsSpace
		clsBreak
	)

	// Fast path: scan once to avoid per-rune scratch allocation when the text
	// is purely non-Latin or purely Latin.
	hasLatin := false
	hasBody := false
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		switch {
		case isInlineBreak(r), isInlineSpace(r), isLatinExtender(r):
		case !isKeycapBase(text, i, r, n) && IsBodyLatinRune(r):
			hasLatin = true
		default:
			hasBody = true
		}
		if hasLatin && hasBody {
			break
		}
		i += n
	}
	if !hasLatin {
		return []LatinSegment{{Start: 0, End: len(text), Latin: false}}
	}
	if !hasBody {
		// Pure Latin text with optional spaces/line breaks stays one segment.
		return []LatinSegment{{Start: 0, End: len(text), Latin: true}}
	}

	type runeTok struct {
		start, end int
		cls        uint8
	}
	toks := make([]runeTok, 0, len(text))
	prevStrong := clsBody
	for i := 0; i < len(text); {
		r, n := utf8.DecodeRuneInString(text[i:])
		var cls uint8
		switch {
		case isInlineBreak(r):
			cls = clsBreak
			prevStrong = clsBody
		case isInlineSpace(r):
			cls = clsSpace
		case isLatinExtender(r):
			cls = prevStrong
		case !isKeycapBase(text, i, r, n) && IsBodyLatinRune(r):
			cls = clsLatin
			prevStrong = clsLatin
		default:
			cls = clsBody
			prevStrong = clsBody
		}
		toks = append(toks, runeTok{start: i, end: i + n, cls: cls})
		i += n
	}

	// Resolve space runs symmetrically against their immediate line neighbors.
	const clsNone uint8 = 255
	for i := 0; i < len(toks); {
		if toks[i].cls != clsSpace {
			i++
			continue
		}
		j := i + 1
		for j < len(toks) && toks[j].cls == clsSpace {
			j++
		}
		left := clsNone
		if i > 0 && toks[i-1].cls != clsBreak {
			left = toks[i-1].cls
		}
		right := clsNone
		if j < len(toks) && toks[j].cls != clsBreak {
			right = toks[j].cls
		}
		resolved := clsBody
		if left != clsBody && right != clsBody && (left == clsLatin || right == clsLatin) {
			resolved = clsLatin
		}
		for k := i; k < j; k++ {
			toks[k].cls = resolved
		}
		i = j
	}

	out := make([]LatinSegment, 0, 4)
	for _, tok := range toks {
		latin := tok.cls == clsLatin
		if n := len(out); n > 0 && out[n-1].Latin == latin {
			out[n-1].End = tok.end
		} else {
			out = append(out, LatinSegment{Start: tok.start, End: tok.end, Latin: latin})
		}
	}
	return out
}

// LatinStyle configures font isolation and optical size/weight calibration for
// Latin runs embedded inside primary (typically CJK) prose.
type LatinStyle struct {
	Family string
	Scale  float32
	Weight int
}

// targetXHeightRatio is the balanced x-height / em target (~0.525em, matching
// SF Pro / Helvetica / CJK visual density) used when optically aligning a
// dedicated Latin typeface with CJK prose.
const targetXHeightRatio = 0.525

// knownXHeightRatios maps normalized Latin typeface family names to their
// lowercase x-height / em ratios so system and popular editorial fonts get
// optical x-height alignment without scanning system font files on the UI thread.
var knownXHeightRatios = map[string]float32{
	"newsreader":                 0.444,
	"halant":                     0.456,
	"eb garamond":                0.426,
	"garamond":                   0.425,
	"adobe garamond pro":         0.425,
	"cormorant garamond":         0.415,
	"baskerville":                0.446,
	"libre baskerville":          0.485,
	"times":                      0.448,
	"times new roman":            0.448,
	"hoefler text":               0.456,
	"palatino":                   0.468,
	"palatino linotype":          0.468,
	"book antiqua":               0.468,
	"charter":                    0.482,
	"bitstream charter":          0.482,
	"iowan old style":            0.478,
	"georgia":                    0.481,
	"source serif 4":             0.478,
	"source serif pro":           0.478,
	"noto serif":                 0.482,
	"lora":                       0.490,
	"literata":                   0.495,
	"crimson text":               0.445,
	"crimson pro":                0.450,
	"spectral":                   0.465,
	"playfair display":           0.475,
	"tiempos text":               0.485,
	"signifier":                  0.475,
	"atkinson hyperlegible":      0.494,
	"atkinson hyperlegible next": 0.494,
	"merriweather":               0.518,
	"ibm plex serif":             0.518,
	"ibm plex sans":              0.525,
	"sf pro":                     0.525,
	"sf pro text":                0.525,
	"helvetica":                  0.523,
	"helvetica neue":             0.523,
	"arial":                      0.519,
	"segoe ui":                   0.530,
	"roboto":                     0.528,
	"geist":                      0.530,
	"inter":                      0.545,
	"inter variable":             0.545,
	"verdana":                    0.545,
}

// LookupLatinXHeightRatio extracts the first concrete family name from a CSS-like
// font-family list and returns its known x-height / em ratio, or 0 if unknown.
func LookupLatinXHeightRatio(familyList string) float32 {
	for part := range strings.SplitSeq(familyList, ",") {
		name := strings.ToLower(strings.Trim(strings.TrimSpace(part), `"'`))
		if name == "" || name == "system-ui" || name == "serif" || name == "sans-serif" || name == "monospace" {
			continue
		}
		if ratio, ok := knownXHeightRatios[name]; ok {
			return ratio
		}
	}
	return 0
}

// OpticalLatinScale computes a gentle font-size multiplier ([0.98, 1.12]) that
// aligns a Latin typeface's x-height with CJK prose. An explicit override > 0
// always wins; unknown fonts return 1.
func OpticalLatinScale(familyList string, measuredXHeightRatio, explicitScale float32) float32 {
	if explicitScale > 0 {
		return explicitScale
	}
	ratio := measuredXHeightRatio
	if ratio <= 0 {
		ratio = LookupLatinXHeightRatio(familyList)
	}
	if ratio <= 0 {
		return 1
	}
	scale := targetXHeightRatio / ratio
	if scale > 0.985 && scale < 1.015 {
		return 1
	}
	return max(0.98, min(1.12, scale))
}

// SplitLatinSpans applies latinFamily only to Latin/ASCII/digit segments of
// spans that do not already declare a custom Font (leaving inline code, <kbd>,
// and inline objects untouched). Spans carrying horizontal Padding (such as
// #tag pills) are never split mid-pill: they use latinFamily only when their
// entire text is Latin.
func SplitLatinSpans(spans []ui.Span, latinFamily string) []ui.Span {
	return SplitLatinSpansWith(spans, 0, LatinStyle{Family: latinFamily})
}

// SplitLatinSpansWith isolates Latin/ASCII/digit runs onto opt.Family and
// optionally applies optical font-size scaling (relative to each span's size or
// baseSize) and a base weight override on unbolded prose runs.
func SplitLatinSpansWith(spans []ui.Span, baseSize float32, opt LatinStyle) []ui.Span {
	if opt.Family == "" || len(spans) == 0 {
		return spans
	}
	applyLatin := func(st style.Attr, hasPadX bool) style.Attr {
		res := style.Resolve(st)
		out := style.Of(st, style.Font(opt.Family))
		if !hasPadX && opt.Scale > 0 && opt.Scale != 1 {
			sz := res.FontSize()
			if sz <= 0 {
				sz = baseSize
			}
			if sz > 0 {
				out = style.Of(out, style.FontSize(sz*opt.Scale))
			}
		}
		if !hasPadX && opt.Weight > 0 && res.FontWeight() == 0 {
			out = style.Of(out, style.FontWeight(style.Weight(opt.Weight)))
		}
		return out
	}
	var out []ui.Span
	for i, sp := range spans {
		if sp.Text == "" || sp.ObjectWidth > 0 {
			if out != nil {
				out = append(out, sp)
			}
			continue
		}
		var hasPadX bool
		if sp.Style != (style.Attr{}) {
			res := style.Resolve(sp.Style)
			if res.Font() != "" {
				if out != nil {
					out = append(out, sp)
				}
				continue
			}
			pad := res.Padding()
			hasPadX = pad.IsSet() && (pad.Left > 0 || pad.Right > 0)
		}
		segs := SplitLatinSegments(sp.Text)
		if len(segs) == 0 || (len(segs) == 1 && !segs[0].Latin) {
			if out != nil {
				out = append(out, sp)
			}
			continue
		}
		if hasPadX && len(segs) > 1 {
			// Keep padded badges (e.g. #中文English) as a single intact pill.
			if out != nil {
				out = append(out, sp)
			}
			continue
		}
		if out == nil {
			out = make([]ui.Span, 0, len(spans)+len(segs))
			out = append(out, spans[:i]...)
		}
		if len(segs) == 1 {
			sp.Style = applyLatin(sp.Style, hasPadX)
			out = append(out, sp)
			continue
		}
		for _, seg := range segs {
			piece := sp
			piece.Text = sp.Text[seg.Start:seg.End]
			if seg.Latin {
				piece.Style = applyLatin(piece.Style, false)
			}
			out = append(out, piece)
		}
	}
	if out == nil {
		return spans
	}
	return out
}

// SplitLatinText splits plain text into ui.Spans so only Latin/ASCII/digit
// segments override the font to latinFamily.
func SplitLatinText(text, latinFamily string) []ui.Span {
	return SplitLatinSpans([]ui.Span{{Text: text}}, latinFamily)
}

// SplitLatinTextWith splits plain text into ui.Spans with optical size/weight calibration.
func SplitLatinTextWith(text string, baseSize float32, opt LatinStyle) []ui.Span {
	return SplitLatinSpansWith([]ui.Span{{Text: text}}, baseSize, opt)
}
