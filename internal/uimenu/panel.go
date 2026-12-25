// Package uimenu defines the shared appearance of menus drawn in the window.
package uimenu

import (
	"time"

	uiglass "github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// GlassMaterial wraps MyGo's Liquid Glass material with a guaranteed-opaque
// ReduceTransparency fallback. When Windows disables Transparency Effects or
// macOS enables Reduce Transparency, uiglass.Glass skips backdrop blur and
// falls back to Theme.Surface.Mix(Tint, ...), which interpolates Alpha too (and
// Space-themed dialogs use a translucent Theme.Surface), letting sharp text
// bleed through menus. Painting Opaque at full alpha keeps every glass menu
// crisp and readable in ReduceTransparency mode while leaving normal Liquid
// Glass untouched.
type GlassMaterial struct {
	Glass  uiglass.Glass
	Opaque s.Color
}

type attachedGlassMaterial struct {
	inner  ui.Material
	opaque s.Color
}

// AttachMaterial delegates element-scoped glass state while preserving the
// opaque ReduceTransparency fallback.
func (m GlassMaterial) AttachMaterial(el ui.Element) ui.Material {
	if attached := m.Glass.AttachMaterial(el); attached != m.Glass {
		return attachedGlassMaterial{inner: attached, opaque: m.Opaque}
	}
	return m
}

// PaintMaterial draws Liquid Glass normally, or a fully opaque surface when
// ReduceTransparency is enabled by the OS.
func (m GlassMaterial) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	paintGlassMaterial(p, box, radii, m.Glass, m.Opaque)
}

// String describes the wrapped glass material for the UI inspector.
func (m GlassMaterial) String() string { return m.Glass.String() }

func (m attachedGlassMaterial) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	paintGlassMaterial(p, box, radii, m.inner, m.opaque)
}

func paintGlassMaterial(p *ui.Painter, box ui.Rect, radii [4]float32, inner ui.Material, opaque s.Color) {
	if box.W <= 0 || box.H <= 0 {
		return
	}
	if p.Preferences().ReduceTransparency {
		bg := opaque
		if bg.A < 255 {
			base := p.Theme().Background
			if base.A < 255 {
				if p.Theme().Dark {
					base = s.RGB(44, 47, 56)
				} else {
					base = s.RGB(255, 255, 255)
				}
			}
			if bg.A > 0 {
				bg = bg.Over(base)
			} else {
				bg = base
			}
		}
		bg.A = 255
		p.FillRadii(box, radii, bg)
		if p.Preferences().HighContrast {
			p.Border(box, p.Theme().Border, 1, max(radii[0], radii[1], radii[2], radii[3]))
		}
		return
	}
	inner.PaintMaterial(p, box, radii)
}

// Panel returns the surface used for context menus and menu buttons.
// The menu builder runs in the window's theme. Resolve colors at paint
// time so the surface follows the same scoped theme as its labels.
func Panel() s.Attr {
	return panelStyle
}

var panelStyle = func() s.Attr {
	white := s.RGB(255, 255, 255)
	black := s.RGB(0, 0, 0)
	// Drawn menus cannot blur the backdrop. Keep the fill opaque.
	dark := s.RGB(44, 47, 56)
	tint := s.LightDark(white, dark)
	sheenTop := s.LightDark(white, white.Alpha(0.11).Over(dark))
	sheenBot := s.LightDark(white, white.Alpha(0.01).Over(dark))
	rimGrad := ui.LinearGradient{
		Angle: 145,
		Stops: []ui.GradientStop{
			{Color: s.LightDark(white.Alpha(0.96), white.Alpha(0.32)), At: 0},
			{Color: s.LightDark(s.Palette.Text.Alpha(0.10), white.Alpha(0.10)), At: 0.48},
			{Color: s.LightDark(white.Alpha(0.76), white.Alpha(0.20)), At: 1},
		},
	}
	shadow := s.LightDark(s.Palette.Text.Alpha(0.16), black.Alpha(0.50))
	return s.Of(s.MinWidth(188), s.Radius(14), s.Padding(6), s.Gap(2),
		s.Background(tint), ui.GradientFill(ui.LinearGradient{
			Angle: 135,
			Stops: []ui.GradientStop{
				{Color: sheenTop, At: 0},
				{Color: tint, At: .5},
				{Color: sheenBot, At: 1},
			},
		}), s.BorderWidth(1), ui.BorderGradient(rimGrad),
		s.Shadow(s.BoxShadow{Y: 14, Blur: 34, Spread: -6, Color: shadow}),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond, Ease: ui.EaseOut}}),
		s.Enter(s.Opacity(.9), s.Scale(.96)))
}()

// HighlightPalette holds the fixed light or dark neutral highlight colors of
// every menu, independent of the active Space's accent color.
type HighlightPalette struct {
	Fill        s.Color // active row capsule
	OnFill      s.Color // active row label and icon
	OnFillMuted s.Color // active row shortcut, subtitle, trailing and chevron
	ParentFill  s.Color // softer capsule held on an open submenu's parent row
}

// Highlight returns the fixed neutral light/dark highlight palette for menus.
func Highlight(dark bool) HighlightPalette {
	if dark {
		return HighlightPalette{
			Fill:        s.RGBA(255, 255, 255, 0.14),
			OnFill:      s.RGB(245, 246, 248),
			OnFillMuted: s.RGBA(245, 246, 248, 0.64),
			ParentFill:  s.RGBA(255, 255, 255, 0.07),
		}
	}
	return HighlightPalette{
		Fill:        s.RGBA(24, 27, 34, 0.09),
		OnFill:      s.RGB(31, 35, 41),
		OnFillMuted: s.RGBA(31, 35, 41, 0.60),
		ParentFill:  s.RGBA(24, 27, 34, 0.045),
	}
}

// HighlightInk is Highlight's OnFill for a binding, which runs in the window's
// theme: like the panel, it takes its side as it paints.
var HighlightInk = s.LightDark(Highlight(false).OnFill, Highlight(true).OnFill)

// Context opens a styled menu at the pointer or focused element.
func Context(el ui.Element, build func(*ui.Menu)) {
	el.PopoverMenu(func(m *ui.Menu) {
		m.Style(Panel())
		build(m)
	})
}
