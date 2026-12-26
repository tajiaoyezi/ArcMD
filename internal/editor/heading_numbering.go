package editor

import (
	"strconv"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/textlayout"
	"github.com/egoist/mygo/ui"
)

// headingNumbers follows the document order, including headings inside folded
// sections. A level jump creates a single child of the closest preceding parent.
func headingNumbers(doc *document.Document) map[string]string {
	if !doc.HeadingNumbering {
		return nil
	}
	numbers := make(map[string]string)
	first := 0
	if doc.HasPageTitle() {
		first = 1
	}
	var levels, counts [6]int
	depth := 0
	for _, block := range doc.Blocks[first:] {
		if block.Kind != "heading" || block.VisibleText() == "" {
			continue
		}
		level := min(6, max(1, block.Level))
		for depth > 0 && levels[depth-1] >= level {
			depth--
		}
		levels[depth] = level
		counts[depth]++
		clear(counts[depth+1:])
		depth++
		var number [32]byte
		label := number[:0]
		for i, count := range counts[:depth] {
			if i > 0 {
				label = append(label, '.')
			}
			label = strconv.AppendInt(label, int64(count), 10)
		}
		numbers[block.ID] = string(label)
	}
	return numbers
}

// SetHeadingNumbering updates the document setting from an editor command.
func (e *Editor) SetHeadingNumbering(enabled bool) {
	if !e.ReadOnly {
		e.Engine.SetHeadingNumbering(enabled)
		e.sync()
		e.invalidate()
	}
}

func (e *Editor) outlineHeadingLabel(item outlineItem) string {
	if number := e.layoutInputs.headingNumbers[item.id]; number != "" {
		return number + " " + item.text
	}
	return item.text
}

func headingNumberInset(number string, headingSize float32) float32 {
	return (float32(len(number))*0.65 + 0.35) * headingSize
}

func headingNumberFont(headingSize float32) textlayout.Font {
	return textlayout.Font{Family: "monospace", Features: "tnum", Size: headingSize * 0.85, Weight: 500}
}

func headingNumberPosition(r row, number string) (x, baseline float32) {
	lineX, lineBaseline := r.layout.FirstLinePosition()
	return r.x + lineX - headingNumberInset(number, r.size), r.y + lineBaseline
}

func (e *Editor) paintHeadingNumber(p *ui.Painter, bounds ui.Rect, r row) {
	number := e.layoutInputs.headingNumbers[r.leaf.Block.ID]
	if number == "" {
		return
	}
	prefix := e.markerLayout(number, headingNumberFont(r.size))
	_, prefixBaseline := prefix.FirstLinePosition()
	x, baseline := headingNumberPosition(r, number)
	dx, dy := e.visualOffset(r)
	prefix.Draw(p, bounds.X+dx+x, bounds.Y+dy+baseline-prefixBaseline, e.page.Marker)
}
