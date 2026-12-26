package editor

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/document"
)

// visualAutoSpaceEm is the lossless render-time CJK–Latin boundary gap (1/8 em,
// matching CSS text-autospace and staying well within W3C CLReq's 1/4 em ceiling).
const visualAutoSpaceEm = float32(0.125)

// spaced puts a space before text typed at a collapsed caret where it
// meets the text before across Chinese and Latin: a letter or digit after
// a Han character, or a Han character after a letter or digit, as the
// common style for mixed Chinese and English. Code, formulas and source
// keep what is typed.
func (e *Editor) spaced(text string, at int) string {
	if text == "" || e.inImageDestination(at, at) {
		return text
	}
	leaf := e.Engine.LeafAt(at)
	if k := leaf.Block.Kind; k == "code" || k == "raw" || k == "math" || e.Engine.CurrentStyle().Code || e.Engine.CurrentStyle().Kbd {
		return text
	}
	block := leaf.Block.Text()
	before := block[:document.ByteOffset(block, at-leaf.Start)]
	if before == "" {
		return text
	}
	prev, _ := utf8.DecodeLastRuneInString(before)
	next, _ := utf8.DecodeRuneInString(text)
	if (han(prev) && latin(next) || latin(prev) && han(next)) && !e.inUnclosedInlineCode(leaf, at) {
		return " " + text
	}
	return text
}

func han(r rune) bool { return unicode.Is(unicode.Han, r) }

// latin is an ASCII letter or digit: other scripts and punctuation take no
// space.
func latin(r rune) bool { return r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) }

func runDisallowsVisualAutoSpace(r document.Run) bool {
	if r.Style.Code || r.Style.Kbd || r.Style.NoMath || r.IsImage() {
		return true
	}
	if strings.Contains(r.Text, "://") {
		return true
	}
	return false
}

// visualAutoSpaceGaps computes lossless render-time gaps at UTF-16 character
// boundaries where a Han character directly touches an ASCII letter or digit
// without modifying the underlying Markdown text.
func visualAutoSpaceGaps(b *document.Block, size float32) []textGap {
	if b == nil || size <= 0 || literalBlock(b.Kind) || len(b.Runs) == 0 {
		return nil
	}
	text := b.Text()
	if text == "" {
		return nil
	}
	// Quick scan: only inspect further when both Han and ASCII letter/digit appear.
	hasHan, hasLatin := false, false
	for _, r := range text {
		if han(r) {
			hasHan = true
		} else if latin(r) {
			hasLatin = true
		}
		if hasHan && hasLatin {
			break
		}
	}
	if !hasHan || !hasLatin {
		return nil
	}

	tokens := inlineTokensInBlock(b, text)
	inInlineToken := func(byteOff int) bool {
		if len(tokens) == 0 {
			return false
		}
		idx := sort.Search(len(tokens), func(i int) bool { return tokens[i].end > byteOff })
		return idx < len(tokens) && byteOff >= tokens[idx].start
	}

	pad := visualAutoSpaceEm * size
	var gaps []textGap
	var prevRune rune
	prevAllowed := false
	prevHas := false
	byteOff := 0
	u16Off := 0
	for _, run := range b.Runs {
		allowedRun := !runDisallowsVisualAutoSpace(run)
		for i := 0; i < len(run.Text); {
			r, n := utf8.DecodeRuneInString(run.Text[i:])
			curAllowed := allowedRun && !inInlineToken(byteOff)
			if prevHas && prevAllowed && curAllowed && (han(prevRune) && latin(r) || latin(prevRune) && han(r)) {
				gaps = append(gaps, textGap{at: u16Off, pad: pad})
			}
			prevRune = r
			prevAllowed = curAllowed
			prevHas = true
			byteOff += n
			u16Off += document.Len(run.Text[i : i+n])
			i += n
		}
	}
	return gaps
}

func visualAutoSpacePadAt(b *document.Block, end int, size float32) float32 {
	if b == nil || end <= 0 || size <= 0 || literalBlock(b.Kind) {
		return 0
	}
	for _, g := range visualAutoSpaceGaps(b, size) {
		if g.at == end {
			return g.pad
		}
		if g.at > end {
			break
		}
	}
	return 0
}
