package editor

import (
	"time"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/egoist/mygo/ui"
)

type selectionDrag struct {
	inlineMath  bool
	moved       bool
	manual      bool
	edge        int
	scrollY     float32
	at          time.Time
	startCellID string
	crossedCell bool
}

func (e *Editor) startTextSelection(ev canvasinput.Event, at int) {
	e.cellTabSelection = ui.TextInputRange{}
	e.blurStage = blurIdle
	e.dragging, e.reveal, e.vertical = true, false, false
	startCellID := ""
	if !e.ReadOnly && ev.Mods == 0 && ev.Clicks == 1 {
		if leaf := e.Engine.LeafAt(at); leaf.Block != nil && leaf.Block.Kind == "cell" {
			startCellID = leaf.Block.ID
		}
	}
	e.selectionDrag = selectionDrag{scrollY: e.Scroll.Y(), at: ev.Time, startCellID: startCellID}
	e.outlineState.jump = outlineJump{}
	if ev.Mods&ui.Shift != 0 {
		e.SetSelection(e.Anchor, at)
	} else {
		e.SetSelection(at, at)
	}
}

func (e *Editor) extendSelection(x, y float32) {
	if e.selectionDrag.inlineMath {
		// Keep the source line as the drag target even outside the popover.
		if e.inlinePopLayout != nil {
			e.SetSelection(e.Anchor, e.inlineMathSourceIndex(x))
		}
		return
	}
	if at, ok := e.IndexForPoint(ui.Point{X: x, Y: y}); ok {
		if at > e.Anchor {
			if leaf := e.Engine.LeafAt(at); e.isAtomicOrHiddenImage(leaf.Block) {
				at = leaf.End
			}
		}
		if e.selectionDrag.startCellID != "" {
			if leaf := e.Engine.LeafAt(at); leaf.Block == nil || leaf.Block.ID != e.selectionDrag.startCellID {
				e.selectionDrag.crossedCell = true
			}
		}
		e.SetSelection(e.Anchor, at)
	}
}

// stepSelectionDrag follows the pointer in viewport coordinates, which
// stay fixed while the document scrolls. Revealing the caret here would
// fight manual scrolling, especially when typewriter mode centers it.
func (e *Editor) stepSelectionDrag(scroll ui.Element, reserve float32) {
	c := ui.Current()
	if !e.dragging {
		return
	}
	d := &e.selectionDrag
	scrolled := e.Scroll.Y() != d.scrollY
	d.moved = d.moved || scrolled
	dt := float32(min(max(c.Now().Sub(d.at), 0), 50*time.Millisecond).Seconds())
	d.at = c.Now()
	// A press alone must preserve word/line selection from multiple
	// clicks, and must not start scrolling when it happens near an edge.
	if !d.moved {
		return
	}
	bounds := scroll.Bounds()
	x, y := e.pointerWindow.X-bounds.X, e.pointerWindow.Y-bounds.Y
	if d.inlineMath && e.scrollInlineMathSelection(x-reserve, dt) {
		e.updateAfter(0)
	}
	band := min(float32(32), e.viewport/2)
	var speed float32
	if !d.inlineMath && band > 0 {
		if y < band {
			speed = -480 * min(1, (band-y)/band)
		} else if y > e.viewport-band {
			speed = 480 * min(1, (y-e.viewport+band)/band)
		}
	}
	// Manual scrolling owns this frame. In particular, do not write an
	// offset that would cancel the scroll container's mouse-wheel glide.
	direction := 0
	if speed > 0 {
		direction = 1
	} else if speed < 0 {
		direction = -1
	}
	if d.edge != direction {
		dt = 0
		d.edge = direction
	}
	if speed != 0 {
		if dt > 0 && !scrolled && !e.Scroll.Scrolling() && !d.manual {
			e.Scroll.SetY(min(max(0, e.Scroll.Y()+speed*dt), e.Scroll.MaxY()))
		}
		if speed < 0 && e.Scroll.Y() > 0 || speed > 0 && e.Scroll.Y() < e.Scroll.MaxY() {
			e.updateAfter(0)
		}
	}
	d.scrollY = e.Scroll.Y()
	before := e.Caret
	e.extendSelection(x-reserve, min(max(y, 0), e.viewport)+e.Scroll.Y())
	if e.Caret != before {
		// Inline and block math may switch their editing layout with the
		// selection; let the next frame update that layout too.
		e.updateAfter(0)
	}
}
