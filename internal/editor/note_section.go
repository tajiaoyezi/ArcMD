package editor

import (
	"fmt"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/textlayout"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// CardEmbedMeta describes a knowledge card rendered inline inside a document.
type CardEmbedMeta struct {
	ID          string
	Title       string
	Kind        string
	Tags        []string
	SourceLabel string
	SourceKind  string
	HasSource   bool
	ParseError  string
	CoverImage  string
	CoverFit    string
	CoverX      float64
	CoverY      float64
}

// RelatedCardItem is a lightweight card entry shown in a document's or
// reader's related-cards sidebar section.
type RelatedCardItem struct {
	SpaceID string
	RelPath string
	ID      string
	Title   string
	Kind    string
	Excerpt string
	Locator string
	Tags    []string
}

func (item RelatedCardItem) key() string { return item.SpaceID + ":" + item.RelPath }

type NoteSection struct {
	Document *document.Document
	Revision uint64
	Key      string
	Options  Options
	Card     *CardEmbedMeta
}

type noteSectionCache struct {
	ref                   string
	layout                string
	revision              uint64
	key                   string
	err                   string
	card                  *CardEmbedMeta
	cardSize              string
	titleLine, sourceLine cardLine
	coverRes              ImageResource
	coverH                float32
	coverShown            bool
	extraImages           int
	bodyH                 float32
	truncated             bool
	lastLine              ui.Rect
	lastLineBaseline      float32
	lastLineCJKPunct      bool
	lastLineClipped       bool
	hasBody               bool
	editor                *Editor
	options               Options
}

const (
	sectionInsetX = 16
	sectionInsetY = 8
)

func newReadOnlySection(doc *document.Document) *Editor {
	ed := FromOwnedDocument(doc)
	ed.SetReadOnly(true)
	ed.printing = true
	ed.noteSectionChild = true
	ed.hideFrontmatter = true
	return ed
}

func isNoteSectionEmbed(block *document.Block) bool {
	if block == nil || block.Kind != "image" {
		return false
	}
	_, _, ok := wiki.ParseSectionRef(block.URL)
	return ok
}

func (e *Editor) noteSectionsStale() bool {
	if e.loadNoteSection == nil {
		return len(e.noteSections) > 0
	}
	for _, cached := range e.noteSections {
		section, err := e.loadNoteSection(cached.ref)
		message := e.noteSectionState(cached.ref, &section, err)
		if cached.revision != section.Revision || cached.key != section.Key || cached.err != message {
			return true
		}
		if cached.coverRes.Loading {
			return true
		}
		if cached.card != nil && section.Card != nil &&
			(cached.card.CoverImage != section.Card.CoverImage || cached.card.CoverFit != section.Card.CoverFit || cached.card.CoverX != section.Card.CoverX || cached.card.CoverY != section.Card.CoverY ||
				cached.card.Title != section.Card.Title || cached.card.Kind != section.Card.Kind || cached.card.SourceLabel != section.Card.SourceLabel) {
			return true
		}
		if child := cached.editor; child != nil {
			for _, resource := range child.images {
				if resource.Loading {
					child.ready = false
					return true
				}
			}
			if !child.ready || child.noteSectionsStale() || child.embeddedResourcesStale() {
				return true
			}
		}
	}
	return false
}

func (e *Editor) noteSectionState(ref string, section *NoteSection, err error) string {
	if section.Key == "" {
		section.Key = ref
	}
	if len(e.noteAncestors) >= 8 || e.noteAncestors[section.Key] {
		return i18n.T("章节引用循环或层数过深")
	}
	if err != nil {
		return err.Error()
	}
	if section.Document == nil {
		return i18n.T("无法读取引用章节")
	}
	return ""
}

func cardPreviewBodyLimit(childOptions Options, maxLines int) float32 {
	fontSz := childOptions.FontSize
	if fontSz <= 0 {
		fontSz = 16
	}
	lineH := childOptions.LineHeight
	if lineH <= 0 {
		lineH = 26.0 / 16
	}
	slack := min(float32(max(0, maxLines-1))*4, fontSz*lineH*0.65)
	return float32(maxLines)*fontSz*lineH + slack
}

func (e *Editor) layoutNoteSection(r *row, options Options, gap float32) float32 {
	ref := r.leaf.Block.URL
	if e.noteSections == nil {
		e.noteSections = map[string]*noteSectionCache{}
	}
	var section NoteSection
	var loadErr error
	if e.loadNoteSection != nil {
		section, loadErr = e.loadNoteSection(ref)
	}
	message := e.noteSectionState(ref, &section, loadErr)
	cardSize := ""
	coverKey := ""
	if section.Card != nil {
		_, cardSize = cardEmbedSizeFromBlock(r.leaf.Block, section.Card)
		coverKey = fmt.Sprintf("|%s|%s|%.3f|%.3f|%s", cardSize, section.Card.CoverFit, section.Card.CoverX, section.Card.CoverY, section.Card.CoverImage)
	}
	layout := fmt.Sprintf("%.3f/%.3f/%.3f/%.3f/%s/%s/%s/%d/%t/%t/%t%s", r.rect.W, options.FontSize, options.LineHeight, options.Zoom, options.FontFamily, options.LatinFontFamily, options.CodeFontFamily, options.FontRevision, options.PDFBodyFont, options.PDFBodyLatinFont, options.PDFCodeFont, coverKey)
	cacheKey := ref + "\x00" + layout
	cached := e.noteSections[cacheKey]
	if cached == nil || cached.revision != section.Revision || cached.key != section.Key || cached.err != message {
		if cached != nil && cached.editor != nil {
			cached.editor.ClearImages()
		}
		cached = &noteSectionCache{ref: ref, layout: layout, revision: section.Revision, key: section.Key, err: message, card: section.Card, cardSize: cardSize}
		if message == "" {
			var cloned *document.Document
			expandCard := section.Card != nil && cardSize == CardSizeLarge
			digestCard := section.Card != nil && !expandCard
			if expandCard {
				// Large card embeds expand the entire card content in full
				// Markdown, only stripping the cover image shown above so it
				// does not duplicate.
				cloned = section.Document.Clone()
				if section.Card.CoverImage != "" {
					for i, blk := range cloned.Blocks {
						if blk != nil && blk.Kind == "image" && blk.URL == section.Card.CoverImage {
							cloned.Blocks = append(cloned.Blocks[:i], cloned.Blocks[i+1:]...)
							break
						}
					}
				}
			} else if digestCard {
				// Compact and medium card embeds share the same lightweight
				// digest rules as the Library waterfall grid.
				cached.extraImages = countDistinctDocImages(section.Document.Blocks, section.Card.CoverImage)
				cloned = DigestCardDocument(section.Document)
			} else {
				cloned = section.Document.Clone()
			}
			cached.hasBody = !cardDocIsEmpty(cloned)
			cached.editor = newReadOnlySection(cloned)
			if digestCard {
				cached.editor.cardDigest = true
			} else if expandCard {
				cached.editor.cardExpanded = true
			}
			cached.editor.noteAncestors = map[string]bool{section.Key: true}
			for key := range e.noteAncestors {
				cached.editor.noteAncestors[key] = true
			}
		}
		e.noteSections[cacheKey] = cached
	}
	r.noteSection = cached
	r.noteSectionKey = cacheKey
	height := float32(88)
	if cached.card != nil {
		cached.card = section.Card
		cached.cardSize = cardSize
		cached.coverRes = ImageResource{}
		cached.coverH = 0
		cached.coverShown = false
		if cached.card.CoverImage != "" && section.Options.LoadImage != nil {
			res := section.Options.LoadImage(cached.card.CoverImage)
			cached.coverRes = res
			if res.Bitmap != nil || res.Loading {
				cached.coverShown = true
				cached.coverH = cardEmbedCoverHeight(cardSize, r.rect.W, res, cached.card.CoverFit == "contain")
			}
		}
	}
	if child := cached.editor; child != nil {
		childOptions := section.Options
		childOptions.Width = max(80, r.rect.W)
		childOptions.Theme, childOptions.Page = options.Theme, options.Page
		childOptions.FontSize, childOptions.LineHeight, childOptions.FontFamily, childOptions.LatinFontFamily, childOptions.Zoom = options.FontSize, options.LineHeight, options.FontFamily, options.LatinFontFamily, options.Zoom
		childOptions.CodeFontFamily = options.CodeFontFamily
		childOptions.FontRevision = options.FontRevision
		childOptions.PDFBodyFont = options.PDFBodyFont
		childOptions.PDFBodyLatinFont = options.PDFBodyLatinFont
		childOptions.PDFCodeFont = options.PDFCodeFont
		childOptions.FullWidth, childOptions.HideFrontmatter = true, true
		child.loadNoteSection = childOptions.LoadNoteSection
		child.loadWhiteboard, child.loadPDF, child.loadBook = childOptions.LoadWhiteboard, childOptions.LoadPDF, childOptions.LoadBook
		child.loadDatabase, child.databaseSnapshot = childOptions.LoadDatabase, childOptions.DatabaseSnapshot
		child.loadBookExternalImg = childOptions.LoadBookExternalImg
		child.layout(childOptions)
		child.viewport = child.contentEnd
		cached.options = childOptions
		height = 36 + child.contentEnd + 12
		if cached.card != nil {
			spec := cardEmbedLayoutOf(cardSize)
			bodyH := float32(0)
			cached.bodyH = 0
			cached.truncated = false
			cached.lastLine = ui.Rect{}
			cached.lastLineBaseline = 0
			cached.lastLineCJKPunct = false
			cached.lastLineClipped = false
			if cached.hasBody {
				maxLines := cardEmbedMaxLines(cardSize, cached.coverShown)
				if maxLines <= 0 {
					cached.bodyH = child.contentEnd
					bodyH = child.contentEnd + spec.bodyPadBottom
				} else {
					maxBodyH := cardPreviewBodyLimit(childOptions, maxLines)
					ellSize := childOptions.FontSize
					if ellSize <= 0 {
						ellSize = 14
					}
					ellW := digestEllipsisWidth(bodyFamily(childOptions.FontFamily), ellSize)
					cut := child.previewBottomInfoForEllipsis(maxBodyH, childOptions.Width-sectionInsetX, ellW)
					cached.bodyH = cut.end
					cached.truncated = cut.truncated
					cached.lastLine = cut.lastLine
					cached.lastLineBaseline = cut.lastLineBaseline
					cached.lastLineCJKPunct = cut.lastLineCJKPunct
					cached.lastLineClipped = cut.lastLineClipped
					bodyH = cut.end + spec.bodyPadBottom
				}
			}
			height = spec.headerH + cached.coverH + bodyH
			if !cached.coverShown && !cached.hasBody {
				height += 16
			}
			if cached.card.HasSource {
				height += spec.footerH
			}
		}
	}
	r.rect.H = height + gap
	return r.rect.H
}

func (e *Editor) embeddedResourcesStale() bool {
	if e.databaseSnapshot != nil || e.loadDatabase != nil {
		for _, cached := range e.databaseSnapshots {
			if e.databaseSnapshot != nil && e.databaseSnapshot(cached.target, cached.viewID) != cached.snapshot {
				return true
			}
			if e.loadDatabase != nil {
				_, _, revision, _ := e.loadDatabase(cached.target)
				if revision != cached.revision {
					return true
				}
			}
		}
	}
	if e.loadWhiteboard != nil {
		for url, cached := range e.embedBoards {
			if _, revision, err := e.loadWhiteboard(url); err == nil && revision != cached.rev {
				return true
			}
		}
	}
	if e.loadPDF != nil {
		for url, cached := range e.embedPDFs {
			if _, revision, err := e.loadPDF(url); err == nil && revision != cached.rev {
				return true
			}
		}
	}
	if e.loadBook != nil {
		for url, cached := range e.embedBooks {
			if _, revision, err := e.loadBook(url); err == nil && revision != cached.rev {
				return true
			}
		}
	}
	return false
}

func (e *Editor) paintNoteSection(painter *ui.Painter, bounds ui.Rect, r row, theme *ui.Theme) bool {
	if r.noteSection == nil {
		return false
	}
	box := r.rect
	deltaX, deltaY := e.visualOffset(r)
	box.X += bounds.X + deltaX
	box.Y += bounds.Y + deltaY
	box.H -= 8
	if card := r.noteSection.card; card != nil {
		return e.paintCardEmbed(painter, box, r, card, deltaY, theme)
	}
	painter.Fill(box, theme.Background, 10)
	painter.Clip(box, 10, func() {
		if e.page.CodeCard.HeaderFill.A > 0 {
			painter.Fill(ui.Rect{X: box.X, Y: box.Y, W: box.W, H: 36}, e.page.CodeCard.HeaderFill, 0)
		}
		painter.Line(box.X, box.Y+35.5, box.X+box.W, box.Y+35.5, 1, e.page.CodeBorder)
		label := textlayout.ShapeText(r.leaf.Block.URL, s.Of(s.Font("system-ui"), s.FontSize(12)), max(20, box.W-140))
		_, lh := label.Size()
		label.Draw(painter, box.X+14, box.Y+(36-lh)/2, theme.TextMuted)
		if r.noteSection.err != "" {
			message := textlayout.ShapeText(r.noteSection.err, s.Of(s.Font("system-ui"), s.FontSize(13)), max(20, box.W-28))
			message.Draw(painter, box.X+14, box.Y+46, theme.TextMuted)
		} else if child := r.noteSection.editor; child != nil {
			contentTop := r.rect.Y + deltaY + 36
			child.Scroll.SetY(min(child.contentEnd, max(0, e.Scroll.Y()-contentTop)))
			child.viewport = max(0, min(child.contentEnd, e.Scroll.Y()+e.viewport-contentTop)-child.Scroll.Y())
			child.paint(painter, ui.Rect{X: box.X, Y: box.Y + 36, W: box.W, H: child.contentEnd}, theme, false)
		}
	})
	painter.Border(box, e.page.CodeBorder, 1, 10)
	return true
}

func (e *Editor) pruneNoteSections() {
	if len(e.noteSections) == 0 {
		return
	}
	used := make(map[string]bool, len(e.noteSectionRows))
	for _, index := range e.noteSectionRows {
		used[e.rows[index].noteSectionKey] = true
	}
	for key, cached := range e.noteSections {
		if !used[key] {
			if cached.editor != nil {
				cached.editor.ClearImages()
			}
			delete(e.noteSections, key)
		}
	}
}

func (e *Editor) noteSectionControls(options *Options, layout, frame *ui.Signal[uint64]) {
	type section struct {
		id, ref  string
		box      ui.Rect
		reveal   bool
		cache    *noteSectionCache
		bitmap   *ui.Bitmap
		coverH   float32
		editable bool
	}
	ui.For(func() []section {
		layout.Get()
		var items []section
		if e.openNoteSection != nil || e.editCardEmbed != nil || e.convertCardEmbed != nil || e.openCardSource != nil || options.CardCoverControls != nil || e.revealCardEmbed != nil {
			for _, index := range e.noteSectionRows {
				r := e.indexedRow(index)
				cache := r.noteSection
				items = append(items, section{id: r.leaf.Block.ID, ref: r.leaf.Block.URL, box: r.rect,
					reveal: options.RevealNoteSection != nil, cache: cache, bitmap: cache.coverRes.Bitmap, coverH: cache.coverH, editable: !e.ReadOnly})
			}
		}
		return items
	}, func(item section) string { return item.id }, func(item section) {
		box, ref := item.box, item.ref
		if card := item.cache.card; card != nil {
			// LivePose moves the hit targets with the painted card without
			// rebuilding any of the buttons or laying out text on each frame.
			pose := func() s.Transform {
				layout.Get()
				frame.Get()
				if i, ok := e.rowIDs[item.id]; ok {
					dx, dy := e.visualOffset(*e.indexedRow(i))
					return s.Transform{X: dx, Y: dy}
				}
				return s.Transform{}
			}
			opacity := func() float32 {
				layout.Get()
				frame.Get()
				plan := e.currentDragPlan()
				if e.dragCard != nil && (plan.active && plan.first == plan.last && item.id == e.dragID || e.handleCardDrop.active && !intersectRect(box, e.handleCardDrop.slot).Empty()) {
					return 0
				}
				if plan.active && !e.isDraggedOwner(item.id, plan) {
					// Only occlude actions behind the lifted card. A compact
					// card on the left leaves the right-hand controls exposed.
					width := e.planCardEmbedActions(box.W).reservedWidth
					shift := pose()
					actions := ui.Rect{X: box.X + box.W - width + shift.X, Y: box.Y + shift.Y,
						W: width, H: cardEmbedLayoutOf(item.cache.cardSize).headerH}
					if !intersectRect(actions, e.dragFloatRect(ui.Rect{}, plan)).Empty() {
						return 0
					}
				}
				return 1
			}
			ui.Box().Key("card-controls:"+item.id).PassThrough(true).
				Style(s.Position(s.Absolute), s.Left(box.X), s.Top(box.Y), s.Width(box.W), s.Height(box.H-8), ui.LivePose(pose), ui.LiveOpacity(opacity)).
				Children(func() {
					e.cardEmbedControls(item.id, ref, ui.Rect{W: box.W, H: box.H}, card, item.cache.cardSize)
					if item.editable && options.CardCoverControls != nil && item.bitmap != nil && item.coverH > 0 {
						cover := ui.Box().Key("card-cover:"+item.id).Style(s.Position(s.Absolute), s.Left(0),
							s.Top(cardEmbedLayoutOf(item.cache.cardSize).headerH), s.Width(box.W), s.Height(item.coverH))
						options.CardCoverControls(ref, cover, item.bitmap)
					}
				})
			return
		}
		const revealW = float32(104)
		width := box.W
		if item.reveal {
			width = max(0, box.W-revealW-10)
		}
		button := ui.ButtonBase().Key("note-source:"+item.id).Style(s.Position(s.Absolute), s.Left(box.X), s.Top(box.Y), s.Cursor(s.CursorPointer)).Style(s.Width(width), s.Height(36)).
			Label(i18n.T("打开引用章节") + " " + ref).Tooltip(i18n.T("打开源文档并定位章节"))
		button.OnClick(func() {
			e.openNoteSection(ref)
		})
		if item.reveal && box.W >= revealW+20 {
			reveal := ui.ButtonBase().Key("note-reveal:"+item.id).Style(s.Position(s.Absolute), s.Left(box.X+box.W-revealW-6), s.Top(box.Y+5), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Style(s.Width(revealW), s.Height(26)).
				Label(i18n.T("在文件夹中显示"))
			reveal.Style(s.Hover(s.Background(e.page.Hover)))
			reveal.Children(func() {
				ui.Text(i18n.T("在文件夹中显示")).Style(s.FontSize(11), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			})
			reveal.OnClick(func() {
				options.RevealNoteSection(ref)
			})
		}
	})
}

// noteSectionIdle is how long typing must pause before a reference closed by
// auto-pairing becomes a card, so the heading can still grow character by
// character.
const noteSectionIdle = 450 * time.Millisecond

// noteSectionEmbedAtCaret reports the standalone section reference written in
// the paragraph at the caret. Inside is true when the caret sits just before
// auto-paired closing brackets rather than after them.
func (e *Editor) noteSectionEmbedAtCaret() (leaf document.Leaf, ref wiki.Embed, atEnd, ok bool) {
	if e.ReadOnly || e.Composing() || e.Anchor != e.Caret {
		return document.Leaf{}, wiki.Embed{}, false, false
	}
	leaf = e.Engine.LeafAt(e.Caret)
	if leaf.Block.Kind != "paragraph" {
		return document.Leaf{}, wiki.Embed{}, false, false
	}
	for _, run := range leaf.Block.Runs {
		if run.Text != "" && (run.Style.Code || run.Style.Kbd) {
			return document.Leaf{}, wiki.Embed{}, false, false
		}
	}
	text := leaf.Block.Text()
	raw := strings.TrimSpace(text)
	refs := wiki.Embeds(raw)
	if len(refs) != 1 || refs[0].Start != 0 || refs[0].End != len(raw) {
		return document.Leaf{}, wiki.Embed{}, false, false
	}
	leading := document.Len(text[:len(text)-len(strings.TrimLeft(text, " \t"))])
	inside := leaf.Start + leading + document.Len(raw) - len(`]]`)
	// Typing "!" in front of an existing [[link]] completes the embed at that
	// offset instead of the paragraph end.
	afterBang := leaf.Start + leading + 1
	if e.Caret == leaf.End || e.Caret == afterBang {
		return leaf, refs[0], true, true
	}
	if e.Caret == inside {
		return leaf, refs[0], false, true
	}
	return document.Leaf{}, wiki.Embed{}, false, false
}

func (e *Editor) convertNoteSection(leaf document.Leaf, ref wiki.Embed) {
	// Preserve filename escapes such as %23 when typed text becomes a block.
	url, _, _, _ := parseObsidianImageEmbed(leaf.Block.Text())
	e.Engine.Edit(func() {
		leaf.Block.Kind = "image"
		leaf.Block.URL = url
		leaf.Block.Runs = []document.Run{{Text: ref.Label}}
		e.SetSelection(leaf.Start, leaf.Start)
	})
	e.sync()
	e.ready = false
}

func (e *Editor) promoteNoteSection() {
	leaf, ref, atEnd, ok := e.noteSectionEmbedAtCaret()
	if !ok {
		e.notePendingID, e.notePendingWait = "", false
		return
	}
	if !atEnd {
		e.notePendingID, e.notePendingAt, e.notePendingWait = leaf.Block.ID, time.Time{}, false
		return
	}
	e.notePendingID, e.notePendingWait = "", false
	e.convertNoteSection(leaf, ref)
}

// FlushNoteSection turns a complete reference waiting on auto-paired closing
// brackets into a card now. Saving, mode switches, Enter and leaving the page
// call it so pending syntax is never exported as escaped text.
func (e *Editor) FlushNoteSection() {
	if e.notePendingID == "" {
		return
	}
	leaf, ref, _, ok := e.noteSectionEmbedAtCaret()
	if !ok || leaf.Block.ID != e.notePendingID {
		e.notePendingID, e.notePendingWait = "", false
		return
	}
	e.notePendingID, e.notePendingWait = "", false
	e.convertNoteSection(leaf, ref)
}

func (e *Editor) promoteIdleNoteSection() {
	c := ui.Current()
	if e.notePendingID == "" {
		return
	}
	leaf, ref, _, ok := e.noteSectionEmbedAtCaret()
	if !ok || leaf.Block.ID != e.notePendingID {
		e.notePendingID, e.notePendingWait = "", false
		return
	}
	now := c.Now()
	if !e.notePendingWait {
		e.notePendingAt, e.notePendingWait = now, true
		e.updateAfter(noteSectionIdle)
		return
	}
	if waited := now.Sub(e.notePendingAt); waited < noteSectionIdle {
		e.updateAfter(noteSectionIdle - waited)
		return
	}
	e.notePendingID, e.notePendingWait = "", false
	if e.loadNoteSection != nil {
		// A prefix of the heading can look complete while typing; convert at
		// idle only once the target really resolves. A missing target stays
		// literal until Enter, blur or save reports it as a card.
		if _, err := e.loadNoteSection(ref.Target + "#" + ref.Heading); err != nil {
			return
		}
	}
	e.convertNoteSection(leaf, ref)
}

func (e *Editor) UnmarkText() {
	if e.mark == nil {
		return
	}
	defer e.invalidate()
	trackPairs := e.pairRevision == e.Revision()
	if !e.ReadOnly && !e.noAutoPair && e.markAtCaret {
		m := *e.mark
		l := e.LeafAt(m.Start)
		if !literalBlock(l.Block.Kind) && !runDisallowsInlineToken(e.CurrentStyle()) && e.tryFillInline(l, m, e.slice(m.Start, m.End)) {
			return
		}
	}
	e.continueInlineFill(nil, false)
	e.Buffer.UnmarkText()
	e.advanceInlineFill()
	if trackPairs {
		e.pairRevision = e.Revision()
		if e.Caret > 0 && e.slice(e.Caret-1, e.Caret) == ")" {
			e.compileTypedImage(e.Caret)
		}
	}
	e.promoteNoteSection()
}

func (e *Editor) skipNoteSectionCloser(replacement *ui.TextInputRange, text string) bool {
	if e.noAutoPair || replacement != nil || text != "]" || e.Composing() || e.Anchor != e.Caret {
		return false
	}
	leaf := e.Engine.LeafAt(e.Caret)
	if leaf.Block.Kind != "paragraph" || e.Caret < leaf.End-2 || e.Caret >= leaf.End {
		return false
	}
	for _, run := range leaf.Block.Runs {
		if run.Style.Code || run.Style.Kbd {
			return false
		}
	}
	raw := leaf.Block.Text()
	refs := wiki.Embeds(raw)
	if len(refs) != 1 || refs[0].Start != 0 || refs[0].End != len(raw) || strings.Trim(e.slice(e.Caret, leaf.End), "]") != "" {
		return false
	}
	e.SetSelection(e.Caret+1, e.Caret+1)
	return true
}
