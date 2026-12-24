package editor

import (
	"time"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type linkHover struct {
	target          webTarget
	anchor          ui.Rect
	since, left     time.Time
	scroll          float32
	rev             uint64
	bar, menu, over bool
	index           linkView
}
type linkPanel struct {
	target                           webTarget
	anchor                           ui.Rect
	windowW, windowH                 float32
	left, textLeft, right            float32
	menu, bar, readonly, cardAllowed bool
	index                            linkView
}

func (e *Editor) dismissWebHover() {
	e.web.hover = linkHover{}
	e.invalidate()
}

// Use the same hit region for the immediate cursor and the delayed toolbar.
// The toolbar can linger while the pointer crosses the gap above a link.
func (e *Editor) webAt(x, y float32) (webTarget, ui.Rect) {
	pt := ui.Point{X: x, Y: y}
	h := &e.web.hover
	if h.target.id != "" && h.rev == e.Revision() && h.scroll == e.Scroll.Y() && h.anchor.Contains(pt) {
		return h.target, h.anchor
	}
	// Hit-test the original header cells, but anchor the toolbar to their
	// visible copy so links in the scrolled body cannot take the hover.
	pt.Y = e.headerPoint(x, y)
	offsetY := y - pt.Y
	for i := range e.rowSpace.between(pt.Y-1, pt.Y+1) {
		r := e.indexedRow(i)
		if r.layout == nil || !r.rect.Contains(pt) {
			continue
		}
		l := r.leaf
		if r.webCard != nil && len(l.Block.Runs) > 0 {
			box := r.webCardBounds(e.zoomFactor())
			if box.Contains(pt) {
				return webTargetAt(l, linkSpan{l.Block.Runs[0].Style.Link, l.Start, l.End}), box
			}
			continue
		}
		for _, span := range linkSpansInLeaf(l) {
			for _, box := range r.layout.SelectionRects(ui.TextInputRange{Start: span.start - l.Start, End: span.end - l.Start}) {
				box.X += r.x
				box.Y += r.y
				if box.Contains(pt) {
					box.Y += offsetY
					return webTargetAt(l, span), box
				}
			}
		}
	}
	return webTarget{}, ui.Rect{}
}

func (e *Editor) updateWebHover(w webTarget, at ui.Rect) bool {
	h := &e.web.hover
	if h.menu || h.over || e.dragging || e.dragActive || e.printing || e.linkOpen || e.Composing() || e.ctxMenuOpen {
		return false
	}
	if w.id == "" {
		if h.target.id == "" {
			return false
		}
		if h.bar {
			if h.left.IsZero() {
				h.left = ui.Current().Now()
			}
		} else {
			*h = linkHover{}
		}
		return true
	}
	if w == h.target && h.anchor == at {
		h.left = time.Time{}
		return false
	}
	*h = linkHover{target: w, anchor: at, since: ui.Current().Now(), scroll: e.Scroll.Y(), rev: e.Revision()}
	return true
}

func (e *Editor) watchWebLink() {
	if q := e.web.pending; q != nil {
		if _, _, ok := q.target.resolve(e); !ok || e.Doc != q.doc || e.ReadOnly || e.windowInactive {
			e.cancelWebRequest()
		}
	}
	h := &e.web.hover
	if h.target.id == "" {
		return
	}
	if e.Revision() != h.rev || e.dragging || e.dragActive || e.linkOpen || e.printing || e.Composing() || e.Scroll.Y() != h.scroll || e.ctxMenuOpen || e.wikiHover.open || e.colorOpen || e.menuOpen || e.slashOpen || e.markPop.open || e.selMenuOpen() || e.windowInactive || e.ReadOnly && h.menu {
		*h = linkHover{}
		return
	}
	if h.menu {
		return
	}
	now := ui.Current().Now()
	if h.over {
		h.left = time.Time{}
		return
	}
	if !e.pointerInside || !h.left.IsZero() {
		if h.left.IsZero() {
			h.left = now
		}
		if wait := 140*time.Millisecond - now.Sub(h.left); h.bar && wait > 0 {
			e.updateAfter(wait)
		} else {
			*h = linkHover{}
		}
		return
	}
	if !h.bar {
		if wait := 350*time.Millisecond - now.Sub(h.since); wait > 0 {
			e.updateAfter(wait)
		} else {
			h.bar = true
		}
	}
}

// Paste one URL as a normal styled run. Keep the menu independent of the
// selection, so typing continues exactly where the paste ended.
func (e *Editor) pasteWebURL(raw string, st document.Style) {
	e.UnmarkText()
	label := e.defaultLinkLabel(raw)
	st.Link = raw
	st.Web = document.WebLink{}
	d := document.New()
	d.Blocks[0].Runs = []document.Run{{Text: label, Style: st}}
	e.Engine.Paste(d)
	e.sync()
	l := e.Engine.LeafAt(e.Caret)
	w := webTargetAt(l, linkSpan{raw, e.Caret - document.Len(label), e.Caret})
	if w.id != "" {
		e.web.hover = linkHover{target: w, menu: true, rev: e.Revision(), scroll: e.Scroll.Y()}
	}
}

func (e *Editor) webPanel(surface ui.Element) linkPanel {
	h := e.web.hover
	if !h.bar && !h.menu {
		return linkPanel{}
	}
	l, span, ok := h.target.resolve(e)
	if !ok {
		return linkPanel{}
	}
	at := h.anchor
	if !h.bar {
		at, _, ok = e.BoundsForRange(ui.TextInputRange{Start: span.end, End: span.end})
		if !ok {
			return linkPanel{}
		}
	}
	b := surface.Bounds()
	at.X += b.X
	at.Y += b.Y
	size := ui.Current().Size().Get()
	return linkPanel{
		target: h.target, anchor: at, windowW: size.Width, windowH: size.Height,
		left: max(8, b.X+6), textLeft: b.X + e.padding, right: min(size.Width-8, b.X+b.W-6),
		bar: h.bar, menu: h.menu, index: h.index, readonly: e.ReadOnly, cardAllowed: canCard(l),
	}
}

func (e *Editor) webLinkKey(ev canvasinput.Event) bool {
	h := &e.web.hover
	if h.target.id == "" {
		if e.web.pending != nil && ev.Mods == 0 && ev.Key == ui.KeyEscape {
			e.cancelWebRequest()
			return true
		}
		return false
	}
	if ev.Mods == 0 && ev.Key == ui.KeyEscape {
		if h.bar && h.menu {
			h.menu = false
			h.over = false
			e.invalidate()
		} else {
			e.dismissWebHover()
		}
		return true
	}
	if h.menu && ev.Mods == 0 {
		switch ev.Key {
		case ui.KeyUp, ui.KeyDown:
			l, _, ok := h.target.resolve(e)
			if !ok {
				e.dismissWebHover()
				return true
			}
			delta := linkView(1)
			if ev.Key == ui.KeyUp {
				delta = -1
			}
			for range 3 {
				h.index = (h.index + 3 + delta) % 3
				if h.target.preservesMarks(h.index) && (h.index != viewCard || canCard(l)) {
					break
				}
			}
			e.invalidate()
			return true
		case ui.KeyEnter:
			if !h.bar && h.index == h.target.view() {
				e.dismissWebHover()
				return false
			}
			e.switchWebLink(h.target, h.index, e.loadLink)
			return true
		}
	}
	e.dismissWebHover()
	return false
}

func (e *Editor) drawWebPanel(st linkPanel) {
	if st.target.id == "" {
		return
	}
	c := ui.Current()
	labels := [...]string{i18n.T("链接视图"), i18n.T("标题视图"), i18n.T("卡片视图")}
	icons := [...]*ui.SVG{iconLink, iconType, iconLinkCard}
	w := st.target
	current := w.view()
	clamp := func(x, width float32) float32 { return max(st.left, min(st.right-width, x)) }
	anchor := st.anchor
	pal := glassMenuColors(c.Theme(), e.page)
	themedOverlay(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).PassThrough(true).OnPressOutside(func() { e.dismissWebHover() }).Children(func() {
			if st.bar {
				controls := float32(196)
				if st.readonly {
					controls = 40
				}
				// Shorten the address before pushing the actions into the document gutter.
				left := max(st.left, min(st.textLeft, anchor.X))
				addressWidth := min(float32(206), max(0, st.right-left-controls-4))
				width := controls + addressWidth + 4
				// Align to the link start, centering only within wider links and cards.
				x, y := clamp(anchor.X+max(0, (anchor.W-width)/2), width), anchor.Y-44
				if y < 8 {
					y = min(st.windowH-46, anchor.Y+anchor.H+6)
				}
				anchor = ui.Rect{X: x, Y: y, W: width, H: 38}
				bar, _ := e.glassPopover(ui.Row().Key("web-link-bar").Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(width), s.Height(38), s.Padding(6), s.Align(s.Center), s.Gap(4)))
				bar.OnHover(func(in bool) { e.web.hover.over = in; e.updateAfter(0) })
				bar.Children(func() {
					if addressWidth > 0 {
						address := ui.ButtonBase().Key("web-address").Label(w.url).KeepFocus().Style(s.Width(addressWidth), s.Height(26), s.Padding(0, 6), s.Align(s.Center), s.Radius(6), s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.highlight)))
						address.Children(func() {
							ui.Text(w.url).Style(s.Grow(1), s.MinWidth(0), s.MaxLines(1), s.FontSize(13), s.TextColor(pal.text))
						})
						address.OnClick(func() {
							if _, _, ok := w.resolve(e); ok && e.openLink != nil {
								e.dismissWebHover()
								e.openLink(w.url)
							}
						})
					}
					markButton(e.page, "web-copy", iconCopy, i18n.T("复制链接地址"), false).Label(i18n.T("复制链接地址")).OnClick(func() {
						if _, _, ok := w.resolve(e); ok {
							c.WriteClipboard(w.url)
							c.Toast(i18n.T("已复制链接地址"))
						}
					})
					if st.readonly {
						return
					}
					markButton(e.page, "web-edit", iconPencil, i18n.T("编辑链接"), false).Label(i18n.T("编辑链接")).OnClick(func() {
						if _, span, ok := w.resolve(e); ok {
							e.dismissWebHover()
							e.cancelWebRequest()
							e.clearBlocks()
							e.openLinkSpan(span)
							e.invalidate()
						}
					})
					ui.Box().Style(s.Width(1), s.Height(17), s.Background(pal.sep))
					btn := ui.ButtonBase().Key("web-mode").Label(i18n.T("切换链接视图")).KeepFocus().Style(s.Grow(1), s.Height(26), s.Radius(7), s.Gap(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.highlight)))
					btn.Children(func() {
						ui.Icon(icons[current]).Style(s.FontSize(15), s.TextColor(pal.icon))
						ui.Text(labels[current]).Style(s.FontSize(13), s.TextColor(pal.text), s.NoWrap(true))
						ui.Icon(iconChevron).Style(s.FontSize(13), s.TextColor(pal.muted))
					})
					btn.OnClick(func() {
						h := &e.web.hover
						h.menu = !h.menu
						h.index = current
						h.over = false
						e.invalidate()
					})
				})
			}
			if !st.menu {
				return
			}
			const width = 180
			if st.bar {
				anchor.X += anchor.W - width
			}
			x, y, maxH := placeMenu(anchor, width, 134, 5, st.windowW, st.windowH)
			panel := ui.Column().Key("web-link-menu").Style(s.Position(s.Absolute), s.Left(clamp(x, width)), s.Top(y), s.Width(width), s.MaxHeight(maxH), s.Padding(6), s.Gap(2))
			var frame glassMenuPanelFrame
			e.glassPopover(panel, func(p *ui.Painter, r ui.Rect) {
				paintGlassMenuPill(p, r, GlassMenuRadius, &e.webPill, frame.resolveTarget(r, false, pal.highlight, pal.dangerFill, pal.parentHover))
			})
			panel.Children(func() {
				ui.Text(i18n.T("显示为")).Style(s.FontSize(12), s.TextColor(pal.muted), s.Margin(2, 9, 4, 9))
				for i, label := range labels {
					v := linkView(i)
					disabled := !w.preservesMarks(v) || v == viewCard && !st.cardAllowed
					ink := pal.text
					if disabled {
						ink = pal.disabled
					} else if v == st.index {
						ink = pal.onHighlight
					}
					item := ui.ButtonBase().Key("web-view-"+label).Label(label).KeepFocus().Disabled(disabled).Style(s.Height(GlassMenuRowHeight), s.Align(s.Center), s.Gap(9), s.Padding(0, 10), s.Radius(GlassMenuRowRadius), s.Cursor(s.CursorPointer))
					if !w.preservesMarks(v) {
						item.Tooltip(i18n.T("请先统一链接文字的格式"))
					} else if disabled {
						item.Tooltip(i18n.T("请在普通段落中使用卡片视图"))
					}
					if v == st.index && !disabled {
						frame.hiItem = item
						frame.hiRow = i
						frame.hasHi = true
					}
					item.Children(func() {
						ui.Icon(icons[i]).Style(s.FontSize(15), s.TextColor(ink))
						ui.Text(label).Style(s.Grow(1), s.FontSize(13), s.TextColor(ink))
						if v == current {
							ui.Icon(iconCheck).Style(s.FontSize(14), s.TextColor(ink))
						}
					})
					item.OnPointerMove(func(float32, float32) {
						if !disabled && e.web.hover.index != v {
							e.web.hover.index = v
							e.invalidate()
						}
					})
					item.OnClick(func() { e.switchWebLink(w, v, e.loadLink) })
				}
			})
		})
	})
}
