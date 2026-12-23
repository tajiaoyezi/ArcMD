package app

import (
	"slices"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	topFavoriteW    = 48
	topFavoriteH    = 32
	topFavoriteGap  = 4
	topFavoriteStep = topFavoriteW + topFavoriteGap
	topFavoriteMax  = 6
)

// Keep global shortcuts beside the fixed toggle, independently of the
// current space's scrolling tabs. Leave room for the space and its tools.
func (a *App) topFavoriteWidth(bar ui.TitleBar) float32 {
	// Use the final panel width so resizing the dock never changes the
	// number of favorite slots halfway through a flight.
	right := max(bar.Right, a.captionWidth())
	switch a.rightPanelKind() {
	case rightPanelQA:
		right = max(right, a.qaTargetWidth(a.windowWidth, 0))
	case rightPanelComments:
		right = max(right, a.commentsPanelTargetWidth(a.windowWidth, 0))
	}
	if a.sideBesideDoc() {
		right = max(right, a.savedSideWidth()+sideMargin+sideDocGap)
	}
	available := a.windowWidth - bar.Left - right
	slots := min(len(a.state.Favorites), topFavoriteMax, max(1, int((available-360)/(2*topFavoriteStep))))
	return max(0, float32(slots*topFavoriteStep-topFavoriteGap))
}

func (a *App) topFavoriteBar(c *ui.Context) {
	ui.Show(func() bool {
		a.watchNavMorph()
		return a.topTabsActive() && len(a.state.Favorites) > 0
	}, func() {
		scroll := ui.ScrollView().Key("top-favorites").Label(i18n.T("收藏")).Style(
			s.Position(s.Absolute), s.Left(func() float32 { return c.TitleBar().Get().Left + 46 }),
			s.Top(func() float32 { return (max(c.TitleBar().Get().Height, 46) - topTabScrollH) / 2 }),
			s.Width(func() float32 { a.watchModel(); return a.topFavoriteWidth(c.TitleBar().Get()) }),
			s.Height(topTabScrollH), s.Direction(s.Horizontal), s.Overflow(s.ScrollX),
		).IgnoreInput(a.watchNavMorph)
		a.trackTopStrip(scroll, a.topFavScroll.Track())
		a.topFavorites.viewport = scroll
		scroll.Children(func() {
			ui.Row().Style(s.Height(topTabScrollH), s.Gap(topFavoriteGap), s.Align(s.Center)).Children(func() {
				ui.For(func() []space.Favorite { a.watchModel(); return a.state.Favorites },
					func(f space.Favorite) space.Favorite { return f },
					func(f space.Favorite) { a.topFavorite(c, f) })
			})
		})
	})
}

func (a *App) topFavorite(c *ui.Context, f space.Favorite) {
	title := vault.Title(f.Path)
	tip := func() string {
		a.watchModel()
		if owner := a.state.Get(f.Space); owner != nil && owner != a.state.ActiveSpace() {
			return title + " · " + owner.Name
		}
		return title
	}
	open := func() bool { a.watchModel(); return a.favoriteOpen(f) }
	alpha := func() float32 { a.watchModel(); return a.navMorph.favoriteOpacity(f, true) }
	hidden := func() bool { return alpha() == 0 }
	tile := ui.Box().Key("top-favorite:"+f.Space+"/"+f.Path).Style(
		s.Width(topFavoriteW), s.Height(topFavoriteH), s.NoShrink(true), s.Radius(topTabRadius),
		s.Cursor(s.CursorPointer), ui.LiveOpacity(alpha),
	).Focusable().Role(ui.RoleButton).Label(tip).Tooltip(tip).AccessSelected(open).
		IgnoreInput(hidden).AccessHidden(hidden)
	a.topFavorites.register(place{f.Space, f.Path}, tile)
	hovered := hoverState(tile)
	ui.Watch(hovered.Get, func(_, _ bool) { tile.Repaint() })
	tile.Draw(func(p *ui.Painter, r ui.Rect) {
		drawNavFavorite(c, p, r, p.Theme(), f, open(), hovered.Get(), 0)
	})
	reveal := func() { tile.ScrollIntoView(ui.ScrollIntoViewOptions{NearestContainer: true}) }
	tile.OnFocus(func(focused bool) {
		if focused {
			reveal()
		}
	})
	// The current tile can fall outside the strip after the window
	// shrinks or a right panel opens, even if the document didn't change.
	ui.Watch(func() float32 {
		if open() {
			return a.topFavorites.viewport.Size().Get().Width
		}
		return 0
	}, func(width, _ float32) {
		tile.Repaint()
		if width > 0 && !a.navMorph.active() {
			reveal()
		}
	})
	ui.Show(func() bool {
		a.watchModel()
		return a.folded() && a.renameSpace == f.Space && a.renaming == f.Path
	}, func() {
		reveal()
		a.renameUnder(tile)
	})
	a.favoriteActions(c, tile, f)
}

// Only icons intersecting the strip need overlay flights. The other
// favorites slide into place inside the grid.
func (a *App) startFavoriteFlights(toTopbar bool) {
	favs := a.state.Favorites
	if len(favs) == 0 {
		return
	}
	width := a.topFavoriteWidth(a.mainCtx.TitleBar().Get())
	x := min(a.topFavScroll.X(), max(0, float32(len(favs)*topFavoriteStep-topFavoriteGap)-width))
	if toTopbar && a.doc != nil {
		if i := a.state.FavoriteIndex(a.doc.space.ID, a.doc.rel); i >= 0 {
			left := float32(i * topFavoriteStep)
			x = min(left, max(x, left+topFavoriteW-width))
		}
	}
	if toTopbar {
		a.topFavScroll.ScrollTo(x, 0)
	}
	for i := int(x / topFavoriteStep); i < len(favs) && float32(i*topFavoriteStep) < x+width; i++ {
		if float32(i*topFavoriteStep+topFavoriteW) > x {
			a.navMorph.favorites = append(a.navMorph.favorites, favs[i])
		}
	}
}

func (m *navMorphState) favoriteLaunch(i int) time.Duration {
	// Leave at least half a beat for the last tile to clear the path of
	// the first pin. The ordinary tabs keep their original timing.
	step := min(navStagger/2, navStagger/time.Duration(max(1, len(m.favorites)-1)))
	return navFirstLaunch - navStagger*3/2 + time.Duration(i)*step
}

func (m *navMorphState) favoriteOpacity(f space.Favorite, top bool) float32 {
	if !m.active() {
		return 1
	}
	t := m.head.Get()
	if i := slices.Index(m.favorites, f); i >= 0 {
		elapsed := t - m.favoriteLaunch(i)
		if top {
			return b2f(elapsed <= 0)
		}
		return b2f(elapsed >= navFlightDur)
	}
	if top {
		return 1 - smooth(seg(float32(t)/float32(time.Millisecond), 120, 260))
	}
	// The grid staggers this interval by tile, finishing before the
	// first document lands. Overlay tiles always hand off at 0 or 1.
	return seg(float32(t)/float32(time.Millisecond), 240, 620)
}

// The compact buttons and the flying tiles use the same painter. At the
// grid end match favoriteTile's centered icon and short title exactly.
func drawNavFavorite(c *ui.Context, p *ui.Painter, r ui.Rect, t *ui.Theme, f space.Favorite, open, hovered bool, u float32) {
	radius := lerp(topTabRadius, favoriteCorner, u)
	p.Fill(r, favoriteFill(t, open, hovered), radius)
	if open {
		p.Border(r, favoriteRim(t), 2, radius)
	}
	mid := r.Center()
	title := vault.Title(f.Path)
	if emoji := leadingEmoji(title); emoji != "" {
		l := c.ShapeText(emoji, s.FontSize(lerp(18, favoriteIcon, u)*.86), 0)
		p.Text(l, mid.X-l.Width/2, mid.Y-l.Height/2, t.Text)
		return
	}
	size := lerp(13, 16, u)
	gap := lerp(1, 2, u)
	l := c.ShapeText(docName(title), s.Of(s.FontSize(lerp(9, 10, u)), s.SingleLine(true)), max(12, r.W-10))
	y := mid.Y - (size+gap+l.Height)/2
	side := size * .94
	p.Icon(fileIconGlyph(f.Path), ui.Rect{X: mid.X - side/2, Y: y + (size-side)/2, W: side, H: side}, docIconInk(t))
	p.Text(l, mid.X-l.Width/2, y+size+gap, t.Text.Alpha(.76))
}
