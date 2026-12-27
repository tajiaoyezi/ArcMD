package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// A strip over the page says what the page shows instead of the text being
// written: what changed about a document, or what two sides both changed. Each
// pane, the focus mode and a document's own window have one of their own.

// pageCover is a page that shows in the place of a document's own: what
// changed about a file (docchanges.go), or what two sides changed
// (docmerge.go).
type pageCover interface {
	own() bool // it is about the document whose page it takes
	file() (*space.Space, string)
	pageEditor() *editor.Editor // nil when the file is no text
	editors() []*editor.Editor  // it, and those of texts that stand between its blocks
	view(width float32)
	strip() docStrip
	do(what string, from ui.Element)
	menu(what string, m *editor.PopupMenu)
	step(by int)
	leave()
	commands(cmd func(title, hint string, run func()))
}

// coverFor is what shows in the place of the page of d, or without a document
// of the space's home. It is nil while the page is the document.
func (a *App) coverFor(d *document) pageCover {
	if m := a.openMerge(d); m != nil {
		return m
	}
	if r := a.reviewFor(d); r != nil {
		return r
	}
	return nil
}

// pageInFront is the document whose page another one takes the place of, nil
// for the space's home. An empty pane has none, so that the next one with a
// document comes to the front.
func (a *App) pageInFront() *document {
	if a.split != nil && a.doc == nil {
		a.focusPane(slices.IndexFunc(a.split.panes, func(p *splitPane) bool { return p.doc != nil }), false)
	}
	return a.doc
}

// coverFiles are what the pages in the place of documents load their pictures
// with.
func (a *App) coverFiles() []*document {
	var out []*document
	for _, m := range a.merges {
		out = append(out, m.files)
	}
	for _, r := range a.reviews() {
		out = append(out, r.files)
	}
	return out
}

type stripTone uint8

const (
	stripPlain stripTone = iota
	stripWarn            // the user has to decide
	stripOK
	stripFailed
	stripGone
)

// stripButton is one of the buttons at the end of a strip. do names what it
// does, as docStripDo knows it.
type stripButton struct {
	do, label          string
	primary, off, menu bool
}

// docStrip is what a strip says. A strip that says the same stays as it is, so
// it holds nothing but what shows.
type docStrip struct {
	tone           stripTone
	icon           *ui.SVG
	text           string // what stands between two ** is bold
	added, removed int
	place          string // which of the places shows
	steps          bool   // it has buttons to the previous and the next one
	buttons        [3]stripButton
}

func (d docStrip) shown() bool { return d.text != "" }

const (
	stripDoBack   = "back"
	stripDoPrev   = "prev"
	stripDoNext   = "next"
	stripDoRewind = "rewind"
)

// docStripFor is the strip over the page of d.
func (a *App) docStripFor(d *document) docStrip {
	if a.pageHidden() && !a.inWindow(d) {
		return docStrip{}
	}
	if c := a.coverFor(d); c != nil {
		return c.strip()
	}
	if d != nil && d.missing {
		return missingStrip()
	}
	if st := a.nextStrip(placeOfDoc(d)); d == nil || st.shown() && !d.conflict {
		return st
	}
	return a.offerStrip(d)
}

// pageHidden reports whether the main card shows something else than a
// document: a new space being made, or the release notes.
func (a *App) pageHidden() bool {
	return a.spaceForm.open && a.spaceForm.id == "" || a.updates.whatsNewOpen
}

// docStripDo does what the button do of the strip over d says. from is the
// button.
func (a *App) docStripDo(d *document, do string, from ui.Element) {
	switch do {
	case stripDoSettle:
		a.settleOn(d)
	case stripDoUnlock:
		a.unlockAndSettle(d)
	case stripDoDisk:
		a.onPage(d, a.useDisk)
	case stripDoMine:
		a.onPage(d, a.keepMine)
	case stripDoNextFile:
		if n := a.mergeNote; n != nil {
			a.settleNext(n.source)
		}
	default:
		if c := a.coverFor(d); c != nil {
			c.do(do, from)
		}
	}
	a.focusUncovered(d)
	a.modelChanged()
}

// escapeCover leaves what shows in the place of the page of d.
func (a *App) escapeCover(d *document) {
	if c := a.coverFor(d); c != nil {
		c.leave()
		a.focusUncovered(d)
	}
}

// focusUncovered gives d the keyboard, which went with what showed in the
// place of its page, or with a button of the strip.
func (a *App) focusUncovered(d *document) {
	if d != nil && a.coverFor(d) == nil && slices.Contains(a.residentDocuments(), d) {
		a.onPage(d, func() { a.focusActiveDocument(true) })
	}
}

// documentStrip is the strip over the page of the document doc returns. It
// stays while the page below it changes, so that one strip turns into the next.
func (a *App) documentStrip(doc func() *document) {
	strip := ui.NewMemo(func() docStrip { a.watchModel(); return a.docStripFor(doc()) })
	fx := newGitFX(a, func(time.Time) {})
	box := ui.Column().Key("doc-strip").Style(s.NoShrink(true), s.Overflow(s.Clip),
		ui.Animate(&ui.Transition{Height: true, Animation: ui.Animation{Duration: 180 * time.Millisecond, Ease: sideEase}}))
	box.Children(func() {
		ui.Show(func() bool { return strip.Get().shown() }, func() {
			a.stripRow(doc, strip.Get, fx)
		})
	})
}

func (a *App) stripRow(doc func() *document, strip func() docStrip, fx *gitFX) {
	tone := func() stripTone { return strip().tone }
	// What does not fit goes to a second line, at its end. The steps stand
	// with the buttons, but right after the text when that counts them.
	follows := func() bool { st := strip(); return st.steps && st.tone == stripWarn }
	steps := func() bool { st := strip(); return st.place != "" || st.steps }
	row := ui.Row().Key("strip").Role(ui.RoleStatus).Style(
		s.Wrap(true), s.Justify(s.End), s.Align(s.Center), s.Gap(8), s.MinHeight(47), s.Padding(8, 16), s.NoShrink(true),
		s.FontSize(13), s.BorderWidth(0, 0, 1, 0),
		s.Dynamic(func() s.Attr {
			switch tone() {
			case stripWarn:
				return s.Of(s.Background(stripTones.warnFill), s.BorderColor(s.Transparent))
			case stripFailed:
				return s.Of(s.Background(stripTones.failedFill), s.BorderColor(s.Transparent))
			default:
				return s.Of(s.Background(s.Palette.Background), s.BorderColor(s.Palette.Border.Alpha(.7)))
			}
		}),
		ui.Animate(&ui.Transition{Colors: true, Opacity: true, Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: sideEase}, ExitDuration: 170 * time.Millisecond}),
		s.Exit(s.Opacity(0)),
	)
	// The parts of a strip that has just come rise one after another; after
	// that, only what changes does.
	came := fx.now()
	comes := func(i int, delay, y float32) s.Attr {
		if fx.now().Sub(came) < time.Millisecond {
			return fx.comes(50+25*float32(i), 140, 5, 4)
		}
		return fx.comes(delay, 140, y, 4)
	}
	row.Children(func() {
		ui.Row().Style(s.Gap(14), s.Align(s.Center), s.Shrink(1), s.MinWidth(0), s.MarginRight(s.AutoMargin)).Children(func() {
			ui.Row().Key("strip-says").Style(s.Gap(9), s.Align(s.Start), s.Shrink(1), s.MinWidth(0)).Children(func() {
				type mark struct {
					icon *ui.SVG
					tone stripTone
				}
				ui.DynamicOn(func() mark { return mark{strip().icon, tone()} }, func(m mark) {
					if m.icon == nil {
						return
					}
					ink := s.Palette.TextMuted
					switch m.tone {
					case stripWarn:
						ink = stripTones.warn
					case stripOK:
						ink = stripTones.ok
					case stripFailed:
						ink = stripTones.failed
					case stripGone:
						ink = stripTones.removed
					}
					ui.Icon(m.icon).Style(s.FontSize(16), s.NoShrink(true), s.AlignSelf(s.Start), s.MarginTop(7), s.TextColor(ink), comes(0, 0, 0))
				})
				type words struct {
					text           string
					added, removed int
				}
				ui.DynamicOn(func() words { st := strip(); return words{st.text, st.added, st.removed} }, func(w words) {
					ui.RichText(func() {
						for i, part := range strings.Split(w.text, "**") {
							run := ui.Text(part)
							if i%2 == 1 {
								run.Style(s.FontWeight(700))
							}
						}
						if w.added > 0 {
							ui.Text(fmt.Sprintf(" +%d", w.added)).Style(s.FontWeight(600), s.TextColor(stripTones.added))
						}
						if w.removed > 0 {
							ui.Text(fmt.Sprintf(" −%d", w.removed)).Style(s.FontWeight(600), s.TextColor(stripTones.removed))
						}
					}).Style(s.Shrink(1), s.MinWidth(0), s.Padding(5, 0), s.FixedLineHeight(20), comes(1, 0, 4))
				})
			})
			ui.Show(func() bool { return steps() && follows() }, func() {
				a.stripSteps(doc, strip).Style(comes(2, 30, 4))
			})
		})
		ui.Show(func() bool { return steps() && !follows() }, func() {
			a.stripSteps(doc, strip).Style(comes(2, 30, 4))
		})
		// A window of its own has its own paper.
		type colors struct {
			shade shade
			dark  bool
		}
		ui.DynamicOn(func() [3]stripButton { return strip().buttons }, func(buttons [3]stripButton) {
			in := comes(3, 30, 4)
			modelView(a, func() colors { return colors{a.paperShade, a.paperDarkForDoc(doc())} }, func() {
				ui.Row().Style(s.Gap(8), s.Shrink(1), s.MinWidth(0), s.Wrap(true), s.Justify(s.End), s.Dynamic(func() s.Attr {
					if st := strip(); st.place != "" && !follows() {
						return s.PaddingLeft(8)
					}
					return s.PaddingLeft(0)
				}), in).Children(func() {
					for _, b := range buttons {
						if b.do != "" {
							a.stripButton(doc, b)
						}
					}
				})
			})
		})
	})
}

func (a *App) stripButton(doc func() *document, b stripButton) {
	variant := sbtnSecondary
	if b.primary {
		variant = sbtnPrimary
	}
	if b.menu {
		btn := a.menuButton(func(m *editor.PopupMenu) {
			if c := a.coverFor(doc()); c != nil {
				c.menu(b.do, m)
			}
		}, ui.PopoverMenuButtonOptions{Placement: ui.Placement{Align: s.End, Offset: 6}})
		t, look := ui.Untrack(ui.Current().Theme), a.paperLook // as button's
		look.Dark = t.Dark
		dressButton(btn, settingsColors(t, look), "strip-"+b.do, b.label, variant, b.off, iconChevronDown)
		return
	}
	btn := a.button("strip-"+b.do, b.label, variant, b.off)
	btn.OnClick(func() { a.docStripDo(doc(), b.do, btn) })
	if n, c := a.mergeNote, a.mainCtx; b.do == stripDoNextFile && n != nil && n.moved && c != nil {
		n.moved = false
		c.After(gitFrame, func() {
			if btn.Valid() && !a.sideHasFocus() && !c.FocusTakesText() && !c.FocusInOverlay() {
				btn.Focus()
			}
		})
	}
}

// stripSteps says which place shows and goes to the ones before and after it.
func (a *App) stripSteps(doc func() *document, strip func() docStrip) ui.Element {
	row := ui.Row().Key("strip-steps").Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true), s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
	step := func(do, label, key string, icon *ui.SVG) {
		btn := ui.ButtonBase().Key("strip-"+do).Style(s.Width(28), s.Height(28), s.Radius(7), s.Align(s.Center), s.Justify(s.Center),
			s.Cursor(s.CursorPointer), s.Hover(s.Background(s.Palette.Text.Alpha(.06)))).Label(label)
		btn.Tooltip(func() string { a.watchModel(); return a.withKey(label, key) })
		btn.Children(func() { ui.Icon(icon).Style(s.FontSize(15)) })
		btn.OnClick(func() { a.docStripDo(doc(), do, btn) })
	}
	row.Children(func() {
		ui.Show(func() bool { return strip().place != "" }, func() {
			ui.Text(func() string { return strip().place }).Style(s.NoWrap(true))
		})
		ui.Show(func() bool { return strip().steps }, func() {
			step(stripDoPrev, i18n.T("上一处"), "change-prev", iconArrowUp)
			step(stripDoNext, i18n.T("下一处"), "change-next", iconArrowDown)
		})
	})
	return row
}
