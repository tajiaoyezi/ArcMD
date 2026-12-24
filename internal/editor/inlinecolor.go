package editor

import (
	"fmt"
	"slices"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	colorColumns    = 8   // Swatches per row.
	colorPanelWidth = 268 // Panel width in DIP.
)

// ColorPreset pairs text and background colors. Nil keeps a color, and "" clears it.
type ColorPreset struct {
	Color      *string // Text color.
	Background *string // Inline background color.
}

type inlineColorPanel struct {
	editor   *Editor          // Owning editor.
	palette  glassMenuPalette // Menu colors for the active theme.
	triggerX float32          // Horizontal center of the toolbar button.
	keyboard bool             // Show focus after keyboard navigation.
	target   colorTarget      // Selection when the panel opened.
	current  ColorPreset      // Nil marks a mixed color.
	kbd      bool             // Keycaps hide text backgrounds.
	picker   *inlinePicker    // Temporary custom color, committed on confirmation.
	slot     int              // Negative outside preset editing.
	drafts   [4]ColorPreset   // Unsaved changes by slot.
	row, col int              // Keyboard focus position.
	buttons  [][]func()       // Actions in the current frame.
}

type colorTarget struct {
	doc           *document.Document // Selected document.
	version       uint64             // Document version at selection time.
	anchor, caret int                // Selection endpoints.
	line          tableSelection     // Selected row or column.
	cell          tableCellSelection // Selected single cell.
	table         string             // Table ID.
	cells         document.CellRange // Selected cell range.
}

// valid checks for a nonempty preset with valid colors.
func (p ColorPreset) valid() bool {
	return (p.Color != nil || p.Background != nil) &&
		(p.Color == nil || *p.Color == "" || document.ValidInlineColor(*p.Color, document.TextColors)) &&
		(p.Background == nil || *p.Background == "" || document.ValidInlineColor(*p.Background, document.TextHighlights))
}

// colorPreset returns the saved preset or the slot's default.
func (e *Editor) colorPreset(slot int) ColorPreset {
	if e.mount != nil && e.mount.options.ColorPreset != nil {
		if p := e.mount.options.ColorPreset(slot); p.valid() {
			return p
		}
	}
	return DefaultColorPreset(slot)
}

// inlineColorSelection captures the editable selection and its shared colors.
func (e *Editor) inlineColorSelection() *inlineColorPanel {
	if e.ReadOnly || e.mark != nil || e.Composing() || e.inlineEditing != "" || len(e.blocks.ids) != 0 {
		return nil
	}
	p := &inlineColorPanel{editor: e, slot: -1}
	t := &p.target
	*t = colorTarget{doc: e.Doc, version: e.Version(), anchor: e.Anchor, caret: e.Caret, line: e.tableSel, cell: e.tableCellSel}
	seen := false
	include := func(runs []document.Run) bool {
		for _, r := range runs {
			if r.IsImage() {
				return false
			}
			if r.Text == "" {
				continue
			}
			st := r.Style
			p.kbd = p.kbd || st.Kbd
			if !seen {
				p.current = ColorPreset{&st.Color, &st.Background}
				seen = true
				continue
			}
			if p.current.Color != nil && *p.current.Color != st.Color {
				p.current.Color = nil
			}
			if p.current.Background != nil && *p.current.Background != st.Background {
				p.current.Background = nil
			}
		}
		return true
	}

	if id, r, ok := e.formattingCellRange(); ok {
		t.table, t.cells = id, r
	} else if sel := e.tableSel; sel.ok {
		d, ok := e.selectedLine()
		if !ok || sel.index < 0 {
			return nil
		}
		t.table = sel.id
		t.cells = document.CellRange{Row1: len(d.rows) - 2, Col0: sel.index, Col1: sel.index}
		if sel.rows {
			t.cells = document.CellRange{Row0: sel.index, Row1: sel.index, Col1: len(d.cols) - 2}
		}
	}
	if t.table != "" {
		table := e.Engine.BlockByID(t.table)
		r := t.cells
		if table == nil || r.Row0 < 0 || r.Row1 >= len(table.Children) || r.Col0 < 0 {
			return nil
		}
		covered := document.CoveredCells(table)
		for cell := range t.line.formatTarget(r).Cells(table) {
			if !covered[cell] && !include(cell.Runs) {
				return nil
			}
		}
	} else {
		lo, hi := min(e.Anchor, e.Caret), max(e.Anchor, e.Caret)
		if lo == hi {
			if !blockSupportsInlineFormat(e.Engine.LeafAt(lo).Block) {
				return nil
			}
			st := e.Engine.CurrentStyle()
			p.current, p.kbd = ColorPreset{&st.Color, &st.Background}, st.Kbd
			return p
		}
		// Reject the entire selection if any block forbids inline formatting.
		for at := lo; at < hi; {
			leaf := e.Engine.LeafAt(at)
			if leaf.End < at || !blockSupportsInlineFormat(leaf.Block) {
				return nil
			}
			if !include(document.SliceRuns(leaf.Block.Runs, at-leaf.Start, min(hi, leaf.End)-leaf.Start)) {
				return nil
			}
			at = leaf.End + 1
		}
	}
	if !seen {
		return nil
	}
	return p
}

// applyInlineColor applies the chosen colors in one edit if the selection still matches.
func (e *Editor) applyInlineColor(p *inlineColorPanel, value ColorPreset) {
	if !value.valid() || (p.kbd && value.Background != nil && *value.Background != "") {
		return
	}
	e.colors = nil
	e.invalidate()
	if !e.colorTargetActive(p.target) {
		return
	}
	if p.target.table != "" {
		e.Engine.SetCellsTextColor(p.target.table, p.target.line.formatTarget(p.target.cells), value.Color, value.Background)
	} else {
		e.Engine.SetTextColor(value.Color, value.Background)
	}
	e.sync()
	e.Focus()
}

// colorTargetActive checks that the original selection is still editable.
func (e *Editor) colorTargetActive(t colorTarget) bool {
	return !e.ReadOnly && e.mark == nil && !e.Composing() && e.inlineEditing == "" && len(e.blocks.ids) == 0 &&
		e.Doc == t.doc && e.Version() == t.version && e.Anchor == t.anchor && e.Caret == t.caret && e.tableSel == t.line && e.tableCellSel == t.cell
}

// inlineColorKey handles panel keys without moving the caret.
func (e *Editor) inlineColorKey(mods ui.Modifiers, key ui.Key) bool {
	p := e.colors
	if p == nil {
		return false
	}
	if !e.colorTargetActive(p.target) {
		e.colors = nil
		e.invalidate()
		return key == ui.KeyEnter || key == ui.KeyEscape || key == ui.KeySpace
	}
	if p.picker != nil {
		switch key {
		case ui.KeyEscape:
			p.finishPicker(false)
		case ui.KeyEnter:
			p.finishPicker(true)
		case ui.KeyTab:
			return false
		default:
			return true
		}
		return true
	}
	if mods&^ui.Shift != 0 {
		e.colors = nil
		e.invalidate()
		return false
	}
	n := len(p.buttons)
	p.keyboard = true
	switch {
	case key == ui.KeyEscape:
		if p.slot >= 0 {
			p.slot = -1
		} else {
			e.colors = nil
		}
	case key >= ui.Key1 && key <= ui.Key4 && mods == 0:
		pick := int(key - ui.Key1)
		if p.slot < 0 {
			e.applyInlineColor(p, e.colorPreset(pick))
		} else {
			p.slot = pick
		}
	case n == 0:
		return true
	case key == ui.KeyDown || key == ui.KeyTab && mods == 0:
		p.row = (p.row + 1) % n
	case key == ui.KeyUp || key == ui.KeyTab && mods == ui.Shift:
		p.row = (p.row + n - 1) % n
	case key == ui.KeyLeft:
		p.col = (p.col + len(p.buttons[p.row]) - 1) % len(p.buttons[p.row])
	case key == ui.KeyRight:
		p.col = (p.col + 1) % len(p.buttons[p.row])
	case key == ui.KeyEnter || key == ui.KeySpace:
		if act := p.buttons[p.row][p.col]; act != nil {
			act()
		}
	default:
		e.colors = nil
		e.invalidate()
		return false
	}
	if n > 0 {
		p.col = min(p.col, len(p.buttons[p.row])-1)
	}
	e.invalidate()
	return true
}

// inlineColorButton adds the color picker to a text or table toolbar.
func (e *Editor) inlineColorButton(color string) {
	label := i18n.T("文字颜色")
	tip := label
	if c := e.binding("inline-color"); c.Valid() {
		tip += " (" + c.Label() + ")"
	}
	btn := ui.ButtonBase().Key("inline-color").Label(label).Tooltip(tip).KeepFocus().
		Style(s.Width(24), s.Height(24), s.Align(s.Center), s.Justify(s.Center), s.Radius(4), s.Cursor(s.CursorPointer), s.Hover(s.Background(e.page.Hover)))
	ink := e.page.CodeText
	if c, ok := inlinePaint(color, e.page.TextColors); ok {
		ink = c
	}
	btn.Style(s.Direction(s.Vertical))
	btn.Children(func() {
		ui.Text("A").Style(s.FontSize(15), s.FontWeight(600), s.TextColor(e.page.CodeText))
		ui.Box().Style(s.Width(14), s.Height(2), s.Radius(1), s.Background(ink))
	})
	btn.OnClick(func() {
		e.OpenInlineColors()
		if p := e.colors; p != nil {
			r := btn.Bounds()
			p.triggerX = r.X + r.W/2
		}
	})
}

type inlineColorLayout struct {
	x, y, width, maxH float32
	showMain, left    bool
}

const pickerGap = 7

func (p *inlineColorPanel) layout(surface ui.Element, size ui.Size) inlineColorLayout {
	e := p.editor
	bounds := e.surfaceBounds(surface)
	at := min(e.Anchor, e.Caret)
	anchor, _, ok := e.BoundsForRange(ui.TextInputRange{Start: at, End: at})
	if t := p.target; t.table != "" {
		d, found := e.tableDecoration(t.table)
		if !found || t.cells.Row0 >= len(d.rows) || t.cells.Col0 >= len(d.cols) {
			return inlineColorLayout{}
		}
		anchor = ui.Rect{X: d.cols[t.cells.Col0], Y: d.rows[t.cells.Row0], H: 24}
	} else if !ok {
		return inlineColorLayout{}
	}
	anchor.X += bounds.X
	anchor.Y += bounds.Y
	width := min(float32(colorPanelWidth), size.Width-16)
	if p.triggerX > 0 {
		anchor.X = p.triggerX - width/2
	}
	anchor.Y = max(8, min(anchor.Y, size.Height-anchor.H-8))
	x, y, maxH := placeMenu(anchor, width, colorPanelHeight, 6, size.Width, size.Height)
	showMain, left := true, false
	if p.picker != nil && x+width+pickerGap+pickerWidth > size.Width-8 {
		if x >= 8+pickerWidth+pickerGap {
			left = true
			x -= pickerWidth + pickerGap
		} else {
			showMain = false
		}
	}
	return inlineColorLayout{x, y, width, maxH, showMain, left}
}

// Resize and reposition the panels without rebuilding the focused field.
// Only the swatches disappear when the window becomes too narrow.
func (p *inlineColorPanel) menu(surface ui.Element, layoutUpdate *ui.Signal[uint64]) {
	c, e := ui.Current(), p.editor
	size := c.Size()
	layout := ui.NewMemo(func() inlineColorLayout {
		layoutUpdate.Get()
		return p.layout(surface, size.Get())
	})
	if layout.Peek().width <= 0 {
		e.colors = nil
		return
	}
	themedOverlay(func() {
		p.palette = glassMenuColors(c.Theme(), e.page)
		group := ui.Row().Key("inline-colors").Style(s.Position(s.Absolute), s.Gap(pickerGap), s.Align(s.Start), s.Dynamic(func() s.Attr {
			r := layout.Get()
			return s.Of(s.Left(r.x), s.Top(r.y), s.Reverse(r.left))
		}))
		// Consume presses in gaps and on labels before they reach the document.
		group.OnPointer(func(ui.PointerEvent) {})
		group.OnPressOutside(func() {
			// The fields' editing menu is a separate overlay.
			if e.colors == p && !c.PopoverMenuOpen() {
				e.colors = nil
				e.invalidate()
			}
		})
		group.Children(func() {
			ui.Show(func() bool { return layout.Get().showMain }, func() {
				panel, _ := e.glassPopover(ui.Column().Key("inline-color-panel").Style(s.Padding(8), s.Gap(5), s.Dynamic(func() s.Attr {
					r := layout.Get()
					return s.Of(s.Width(r.width), s.MaxHeight(r.maxH))
				})))
				panel.Style(s.Overflow(s.Scroll), s.NoShrink(true)).Style(glassMenuTransition)
				panel.Children(func() {
					d := p.picker
					ui.DynamicOn(func() int {
						if d != nil {
							return d.changed.Get()
						}
						return 0
					}, func(int) {
						p.buttons = nil
						p.swatches(true)
						p.swatches(false)
						p.presets()
						p.row = min(p.row, len(p.buttons)-1)
						p.col = min(p.col, len(p.buttons[p.row])-1)
					})
				})
			})
			if p.picker != nil {
				p.pickerView(layout)
			}
		})
	})
}

// buttonRow groups controls for keyboard navigation.
func (p *inlineColorPanel) buttonRow(build func()) {
	p.buttons = append(p.buttons, nil)
	ui.Row().Style(s.Height(28), s.NoShrink(true), s.Gap(4), s.Align(s.Center)).Children(build)
}

// button binds the same action to mouse and keyboard input.
func (p *inlineColorPanel) button(key, label string, selected bool, action func()) ui.Element {
	pal, e := p.palette, p.editor
	r := len(p.buttons) - 1
	col := len(p.buttons[r])
	p.buttons[r] = append(p.buttons[r], action)
	b := ui.ButtonBase().Key(key).KeepFocus().Label(label).
		Style(s.Height(28), s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Center), s.Justify(s.Center), s.Radius(6), s.BorderWidth(1), s.BorderColor(pal.sep), s.Cursor(s.CursorPointer), s.Hover(s.Background(pal.hoverBg)))
	if selected {
		b.Checked(true).Style(s.BorderWidth(2), s.BorderColor(pal.text))
	}
	if p.keyboard && p.row == r && p.col == col {
		b.Style(s.Background(pal.hoverBg), s.BorderColor(pal.muted))
	}
	if action == nil {
		b.Disabled(true).Style(s.Opacity(.38))
	} else {
		b.OnClick(func() {
			if e.colors == p {
				action()
				e.invalidate()
			}
		})
	}
	return b
}

// swatches shows text or background colors for the selection or draft.
func (p *inlineColorPanel) swatches(bg bool) {
	e, pal := p.editor, p.palette
	editing := p.slot >= 0
	value := p.current
	if editing {
		value = p.drafts[p.slot]
	}
	value = p.preview(value)
	title, names, current := i18n.T("字色"), document.TextColors, value.Color
	if bg {
		title, names, current = i18n.T("背景色"), document.TextHighlights, value.Background
	}
	more := p.moreColors(bg, current, !editing && current == nil)
	firstRow := len(p.buttons)
	items := append([]string{""}, names...)
	for start := 0; start < len(items); start += colorColumns {
		p.buttonRow(func() {
			for _, name := range items[start:min(start+colorColumns, len(items))] {
				label := i18n.T("默认")
				if bg {
					label = i18n.T("无")
				}
				if name != "" {
					label = ColorName(name, bg)
				}
				on := current != nil && *current == name
				var action func()
				if editing || !bg || !p.kbd || name == "" {
					action = func() {
						// Selecting a different channel keeps the current preview in the draft.
						p.finishPicker(editing && p.picker != nil && p.picker.bg != bg)
						if p.picker != nil {
							return
						}
						if editing {
							if bg {
								p.drafts[p.slot].Background = &name
							} else {
								p.drafts[p.slot].Color = &name
							}
						} else if bg {
							e.applyInlineColor(p, ColorPreset{Background: &name})
						} else {
							e.applyInlineColor(p, ColorPreset{Color: &name})
						}
					}
				}
				b := p.button(fmt.Sprintf("inline-color:%t:%s", bg, name), title+"："+label, on, action)
				b.Children(func() {
					if bg {
						glyph := ""
						if name == "" {
							glyph = "╱"
						}
						if on {
							glyph = "✓"
						}
						ui.Box().Style(s.Width(20), s.Height(20), s.Radius(4), s.Background(e.page.Highlights[name]), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Text(glyph).Style(s.FontSize(13), s.TextColor(pal.text))
						})
					} else {
						ink := pal.text
						if name != "" {
							ink = e.page.TextColors[name]
						}
						ui.Text("A").Style(s.FontSize(16), s.FontWeight(600), s.TextColor(ink))
					}
				})
			}
		})
	}
	p.buttons[firstRow] = append(p.buttons[firstRow], more)
}

// presets shows saved colors or editable drafts.
func (p *inlineColorPanel) presets() {
	e, pal := p.editor, p.palette
	editing := p.slot >= 0
	textButton := func(label string, action func()) {
		p.button(label, label, false, action).Children(func() {
			ui.Text(label).Style(s.FontSize(12), s.TextColor(pal.text))
		})
	}
	dirty, valid := false, true
	ui.Text(i18n.T("常用配色")).Style(s.FontSize(12), s.TextColor(pal.muted))
	p.buttonRow(func() {
		for i := range 4 {
			saved := e.colorPreset(i)
			choice := saved
			var action func()
			if editing {
				choice = p.drafts[i]
				if p.slot == i {
					choice = p.preview(choice)
				}
				dirty = dirty || !choice.Equal(saved)
				valid = valid && choice.valid() && (p.picker == nil || !p.picker.invalid)
				action = func() {
					p.finishPicker(true)
					if p.picker == nil {
						p.slot = i
					}
				}
			} else if !p.kbd || choice.Background == nil || *choice.Background == "" {
				action = func() { e.applyInlineColor(p, choice) }
			}
			label := fmt.Sprintf(i18n.T("常用配色 %d"), i+1)
			b := p.button(label, label, p.slot == i, action)
			tip := label
			if combo := e.binding(fmt.Sprintf("inline-color-%d", i+1)); combo.Valid() {
				tip += " (" + combo.Label() + ")"
			}
			b.Tooltip(tip)
			b.Children(func() {
				ink, fill := pal.text, s.Transparent
				if choice.Color != nil && *choice.Color != "" {
					ink, _ = inlinePaint(*choice.Color, e.page.TextColors)
				}
				if choice.Background != nil {
					fill, _ = inlinePaint(*choice.Background, e.page.Highlights)
				}
				ui.Box().Style(s.Width(24), s.Height(20), s.Radius(4), s.Background(fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text("A").Style(s.FontSize(16), s.FontWeight(600), s.TextColor(ink))
				})
			})
		}
	})
	p.buttonRow(func() {
		if editing {
			textButton(i18n.T("恢复默认"), func() { p.finishPicker(false); p.drafts[p.slot] = DefaultColorPreset(p.slot) })
			textButton(i18n.T("取消"), func() { p.finishPicker(false); p.slot = -1 })
			var save func()
			if dirty && valid && e.mount != nil && e.mount.options.SaveColorPresets != nil {
				save = func() {
					p.finishPicker(true)
					e.mount.options.SaveColorPresets(p.drafts)
					p.slot = -1
				}
			}
			textButton(i18n.T("保存"), save)
		} else {
			textButton(i18n.T("清除颜色"), func() { e.applyInlineColor(p, ColorPreset{new(""), new("")}) })
			if e.mount != nil && e.mount.options.SaveColorPresets != nil {
				textButton(i18n.T("编辑配色"), func() {
					p.finishPicker(false)
					for i := range p.drafts {
						p.drafts[i] = e.colorPreset(i)
					}
					p.slot = 0
				})
			}
		}
	})
}

// Equal compares presets and distinguishes nil from an empty string.
func (p ColorPreset) Equal(other ColorPreset) bool {
	same := func(a, b *string) bool { return a == b || a != nil && b != nil && *a == *b }
	return same(p.Color, other.Color) && same(p.Background, other.Background)
}

// DefaultColorPreset returns the built-in colors for a slot.
func DefaultColorPreset(slot int) ColorPreset {
	switch slot {
	case 0:
		return ColorPreset{Background: new("light-yellow")}
	case 1:
		return ColorPreset{Color: new("red")}
	case 2:
		return ColorPreset{Color: new("blue")}
	case 3:
		return ColorPreset{Color: new("purple"), Background: new("light-purple")}
	}
	return ColorPreset{}
}

// ApplyColorPreset applies a saved preset to the current selection.
func (e *Editor) ApplyColorPreset(slot int) {
	if slot < 0 || slot >= 4 {
		return
	}
	if p := e.inlineColorSelection(); p != nil {
		e.applyInlineColor(p, e.colorPreset(slot))
	}
}

// OpenInlineColors opens the color panel at the selection or caret.
func (e *Editor) OpenInlineColors() {
	p := e.inlineColorSelection()
	if p == nil {
		return
	}
	e.closeTransientPopupsForContextMenu()
	if h := p.current.Background; h != nil && *h != "" {
		i := slices.Index(document.TextHighlights, *h) + 1
		p.row, p.col = i/colorColumns, i%colorColumns
	}
	e.colors = p
	e.Focus()
}
