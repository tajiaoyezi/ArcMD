package editor

import (
	"strings"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/textlayout"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type webCardLayout struct {
	icon                        *ui.Bitmap
	loading, compact            bool
	url, title, second, summary cardLine
	titleWidth                  float32
}

func (card *webCardLayout) height(zoom float32) float32 {
	if card.compact {
		return 64 * zoom
	}
	return 112 * zoom
}

// Row rectangles include the paragraph gap. Keep painting, selection
// bounds, the toolbar anchor and pointer hits on the same visible box.
func (r *row) webCardBounds(zoom float32) ui.Rect {
	box := r.rect
	box.H = r.webCard.height(zoom)
	return box
}

func (e *Editor) paintWebCard(p *ui.Painter, bounds ui.Rect, r row, t *ui.Theme, dx, dy float32) {
	z := e.zoomFactor()
	box := r.webCardBounds(z)
	box.X += bounds.X + dx
	box.Y += bounds.Y + dy
	card := r.webCard
	st := r.leaf.Block.Runs[0].Style
	pad := 16 * z
	p.Clip(box, 10, func() {
		x, width := box.X+pad, box.W-2*pad
		if card.compact {
			if card.icon != nil && width >= 72*z {
				side := 24 * z
				p.Image(card.icon, ui.Rect{X: x, Y: box.Y + (box.H-side)/2, W: side, H: side}, ui.Contain)
				x += side + 12*z
				width -= side + 12*z
			}
			if width > 0 {
				host := card.title.shape(r.leaf.Block.Text(), 14*z, s.Semibold, width)
				_, h := host.Size()
				host.Draw(p, x, box.Y+22*z-h/2, t.Text)
				address := card.url.shape(st.Link, 12*z, s.Regular, width)
				_, h = address.Size()
				address.Draw(p, x, box.Y+42*z-h/2, t.Accent)
			}
			return
		}
		if bmp := e.web.cache[st.Link].Bitmap; !card.loading && bmp != nil && box.W >= 420*z {
			img := box
			img.W *= .29
			p.Image(bmp, img, ui.Cover)
			x += img.W
			width -= img.W
		}
		if width <= 0 {
			return
		}
		summaryText := st.Web.Display().Summary
		y := box.Y + 21*z
		if !card.loading && summaryText == "" {
			y += 14 * z
		}
		addressX := x
		if card.icon != nil && width >= 64*z {
			side := 16 * z
			p.Image(card.icon, ui.Rect{X: x, Y: y - side/2, W: side, H: side}, ui.Contain)
			addressX += side + 6*z
		}
		address := card.url.shape(st.Link, 12*z, s.Regular, width-(addressX-x))
		_, ah := address.Size()
		address.Draw(p, addressX, y-ah/2, t.Accent)

		if card.loading {
			for i, k := range []float32{.85, .62} {
				p.Fill(ui.Rect{X: x, Y: y + float32(26+30*i)*z, W: width * k, H: 10 * z}, t.TextMuted.Alpha(.16), 5)
			}
			return
		}
		if card.titleWidth != width {
			card.titleWidth = width
			text := strings.Join(strings.Fields(r.leaf.Block.Text()), " ")
			font := s.Of(s.Font("system-ui"), s.FontSize(16*z), s.FontWeight(s.Semibold))
			lines := textlayout.ShapeText(text, font, width).Lines()
			split := len(text)
			if len(lines) > 1 {
				split = document.ByteOffset(text, lines[1].Start)
			}
			card.title.shape(text[:split], 16*z, s.Semibold, width)
			card.second.shape(text[split:], 16*z, s.Semibold, width)
		}
		center := y + 33*z
		if card.second.text != "" {
			center -= 10 * z
		}
		for _, line := range []*cardLine{&card.title, &card.second} {
			if line.text != "" {
				_, h := line.layout.Size()
				line.layout.Draw(p, x, center-h/2, t.Text)
				center += 20 * z
			}
		}
		if summaryText != "" {
			summary := card.summary.shape(summaryText, 13*z, s.Regular, width)
			_, sh := summary.Size()
			summary.Draw(p, x, y+66*z-sh/2, e.page.Caption)
		}
	})
	p.Border(box, e.page.MathBorder, 1, 10)
}

func (e *Editor) webCardPointer(ev canvasinput.Event, open func(string)) bool {
	if pressed := e.web.pressedCard; pressed.id != "" {
		switch ev.Kind {
		case canvasinput.PointerMove, canvasinput.PointerUp:
			dx, dy := ev.X-e.pendingLinkDown.X, ev.Y-e.pendingLinkDown.Y
			if dx*dx+dy*dy > 9 {
				e.web.pressedCard = webTarget{}
			} else if ev.Kind == canvasinput.PointerUp {
				e.web.pressedCard = webTarget{}
				if hit, _ := e.webAt(ev.X, ev.Y); hit == pressed && ev.Button == 0 && open != nil {
					open(pressed.url)
				}
			}
			return true
		case canvasinput.PointerDown:
			e.web.pressedCard = webTarget{}
		}
	}
	if ev.Kind != canvasinput.PointerDown || ev.Button != 0 || ev.Mods&^ui.Cmd != 0 {
		return false
	}
	pt := ui.Point{X: ev.X, Y: ev.Y}
	for i := range e.rowSpace.between(pt.Y-1, pt.Y+1) {
		r := e.indexedRow(i)
		if r.webCard == nil || !r.webCardBounds(e.zoomFactor()).Contains(pt) {
			continue
		}
		if r.webCard.loading {
			e.cancelWebRequest()
			return true
		}
		if !isWebCard(r.leaf.Block) {
			continue
		}
		if open != nil && ev.Clicks < 2 {
			e.web.pressedCard, _ = e.webAt(ev.X, ev.Y)
			e.pendingLinkDown = pt
		}
		e.SetSelection(r.leaf.Start, r.leaf.Start)
		e.SelectBlocks(r.leaf.Block.ID, r.leaf.Block.ID)
		return true
	}
	return false
}
