package editor

// Inline completion beyond [[links]]: ":name" offers emoji by name, as
// GitHub's :shortcodes:, and "@" offers today's, tomorrow's and
// yesterday's dates and documents to link to. A list opens under the
// caret; the arrows step, Enter and Tab pick, Escape closes. Typing the
// closing colon of a shortcode that names one emoji puts the emoji in at
// once.

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// EmojiItem is an emoji offered for a :shortcode:, with its shortcode.
type EmojiItem struct {
	Emoji, Name string
}

// completeItem is a row of the list: what it shows and what it puts in
// place of the trigger and what was typed after it.
type completeItem struct {
	icon, label, hint, insert string

	doc WikiItem // the document of a mention
}

// completion is the open list: trigger is ':' or '@', start the offset of
// the trigger, typed what follows it up to the caret, and dismissed the
// start Escape closed it at.
type completion struct {
	open      bool
	trigger   rune
	start     int
	typed     string
	index     int
	dismissed int
	items     []completeItem
	reveal    bool
	scroll    scrollPosition
}

// triggerBefore finds a trigger the caret is completing in before (the
// block's text up to the caret): the trigger at a word's start, and what
// follows it without spaces. A shortcode is letters, digits, _, + and -.
func triggerBefore(before string) (trigger rune, at int, typed string, ok bool) {
	for i := len(before); i > 0; {
		r, n := utf8.DecodeLastRuneInString(before[:i])
		i -= n
		if r == ':' || r == '@' {
			typed = before[i+n:]
			if i > 0 {
				prev, _ := utf8.DecodeLastRuneInString(before[:i])
				if unicode.IsLetter(prev) || unicode.IsDigit(prev) || prev == ':' {
					return 0, 0, "", false
				}
			}
			if r == ':' {
				for _, c := range typed {
					if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '+' || c == '-') {
						return 0, 0, "", false
					}
				}
			}
			return r, i, typed, true
		}
		if unicode.IsSpace(r) || len(before)-i > 40 {
			return 0, 0, "", false
		}
	}
	return 0, 0, "", false
}

// watchComplete opens, fills or closes the list for what is typed before
// a collapsed caret.
func (e *Editor) watchComplete(now time.Time, emoji func(string) []EmojiItem, docs func(string) []WikiItem) {
	m := &e.complete
	wasOpen := m.open
	m.open = false
	if !e.focused || e.Anchor != e.Caret || e.mark != nil || e.slashOpen || e.wiki.open || e.ReadOnly {
		return
	}
	leaf := e.Engine.LeafAt(e.Caret)
	if k := leaf.Block.Kind; k == "code" || k == "raw" || k == "math" || e.Engine.CurrentStyle().Code || e.Engine.CurrentStyle().Kbd {
		return
	}
	text := leaf.Block.Text()
	before := text[:document.ByteOffset(text, e.Caret-leaf.Start)]
	// A shortcode closed by its colon becomes its emoji.
	if emoji != nil && strings.HasSuffix(before, ":") {
		if r, at, typed, ok := triggerBefore(before[:len(before)-1]); ok && r == ':' && len(typed) >= 2 {
			for _, it := range emoji(typed) {
				if it.Name == strings.ToLower(typed) {
					start := leaf.Start + document.Len(before[:at])
					e.ReplaceText(&ui.TextInputRange{Start: start, End: e.Caret}, it.Emoji)
					m.items = nil
					return
				}
			}
		}
	}
	trigger, at, typed, ok := triggerBefore(before)
	if !ok {
		return
	}
	start := leaf.Start + document.Len(before[:at])
	if start == m.dismissed {
		return
	}
	if trigger != m.trigger || typed != m.typed || start != m.start || m.items == nil {
		m.items = nil
		switch trigger {
		case ':':
			if emoji != nil && len(typed) >= 2 {
				for _, it := range emoji(typed) {
					m.items = append(m.items, completeItem{icon: it.Emoji, label: ":" + it.Name + ":", insert: it.Emoji})
					if len(m.items) == 8 {
						break
					}
				}
			}
		case '@':
			m.items = mentionDates(now, typed)
			if docs != nil && typed != "" {
				for _, d := range docs(typed) {
					m.items = append(m.items, completeItem{label: d.Name, hint: d.Hint, insert: "[[" + d.LinkTarget() + "]]", doc: d})
					if len(m.items) >= 8 {
						break
					}
				}
			}
		}
		m.index = 0
		m.reveal = true

		m.scroll = scrollPosition{}
	}
	m.trigger, m.start, m.typed, m.open = trigger, start, typed, len(m.items) > 0
	if m.open && !wasOpen {
		m.reveal = true
		m.scroll = scrollPosition{}
	}
	m.index = max(0, min(m.index, len(m.items)-1))
}

// mentionDates are the dates "@" offers, those whose names start with what
// is typed: in Chinese, pinyin initials or English.
func mentionDates(now time.Time, typed string) []completeItem {
	typed = strings.ToLower(typed)
	var out []completeItem
	for _, d := range []struct {
		name, keys string
		days       int
	}{{i18n.T("今天"), "today jt jintian", 0}, {i18n.T("明天"), "tomorrow mt mingtian", 1}, {i18n.T("昨天"), "yesterday zt zuotian", -1}} {
		match := typed == "" || strings.HasPrefix(d.name, typed)
		for _, k := range strings.Fields(d.keys) {
			match = match || strings.HasPrefix(k, typed)
		}
		if match {
			day := now.AddDate(0, 0, d.days).Format("2006-01-02")
			out = append(out, completeItem{icon: "📅", label: d.name, hint: day, insert: day})
		}
	}
	return out
}

// pick puts the item in place of the trigger and what was typed after it.
func (e *Editor) pick(it completeItem) {
	m := &e.complete
	if it.doc.URL != "" {
		e.insertDocumentLink(m.start, e.Caret, it.doc)
	} else {
		e.ReplaceText(&ui.TextInputRange{Start: m.start, End: e.Caret}, it.insert)
	}
	m.open, m.items, m.typed = false, nil, ""
	m.dismissed = m.start
}

// completeKeys moves through the list.
func (e *Editor) completeKeys(ev canvasinput.Event) bool {
	m := &e.complete
	if !m.open || e.mark != nil || ev.Mods != 0 {
		return false
	}
	switch ev.Key {
	case ui.KeyEscape:
		m.open, m.dismissed = false, m.start
	case ui.KeyDown:
		if len(m.items) == 0 {
			return false
		}
		m.index = min(len(m.items)-1, m.index+1)
		m.reveal = true
	case ui.KeyUp:
		if len(m.items) == 0 {
			return false
		}
		m.index = max(0, m.index-1)
		m.reveal = true
	case ui.KeyEnter, ui.KeyTab:
		if len(m.items) == 0 {
			return false
		}
		e.pick(m.items[m.index])
	default:
		return false
	}
	return true
}

// completeMenu is the list under the caret.
func (e *Editor) completeMenu(surface ui.Element) {
	c := ui.Current()
	m := &e.complete
	if !m.open || !e.focused {
		return
	}
	bounds := e.surfaceBounds(surface)
	caret, _, _ := e.BoundsForRange(e.Selection().Range)

	windowW, windowH := c.Size().Peek().Width, c.Size().Peek().Height
	const width, rowH = 280, 34
	height := float32(min(len(m.items), 8))*(rowH+2) + 44
	anchor := ui.Rect{X: bounds.X + caret.X, Y: bounds.Y + caret.Y, W: caret.W, H: caret.H}
	x, y, maxH := placeMenu(anchor, width, height, 4, windowW, windowH)
	title := i18n.T("表情")
	if m.trigger == '@' {
		title = i18n.T("提及日期或文档")
	}
	themedOverlay(func() {
		menu := ui.Column().Key("complete-menu").Style(s.Position(s.Absolute), s.Left(x), s.Top(y), s.Width(width))
		panel, pal := e.glassPopover(menu)
		panel.Children(func() {
			ui.Text(title).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(pal.muted), s.Padding(8, 12, 5, 12), s.AlignSelf(s.Start))
			ui.Box().Style(s.Height(1), s.Margin(0, 6), s.Background(pal.sep), s.NoShrink(true))
			ui.ScrollView().Key("complete-scroll").Style(s.MaxHeight(min(8*(rowH+2)+10, max(rowH, maxH-34)))).TrackScroll(m.scroll.Track()).Children(func() {
				topAnchor := ui.Box().Key("complete-top").Style(s.Height(0))
				var selectedEl ui.Element
				var hasSelected bool
				ui.Column().Style(s.Padding(4, 6, 6, 6), s.Gap(2)).Children(func() {
					for i, it := range m.items {
						selected := i == m.index
						row := ui.ButtonBase().Key("complete-row:"+it.label+it.hint).Style(s.Height(rowH), s.Padding(0, 10), s.Gap(9), s.Radius(contextRowRadius), s.Cursor(s.CursorPointer), s.Align(s.Center)).KeepFocus().Label(it.label)
						fg, ic, mut := pal.text, pal.muted, pal.muted
						if selected {
							row.Style(s.Background(pal.highlight))
							fg, ic, mut = pal.onHighlight, pal.onHighlight, pal.onHighlightMuted
						} else {
							row.Style(s.Hover(s.Background(pal.hoverBg)))
						}
						hover := hoverSignal(row)
						iconInk := func() s.Color {
							if !selected && hover.Get() {
								return pal.icon
							}
							return ic
						}
						row.Children(func() {
							if it.icon != "" {
								ui.Text(it.icon).Style(s.FontSize(16), s.Width(20), s.NoWrap(true), s.NoShrink(true))
							} else {
								ui.Box().Style(s.Width(20), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
									ui.Icon(iconLink).Style(s.FontSize(15), s.TextColor(iconInk))
								})
							}
							ui.Text(it.label).Style(s.FontSize(13), s.TextColor(fg), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							if it.hint != "" {
								ui.Text(it.hint).Style(s.FontSize(11.5), s.TextColor(mut), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
							}
						})
						if selected {
							selectedEl, hasSelected = row, true
						}
						row.OnClick(func() {
							e.pick(it)
							e.Focus()
						})
					}
				})
				bottomAnchor := ui.Box().Key("complete-bottom").Style(s.Height(0))
				if m.reveal {
					m.reveal = false
					if len(m.items) > 0 {
						if m.index == 0 {
							topAnchor.ScrollIntoView(ui.ScrollIntoViewOptions{})
						} else if m.index == len(m.items)-1 {
							bottomAnchor.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
						if hasSelected {
							selectedEl.ScrollIntoView(ui.ScrollIntoViewOptions{})
						}
					}
				}
			})
		})
	})
}
