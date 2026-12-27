package app

import (
	"fmt"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// view shows m in a card or a window width wide.
func (m *docMerge) view(width float32) {
	a := m.a
	page := ui.Column().Key("page").Style(s.Grow(1), s.MinHeight(0))
	if m.came {
		m.came = false
		page.Style(newGitFX(a, func(time.Time) {}).comes(0, 150, 8, 0))
	}
	page.Children(func() {
		ui.DynamicOn(func() *mergeWhole { a.watchModel(); return m.whole }, func(whole *mergeWhole) {
			if whole != nil {
				m.halves(whole)
			} else {
				m.textView(width)
			}
		})
	})
}

func (m *docMerge) textView(width float32) {
	a, c := m.a, ui.Current()
	dark := ui.Untrack(func() bool { return c.Theme().Dark })
	editor.View(m.ed, m.options(width, dark))
	type config struct {
		accent                 s.Color
		options                uint64
		gen                    int
		begun, ended, resizing bool
	}
	ui.Watch(func() config {
		a.watchModel()
		return config{accentFill(a.look), a.optionsRevision, m.gen, m.begun, m.ended, a.pageResizing()}
	}, func(next, prev config) {
		if next != prev {
			m.ed.SetOptions(m.options(width, dark))
		}
	})
	a.watchStores(m.files, m.editors)
}

func (m *docMerge) options(width float32, dark bool) editor.Options {
	o := m.look(width, dark)
	o.Changes, o.Slots = m.changes(), m.slots(dark)
	return o
}

// look is how a text of the file shows.
func (m *docMerge) look(width float32, dark bool) editor.Options {
	o := m.a.coverOptions(m, m.files, m.host(), width, dark)
	o.LoadImage = func(url string) editor.ImageResource { return m.a.imageResourceFor(m.files, url) }
	o.ProbeImage = func(url string) editor.ImageResource { return m.a.probeImageResourceFor(m.files, url) }
	o.Placeholder = " " // a page that is all in conflict does not invite to write
	return o
}

// changes are the marks of what was taken without asking, and a bar beside
// each place.
func (m *docMerge) changes() editor.Changes {
	ch := m.page.marks
	if !m.begun || m.ended {
		return editor.Changes{CodeNumbers: ch.CodeNumbers, Numbers: ch.Numbers}
	}
	for _, p := range m.places {
		bar := editor.ChangeBarPending
		if p.choice != chooseNone {
			bar = editor.ChangeBarDecided
		}
		ch.Bars = append(ch.Bars, editor.PlaceBar{Place: m.placeOf(p), Bar: bar})
	}
	return ch
}

func (m *docMerge) slots(dark bool) []editor.Slot {
	slots := make([]editor.Slot, 0, len(m.page.slots))
	for _, sl := range m.page.slots {
		slot := editor.Slot{Key: m.slotKey(sl), Before: sl.before, Fit: true}
		switch {
		case sl.place != nil:
			slot.Height, slot.Lead, slot.Tail = m.guess(sl.place, dark), 4, 16
			slot.Build = func() { m.placeView(sl.place) }
		case sl.beside:
			slot.Fit = false
			slot.Build = func() { m.autoMark(sl.auto, sl.before, slot.Key) }
		default:
			if m.begun {
				slot.Height = 26
			}
			slot.Build = func() { m.autoRow(sl.auto) }
		}
		slots = append(slots, slot)
	}
	return slots
}

// textWidth is how wide the text of the page is, 0 before that is known.
func (m *docMerge) textWidth() float32 {
	for _, d := range []*editor.Editor{m.ed, m.covered()} {
		if d != nil && d.Padding() > 0 {
			return d.BodyWidth()
		}
	}
	return 0
}

// guess is about how high a place is before it shows. Where it is about to
// open it is as high as its text in the document.
func (m *docMerge) guess(p *mergePlace, dark bool) float32 {
	zoom, width := m.a.pageZoomFor(m.host()), m.textWidth()
	text := func(v mergeVersion) float32 {
		h, per := float32(0), max(10, width/16/zoom)
		for _, line := range plainLines(v.blocks) {
			h += 8 + 26*float32(math.Ceil(float64(max(1, float32(len([]rune(line)))/per))))
		}
		return h * zoom
	}
	if !m.begun {
		v := &p.sides[0]
		if len(v.blocks) == 0 || width == 0 || len(m.places) > 20 { // more take a while
			return text(*v)
		}
		ps := m.lay(p, "a", v, m.atWidth(v, width, false, dark))
		return ps.height + ps.below
	}
	switch p.choice {
	case chooseNone:
		rows := len(p.sides[0].page) + len(p.sides[1].page)
		return 14 + 28 + 2*(48+8+12) + text(p.sides[0]) + text(p.sides[1]) + 24*float32(rows) + 30
	case chooseOwn:
		return 14 + 26 + text(p.own)
	}
	h := float32(14 + 26)
	for k, side := range p.sides {
		if p.choice == chooseBoth || p.choice == chooseLocal+mergeChoice(k) {
			h += text(side)
		}
	}
	return h
}

// ---- a place

// placeState is which parts of a place show.
type placeState struct {
	asks   bool    // what the text was, and how each side has it now
	cards  bool    // each side in a card, to take
	writes bool    // or the user writes the text
	text   [2]bool // the text of a side
	own    bool    // the text the user wrote
	done   bool    // what was decided
}

func (m *docMerge) stateOf(p *mergePlace) placeState {
	var st placeState
	switch {
	case p.choice != chooseNone:
		for k, side := range p.sides {
			st.text[k] = !side.gone() && (p.choice == chooseBoth || p.choice == chooseLocal+mergeChoice(k))
		}
		st.own, st.done = p.choice == chooseOwn, !m.ended
	case !m.begun:
		st.text[0] = !p.sides[0].gone()
	default:
		st.asks, st.writes = true, m.writing == p
		st.cards = !st.writes
		st.text = [2]bool{st.cards, st.cards}
	}
	return st
}

// placeView shows what the text was in a place, a card for the text of each
// side, and what the user can do. Once that is decided only the text stays,
// as the page has it. The parts fold, so that nothing jumps.
func (m *docMerge) placeView(p *mergePlace) {
	a := m.a
	state := ui.NewMemo(func() placeState { a.watchModel(); return m.stateOf(p) })
	// told is how much there is besides the text, which alone stands as it does
	// in the document.
	told := opens(func() bool { st := state.Get(); return st.asks || st.done }, 220, 220)
	box := ui.Column().Style(s.PaddingTop(func() float32 { return 2 * told.Get() }), s.PaddingBottom(func() float32 { return 12 * told.Get() }))
	box.TabStop(false)
	m.spots[p] = &mergeSpot{box: box}
	size := box.Size()
	width := func() float32 {
		if w := size.Get().Width; w > 0 {
			return w
		}
		return m.ed.BodyWidth()
	}
	box.Children(func() {
		folds(func() bool { return state.Get().asks }, func() { m.oldText(p) })
		folds(func() bool { return state.Get().writes }, func() { m.sideLines(p) })
		for _, k := range p.order() {
			m.sideCard(p, k, state.Get, told.Get, width)
		}
		folds(func() bool { return state.Get().own }, func() {
			ui.DynamicOn(func() int { a.watchModel(); return m.wrote[p] }, func(n int) {
				m.passageView(p, "own"+strconv.Itoa(n), &p.own, func() bool { return false }, func() float32 { return 0 }, told.Get, width)
			})
		})
		folds(func() bool { return state.Get().cards }, func() { m.otherWays(p) })
		folds(func() bool { return state.Get().writes }, func() { m.writeBox(p, width) })
		folds(func() bool { return state.Get().done }, func() { m.doneRow(p) })
	})
}

// passageSlack is how far marks reach out of the text beside it.
const passageSlack = float32(8)

// folds has what build makes unfold and fold as open says.
func folds(open func() bool, build func()) {
	at := opens(open, 220, 220)
	ui.Show(func() bool { return open() || at.Get() > 0 }, func() {
		box := ui.Column().Style(s.NoShrink(true), s.Margin(0, -passageSlack), s.Opacity(at.Get))
		box.Children(func() {
			inside := ui.Column().Style(s.Padding(0, passageSlack))
			inside.Children(build)
			unfolds(box, inside, at.Get)
		})
	})
}

func (m *docMerge) oldText(p *mergePlace) {
	row := ui.RichText(func() {
		none := blankLines(p.before.lines)
		if none && m.source == mergeCloud && m.from[0] == "" {
			said := i18n.T("两边第一次同步，没有上次的版本可以对照，只标出不一样的字。")
			if m.cloud.ConflictCopyPath != "" {
				said = i18n.T("没有上次同步时的版本可以对照，只标出不一样的字。")
			}
			ui.Text(said)
			return
		}
		ui.Text(m.source.oldLabel()).Style(s.FontWeight(600), s.MarginRight(9))
		if none && !p.page {
			ui.Text(i18n.T("没有这一段"))
			return
		}
		ui.Text(plainText(p.before))
	})
	row.Style(s.PaddingBottom(8), s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted))
}

// plainText is a version in a few lines without its formatting.
func plainText(v mergeVersion) string {
	const most = 12
	lines := plainLines(v.blocks)
	if len(v.page) == 1 {
		return v.page[0].New
	}
	for _, row := range v.page {
		lines = append(lines, row.Name+" "+row.New)
	}
	if len(lines) == 0 {
		lines = slices.DeleteFunc(slices.Clone(v.lines), func(l string) bool { return strings.TrimSpace(l) == "" })
	}
	if len(lines) > most {
		lines = append(slices.Clone(lines[:most-1]), "…")
	}
	return strings.Join(lines, "\n")
}

func plainLines(blocks []*model.Block) []string {
	var lines []string
	for _, b := range blocks {
		switch {
		case b.Kind == "table":
			for _, row := range b.Children {
				var cells []string
				for _, cell := range row.Children {
					if text := strings.Join(plainLines(cell.Children), " "); text != "" {
						cells = append(cells, text)
					} else if text := cell.VisibleText(); text != "" {
						cells = append(cells, text)
					}
				}
				lines = append(lines, strings.Join(cells, " · "))
			}
		case len(b.Children) > 0:
			lines = append(lines, plainLines(b.Children)...)
		case strings.TrimSpace(b.VisibleText()) != "":
			lines = append(lines, strings.Split(b.VisibleText(), "\n")...)
		case b.Kind != "paragraph":
			lines = append(lines, editor.BlockExcerpt(b))
		}
	}
	return lines
}

// sideCard shows the text of a side in a card with the button that takes it.
func (m *docMerge) sideCard(p *mergePlace, k int, state func() placeState, told, width func() float32) {
	a, side, w := m.a, &p.sides[k], m.words()[k]
	q := opens(func() bool { return state().cards }, 220, 220)
	card := ui.Column().Key("merge-side-"+strconv.Itoa(k)).Style(
		s.Radius(10), s.NoShrink(true),
		s.PaddingLeft(func() float32 { return 15 * q.Get() }), s.PaddingRight(func() float32 { return 15 * q.Get() }),
		s.MarginBottom(func() float32 { return 8 * q.Get() }),
		s.Background(func() s.Color { return s.Palette.Surface.Alpha(q.Get()) }),
		ui.Animate(&ui.Transition{Shadow: true, Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
	)
	over := hoverState(card)
	card.Style(s.Dynamic(func() s.Attr {
		if over.Get() && state().cards {
			return s.Shadow(s.BoxShadow{Spread: 1.5, Color: s.Palette.Accent.Alpha(.55)})
		}
		return s.Shadow(s.BoxShadow{})
	}))
	card.Children(func() {
		folds(func() bool { return state().cards }, func() {
			ui.Row().Style(s.Height(48), s.PaddingTop(4), s.Gap(8), s.Align(s.Center), s.FontSize(12.5), s.TextColor(s.Palette.TextMuted)).Children(func() {
				ui.Icon(w.icon).Style(s.FontSize(15), s.NoShrink(true))
				ui.Text(i18n.T(w.name)).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(s.Palette.Text), s.NoWrap(true))
				ui.Text(func() string { a.watchModel(); return m.changed[k].String(a.gitNow()) }).Style(s.SingleLine(true), s.MinWidth(0), s.Shrink(1), s.MarginRight(s.AutoMargin))
				label, name := i18n.T("采用"), i18n.T(w.take)
				if side.gone() {
					label = m.cutName(k)
					name = label
				}
				a.button("merge-take-"+strconv.Itoa(k), label, sbtnSecondary, false).Label(name).OnClick(func() { m.choose(p, chooseLocal+mergeChoice(k)) })
			})
		})
		if side.gone() {
			folds(func() bool { return state().text[k] }, func() {
				row := ui.Row().Style(s.Gap(8), s.Align(s.Center), s.PaddingBottom(12), s.FontSize(14.5), s.FixedLineHeight(26))
				if m.apart() {
					row.Style(s.TextColor(s.Palette.TextMuted)).Children(func() { ui.Text(i18n.T(w.none)) })
					return
				}
				row.Style(s.TextColor(m.removedInk())).Children(func() {
					ui.Icon(iconTrash).Style(s.FontSize(15), s.TextColor(stripTones.removed))
					ui.Text(i18n.T(w.gone))
				})
			})
			return
		}
		folds(func() bool { return state().text[k] }, func() {
			if len(side.page) > 0 {
				folds(func() bool { return state().cards }, func() { m.pageRows(side.page) })
			}
			// A text that folds away keeps its lines.
			card := func() bool { return !state().text[k] || state().cards }
			m.passageView(p, [2]string{"a", "b"}[k], side, card, q.Get, told, func() float32 {
				if card() {
					return width() - 30
				}
				return width()
			})
		})
	})
}

func (m *docMerge) removedInk() s.Color {
	return m.a.pageStyle(ui.Untrack(func() bool { return ui.Current().Theme().Dark })).Changes.RemovedText
}

// pageRows lists what a side says about the page itself.
func (m *docMerge) pageRows(rows []editor.PageChange) {
	added := m.a.pageStyle(ui.Untrack(func() bool { return ui.Current().Theme().Dark })).Changes.AddedSpan
	even := evenNames(66)
	ui.Column().Style(s.PaddingBottom(10), s.Gap(2), s.FontSize(13.5), s.FixedLineHeight(22)).Children(func() {
		for _, row := range rows {
			ui.Row().Style(s.Align(s.Start), s.Gap(12)).Children(func() {
				even(ui.Text(m.a.propertyName(m.space, m.rel, row.Name)).Style(s.NoShrink(true), s.TextColor(s.Palette.TextMuted), s.NoWrap(true)))
				ui.RichText(func() {
					ui.Text(row.New).Style(s.Radius(4), s.Padding(.5, 0), s.Background(added))
				}).Style(s.MinWidth(0), s.Shrink(1), s.TextColor(s.Palette.Text))
			})
		}
	})
}

// evenNames has the texts behind names start where the longest name ends.
func evenNames(least float32) func(name ui.Element) {
	widest := ui.NewSignal(least)
	return func(name ui.Element) {
		size := name.Style(s.MinWidth(widest)).Size()
		ui.Watch(func() float32 { return size.Get().Width }, func(width, _ float32) { widest.Set(max(width, widest.Peek())) })
	}
}

// quietButton is a small button without a frame.
func quietButton(key, label string) ui.Element {
	b := ui.ButtonBase().Key(key).Label(label).Style(s.Padding(4, 10), s.Radius(7), s.Cursor(s.CursorPointer), s.NoShrink(true),
		s.FontSize(12.5), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted),
		s.Hover(s.Background(s.Palette.Surface), s.TextColor(s.Palette.Text)), ui.Animate(&ui.Transition{Colors: true, Animation: ui.Animation{Duration: 120 * time.Millisecond}}))
	b.Children(func() { ui.Text(label).Style(s.NoWrap(true)) })
	return b
}

func textLink(key, label string) ui.Element {
	b := ui.ButtonBase().Key(key).Label(label).Style(s.Cursor(s.CursorPointer), s.Radius(4), s.TextColor(s.Palette.Accent), s.NoShrink(true), s.Hover(s.Opacity(.75)))
	b.Children(func() { ui.Text(label).Style(s.NoWrap(true)) })
	return b
}

// otherWays are what else the user can do than take a side. A property of the
// page has one value, and so has what stands in the schema of a database. A
// column that is told of in words would be JSON to write.
func (m *docMerge) otherWays(p *mergePlace) {
	if p.page || p.columns && !p.writes() {
		return
	}
	ui.Row().Style(s.Gap(2), s.Margin(-2, 0, 2)).Children(func() {
		if !p.sides[0].gone() && !p.sides[1].gone() && !vault.IsDatabase(m.rel) {
			quietButton("merge-both", i18n.T("两段都保留")).OnClick(func() { m.choose(p, chooseBoth) })
		}
		quietButton("merge-write", i18n.T("自己改")).OnClick(func() { m.writeOwn(p) })
	})
}

// sideLines shows both texts small, over the one the user writes.
func (m *docMerge) sideLines(p *mergePlace) {
	even := evenNames(0)
	for k, w := range m.words() {
		ui.Row().Style(s.Gap(8), s.Align(s.Start), s.MarginBottom(4), s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).Children(func() {
			ui.Icon(w.icon).Style(s.FontSize(15), s.NoShrink(true), s.AlignSelf(s.Start), s.MarginTop(2.5))
			even(ui.Text(i18n.T(w.name)).Style(s.FontWeight(600), s.TextColor(s.Palette.Text), s.NoWrap(true), s.NoShrink(true)))
			text := i18n.T(w.gone)
			switch {
			case !p.sides[k].gone():
				text = plainText(p.sides[k])
			case m.apart():
				text = i18n.T(w.none)
			}
			ui.Text(text).Style(s.MinWidth(0), s.Shrink(1))
		})
	}
}

// doneRow says what was decided, and takes the user back.
func (m *docMerge) doneRow(p *mergePlace) {
	text := ""
	ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(3, 0), s.FontSize(12.5), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).Children(func() {
		ui.Icon(iconCheck).Style(s.FontSize(15), s.TextColor(stripTones.ok))
		if p.page { // what it has now shows at the top of the page
			ui.Text(m.a.propertyName(m.space, m.rel, p.name)).Style(s.FontWeight(600), s.NoWrap(true))
		}
		ui.Text(func() string {
			m.a.watchModel()
			if t := m.decision(p); t != "" {
				text = t // it stays while the row folds away
			}
			return text
		})
		again := textLink("merge-again", i18n.T("重新选择")).Style(s.MarginLeft(6)).OnClick(func() { m.choose(p, chooseNone) })
		if spot := m.spots[p]; spot != nil {
			spot.again = again
		}
	})
}

func (m *docMerge) decision(p *mergePlace) string {
	switch p.choice {
	case chooseLocal, chooseRemote:
		k := int(p.choice - chooseLocal)
		if p.sides[k].gone() {
			if m.leavesOut(k) {
				return i18n.T("没有加上这一段")
			}
			return i18n.T(m.words()[k].cut)
		}
		return i18n.T(m.words()[k].taken)
	case chooseBoth:
		return i18n.T("两段都保留了")
	case chooseOwn:
		if p.own.gone() {
			return i18n.T("这一段已经删掉")
		}
		return i18n.T("用了自己写的这一段")
	}
	return ""
}

// ---- texts in a place

// passage is a part of the text in an editor of its own, which lays it out as
// the page does.
type passage struct {
	ed      *editor.Editor
	at      passageAt
	options editor.Options
	passageCut
}

// passageCut is what shows of the page of a passage, which is width by page: as
// a part of the document, with the room that has below it, and in a card.
type passageCut struct {
	width, page         float32
	top, height, below  float32
	cardTop, cardHeight float32
}

// passageAt is what a passage was laid out for.
type passageAt struct {
	width, zoom float32
	options     uint64
	pictures    int
	numbers     string // of the items of its lists, or its first line
	whole       *editor.Numbers
	card        bool // in a card, and not as a part of the page
	resizing    bool
	dark        bool
}

// passageMargin is the editor's margin at the left of a text that fills it.
const passageMargin = float32(80)

// passageLead is the empty paragraph above a passage from inside the page.
const passageLead = "lead"

// passageRoom is the width of an editor whose text is width wide.
func passageRoom(width float32) float32 {
	if room := width + passageMargin + 46; room*.12 >= 46 {
		return room
	}
	return max((width+passageMargin)/.88, width+passageMargin+24)
}

// atWidth is what the text of v is to be laid out for.
func (m *docMerge) atWidth(v *mergeVersion, width float32, card, dark bool) passageAt {
	numbers := ""
	if m.name != "" {
		numbers = strconv.Itoa(v.first)
	}
	for _, b := range v.blocks {
		if b.Kind == "numbered" {
			numbers += strconv.Itoa(b.Start) + " "
		}
	}
	return passageAt{width, m.a.pageZoomFor(m.host()), m.a.optionsRevision, m.pictures, numbers, m.page.marks.Numbers, card, m.a.pageResizing(), dark}
}

func (m *docMerge) lay(p *mergePlace, name string, v *mergeVersion, at passageAt) *passage {
	name = m.slotOf(p) + name
	ps := m.passages[name]
	doc := func() *model.Document {
		doc := model.New()
		doc.Blocks = nil
		if !m.opensPage(p) {
			// A heading is the title of the page only at its top.
			lead := model.NewBlock("paragraph", "")
			lead.ID = passageLead
			doc.Blocks = append(doc.Blocks, lead)
		}
		for _, b := range v.blocks {
			doc.Blocks = append(doc.Blocks, b.Clone())
		}
		return doc
	}
	switch {
	case ps == nil:
		ps = &passage{ed: editor.FromOwnedDocument(doc())}
		ps.ed.SetReadOnly(true)
		m.passages[name] = ps
	case ps.at == at:
		return ps
	case ps.at.numbers != at.numbers:
		ps.ed.SetReadOnly(false)
		ps.ed.Engine.ReplaceDocument(doc())
		ps.ed.SetReadOnly(true)
	}
	if ps.at.pictures != at.pictures {
		ps.ed.InvalidateImage("")
	}
	o := m.look(passageRoom(at.width), at.dark)
	o.FullWidth, o.HideHeader, o.HideFrontmatter, o.DisableFind = true, true, true, true
	o.Outline, o.SetOutline, o.OnZoom = false, nil, nil
	if at.card {
		o.Changes = v.marks
	}
	if m.name != "" {
		o.Changes.CodeNumbers = lineNumbers(v.blocks, v.first)
	}
	o.Changes.Numbers = at.whole
	ps.at, ps.options = at, o
	ps.cut(ps.ed.ContentHeight(o, o.Width))
	return ps
}

// cut takes from the page of ps, which is page high, what shows of it.
func (ps *passage) cut(page float32) {
	blocks := ps.ed.Doc.Blocks
	if blocks[0].ID == passageLead {
		blocks = blocks[1:]
	}
	first, last := blocks[0].ID, blocks[len(blocks)-1].ID
	ps.width, ps.page = ps.options.Width, page
	if y, h, _, ok := ps.ed.PlaceView(editor.Place{Blocks: []string{first, last}}); ok {
		y += ps.ed.Scroll.Y()
		ps.cardTop, ps.cardHeight = y, h+16
		ps.top = y
		if r, ok := ps.ed.BlockRect(first); ok {
			ps.top = min(y, r.Y) // the room over a heading belongs to the page
		}
		ps.height, ps.below = y+h-ps.top+6, 0
		if r, ok := ps.ed.BlockRect(last); ok {
			ps.below = max(0, r.Y+r.H-ps.top-ps.height)
		}
	}
}

// opensPage reports whether p stands where the page begins.
func (m *docMerge) opensPage(p *mergePlace) bool {
	first := slices.IndexFunc(m.places, func(q *mergePlace) bool { return !q.page })
	if first < 0 || m.places[first] != p {
		return false
	}
	for _, sl := range m.page.slots {
		if sl.place == p {
			return len(m.page.doc.Blocks) == 0 || sl.before == m.page.doc.Blocks[0].ID
		}
	}
	return false
}

// passageView shows the blocks of v. card tells whether they stand in a card,
// where what is new in them has marks, and carded how much of the card is there.
func (m *docMerge) passageView(p *mergePlace, name string, v *mergeVersion, card func() bool, carded, told, width func() float32) {
	if len(v.blocks) == 0 {
		return
	}
	dark := ui.Untrack(func() bool { return ui.Current().Theme().Dark })
	at := func() passageAt {
		m.a.watchModel()
		return m.atWidth(v, width(), card(), dark)
	}
	ps := m.lay(p, name, v, ui.Untrack(at))
	cut := ui.NewSignal(ps.passageCut)
	options := func() editor.Options {
		o := ps.options
		o.OnHeight = func(page float32) {
			// The user unfolded code, say.
			ps.cut(page)
			cut.Set(ps.passageCut)
		}
		return o
	}
	ui.Watch(at, func(next, prev passageAt) {
		if next != prev {
			ps = m.lay(p, name, v, next)
			ps.ed.SetOptions(options())
			cut.Set(ps.passageCut)
		}
	})
	box := ui.Column().Style(s.NoShrink(true), s.Overflow(s.Clip), s.Margin(0, -passageSlack),
		s.MarginBottom(func() float32 { return cut.Get().below * (1 - told()) }),
		s.Height(func() s.Length { return s.Px(lerp(cut.Get().height, cut.Get().cardHeight, carded())) }))
	box.Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Left(passageSlack-passageMargin), s.Top(func() float32 { return -lerp(cut.Get().top, cut.Get().cardTop, carded()) }),
			s.Width(func() float32 { return cut.Get().width }), s.Height(func() float32 { return cut.Get().page })).Children(func() {
			editor.View(ps.ed, options())
		})
	})
}

// ---- the user's own text

// writeOwn has the user write the text of p.
func (m *docMerge) writeOwn(p *mergePlace) {
	m.writing, p.choice = p, chooseNone
	if p.draft == nil {
		p.draft = m.draft(p)
		p.began = editor.ExportMarkdown(p.draft.Committed())
	}
	m.put()
	m.a.modelChanged()
	m.a.after(180, func() {
		if m.writing != nil && m.writing.draft == p.draft {
			p.draft.Focus()
		}
	})
}

// draft is what the user begins with: an empty block like those both sides
// have. What holds more, as a table, code or a toggle with its content, is
// changed and not written anew.
func (m *docMerge) draft(p *mergePlace) *editor.Editor {
	like := p.shown()
	doc := model.New()
	doc.Blocks = nil
	if like == nil {
		doc.Blocks = append(doc.Blocks, model.NewBlock("paragraph", ""))
		return editor.FromOwnedDocument(doc)
	}
	switch b := like.blocks[0]; b.Kind {
	case "paragraph", "heading", "bullet", "numbered", "task", "quote", "callout", "toggle":
		if len(b.Children) == 0 && (b.Kind != "toggle" || len(like.blocks) == 1) {
			empty := model.NewBlock(b.Kind, "")
			empty.Level, empty.Indent, empty.Start, empty.Color, empty.Emoji = b.Level, b.Indent, b.Start, b.Color, b.Emoji
			doc.Blocks = append(doc.Blocks, empty)
			return editor.FromOwnedDocument(doc)
		}
	}
	for _, b := range like.blocks {
		b = b.Clone()
		renewIDs(b)
		doc.Blocks = append(doc.Blocks, b)
	}
	return editor.FromOwnedDocument(doc)
}

func renewIDs(b *model.Block) {
	b.ID = model.NewBlock(b.Kind, "").ID
	for _, child := range b.Children {
		renewIDs(child)
	}
}

// takeOwn takes what the user wrote, unless that is nothing.
func (m *docMerge) takeOwn(p *mergePlace) {
	if !writesText(p.draft) {
		return
	}
	m.mergeText.write(p, p.draft.Committed())
	m.wrote[p]++
	m.choose(p, chooseOwn)
}

// writesText reports whether there is more in ed than the empty block that the
// user began with.
func writesText(ed *editor.Editor) bool {
	doc := ed.Committed()
	return strings.TrimSpace(doc.PlainText()) != "" ||
		slices.ContainsFunc(doc.Blocks, func(b *model.Block) bool { return b.Kind == "image" || b.Kind == "rule" })
}

func (m *docMerge) writeBox(p *mergePlace, width func() float32) {
	a, ed := m.a, p.draft
	if ed == nil {
		return
	}
	dark := ui.Untrack(func() bool { return ui.Current().Theme().Dark })
	const padX, padY = 8, 10
	changed := ui.NewSignal(0)
	var high *ui.Signal[float32]
	options := func(w float32) editor.Options {
		o := m.look(w-4-2*padX, dark)
		o.FullWidth, o.CompactMargins, o.HideHeader, o.HideFrontmatter, o.DisableFind = true, true, true, true, true
		o.Outline, o.SetOutline, o.OnZoom = false, nil, nil
		o.NoAutoPair, o.AutoSpace = a.prefs.NoAutoPair, a.prefs.AutoSpace
		o.Placeholder = i18n.T("写下这一段")
		o.OnDocumentChange = func() { changed.Set(changed.Peek() + 1) }
		o.OnHeight = func(h float32) { high.Set(h) }
		theme := *o.Theme
		theme.Background = s.Transparent
		o.Theme = &theme
		if m.name != "" {
			o.Changes.CodeNumbers = lineNumbers(ed.Doc.Blocks, p.own.first)
		}
		return o
	}
	first := options(ui.Untrack(width))
	high = ui.NewSignal(ed.ContentHeight(first, first.Width))
	type config struct {
		width   float32
		options uint64
		changed int
	}
	ui.Watch(func() config {
		a.watchModel()
		return config{width(), a.optionsRevision, changed.Get()}
	}, func(next, prev config) {
		if next.width != prev.width || next.options != prev.options || m.name != "" {
			ed.SetOptions(options(next.width))
		}
	})
	box := ui.Column().Key("merge-write-box").Style(s.Margin(6, 2, 8), s.Padding(padY, padX), s.Radius(8), s.NoShrink(true),
		s.Shadow(s.BoxShadow{Spread: 1.5, Color: s.Palette.Accent}), s.Height(func() float32 { return max(74, min(420, high.Get()+2*padY)) }))
	box.Children(func() { editor.View(ed, first) })
	a.inSpaceColor(func() {
		ui.Row().Style(s.Gap(6), s.Padding(0, 2, 6)).Children(func() {
			ui.DynamicOn(func() bool { changed.Get(); return writesText(ed) }, func(some bool) {
				a.button("merge-own", i18n.T("用这段"), sbtnPrimary, !some).OnClick(func() { m.takeOwn(p) })
			})
			a.button("merge-back", i18n.T("返回选择"), sbtnGhost, false).OnClick(func() { m.choose(p, chooseNone) })
		})
	})
}

// ---- what was taken without asking

// autoWords are what the page says about the side auto comes from.
func (m *docMerge) autoWords(auto *mergeAuto) mergeWords {
	switch auto.origin {
	case merge.OriginLocal:
		return m.words()[0]
	case merge.OriginRemote:
		return m.words()[1]
	}
	return mergeWords{icon: iconGitMerge, from: "来自两边，已自动合并", emptied: "两边都删掉了这里的内容，已自动合并", auto: "两边的改动，已自动合并", undone: "已撤销两边的改动"}
}

// autoText says where auto comes from, with the time when that is known.
func (m *docMerge) autoText(auto *mergeAuto) string {
	w := m.autoWords(auto)
	if w.autoAt == "" {
		return i18n.T(w.auto)
	}
	k := 0
	if auto.origin == merge.OriginRemote {
		k = 1
	}
	when := gitWhen(m.changed[k].when, m.a.gitNow())
	if when == "" {
		return i18n.T(w.auto)
	}
	return gitFill(i18n.T(w.autoAt), when)
}

// autoMark is the icon beside a block that a side changed. It tells more on a
// click, and there the user can take the change back.
func (m *docMerge) autoMark(auto *mergeAuto, block, slot string) {
	top := func() float32 {
		m.a.watchModel()
		at, ok := m.ed.SlotRect(slot)
		if y, _, _, found := m.ed.PlaceView(editor.Place{Blocks: []string{block}}); ok && found {
			return max(0, y+m.ed.Scroll.Y()-at.Y)
		}
		return 0
	}
	m.sideMark(auto, top)
}

func (m *docMerge) sideMark(auto *mergeAuto, top func() float32) {
	a, w := m.a, m.autoWords(auto)
	open := ui.NewSignal(false)
	ui.Show(func() bool { a.watchModel(); return m.begun && !m.ended }, func() {
		b := ui.ButtonBase().Key("merge-auto").Label(i18n.T(w.from)).Style(
			s.Position(s.Absolute), s.Left(-31), s.Top(top), s.Width(26), s.Height(26), s.Radius(6), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer), s.TextColor(s.Palette.TextMuted), s.Hover(s.Background(s.Palette.Surface), s.TextColor(s.Palette.Accent)),
			s.When(open.Get, s.Background(s.Palette.Surface), s.TextColor(s.Palette.Accent)), fades(180), s.Enter(s.Opacity(0)))
		b.Children(func() { ui.Icon(w.icon).Style(s.FontSize(15)) })
		b.OnClick(func() { open.Set(!open.Peek()) })
		ui.PopoverBase(b, open, func(panel ui.Element) {
			t := ui.Untrack(ui.Current().Theme)
			editor.StyleGlassMenuPanel(panel, t, a.pageStyle(t.Dark))
			panel.Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(14), s.Height(46), s.Padding(0, 8, 0, 16), s.Radius(12)).Role(ui.RoleDialog).Label(i18n.T(w.from))
			panel.Children(func() {
				ui.Text(m.autoText(auto)).Style(s.FontSize(12.5), s.NoWrap(true), s.TextColor(t.Text))
				undo := a.button("merge-undo", i18n.T("撤销这处"), sbtnSecondary, false).OnClick(func() {
					open.Set(false)
					m.undo(auto, true)
				})
				undo.Focus()
			})
		}, ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: 7})
	})
}

// autoRow tells of a change that has no block to stand beside: one that was
// taken back, that only took blocks out, or that is about the page itself.
func (m *docMerge) autoRow(auto *mergeAuto) {
	a, w := m.a, m.autoWords(auto)
	folds(func() bool { a.watchModel(); return m.begun && !m.ended }, func() {
		if auto.page != nil && !auto.undone {
			m.pageRows(auto.page)
			return
		}
		icon, text, link := w.icon, i18n.T(w.emptied), i18n.T("撤销这处")
		if auto.undone {
			icon, text, link = iconUndo, i18n.T(w.undone), i18n.T("恢复")
		}
		ui.Row().Style(s.Gap(6), s.Align(s.Center), s.Padding(3, 0), s.FontSize(12.5), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted)).Children(func() {
			ui.Icon(icon).Style(s.FontSize(14), s.NoShrink(true))
			for _, row := range auto.page {
				ui.Text(row.Name).Style(s.FontWeight(600), s.NoWrap(true))
			}
			ui.Text(text).Style(s.MinWidth(0), s.Shrink(1))
			textLink("merge-redo", link).Style(s.MarginLeft(6)).OnClick(func() { m.undo(auto, !auto.undone) })
		})
	})
	if auto.page != nil && !auto.undone {
		m.sideMark(auto, func() float32 { return 0 })
	}
}

// ---- files whose sides cannot be put together

// halves shows both sides of a file next to each other, for the user to take
// one.
func (m *docMerge) halves(whole *mergeWhole) {
	uiscroll.Wrap("merge-files", uiscroll.Options{NoGutter: true}, []s.Attr{s.Grow(1), s.MinHeight(0)}, nil, func() {
		row := ui.Row().Style(s.Padding(22, 24), s.Gap(pairGap), s.Align(s.Start))
		size := row.Size()
		row.Children(func() {
			ui.DynamicOn(func() int { return int(size.Get().Width) }, func(w int) {
				if w > 0 {
					for k := range whole.sides {
						m.half(whole, k, (float32(w)-48-pairGap)/2-24)
					}
				}
			})
		})
	})
}

func (m *docMerge) half(whole *mergeWhole, k int, room float32) {
	a, side, w := m.a, whole.sides[k], m.words()[k]
	chosen := func() int { a.watchModel(); return whole.chosen - 1 }
	card := ui.Column().Key("merge-half-"+strconv.Itoa(k)).Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Radius(10), s.Padding(12), s.Background(s.Palette.Surface),
		ui.Animate(&ui.Transition{Opacity: true, Pose: true, Shadow: true, Animation: ui.Animation{Duration: 250 * time.Millisecond}}))
	over := hoverState(card)
	card.Style(s.Dynamic(func() s.Attr {
		switch at := chosen(); {
		case at == k:
			return s.Shadow(s.BoxShadow{Spread: 2, Color: stripTones.ok})
		case at >= 0:
			return s.Of(s.Opacity(.38), s.Scale(.97))
		case over.Get():
			return s.Shadow(s.BoxShadow{Spread: 1.5, Color: s.Palette.Accent.Alpha(.55)})
		}
		return s.Shadow(s.BoxShadow{})
	}))
	card.Children(func() {
		ui.Row().Style(s.Height(28), s.MarginBottom(8), s.Gap(8), s.Align(s.Center), s.FontSize(12.5), s.TextColor(s.Palette.TextMuted)).Children(func() {
			ui.Icon(w.icon).Style(s.FontSize(15), s.NoShrink(true))
			ui.Text(i18n.T(w.name)).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(s.Palette.Text), s.NoWrap(true))
			ui.Text(func() string { a.watchModel(); return m.changed[k].String(a.gitNow()) }).Style(s.SingleLine(true), s.MinWidth(0), s.Shrink(1))
		})
		note, take, name := byteSize(int64(len(side.data))), i18n.T("采用"), i18n.T(w.take)
		if !side.exists {
			note, take = "", i18n.T("删掉这个文件")
			name = take
		}
		width, height := side.picture.IntrinsicSize()
		tile := ui.Column().Style(s.Radius(8), s.Overflow(s.Clip), s.NoShrink(true))
		if side.picture.HasVisual() && width > 0 {
			note = fmt.Sprintf("%.0f × %.0f · %s", width, height, note)
			scale := min(room/width, maxPairHeight/height)
			tile.Style(s.Width(width*scale), s.Height(height*scale)).Children(func() {
				dark := ui.Untrack(func() bool { return ui.Current().Theme().Dark })
				if svg := side.picture.SVGFor(dark); svg != nil {
					ui.Image(svg).Style(s.Width(width*scale), s.Height(height*scale))
				} else if bmp := side.picture.BitmapFor(dark); bmp != nil {
					ui.Image(bmp).Style(s.Width(width*scale), s.Height(height*scale))
				}
			})
		} else {
			tile.Style(s.Width(room), s.Height(120), s.Gap(8), s.Align(s.Center), s.Justify(s.Center), s.Background(s.Palette.Background.Alpha(.6))).Children(func() {
				if side.exists {
					fileIcon(m.rel, path.Base(m.rel), 28)
					ui.Text(path.Base(m.rel)).Style(s.FontSize(13), s.SingleLine(true), s.MaxWidth(room-32))
					return
				}
				ui.Icon(iconTrash).Style(s.FontSize(22), s.TextColor(m.removedInk()))
				ui.Text(i18n.T(w.goneFile)).Style(s.FontSize(13), s.TextColor(m.removedInk()))
			})
		}
		ui.Row().Style(s.Height(30), s.MarginTop(10), s.Align(s.Center), s.Gap(8), s.FontSize(12), s.TextColor(s.Palette.TextMuted)).Children(func() {
			ui.Text(note).Style(s.SingleLine(true), s.MinWidth(0), s.Shrink(1), s.MarginRight(s.AutoMargin))
			type state struct {
				at    int
				ready bool
			}
			ui.DynamicOn(func() state { return state{chosen(), m.ready() && !m.locked()} }, func(st state) {
				switch st.at {
				case -1:
					a.button("merge-take-"+strconv.Itoa(k), take, sbtnSecondary, !st.ready).Label(name).OnClick(func() { m.take(k) })
				case k:
					ui.Row().Style(s.Gap(5), s.Align(s.Center), s.FontSize(12.5), s.TextColor(stripTones.ok)).Children(func() {
						ui.Icon(iconCheck).Style(s.FontSize(15))
						ui.Text(i18n.T("已采用")).Style(s.NoWrap(true))
					})
				}
			})
		})
	})
}
