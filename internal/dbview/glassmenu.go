package dbview

import (
	"time"

	"github.com/Ciao1019/ArcMD/internal/uimenu"
	uiglass "github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// dbMenu collects the rows of a menu, which columnMenu draws. The menus MyGo
// draws itself highlight a row in the color of the theme.
type dbMenu struct{ items []*dbMenuItemSpec }

type dbMenuItemSpec struct {
	label                                string
	icon                                 *ui.SVG
	dot                                  string // the name of the color it offers
	checkable, checked, disabled, danger bool
	mods                                 ui.Modifiers
	key                                  ui.Key
	click                                func()
	sub                                  *dbMenu
	separator                            bool
}

func (m *dbMenu) Item(label string) *dbMenuItemSpec {
	it := &dbMenuItemSpec{label: label}
	m.items = append(m.items, it)
	return it
}

func (m *dbMenu) Separator() { m.Item("").separator = true }

func (it *dbMenuItemSpec) Checked(on bool) *dbMenuItemSpec {
	it.checkable, it.checked = true, on
	return it
}
func (it *dbMenuItemSpec) Disabled(on bool) *dbMenuItemSpec  { it.disabled = on; return it }
func (it *dbMenuItemSpec) OnClick(fn func()) *dbMenuItemSpec { it.click = fn; return it }
func (it *dbMenuItemSpec) Shortcut(mods ui.Modifiers, key ui.Key) *dbMenuItemSpec {
	it.mods, it.key = mods, key
	return it
}

func dbMenuItem(m *dbMenu, icon *ui.SVG, label string) *dbMenuItemSpec {
	it := m.Item(label)
	it.icon = icon
	return it
}

func dbDangerMenuItem(m *dbMenu, icon *ui.SVG, label string) *dbMenuItemSpec {
	it := dbMenuItem(m, icon, label)
	it.danger = true
	return it
}

func dbSubmenuItem(m *dbMenu, icon *ui.SVG, label string, build func(*dbMenu)) *dbMenuItemSpec {
	it := dbMenuItem(m, icon, label)
	it.sub = &dbMenu{}
	build(it.sub)
	return it
}

func dbColorMenuItem(m *dbMenu, colorName string) *dbMenuItemSpec {
	it := m.Item(colorLabel(colorName))
	it.dot = colorName
	return it
}

func (m *dbMenu) draw(to *columnMenu) {
	for _, it := range m.items {
		switch {
		case it.separator:
			to.separator()
		case it.sub != nil:
			to.submenuRow(*it, it.sub.draw)
		default:
			el := to.parts.Item
			if it.checkable {
				el = func() ui.Element { return to.parts.CheckItem(ui.NewSignal(it.checked)) }
			}
			row := to.row(el(), *it)
			if it.click != nil {
				row.OnClick(it.click)
			}
		}
	}
}

func dbMenuPopup(parts *ui.MenuParts, build func(*dbMenu)) {
	columnMenuPopup(parts, func(to *columnMenu) {
		m := &dbMenu{}
		build(m)
		m.draw(to)
	})
}

// dbMenuButton has el open a menu below it, while open is true if it is given.
func dbMenuButton(el ui.Element, build func(*dbMenu), open ...*ui.Signal[bool]) {
	if len(open) == 0 {
		open = append(open, ui.NewSignal(false))
	}
	dbMenuPopup(el.MenuBase(open[0]), build)
}

// dbContextMenu opens a menu at the pointer, or by the keys, on el.
func dbContextMenu(el ui.Element, build func(*dbMenu)) {
	dbMenuPopup(ui.ContextMenuBase(el, ui.NewSignal(false)), build)
}

// columnMenu draws the menus of a database, using the same rows for a secondary
// click and a press on a menu button.
type columnMenu struct {
	parts   *ui.MenuParts
	panel   ui.Element
	pal     Palette
	rows    []ui.Element
	colors  []s.Color
	pointer *ui.Signal[bool]
	point   *ui.Signal[ui.Point]
	outside *ui.Signal[bool]
	openSub *ui.Signal[ui.Element]
}

func (m *columnMenu) rowActive(row ui.Element) bool {
	if !row.Focused() {
		return false
	}
	if !m.pointer.Get() {
		return true
	}
	if m.outside.Get() {
		return false
	}
	return row.Bounds().Contains(m.point.Get())
}

func (m *columnMenu) rowActivePeek(row ui.Element) bool {
	if !row.Focused() {
		return false
	}
	if !m.pointer.Peek() {
		return true
	}
	if m.outside.Peek() {
		return false
	}
	return row.Bounds().Contains(m.point.Peek())
}

func styleDBGlassSurface(panel ui.Element, t *ui.Theme, drawExtra func(*ui.Painter, ui.Rect)) {
	white := s.RGB(255, 255, 255)
	black := s.RGB(0, 0, 0)
	var (
		glassTint s.Color
		opaqueBg  s.Color
		clarity   float32
		sheenTop  s.Color
		sheenBot  s.Color
		rimGrad   ui.LinearGradient
		shadow    s.Color
	)
	if t.Dark {
		glassTint = s.RGBA(44, 47, 56, 0.44)
		opaqueBg = s.RGB(44, 47, 56)
		clarity = 0.25
		sheenTop = white.Alpha(0.11)
		sheenBot = white.Alpha(0.01)
		rimGrad = ui.LinearGradient{
			Angle: 145,
			Stops: []ui.GradientStop{
				{Color: white.Alpha(0.32), At: 0},
				{Color: white.Alpha(0.10), At: 0.48},
				{Color: white.Alpha(0.20), At: 1},
			},
		}
		shadow = black.Alpha(0.50)
	} else {
		glassTint = white.Alpha(0.58)
		opaqueBg = white
		clarity = 0.20
		sheenTop = white.Alpha(0.42)
		sheenBot = white.Alpha(0.06)
		rimGrad = ui.LinearGradient{
			Angle: 145,
			Stops: []ui.GradientStop{
				{Color: white.Alpha(0.96), At: 0},
				{Color: t.Text.Alpha(0.10), At: 0.48},
				{Color: white.Alpha(0.76), At: 1},
			},
		}
		shadow = t.Text.Alpha(0.16)
	}
	// There may not be room for all the rows.
	panel.Style(s.Overflow(s.Scroll), s.MinWidth(188), s.Radius(14), s.Padding(6), s.Gap(2), s.Background(s.Transparent),
		s.BorderWidth(1), ui.BorderGradient(rimGrad),
		s.Shadow(s.BoxShadow{Y: 14, Blur: 34, Spread: -6, Color: shadow}),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond, Ease: ui.EaseOut}, Colors: true, Opacity: true, Pose: true}),
		s.Enter(s.Opacity(0.9), s.Scale(0.96), s.Y(3))).
		Material(uimenu.GlassMaterial{Glass: uiglass.Glass{Style: uiglass.Regular, Tint: glassTint, Clarity: clarity}, Opaque: opaqueBg}).
		Draw(func(p *ui.Painter, r ui.Rect) {
			p.FillGradient(r, ui.LinearGradient{
				Angle: 135,
				Stops: []ui.GradientStop{
					{Color: sheenTop, At: 0},
					{Color: s.Transparent, At: 0.50},
					{Color: sheenBot, At: 1},
				},
			}, 14)
			if drawExtra != nil {
				drawExtra(p, r)
			}
		})
}

func columnMenuPopup(parts *ui.MenuParts, build func(*columnMenu), place ...ui.Placement) {
	openColumnMenuPopup(parts, nil, ui.Element{}, build, place...)
}

func openColumnMenuPopup(parts *ui.MenuParts, parent *columnMenu, trigger ui.Element, build func(*columnMenu), place ...ui.Placement) {
	parts.Popup(func(panel ui.Element) {
		if parent != nil {
			ui.Current().Post(func() {
				parent.openSub.Set(trigger)
				parent.panel.Repaint()
			})
			ui.OnCleanup(func() {
				if parent.openSub.Peek() == trigger {
					parent.openSub.Set(ui.Element{})
					parent.panel.Repaint()
				}
			})
		}
		t := ui.Untrack(func() *ui.Theme { return ui.Current().Theme() })
		m := &columnMenu{
			parts:   parts,
			panel:   panel,
			pal:     paletteOf(t),
			pointer: ui.NewSignal(false),
			point:   ui.NewSignal(ui.Point{}),
			outside: ui.NewSignal(false),
			openSub: ui.NewSignal(ui.Element{}),
		}
		panel.OnPointerMove(func(x, y float32) {
			r := panel.Bounds()
			m.point.Set(ui.Point{X: r.X + x, Y: r.Y + y})
			m.outside.Set(false)
			m.pointer.Set(true)
			panel.Repaint()
		})
		panel.OnHover(func(in bool) {
			m.outside.Set(!in)
			panel.Repaint()
		})
		panel.ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputKeyDown {
				m.pointer.Set(false)
				m.outside.Set(false)
				panel.Repaint()
			}
		})
		pill := new(dbMenuPillState)
		styleDBGlassSurface(panel, t, func(p *ui.Painter, r ui.Rect) {
			target := dbMenuPillTarget{}
			panelBox := panel.LayoutBounds()
			for i, row := range m.rows {
				if m.rowActivePeek(row) {
					rb := row.LayoutBounds()
					rb.X -= panelBox.X
					rb.Y -= panelBox.Y
					target = dbMenuPillTarget{active: true, rowID: i, rect: rb, color: m.colors[i], radius: 8}
					break
				}
			}
			if !target.active {
				if sub := m.openSub.Peek(); sub != (ui.Element{}) {
					for i, row := range m.rows {
						if row == sub {
							rb := row.LayoutBounds()
							rb.X -= panelBox.X
							rb.Y -= panelBox.Y
							target = dbMenuPillTarget{active: true, rowID: i, rect: rb, color: uimenu.Highlight(t.Dark).ParentFill, radius: 8}
							break
						}
					}
				}
			}
			paintDBMenuPill(p, r, 14, pill, target)
		})
		build(m)
	}, place...)
}

func (m *columnMenu) separator() {
	m.parts.Separator().Style(s.Height(1), s.Margin(3, 6), s.NoShrink(true), s.Background(m.pal.Border))
}
func (m *columnMenu) row(el ui.Element, it dbMenuItemSpec) ui.Element {
	hi := uimenu.Highlight(ui.Current().Theme().Dark)
	accent := hi.Fill
	hiInk, hiMuted := hi.OnFill, hi.OnFillMuted
	ink, muted := m.pal.Text, m.pal.TextMuted
	if it.danger {
		accent = s.RGB(220, 38, 38)
		hiInk = s.RGB(255, 255, 255)
		hiMuted = hiInk.Alpha(.84)
		ink = m.pal.Danger
	}
	el.Label(it.label).FocusRing(false).Style(s.Height(30), s.NoShrink(true), s.Padding(0, 10), s.Radius(8), s.Align(s.Center), s.Gap(9))
	active := func() bool { return m.rowActive(el) }
	if it.disabled {
		el.Disabled(true).Style(s.TextColor(muted))
		active = func() bool { return false }
	} else {
		if ui.Current().Preferences().ReduceMotion {
			el.Style(s.Hover(s.Background(accent), s.TextColor(hiInk)), s.Focused(s.Background(accent)))
		}
		m.rows = append(m.rows, el)
		m.colors = append(m.colors, accent)
		el.Style(s.Cursor(s.CursorPointer), s.TextColor(ink), s.When(active, s.TextColor(hiInk))).
			OnFocus(func(on bool) {
				if on && m.outside.Peek() {
					m.pointer.Set(false)
					m.outside.Set(false)
				}
				m.panel.Repaint()
			})
	}
	if it.key != 0 {
		el.KeyShortcuts(it.mods, it.key)
	}
	el.Children(func() {
		switch {
		case it.dot != "":
			colorDot(it.dot, active)
		case it.icon != nil:
			ui.Icon(it.icon).Style(s.FontSize(14.5), s.NoShrink(true))
		}
		ui.Text(it.label).Style(s.FontSize(13), s.SingleLine(true), s.Grow(1))
		if it.key != 0 {
			ui.Text(ui.ShortcutText(it.mods, it.key)).Style(s.FontSize(11), s.TextColor(muted), s.When(active, s.TextColor(hiMuted)))
		}
		if it.sub != nil {
			ui.Icon(iconChevronRight).Style(s.FontSize(13))
		} else if it.checked {
			ui.Icon(iconCheck).Style(s.FontSize(13))
		}
	})
	return el
}

// colorDot shows a color an option can have.
func colorDot(name string, active func() bool) {
	dot := ui.Box().Style(s.Width(10), s.Height(10), s.Radius(5), s.NoShrink(true))
	border, normal, highlighted := float32(.75), float32(.18), float32(.55)
	if name == "default" {
		border, normal, highlighted = 1.25, .45, .80
	} else {
		dot.Style(s.Background(StatusDotColor(ui.Current().Theme().Dark, name)))
	}
	dot.Style(s.BorderWidth(border), s.BorderColor(func() s.Color {
		if active() {
			return uimenu.HighlightInk.Alpha(highlighted)
		}
		return s.Palette.Text.Alpha(normal)
	}))
}

func (m *columnMenu) item(icon *ui.SVG, label string, checked ...bool) ui.Element {
	on := len(checked) > 0 && checked[0]
	return m.row(m.parts.Item().Checked(on), dbMenuItemSpec{icon: icon, label: label, checked: on})
}
func (m *columnMenu) dangerItem(icon *ui.SVG, label string) ui.Element {
	return m.row(m.parts.Item(), dbMenuItemSpec{icon: icon, label: label, danger: true})
}
func (m *columnMenu) submenu(icon *ui.SVG, label string, build func(*columnMenu)) {
	m.submenuRow(dbMenuItemSpec{icon: icon, label: label, sub: &dbMenu{}}, build)
}
func (m *columnMenu) submenuRow(it dbMenuItemSpec, build func(*columnMenu)) {
	sub := m.parts.Submenu()
	trigger := m.row(sub.Trigger, it)
	// The trigger ends 7 DIPs inside the panel. Leave 4 DIPs of visible space.
	openColumnMenuPopup(sub, m, trigger, build, ui.Placement{Side: ui.SideRight, Offset: 11, EdgeMargin: 15})
}
