package app

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/Ciao1019/ArcMD/internal/bookdoc"
	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// view shows r in a card or a window width wide.
func (r *docReview) view(width float32) {
	a := r.a
	page := ui.Column().Key("page").Style(s.Grow(1), s.MinHeight(0))
	if r.came {
		r.came = false
		page.Style(newGitFX(a, func(time.Time) {}).comes(0, 150, 8, 0))
	}
	page.Children(func() {
		if r.ed == nil {
			a.reviewFiles(r)
		} else {
			a.reviewText(r, width)
		}
	})
}

// coveredCorner keeps the controls of the page of d in their places while
// something else shows there. Those that edit rest.
func (a *App) coveredCorner(d *document, cardWidth float32) {
	ui.Row().Key("doc-corner").Style(s.Gap(2), s.Align(s.Center)).Children(func() {
		if a.showPageZoomButton(d) {
			a.pageZoomButton(d)
		}
		if a.inWindow(d) {
			a.pageWidthButton(d)
		}
		if d.ed == nil || d.loadErr != nil || d.isWhiteboard() || d.isPDF() || d.isBook() || d.isMDZ() || d.isDatabase() {
			return
		}
		a.customToolbarCorner(d, cardWidth)
		d.ed.CornerAtRest()
	})
}

func (a *App) reviewText(r *docReview, width float32) {
	c := ui.Current()
	dark := ui.Untrack(func() bool { return c.Theme().Dark })
	editor.View(r.ed, r.options(width, dark))
	type config struct {
		accent   s.Color
		options  uint64
		at, gen  int
		resizing bool
	}
	ui.Watch(func() config {
		a.watchModel()
		return config{accentFill(a.look), a.optionsRevision, r.at, r.gen, a.pageResizing()}
	}, func(next, prev config) {
		if next != prev {
			r.ed.SetOptions(r.options(width, dark))
		}
	})
	a.watchStores(r.files, r.editors)
	if r.seen {
		return
	}
	r.seen = true
	c.After(60*time.Millisecond, func() {
		if len(r.cmp.Places) == 0 {
			return
		}
		if y, h, view, ok := r.ed.PlaceView(r.cmp.Places[0]); ok && (!placeSeen(y, h, view) || r.ed.PlaceHidden(r.cmp.Places[0])) {
			r.ed.GlideToPlace(r.cmp.Places[0])
			r.glided = true
		}
	})
}

// pageResizing reports whether something beside the page is being resized.
func (a *App) pageResizing() bool {
	return a.dockSliding || a.qa.resizing || a.side.resizing || a.splitResizing || a.sidebarResize.dragging
}

// placeSeen reports whether what stands at y in a view, h high, can be read
// without scrolling.
func placeSeen(y, h, view float32) bool {
	return y >= 0 && y+min(h, view-20) <= view-4
}

func (r *docReview) options(width float32, dark bool) editor.Options {
	o := r.a.coverOptions(r, r.files, r.over, width, dark)
	o.Changes, o.Slots = r.changes(), r.slots()
	r.loads(&o)
	return o
}

// coverOptions are those of a page that takes the place of the one of over:
// nothing in them edits. d has the pictures and what else the text embeds.
func (a *App) coverOptions(c pageCover, d, over *document, width float32, dark bool) editor.Options {
	here := func(fn func()) {
		if over == nil {
			fn()
			return
		}
		a.navigateInPane(over, fn)
	}
	o := a.readingOptions(dark)
	o.Width = width
	o.Zoom = a.pageZoomFor(over)
	o.OnZoom = func(z float32) { a.setPageZoomFor(over, z) }
	o.Page = a.pageStyleFor(over, dark)
	o.Resizing = a.pageResizing()
	o.Column, o.FullWidth = a.prefs.Column(), a.prefs.FullWidth()
	o.DocTitle = path.Base(d.rel)
	o.HideReadOnlyNotice = true
	o.Outline, o.SetOutline = !a.prefs.OutlineClosed, a.setOutline
	o.OutlineWidth, o.SetOutlineWidth = a.prefs.EffectiveOutlineWidth(), a.setOutlineWidth
	o.OutlineDensity, o.OutlineRight = a.prefs.OutlineDensity, a.prefs.OutlineOnRight()
	o.TrimImages, o.LoadRawImage = d.trimImages, d.rawImage
	o.CachedLinkIcon = a.cachedLinkIcon(d)
	o.OpenLink = func(url string) {
		if c.own() || strings.Contains(url, "://") {
			here(func() { a.followLink(url) })
		}
	}
	o.OpenWiki = func(name string) { here(func() { a.openWiki(name) }) }
	o.OpenTag = func(tag string) { here(func() { a.openTag(tag) }) }
	o.PreviewWiki = func(name string) editor.WikiPreview { return a.previewWikiFor(d, name) }
	o.LoadNoteSection = func(ref string) (editor.NoteSection, error) { return a.loadNoteSectionFor(d, ref) }
	o.LoadWhiteboard = func(url string) (*whiteboard.Scene, uint64, error) { return a.loadWhiteboardFor(d, url) }
	o.LoadPDF = func(url string) (*pdfdoc.Document, uint64, error) { return a.loadPDFFor(d, url) }
	o.AsyncPDF = a.win != nil
	o.LoadBook = func(url string) (*bookdoc.Document, uint64, error) { return a.loadBookFor(d, url) }
	o.LoadBookExternalImg = func(book, src string) editor.ImageResource { return a.loadBookExternalImageFor(d, book, src) }
	o.LoadDatabase = func(target string) (*database.Store, dbview.Options, uint64, error) {
		return a.loadShownDatabase(d, target)
	}
	o.DatabaseSnapshot = func(target, view string) string { return a.databaseSnapshotFor(d, target, view) }
	o.CardGeneration = a.cardGen
	return o
}

// loadShownDatabase is loadDatabaseFor for a page that only shows what d loads.
// A view can still be sorted and filtered there, but that stays there.
func (a *App) loadShownDatabase(d *document, target string) (*database.Store, dbview.Options, uint64, error) {
	store, opts, _, err := a.loadDatabaseFor(d, target)
	if err != nil {
		return nil, opts, 0, err
	}
	opts.ReadOnly, opts.OnChanged = true, nil
	store = a.ownStore(d, target, store)
	return store, opts, store.Revision(), nil
}

// ownStores are the databases on a page that only shows them, by what the page
// calls them.
type ownStores map[string]storeCopy

// storeCopy is a database as it was at a revision.
type storeCopy struct {
	*database.Store
	of  *database.Store
	rel string // its file
	at  uint64
}

// ownStore is a copy of the open database of, which the pages of d call target,
// for them alone. It is made again when the database changes.
func (a *App) ownStore(d *document, target string, of *database.Store) *database.Store {
	own, now := d.stores[target], of.Revision()
	if own.of != of || own.at != now {
		_, rel, _ := a.resolveDatabaseRef(d, target)
		own = storeCopy{of.Fork(), of, rel, now}
		if d.stores == nil {
			d.stores = ownStores{}
		}
		d.stores[target] = own
	}
	return own.Store
}

// watchStores has the pages in editors, which load their files with d, show the
// databases that they only show as they are now.
func (a *App) watchStores(d *document, editors func() []*editor.Editor) {
	ui.Watch(func() string {
		a.watchModel()
		changed := ""
		for _, target := range slices.Sorted(maps.Keys(d.stores)) {
			own := d.stores[target]
			if now := a.openStore(d.space, own.rel); now == nil {
				changed += own.rel + "\n"
			} else if at := now.Revision(); now != own.of || at != own.at {
				changed += fmt.Sprintln(own.rel, at)
			}
		}
		return changed
	}, func(changed, _ string) {
		if changed != "" {
			for _, ed := range editors() {
				ed.RefreshResources()
			}
		}
	})
}

// readingOptions are how the user reads documents: fonts, sizes and keys.
func (a *App) readingOptions(dark bool) editor.Options {
	return editor.Options{
		FontSize:          a.prefs.ReadingSize(),
		LineHeight:        a.prefs.ReadingLine(),
		FontFamily:        a.prefs.BodyBaseFamily(),
		LatinFontFamily:   a.prefs.BodyLatinFamily(),
		LatinXHeightRatio: a.latinXHeightRatio(),
		CodeFontFamily:    a.prefs.CodeFamily(),
		FontRevision:      a.fonts.revision,
		NoVisualAutoSpace: !a.prefs.VisualAutoSpace(),
		NoSmartWrap:       !a.prefs.SmartWrap(),
		ParagraphIndent:   a.prefs.ParagraphIndent,
		CopyPlainText:     a.prefs.CopyPlainText,
		CodeNoWrap:        a.prefs.CodeNoWrap,
		CodeMaxHeight:     a.prefs.CodeMaxHeight,
		ImageMaxHeight:    a.prefs.ImageMaxHeight,
		Theme:             a.documentTheme(dark),
		Page:              a.pageStyle(dark),
		Bindings:          a.editorBindings(),
		Reserved:          a.reservedKeys(),
	}
}

func (r *docReview) loads(o *editor.Options) {
	o.LoadImage = func(url string) editor.ImageResource { return r.picture(url, false) }
	o.ProbeImage = func(url string) editor.ImageResource { return r.picture(url, true) }
	o.LoadWhiteboard = r.board
}

// changes are the marks of the page: the bar of the place the strip counts
// stands out, and the places show one after another.
func (r *docReview) changes() editor.Changes {
	ch := r.cmp.Changes
	ch.Since, ch.Delays = r.since, map[string]time.Duration{}
	for i, p := range r.cmp.Places {
		bar := editor.ChangeBarMuted
		if i == r.at {
			bar = editor.ChangeBarAccent
		}
		for _, id := range p.Blocks {
			ch.Bars = append(ch.Bars, editor.PlaceBar{Place: editor.Place{Blocks: []string{id}}, Bar: bar})
			ch.Delays[id] = placeDelay(i)
		}
		for _, key := range p.Slots {
			if !strings.HasPrefix(key, "note:") {
				ch.Bars = append(ch.Bars, editor.PlaceBar{Place: editor.Place{Slots: []string{key}}, Bar: bar})
			}
		}
	}
	return ch
}

func placeDelay(i int) time.Duration { return time.Duration(min(i, 8)) * 90 * time.Millisecond }

func (r *docReview) slots() []editor.Slot {
	slots := make([]editor.Slot, 0, len(r.cmp.Slots))
	for _, c := range r.cmp.Slots {
		slot := editor.Slot{Key: c.Key, Before: c.Before, Fit: true}
		switch {
		case c.Hidden > 0:
			slot.Height, slot.Build = 54, func() { r.foldRow(c) }
		case c.New != nil:
			slot.Height, slot.Lead, slot.Tail = 260, 8, 12
			slot.Build = func() { r.pair(c) }
		case len(c.Page) > 0:
			slot.Height, slot.Tail = 12+float32(len(c.Page))*24, 12
			slot.Build = func() { r.pageRows(c.Page) }
		default:
			slot.Height, slot.Build = 32, func() { r.noteRow(c.Note) }
		}
		slots = append(slots, slot)
	}
	return slots
}

// marks has what stands in a slot come with the marks around it.
func (r *docReview) marks(key string, ms, y float32) s.Attr {
	if r.since.IsZero() {
		return s.Of()
	}
	fx := newGitFX(r.a, func(time.Time) {})
	delay := float32(0)
	for i, p := range r.cmp.Places {
		for _, k := range p.Slots {
			if k == key {
				delay = float32(placeDelay(i).Milliseconds())
			}
		}
	}
	wait := float32(r.since.Sub(fx.now()).Milliseconds())
	if wait+delay+ms <= 0 {
		return s.Of()
	}
	return fx.comes(max(0, wait+delay), ms, y, 0)
}

// foldRow stands for paragraphs without changes; a click shows them.
func (r *docReview) foldRow(c editor.ComparedSlot) {
	text := gitPlural("%d 段没有改动", c.Hidden)
	if c.Lines {
		text = gitPlural("%d 行没有改动", c.Hidden)
	}
	ui.Row().Children(func() {
		b := ui.ButtonBase().Key(c.Key).Label(text).Tooltip(i18n.T("展开")).Style(
			s.Margin(14, 0, 16, 1), s.Padding(2, 8, 2, 0), s.Gap(9), s.Align(s.Center), s.Radius(6), s.Cursor(s.CursorPointer),
			s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.Hover(s.TextColor(s.Palette.Text)), fades(120))
		b.Children(func() {
			ui.Icon(iconChevronsUpDown).Style(s.FontSize(14))
			ui.Text(text).Style(s.NoWrap(true))
		})
		b.OnClick(func() { r.unfold(c.Key) })
	})
}

// noteRow says what changed about a block that has no text to say it after.
func (r *docReview) noteRow(note string) {
	accent := s.Palette.Accent
	ui.Row().Children(func() {
		ui.Text(note).Style(s.Margin(4, 0, 8, 0), s.Padding(0, 7), s.Radius(6), s.FontSize(11.5), s.FixedLineHeight(20),
			s.TextColor(accent), s.Background(accent.Alpha(.11)), s.NoWrap(true))
	})
}

// pageRows lists what changed about the page itself, over its title.
func (r *docReview) pageRows(rows []editor.PageChange) {
	look := r.look()
	box := ui.Column().Style(s.Gap(2), s.PaddingBottom(12), s.FontSize(13.5), s.FixedLineHeight(22), r.marks("page", 300, 0))
	box.Children(func() {
		for _, row := range rows {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				ui.Text(r.a.propertyName(r.space, r.rel, row.Name)).Style(s.Width(78), s.NoShrink(true), s.TextColor(s.Palette.TextMuted), s.NoWrap(true))
				ui.RichText(func() {
					look.run(row.Old, editor.ChangeRemoved)
					ui.Text(" → ")
					look.run(row.New, editor.ChangeAdded)
				}).Style(s.TextColor(s.Palette.Text))
			})
		}
	})
}

// reviewLook draws marked words outside of the editor as it draws them.
type reviewLook struct{ page editor.Page }

func (r *docReview) look() reviewLook {
	return reviewLook{r.a.pageStyle(ui.Untrack(func() bool { return ui.Current().Theme().Dark }))}
}

func (l reviewLook) run(text string, kind editor.ChangeKind) {
	run := ui.Text(text)
	hug := s.Of(s.Radius(4), s.Padding(.5, 0)) // no wider than its letters
	switch kind {
	case editor.ChangeAdded:
		run.Style(hug, s.Background(l.page.Changes.AddedSpan))
	case editor.ChangeRemoved:
		run.Style(hug, s.Background(l.page.Changes.RemovedSpan), s.Strikethrough(true), s.TextColor(l.page.Changes.RemovedText))
	}
}

// pair shows a picture, a formula or a diagram as it was beside what it is.
func (r *docReview) pair(c editor.ComparedSlot) {
	box := ui.Column().Style(s.Padding(8, 0, 12, 0), r.marks(c.Key, 300, 0))
	size := box.Size()
	box.Children(func() {
		type state struct {
			width   int
			options uint64
			loading [2]bool
		}
		picture := c.New.Kind == "image"
		ui.DynamicOn(func() state {
			r.a.watchModel()
			st := state{width: int(size.Get().Width), options: r.a.optionsRevision}
			if picture {
				st.loading = [2]bool{r.versionPicture(c.Old.URL, true).Loading, r.versionPicture(c.New.URL, false).Loading}
			}
			return st
		}, func(st state) {
			width := float32(st.width)
			if width == 0 {
				width = r.ed.BodyWidth()
			}
			half := (width - pairGap) / 2
			if picture {
				r.sideBySide(func() { r.pictureCell(r.versionPicture(c.Old.URL, true), half, false) },
					func() { r.pictureCell(r.versionPicture(c.New.URL, false), half, true) })
				return
			}
			before, after := r.drawing(c.Old, half), r.drawing(c.New, half)
			high := max(70, before.block.H+20, after.block.H+20)
			r.sideBySide(func() { r.drawingCell(before, high, false) }, func() { r.drawingCell(after, high, true) })
		})
		if c.Caption != nil {
			r.caption(c)
		}
	})
}

const pairGap = float32(14)

// sideBySide has the old one at the left, named, and the new one at the right.
func (r *docReview) sideBySide(before, after func()) {
	was, now := i18n.T([...]string{sinceCommit: "上次提交时", sinceSync: "上次同步时", sinceVersion: "旧版本"}[r.base]), i18n.T("现在")
	if r.hash != "" {
		was, now = i18n.T("提交之前"), i18n.T("提交之后")
	}
	cell := func(label string, ink s.Color, show func()) {
		ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Align(s.Start)).Children(func() {
			ui.Text(label).Style(s.FontSize(12.5), s.FixedLineHeight(22), s.TextColor(ink), s.NoWrap(true))
			show()
		})
	}
	ui.Row().Style(s.Gap(pairGap), s.Align(s.Start)).Children(func() {
		if before != nil {
			cell(was, s.Palette.TextMuted, before)
		}
		if after != nil {
			cell(now, s.Palette.Text, after)
		}
	})
}

// versionPicture is the picture at url in the old or the new version.
func (r *docReview) versionPicture(url string, old bool) editor.ImageResource {
	if res, ok := r.pictures[versionPicture{url, old}]; ok {
		return res
	}
	return r.a.imageResourceFor(r.files, url)
}

// maxPairHeight keeps a tall screenshot from pushing the text away.
const maxPairHeight = float32(480)

func (r *docReview) pictureCell(res editor.ImageResource, room float32, now bool) {
	w, h := res.IntrinsicSize()
	if w <= 0 || h <= 0 {
		w, h = 16, 9
	}
	if res.HasVisual() {
		room = min(room, float32(w))
	}
	width := min(room, maxPairHeight*float32(w)/float32(h))
	height := width * float32(h) / float32(w)
	r.frame(now, width, height).Children(func() {
		dark := ui.Untrack(func() bool { return ui.Current().Theme().Dark })
		if svg := res.SVGFor(dark); svg != nil {
			ui.Image(svg).Style(s.Width(width), s.Height(height))
		} else if bmp := res.BitmapFor(dark); bmp != nil {
			ui.Image(bmp).Style(s.Width(width), s.Height(height))
		} else if !res.Loading {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(6), s.TextColor(s.Palette.TextMuted), s.FontSize(12.5)).Children(func() {
				ui.Icon(iconImage).Style(s.FontSize(22))
				ui.Text(i18n.T("图片无法显示"))
			})
		}
	})
}

// frame holds one of two versions: the old one faded, the new one ringed.
func (r *docReview) frame(now bool, width, height float32) ui.Element {
	box := ui.Column().Style(s.Width(width), s.Height(height), s.Radius(8), s.Overflow(s.Clip), s.NoShrink(true), s.Background(s.Palette.Surface))
	if !now {
		return box.Style(s.Opacity(.55))
	}
	return box.Style(s.Shadow(s.BoxShadow{Spread: 2, Color: stripTones.ok}))
}

// drawing is a formula or a diagram in an editor of its own. block is where
// it stands on the page, which is height high.
type drawing struct {
	ed      *editor.Editor
	options editor.Options
	height  float32
	block   ui.Rect
}

func (r *docReview) drawing(b *model.Block, width float32) drawing {
	doc := model.New()
	doc.Blocks = []*model.Block{b.Clone()}
	d := drawing{ed: editor.FromOwnedDocument(doc)}
	d.ed.SetReadOnly(true)
	dark := ui.Untrack(func() bool { return ui.Current().Theme().Dark })
	o := r.a.readingOptions(dark)
	o.Width, o.Zoom = width, prefs.DefaultPageZoom
	o.FullWidth, o.CompactMargins, o.HideHeader, o.HideReadOnlyNotice, o.DisableFind = true, true, true, true, true
	r.loads(&o)
	d.options = o
	d.height = d.ed.ContentHeight(o, width)
	d.block, _ = d.ed.BlockRect(b.ID)
	return d
}

func (r *docReview) drawingCell(d drawing, height float32, now bool) {
	r.frame(now, d.options.Width, height).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Left(0), s.Top(height/2-d.block.Y-d.block.H/2), s.Width(d.options.Width), s.Height(d.height)).Children(func() {
			editor.View(d.ed, d.options)
		})
	})
}

// caption is a picture's caption with both versions in it.
func (r *docReview) caption(c editor.ComparedSlot) {
	look := r.look()
	text := utf16.Encode([]rune(c.Caption.Text()))
	ui.RichText(func() {
		at := 0
		for _, sp := range c.CaptionSpans {
			if sp.Start > at {
				ui.Text(string(utf16.Decode(text[at:sp.Start])))
			}
			look.run(string(utf16.Decode(text[sp.Start:sp.End])), sp.Kind)
			at = sp.End
		}
		if at < len(text) {
			ui.Text(string(utf16.Decode(text[at:])))
		}
	}).Style(s.MarginTop(6), s.FontSize(13), s.FixedLineHeight(20), s.TextColor(s.Palette.TextMuted), s.TextAlign(s.Center))
}

// reviewFiles shows a file that is no text as it was beside what it is.
func (a *App) reviewFiles(r *docReview) {
	uiscroll.Wrap("review-files", uiscroll.Options{NoGutter: true}, []s.Attr{s.Grow(1), s.MinHeight(0)}, nil, func() {
		ui.Row().Style(s.Justify(s.Center), s.Padding(28, 40, 40)).Children(func() {
			column := ui.Column().Style(s.Grow(1), s.MaxWidth(820), s.MinWidth(0))
			size := column.Size()
			column.Children(func() {
				ui.DynamicOn(func() int { return int(size.Get().Width) }, func(w int) {
					if w == 0 {
						return
					}
					half := (float32(w) - pairGap) / 2
					var before, after func()
					if r.existed {
						before = func() { r.fileCell(r.size, true, half) }
					}
					if r.exists {
						after = func() { r.fileCell(int64(len(r.after)), false, half) }
					}
					r.sideBySide(before, after)
				})
			})
		})
	})
}

func (r *docReview) fileCell(size int64, old bool, room float32) {
	res := r.pictures[versionPicture{old: old}]
	note := byteSize(size)
	if res.HasVisual() {
		if w, h := res.IntrinsicSize(); w > 0 {
			note = fmt.Sprintf("%.0f × %.0f · %s", w, h, note)
		}
		r.pictureCell(res, room, !old)
	} else {
		r.frame(!old, room, 120).Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			fileIcon(r.rel, path.Base(r.rel), 28)
			ui.Text(path.Base(r.rel)).Style(s.FontSize(13), s.SingleLine(true), s.MaxWidth(room-32))
		})
	}
	ui.Text(note).Style(s.MarginTop(8), s.FontSize(12.5), s.FixedLineHeight(18), s.TextColor(s.Palette.TextMuted), s.NoWrap(true))
}
