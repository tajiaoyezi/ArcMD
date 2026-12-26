package app

import (
	"math"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebarMinDocWidth is the document column the drag tries to leave, in
// DIPs. The sidebar stops growing before it takes that room; a window too
// small to honor both keeps the sidebar at its minimum.
const sidebarMinDocWidth float32 = 480

// sidebarNudge is how far Left/Right move the focused resize edge.
const sidebarNudge float32 = 16

// sidebarResize is a press on the docked file sidebar's right edge.
type sidebarResize struct {
	dragging bool
	width    float32
	originX  float32
	originW  float32
}

// sidebarPreferredWidth is the width the reader asked for: the live drag,
// otherwise the saved preference, otherwise the Zen default of 230.
func (a *App) sidebarPreferredWidth() float32 {
	if a.sidebarResize.dragging && a.sidebarResize.width > 0 {
		return a.sidebarResize.width
	}
	if a.prefs != nil {
		return a.prefs.EffectiveSidebarWidth()
	}
	return float32(sidebarWidth)
}

// sidebarWidthBounds is the drag range for a window of winW. The upper end
// shrinks so the document, and an open assistant, keep their room when the
// window allows it.
func (a *App) sidebarWidthBounds(winW float32) (minW, maxW float32) {
	minW = prefs.MinSidebarWidth
	maxW = prefs.MaxSidebarWidth
	if winW <= 0 {
		return minW, maxW
	}
	reserved := sidebarMinDocWidth
	if a.qa.open && !a.focus {
		reserved += a.qaPreferredWidth()
	}
	if limit := winW - reserved; limit < maxW {
		maxW = limit
	}
	if maxW < minW {
		maxW = minW
	}
	return minW, maxW
}

// sidebarWidthFor clamps the preferred width to the window's bounds.
// A non-positive winW returns the preferred width unclamped by the window.
func (a *App) sidebarWidthFor(winW float32) float32 {
	pref := a.sidebarPreferredWidth()
	if winW <= 0 {
		return pref
	}
	minW, maxW := a.sidebarWidthBounds(winW)
	if pref < minW {
		return minW
	}
	if pref > maxW {
		return maxW
	}
	return pref
}

// sidebarPaneWidth is the file sidebar's width for the current window.
// Library mode does not use it; that column has its own width.
func (a *App) sidebarPaneWidth() float32 {
	return a.sidebarWidthFor(a.windowWidth)
}

// sidebarUnfoldWidth is how wide the window must be before a sidebar that
// folded itself opens again. The extra room is the sidebar's own width, so
// coming back never makes the document narrower than it was at narrowWidth.
func (a *App) sidebarUnfoldWidth(window float32) float32 {
	return narrowWidth + a.sidebarWidthFor(window) + 10
}

// favoriteGridWidth is the favorites grid: the file sidebar less its margins.
func (a *App) favoriteGridWidth() float32 {
	w := a.sidebarPaneWidth() - 20
	if w < favoriteTileH {
		return favoriteTileH
	}
	return w
}

// setSidebarWidth remembers width, storing nothing when it is the default,
// and snaps the dock so the edge does not ease there.
func (a *App) setSidebarWidth(width float32) {
	w := prefs.NormalizeSidebarWidth(width)
	if a.prefs == nil {
		a.jumpDockToSidebar()
		return
	}
	stored := w
	if stored == prefs.DefaultSidebarWidth {
		stored = 0
	}
	if a.prefs.SidebarWidth != stored {
		a.prefs.SidebarWidth = stored
		a.savePrefs()
	}
	a.jumpDockToSidebar()
}

// resetSidebarWidth restores the Zen default of 230.
func (a *App) resetSidebarWidth() { a.setSidebarWidth(float32(sidebarWidth)) }

// jumpDockToSidebar moves the dock to the file sidebar's width at once.
// Fold, library, and focus animations keep easing on their own.
func (a *App) jumpDockToSidebar() {
	if a.dockWidth == nil || a.sidebarResize.dragging || a.library.open || a.folded() || a.focus {
		return
	}
	a.dockWidth.Jump(a.sidebarPaneWidth())
}

// sidebarResizeHandle is the edge between the docked file sidebar and the
// document. Dragging changes the width, a double-click restores 230, and
// Left/Right nudge it while the edge is focused.
func (a *App) sidebarResizeHandle(dock func() float32) {
	c := ui.Current()
	ui.OnCleanup(func() { a.sidebarResize.dragging = false })
	handle := ui.Box().Key("sidebar-resize").Style(
		style.Position(style.Absolute),
		style.Left(func() float32 { return max(0, dock()-4) }),
		style.Top(0),
		style.Bottom(0),
		style.Width(8),
		style.Cursor(style.CursorResizeEW),
	).Focusable().Role(ui.RoleSplitter).
		Label(i18n.T("调整侧边栏宽度")).
		Tooltip(i18n.T("拖动调整宽度；双击恢复默认")).
		// The edge is as high as the window, which leaves no room above it.
		TooltipPlacement(ui.Placement{Side: ui.SideRight, Align: style.Center, Offset: 6}).
		TooltipFollowsPointer(style.Vertical)

	clamp := func(w float32) float32 {
		minW, maxW := a.sidebarWidthBounds(c.Size().Get().Width)
		w = float32(math.Round(float64(w)))
		if w < minW {
			return minW
		}
		if w > maxW {
			return maxW
		}
		return w
	}
	apply := func(w float32) {
		a.sidebarResize.width = w
		if a.dockWidth != nil {
			a.dockWidth.Jump(w)
		}
		a.modelChanged()
	}
	handle.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 && ev.Kind != ui.PointerCancel {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Clicks == 2 {
				a.sidebarResize.dragging = false
				a.resetSidebarWidth()
				return
			}
			cur := a.sidebarPaneWidth()
			a.sidebarResize.dragging = true
			a.sidebarResize.originX = ev.Window.X
			a.sidebarResize.originW = cur
			apply(cur)
		case ui.PointerMove:
			if a.sidebarResize.dragging {
				apply(clamp(a.sidebarResize.originW + ev.Window.X - a.sidebarResize.originX))
			}
		case ui.PointerRelease, ui.PointerCancel:
			if !a.sidebarResize.dragging {
				return
			}
			live := a.sidebarResize.width
			a.sidebarResize.dragging = false
			if ev.Kind == ui.PointerCancel || live == a.sidebarResize.originW {
				a.modelChanged()
				a.jumpDockToSidebar()
				return
			}
			a.setSidebarWidth(live)
		}
	})
	nudge := func(delta float32) {
		if a.sidebarResize.dragging {
			return
		}
		cur := a.sidebarPaneWidth()
		if w := clamp(cur + delta); w != cur {
			a.setSidebarWidth(w)
		}
	}
	handle.OnShortcut(0, ui.KeyLeft, func() { nudge(-sidebarNudge) })
	handle.OnShortcut(0, ui.KeyRight, func() { nudge(sidebarNudge) })
	handle.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if !(a.sidebarResize.dragging || p.Hovered() || p.Pressed() || handle.FocusVisible()) {
			return
		}
		acc := accentFill(a.look)
		p.Fill(ui.Rect{X: r.X + (r.W-1)/2, Y: r.Y, W: 1, H: r.H}, acc.Alpha(0.45), 0)
		p.Fill(ui.Rect{X: r.X + (r.W-3)/2, Y: r.Y + (r.H-28)/2, W: 3, H: 28}, acc.Alpha(0.72), 1.5)
	})
}
