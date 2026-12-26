package editor

import (
	"fmt"
	"image"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/bookdoc"
	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/mermaid"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/Ciao1019/ArcMD/internal/tex"
	"github.com/Ciao1019/ArcMD/internal/textlayout"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type layoutPageKey struct {
	has                           bool
	page                          Page
	fontSize, lineHeight, column  float32
	zoom                          float32
	fullWidth                     bool
	fontFamily                    string
	latinFontFamily               string
	latinXHeightRatio             float32
	codeFontFamily                string
	fontRevision                  uint64
	noteKey                       string
	codeNoWrap                    bool
	noVisualAutoSpace             bool
	noSmartWrap                   bool
	paragraphIndent               bool
	codeMaxHeight, imageMaxHeight float32
	compactMargins                bool
	hideHeader                    bool
	cardDigest                    bool
	cardExpanded                  bool
}

func sameLayoutPageKey(a, b layoutPageKey) bool {
	return a.has == b.has &&
		a.fontSize == b.fontSize &&
		a.lineHeight == b.lineHeight &&
		a.fontFamily == b.fontFamily &&
		a.latinFontFamily == b.latinFontFamily &&
		a.latinXHeightRatio == b.latinXHeightRatio &&
		a.codeFontFamily == b.codeFontFamily &&
		a.fontRevision == b.fontRevision &&
		a.column == b.column &&
		a.zoom == b.zoom &&
		a.fullWidth == b.fullWidth &&
		a.noteKey == b.noteKey &&
		a.codeNoWrap == b.codeNoWrap &&
		a.noVisualAutoSpace == b.noVisualAutoSpace &&
		a.noSmartWrap == b.noSmartWrap &&
		a.paragraphIndent == b.paragraphIndent &&
		a.codeMaxHeight == b.codeMaxHeight &&
		a.imageMaxHeight == b.imageMaxHeight &&
		a.compactMargins == b.compactMargins &&
		a.hideHeader == b.hideHeader &&
		a.cardDigest == b.cardDigest &&
		a.cardExpanded == b.cardExpanded &&
		samePage(a.page, b.page)
}

const (
	blurIdle uint8 = iota
	blurClear
	blurHold
)

type markerLayoutKey struct {
	label string
	font  textlayout.Font
}

type databaseResourceState struct {
	target, viewID string
	revision       uint64
	snapshot       string
}

type Editor struct {
	web                         webLinks
	webPill                     glassMenuPillState
	loadLink                    LinkLoader
	markerLayouts               map[markerLayoutKey]*textlayout.TextLayout
	resourceGeneration          uint64
	mapUpdates                  map[*ui.FrameLoop]struct{}
	slashMainPill, slashSubPill glassMenuPillState
	contextOpen                 *ui.Signal[bool]
	mount                       *editorMount
	mounts                      map[*editorMount]bool
	pointerWindow               ui.Point
	noteSectionRows             []int
	noteSections                map[string]*noteSectionCache
	loadNoteSection             func(string) (NoteSection, error)
	openNoteSection             func(string)
	notePendingID               string
	notePendingAt               time.Time
	notePendingWait             bool
	noteAncestors               map[string]bool
	notesDoc                    *document.Document
	notesRevision               uint64
	notesKey                    string
	noteRefs                    []noteReferences
	noteOrder                   []string
	imageResize                 imageResize
	linkRevision                uint64
	wikiHover                   wikiHoverState
	services                    *ui.Context
	pairs                       []autoPair
	pairRevision                uint64
	noAutoPair                  bool
	hoverID                     string
	*Buffer
	Scroll documentScroll

	RequestFocus                                   bool
	blurStage                                      uint8
	handleIDs, decorationIDs                       map[string]int
	rowIDs                                         map[string]int
	rowSpace, decorationSpace                      spatialIndex
	rowYOff, decYOff                               fenwick64
	handleYOff, foldYOff                           fenwick64
	resizerYOff, outlineYOff                       fenwick64
	slotYOff                                       fenwick64
	handleEnds                                     []blockSliceEnd
	hasLazyY                                       bool
	rows                                           []row
	decorations                                    []decoration
	handles                                        []blockHandle
	resizers                                       []columnHandle
	hasColumnResizers                              bool
	hasLayoutImages                                bool
	hasDBEmbeds                                    bool
	hasMediaEmbeds                                 bool
	cache                                          map[string]cachedShape
	cacheClock                                     uint64
	heightHints                                    map[string]heightHint
	images                                         map[string]ImageResource
	imageKeep                                      map[string]bool // reusable scratch for TrimImages
	loadImage                                      func(string) ImageResource
	imageCaptionID                                 string
	imageViewer                                    ImageViewer
	width, height, viewport, padding, rightPadding float32
	cacheRevision                                  uint64
	resizePending                                  bool
	resizeScroll                                   float32
	windowResize                                   windowResize
	resizeBatch                                    bool
	resizeRemaining                                int
	layoutInputs                                   layoutInputs
	cacheTheme                                     ui.Theme
	ready, focused, dragging, reveal               bool
	suspended                                      bool
	onUnmount                                      func()
	selectionDrag                                  selectionDrag
	pressedCodeID, contextCodeID                   string
	preferredX                                     float32
	vertical                                       bool
	lastInput                                      time.Time
	dragID, dropID                                 string
	resizing                                       *columnHandle
	resizeX                                        float32
	resizeY                                        float32
	menuOpen                                       bool
	ctxMenuOpen                                    bool
	selTurnOpen, selAlignOpen                      bool
	cellTabSelection                               ui.TextInputRange // Keep the format bar out of the way during table navigation.
	menuID                                         string
	menuSub                                        string
	menuScroll                                     scrollPosition

	tableSel                      tableSelection
	tableHint                     tableSelection // Passive line marker, never an edit selection.
	tableCellSel                  tableCellSelection
	cellFillOpen, cellFillOpened  bool
	cellAlignOpen, cellVAlignOpen bool
	tableStyleOpen                bool
	foldButtons                   []foldButton
	revealKey                     [2]uint64
	find                          finder
	revealAt                      *ui.TextInputRange
	// lastAnnotation is the hand-drawn mark the bar's pen applies;
	// drawIn the new mark drawing itself; annotatePanel the mark picker.
	lastAnnotation, lastAnnotationColor string
	drawIn                              annotationReveal
	annotatePanel, annotatePanelOpened  bool
	colors                              *inlineColorPanel // Active color panel.
	reduceMotion                        bool
	markPop                             markPopover
	openReveal                          openReveal
	// refusedAt is when typing last reached the locked page.
	refusedAt   time.Time
	tableDanger bool
	attach      func()
	// pasteImage takes a picture pasted from the clipboard; dropFiles takes
	// files dragged in from another app or pasted, to go before the top-level
	// block at the index (-1: at the caret). fileOver is where files dragged
	// over the page would go, the y of the line showing it, or -1.
	pasteImage func([]byte)
	// contentEnd is the bottom of the last block; laidBlank whether the
	// layout left room for the starter.
	contentEnd     float32
	laidBlank      bool
	dropFiles      func([]string, int)
	fileOver       float32
	fileDragInside bool
	slashOpen      bool
	slashQuery     string
	slashIndex     int
	slashSub       string
	slashSubIndex  int
	slashSubKey    bool
	slashDismissed [2]string
	slashReveal    bool
	slashScroll    scrollPosition

	linkOpen                      bool
	linkURL                       string
	linkText                      string
	linkImage                     bool
	linkImageAt                   int
	linkHasInlineImage            bool
	linkRange                     ui.TextInputRange
	linkOpened                    bool
	pendingLink                   linkSpan
	pendingLinkDown               ui.Point
	pendingToggleID               string
	pendingToggleDown             ui.Point
	inlineEditing, laidInline     string
	laidEscape                    bool
	laidEscapeLine                escapeLine
	notes                         map[string]noteTarget
	noteReturn                    int
	noteHasReturn                 bool
	noteOriginID                  string
	noteOriginOffset              int
	readingSize, readingLine      float32
	pageZoom                      float32
	onZoom                        func(float32)
	onActivity                    func(InputActivity)
	zoomWheelAccum                float32
	fontFamily                    string
	latinFontFamily               string
	codeFontFamily                string
	fontRevision                  uint64
	pdfBodyFont, pdfBodyLatinFont bool
	pdfCodeFont                   bool
	openLink                      func(string)
	canRevealLink                 func(string) bool
	revealLink                    func(string)
	directLinks                   bool
	disableFind                   bool
	placeholder                   string
	hideReadOnlyNotice            bool
	readOnlyNotice                string
	hideFrontmatter               bool
	hideHeader                    bool
	compactMargins                bool
	cardDigest                    bool
	cardExpanded                  bool
	laidFM                        frontmatterLayoutKey
	laidHeaderSlotH               float32
	outline                       []outlineItem
	outlineState                  outlineState
	minimap                       minimapState
	pointer                       ui.Point
	flowHover                     flowHover
	pointerInside                 bool
	clickSeq                      uint64
	clickPoint                    ui.Point
	copiedID                      string
	copiedAt                      time.Time
	page                          Page
	laidPage                      layoutPageKey
	colorOpen                     bool
	colorID                       string
	langOpen                      bool
	langID                        string
	langClosedByOutside           string
	langAt                        ui.Rect
	colorAt                       ui.Rect
	listNumOpen                   bool
	listNumOpened                 bool
	listNumID                     string
	listNumAt                     ui.Rect
	listNumText                   string
	listNumFocusInput             bool
	listNumRevision               uint64
	words                         int
	wordsRevision                 uint64
	wordsReady                    bool
	wordCache                     map[string]cachedWordCount
	accessDoc                     *document.Document
	accessRev                     uint64
	accessStart                   int
	accessEnd                     int
	accessVal                     string
	// wiki completes the [[link]] being typed (wikilinks.go).
	wiki wikiState
	// headerSlotH and footerH are the heights the host's Header and Footer
	// slots took on the last layout frame.
	headerSlotH float32
	footerH     float32
	// printing paints for paper: no caret, hints, controls or hover
	// (print.go).
	printing         bool
	windowInactive   bool
	noteSectionChild bool
	printPageH       float32
	mapTablePreview  bool // compact cell metrics for read-only document map previews
	mapMathPreview   bool // compact formula width (no full-column \tag stretch) in document map
	mapListNumber    int  // explicit numbered-list ordinal for single-block document map previews
	mapListIndent    int  // original list indent level for numbered-list marker style (1., a., i.)
	// typewriter keeps the caret's line at the middle of the page; dim
	// fades the blocks but the caret's, as focus mode does.
	typewriter, dim bool
	// header is the page's icon and cover (header.go).
	header                      headerState
	sourcePreview               sourcePreview
	mathEditing, laidMath       string
	mermaidEditing, laidMermaid string
	mermaidSource               mermaidSource
	boardEditing, laidBoard     string
	boardHoverID                string
	boardFocusPending           bool
	boardModalID                string
	laidModalBoard              string
	boardModalFocusPending      bool
	boardHeights                map[string]float32

	boards                   map[string]*Board
	boardSynced              map[string]string
	boardSyncs               map[string]boardSync
	boardScenes              map[string]boardSceneCache
	embedBoards              map[string]embedBoardCache
	loadWhiteboard           func(string) (*whiteboard.Scene, uint64, error)
	createWhiteboard         func(*whiteboard.Scene) (string, error)
	saveWhiteboard           func(string, *whiteboard.Scene, uint64) uint64
	whiteboardLocked         func(string) bool
	openWhiteboard           func(string, bool)
	saveBlockAsWhiteboard    func(string, *whiteboard.Scene)
	boardWikiSuggest         func(string) []string
	openWikiSplit            func(string, bool)
	pdfBrowsing, laidPDF     string
	pdfFocusPending          bool
	asyncPDF                 bool
	pdfModalID, laidModalPDF string
	pdfModalFocusPending     bool
	pdfHeights               map[string]float32
	pdfRestPages             map[string]int

	pdfs                       map[string]*PDFViewer
	pdfEmbedRev                map[string]uint64
	embedPDFs                  map[string]embedPDFCache
	loadPDF                    func(string) (*pdfdoc.Document, uint64, error)
	openPDF                    func(string, bool)
	attachPDF                  func()
	bookBrowsing, laidBook     string
	bookFocusPending           bool
	bookModalID, laidModalBook string
	bookModalFocusPending      bool
	bookHeights                map[string]float32
	bookRestChapters           map[string]int

	books               map[string]*BookViewer
	bookEmbedRev        map[string]uint64
	embedBooks          map[string]embedBookCache
	databaseSnapshots   map[string]databaseResourceState
	loadBook            func(string) (*bookdoc.Document, uint64, error)
	openBook            func(string, bool)
	openBookInBrowser   func(string)
	loadBookExternalImg func(string, string) ImageResource
	htmlWebView         func(bookURL, slot string, scrollToContainer bool) HTMLWebView
	attachHTML          func()
	attachEPUB          func()
	dbHeights           map[string]float32

	dbStates                    map[string]*dbview.State
	dbSyncedView                map[string]string
	dbPickerOpen                bool
	dbPickerQuery               string
	loadDatabase                func(string) (*database.Store, dbview.Options, uint64, error)
	openDatabase                func(string, string, bool)
	listDatabases               func() []database.SpaceDBInfo
	createDatabase              func(string) (string, string, string, error)
	databaseSnapshot            func(string, string) string
	createCard                  func(text, imageURL, blockID string)
	pickCard                    func()
	editCardEmbed               func(ref string)
	convertCardEmbed            func(blockID, ref string)
	openCardSource              func(ref string)
	revealCardEmbed             func(ref string)
	relatedCards                func() []RelatedCardItem
	openRelatedCard             func(item RelatedCardItem)
	cardGen                     uint64
	laidFindKey                 string
	bindings                    map[string]Combo
	onCustomizeToolbar          func()
	openWiki, openTag           func(string)
	maths                       map[string]mathShape
	mathGlyphs                  map[mathGlyphKey]mathGlyph
	tableWidths                 map[string]cachedTableWidths
	mermaids                    map[string]mermaidShape
	mermaidLayouts              map[string]*mermaidLabel
	mermaidViewer               mermaidViewer
	codeLex                     map[string]*codeLexCache
	spaceWidths                 map[textlayout.Font]float32
	codeNoWrap                  bool
	noCodeAutoFormat            bool
	codeWrapOverride            map[string]bool
	codeScrollX                 map[string]float32
	codeBarDrag                 string
	codeBarGrab                 float32
	comments                    []CommentSpan
	commentHoverID              string
	commentHoverBadge           string
	commentBadges               []commentBadgeHit
	onCommentSelection          func(CommentSelection)
	onCommentClick              func(string, ui.Rect)
	onCommentBlockClick         func(string, ui.Rect)
	onCommentHover              func(string)
	changes                     Changes
	hasChanges                  bool
	changeIdx                   changeIndex
	slots                       []Slot
	slotBuilds                  map[string]func()
	slotFit                     map[string]float32
	changeNow                   time.Time
	laidNotes                   map[string]string
	laidSlots                   []laidSlot
	rowNotes                    map[string]rowNote // by the ID of the text they follow
	slotIDs                     map[string]int
	laidSlotSpec                []slotSpec
	laidSlotsDisabled           bool
	staticPreview               bool
	slotLayoutRev               uint64
	rowsLaid                    uint64 // grows as deferred rows are laid out, which may move the slots below
	pendingScroll               Place
	codeMaxHeight               float32
	imageMaxHeight              float32
	codeExpanded                map[string]bool
	imageExpanded               map[string]bool
	noVisualAutoSpace           bool
	noSmartWrap                 bool
	paragraphIndent             bool
	latinXHeightRatio           float32
	typingBlockID               string
	laidTypingBlock             string
	codeScrollY                 map[string]float32
	imageScrollY                map[string]float32
	codeVBarDrag, imageVBarDrag string
	codeVBarGrab, imageVBarGrab float32
	// bookmarks are the host's marks on the page (bookmarks.go).
	bookmarks bookmarkState
	// reserved are keys the host takes, which the page leaves alone.
	reserved []Combo
	// blocks is the block selection (blockselect.go).
	blocks blockSelection
	// column is the text column's width as last laid out.
	column float32
	// complete is the list of emoji and mentions being typed (complete.go);
	// calc is the inline math calculator pill under the caret (calc.go);
	// autoSpace puts a space between Chinese and Latin text as it is typed.
	complete         completion
	calc             inlineCalc
	autoSpace        bool
	copyPlainText    bool
	decodePastedURLs bool
	// goalEditing shows the box that takes a word goal of the writer's own.
	goalEditing  bool
	goalText     string
	viewerOpts   Options
	probeImage   func(string) ImageResource
	loadRawImage func(string) image.Image
	ctxInlineImg inlineImageContext

	motion                   motionState
	dragStartX               float32
	dragStartY               float32
	dragX, dragY             float32
	dragActive               bool
	dragViewportY, dragGrabY float32
	dragScrolling            bool
	dragCard                 *CardEmbedMeta
	dragCardHeight           float32
	dragTitle                cardLine
	imgDrag                  imageDragState
	handleImageDrop          imageDropTarget
	handleCardDrop           cardDropTarget
	inlineMath               inlineMathEdit
	inlineValidBox           tex.Box
	inlineValidID            string
	inlinePopRect            ui.Rect
	inlinePopSource          ui.Rect
	inlinePopLayout          *textlayout.TextLayout
	inlinePopStart           int
	inlinePopLen             int
	inlineScroll             inlineSourceScroll
	smartBack                smartRollback
	escapes                  liveEscapes
	filledInline             *inlineFill
	mathFence                mathFenceRollback
	tableDrag                tableRowDrag
	tableColDrag             tableColDrag
	resizeMoved              bool
	scrollGlide              scrollGlideState
	unfoldPending            bool
	taskAnim                 map[string]time.Time
	imageEnters              map[string]imageEnterEntry
	captionedImages          map[string]bool
	hideImageCaptions        bool
	inImageRow               bool
	imageRowID               string
	imageRowCol              int
	imageRowCount            int
	scrollBounds             ui.Rect
	surfaceReserve           float32
	uiTextCache              map[uiTextCacheKey]*textlayout.TextLayout
	codeLineStarts           map[string]cachedCodeLines
}

type row struct {
	webCard        *webCardLayout
	noteSection    *noteSectionCache
	noteSectionKey string
	leafRevision   uint64
	leaf           document.Leaf
	layout         *textLayout
	rect           ui.Rect
	x, y           float32
	picture        *imageFigure
	// number is the position of a numbered item in its list, from 1.
	number    int
	quoteItem *document.Block
	// Math geometry is relative to rect, so moving preceding paragraphs
	// also moves the formula and its preview without reshaping them.
	math      *tex.Box
	mathErr   string
	mathError *textlayout.TextLayout

	mermaid      *mermaid.Diagram
	mermaidErr   string
	mermaidError *textlayout.TextLayout

	boardScene *whiteboard.Scene
	boardRect  ui.Rect
	boardErr   string
	boardError *textlayout.TextLayout

	pdfDoc   *pdfdoc.Document
	pdfRect  ui.Rect
	pdfErr   string
	pdfError *textlayout.TextLayout
	dbRect   ui.Rect
	dbPrint  *databasePrintTable // Set while printing only.

	bookDoc   *bookdoc.Document
	bookRect  ui.Rect
	bookErr   string
	bookError *textlayout.TextLayout

	// Pack the small fields together: every row of a large document has them,
	// also those that only a few kinds of blocks use.
	size                                   float32 // The font size, which sizes the row's hand-drawn marks.
	mathTop, mathScale, mathPanel          float32
	mermaidTop, mermaidScale, mermaidPanel float32
	codeContentH, codeViewH                float32

	tableHeader               bool
	mathHidden, mermaidHidden bool
	boardEditing, boardEmbed  bool
	pdfBrowsing, pdfEmbed     bool
	bookBrowsing, bookEmbed   bool
	dbEmbed                   bool
	emptyColumn               bool // Its outline is the hint, keeping the writing area clear.
	codeCompact               bool
	codeExpandable            bool
	codeFolded                bool

	yApplied float64
}

// decoration is what the page draws behind its text: the fill of a code
// block or callout, the bar of a quote, a table's cells.
type decoration struct {
	kind         string
	rect         ui.Rect
	header       bool
	headerRow    bool
	headerCol    bool
	hasHeaderRow bool
	hasHeaderCol bool
	tableStyle   string
	// table is the whole table a cell belongs to, which clips its header's
	// fill to the table's rounded corners; right and below draw the cell's
	// inner rules, so neighbouring cells share one hairline.
	table        ui.Rect
	right, below bool
	label        string
	// tone is a callout's or cell's color; bg is a text block's background color.
	tone     string
	bg       string
	inColumn bool
	// id is the block of a code block or table, whose hover controls act
	// on it.
	id      string
	ownerID string
	rowIdx  int
	colIdx  int
	rowSpan int
	colSpan int
	// cols and rows are a table's column and row edges.
	cols, rows []float32
	// column identifies a column container; empty keeps its writing area
	// visible without focus.
	column         *document.Block
	empty          bool
	imageRow       bool
	mermaidHidden  bool
	mermaidWellOff float32
	boardEditing   bool
	boardEmbed     bool
	boardURL       string
	pdfBrowsing    bool
	pdfEmbed       bool
	pdfURL         string
	bookBrowsing   bool
	bookEmbed      bool
	bookURL        string
	dbEmbed        bool
	codeZoom       float32
	codeFolded     bool
	codeCompact    bool
	codeExpandable bool
	codeLineCount  int
	codeNoWrap     bool
	yApplied       float64
}

// blockBackgroundRect returns the tight text-body rectangle for a block's
// background decoration while keeping rect.Y >= y for incremental shifting.
func blockBackgroundRect(b *document.Block, x, y, w, top, bottom, total, gap, z float32) ui.Rect {
	bx, bw := x, w
	switch b.Kind {
	case "bullet", "numbered", "task":
		if b.Indent > 0 {
			off := min(float32(b.Indent)*24*z, max(0, w-24))
			bx += off
			bw -= off
		}
	case "toggle":
		if b.Indent > 0 {
			off := min(float32(b.Indent)*20*z, max(0, w-24))
			bx += off
			bw -= off
		}
	}
	by := y
	bh := max(0, total-gap)
	switch b.Kind {
	case "heading":
		by = y + top
		bh = max(0, total-top-bottom)
	case "footnote":
		by = y + top
		bh = max(0, total-top-gap)
	}
	return ui.Rect{X: bx, Y: by, W: bw, H: bh}
}

// blockBackgroundPaintRect expands a block's tight decoration rect outward by a
// subtle breathing margin without altering text alignment or line wrapping.
func blockBackgroundPaintRect(r ui.Rect, z float32, inColumn bool) (ui.Rect, float32) {
	padX := 8 * z
	if inColumn {
		padX = min(padX, columnInset-2)
	}
	padY := 3 * z
	return ui.Rect{
		X: r.X - padX,
		Y: r.Y - padY,
		W: r.W + 2*padX,
		H: r.H + 2*padY,
	}, 6 * z
}

// hovered reports whether the pointer is over r, with slack around it for
// controls drawn just outside, as a table's add bars are.
func (e *Editor) hovered(r ui.Rect, slack float32) bool {
	p := e.pointer
	return e.pointerInside && !e.dragging && e.dragID == "" && p.X >= r.X-slack && p.X <= r.X+r.W+slack && p.Y >= r.Y-slack && p.Y <= r.Y+r.H+slack
}

// copyButton is where a code block shows its copy button.
func copyButton(d decoration) ui.Rect {
	z := codeDecZoom(d)
	w := codeCopyPillWidth(z)
	h := 24 * z
	return ui.Rect{X: d.rect.X + d.rect.W - 10*z - w, Y: d.rect.Y + (codeHeaderHeight(z)-h)/2, W: w, H: h}
}

// languageButton is where a code block shows and picks its language.
func languageButton(d decoration) ui.Rect {
	if d.kind == "mermaid" {
		return mermaidLanguageButton(d)
	}
	return codeLanguagePillRect(d, false)
}

// paintLanguage draws a code block's language button.
func (e *Editor) paintLanguage(p *ui.Painter, r ui.Rect, d decoration, t *ui.Theme) {
	label := languageLabel(d.label)
	if label == i18n.T("纯文本") || label == "" {
		label = "Plain Text"
	}
	span := ui.Span{Text: label, Style: s.Of(s.FontSize(14), s.TextColor(t.Text))}
	w, h := measureSpan(p, span)
	if e.langOpen && e.langID == d.id || e.hovered(languageButton(d), 0) {
		p.Fill(ui.Rect{X: r.X, Y: r.Y, W: w + 26, H: r.H}, e.page.Hover, 4)
	}
	p.RichText(r.X+4, r.Y+(r.H-h)/2, 0, span)
	p.Icon(iconChevron, ui.Rect{X: r.X + 6 + w, Y: r.Y + 4, W: 14, H: 14}, e.page.Placeholder)
}

// calloutIconRect is a callout's icon at 100% zoom, which picks its color.
func calloutIconRect(d decoration) ui.Rect {
	return ui.Rect{X: d.rect.X + 16, Y: d.rect.Y + 17, W: 24, H: 24}
}

func (e *Editor) calloutIconBox(d decoration) ui.Rect {
	z := e.zoomFactor()
	return ui.Rect{X: d.rect.X + 16*z, Y: d.rect.Y + 17*z, W: 24 * z, H: 24 * z}
}

// calloutHue is the color of a callout's tone.
func (e *Editor) calloutHue(tone string, t *ui.Theme) s.Color {
	return e.page.Callouts[tone].Icon
}

// calloutIcon tells the tones apart by more than color, as GitHub's alerts
// do: a note, a tip, something important, a warning, a caution.
func calloutIcon(tone string) *ui.SVG {
	switch tone {
	case "green":
		return iconBulb
	case "purple":
		return iconNotice
	case "yellow":
		return iconWarn
	case "red":
		return iconStop
	}
	return iconInfo
}

// CalloutName names a callout color for menus and the command bar.
func CalloutName(tone string) string {
	switch tone {
	case "green":
		return i18n.T("绿色 · 提示")
	case "purple":
		return i18n.T("紫色 · 重要")
	case "yellow":
		return i18n.T("黄色 · 警告")
	case "red":
		return i18n.T("红色 · 危险")
	}
	return i18n.T("蓝色 · 说明")
}

// blockHandle is the grip beside a top-level block, with the add button
// before it; top is where the block begins, where a dragged block drops.
type blockSliceEnd struct {
	rowEnd, decEnd, resEnd, foldEnd, outEnd int
}

type blockHandle struct {
	pairSide int // -1 on the left, +1 on the right, zero for single rows.
	id       string
	index    int
	rect     ui.Rect
	top      float32
	yApplied float64
}

const (
	// marginBtnSize, marginBtnRadius and marginBtnStep keep the left-margin
	// edit controls (+, grip, heading/fold) and right-margin bookmark button
	// identical in cube size, radius, spacing and hover styling.
	marginBtnSize   float32 = 22
	marginBtnRadius float32 = 6
	marginBtnStep   float32 = 24
)

// The add button sits outside the grip, away from the bookmark.
func (h blockHandle) plus() ui.Rect {
	r := h.rect
	if h.pairSide > 0 {
		r.X += marginBtnStep
	} else {
		r.X -= marginBtnStep
	}
	return r
}

// foldButton is the triangle that folds a heading or list item, or a heading's
// hover level badge (H1..H6) that morphs into the fold triangle on direct hover.
type foldButton struct {
	id     string
	rect   ui.Rect
	folded bool
	// always shows the triangle, as a toggle's, not only under the pointer.
	always bool
	// headingLevel is 1..6 for heading blocks (0 for lists and toggles).
	headingLevel int
	// foldable reports whether clicking this slot toggles folding.
	foldable bool
	yApplied float64
}

func isList(kind string) bool { return kind == "bullet" || kind == "numbered" || kind == "task" }

type columnHandle struct {
	id             string
	col            int
	row            int
	x, y, h, width float32
	minSize        float32
	maxTableW      float32
	bodyW          float32
	widths         []float32
	equalWidths    []float32
	isColumns      bool
	isImageRow     bool
	isTable        bool
	isRowHeight    bool
	yApplied       float64
}

// outlineDrag is a heading of the outline dragged to move its section.
type outlineDrag struct{ id string }

// outlineItem is a heading of the outline beside the page; the page
// title is one too.
type outlineItem struct {
	id, text string
	level    int
	y        float32
	yApplied float64
}

// pageTop is the room above the first block, as a page's top margin.
const pageTop = 48

// pageBottom is the room left below the last block, and starterRoom the
// more a blank document leaves for the starter.
const (
	pageBottom       = 140
	PageBottomMargin = pageBottom
	starterRoom      = 120
)

// Keep exact, immutable inputs instead of JSON-encoding every paragraph on
// each resize frame. Runs are copied only when the shape actually changes.
type shapeStyle struct {
	escapeHint                             int
	escapeLine                             escapeLine
	font                                   textlayout.Font
	latinFontFamily                        string
	latinScale, inlineCodeScale, indent    float32
	latinWeight                            int
	align, kind, language, revealed, notes string
	checked, header, noWrap                bool
	visualAutoSpace, smartWrap             bool
}

type cachedShape struct {
	key      shapeStyle
	runs     []document.Run
	width    float32
	layout   *textLayout
	lastUsed uint64
}

type ImageTransform uint8

const (
	ImageRotateCW ImageTransform = iota + 1
	ImageRotateCCW
	ImageRotate180
	ImageFlipH
	ImageFlipV
)

// InputActivity identifies an interactive editing action in the editor.
type InputActivity uint8

const (
	ActivityType InputActivity = iota + 1
	ActivityEnter
	ActivityDelete
)

type Options struct {
	// Placeholder says in an empty document what to write, in place of the
	// hints about the slash menu.
	Placeholder string
	LoadLink    LinkLoader
	// ShowWebLinkDialog mounts the host form for editing an existing web link.
	ShowWebLinkDialog func(WebLinkDialog)
	// CachedLinkIcon only reads local pixels, never the network.
	CachedLinkIcon func(string) *ui.Bitmap
	// OnDocumentChange wakes the host after a content or selection change.
	OnDocumentChange func()
	// OnHeight hears how high the whole page is each time that changed.
	OnHeight func(float32)
	// Resizing keeps offscreen shaping cached during an interactive resize.
	// Hosts must clear it on release; the final layout is always exact.
	Resizing             bool
	NoAutoPair           bool
	CodeNoWrap           bool
	NoCodeAutoFormat     bool
	CodeMaxHeight        float32
	ImageMaxHeight       float32
	FontSize, LineHeight float32
	// Zoom scales the entire document page proportionally (0.50–2.00; 0 means 1.0).
	// OnZoom, when set, receives updated zoom values from ⌘/Ctrl+wheel and trackpad pinch.
	Zoom   float32
	OnZoom func(float32)
	// OnVirtualWheel runs when a virtual page consumes a mouse wheel event
	// before it can reach an enclosing scroll handler.
	OnVirtualWheel func()
	// OnActivity, when set, receives lightweight typing/enter/delete signals.
	OnActivity func(InputActivity)
	// Column is the text column's width, 0 for 820. FullWidth spans the full
	// viewport width, keeping only the side gutters. Code keeps its monospace.
	FontFamily        string
	LatinFontFamily   string
	LatinXHeightRatio float32
	CodeFontFamily    string
	// FontRevision changes when the host registers or removes a font face.
	FontRevision uint64
	// PDFBodyFont, PDFBodyLatinFont and PDFCodeFont identify faces registered
	// by the PDF host.
	PDFBodyFont, PDFBodyLatinFont, PDFCodeFont bool
	DocTitle                                   string
	Column                                     float32
	FullWidth                                  bool
	Width                                      float32
	Theme                                      *ui.Theme
	LoadImage                                  func(string) ImageResource
	ProbeImage                                 func(string) ImageResource
	TrimImages                                 func(keep map[string]bool) []string
	LoadRawImage                               func(string) image.Image
	// StaticPreviewHeight limits image decoding to a non-scrolling thumbnail's
	// visible height, in layout DIPs before scaling. Zero enables preloading.
	StaticPreviewHeight float32
	// ReplaceImage selects a new file for a stable block ID. RevealImage
	// opens its local file (or nearest existing folder) in the file manager.
	ReplaceImage       func(id, url string)
	ReplaceInlineImage func(at int, url string)
	RevealImage        func(url string)
	// ImageRefStatus is a cheap capability query. CheckImageRefs revalidates
	// shared references before an overwrite, returning on the window thread.
	ImageRefStatus    func(url string) ImageRefInfo
	CheckImageRefs    func(ImageTarget, func(ImageRefInfo, error))
	EditImage         func(ImageEdit) (ImageEditResult, error)
	ImageDecodeFailed func()
	// AllowImageEditInReadOnly permits crop, rotate/flip, and overwrite inside
	// ImageViewer even when the host Editor is in preview-only mode (such as the
	// Knowledge Card detail preview panel, while locked documents keep it false).
	AllowImageEditInReadOnly bool
	// OnImageViewerClose, when set, is called when the editor's image viewer closes.
	OnImageViewerClose func()
	// Image context menu actions provided by the host.
	CopyImage          func(url string)
	SaveImageAs        func(url string)
	OpenImageExternal  func(url string)
	ResolveImagePath   func(url string) string
	ReloadImage        func(url string)
	DownloadImageLocal func(id string, inlineAt int, url string)
	UploadImageToHost  func(id string, inlineAt int, url string)
	CanTrashImage      func(url string) bool
	TrashImageFile     func(url string) bool
	// Attach, when set, lets the slash menu insert images: the host picks
	// them and inserts them at the caret.
	Attach func()
	// DropFiles, when set, makes the page take files dragged in from other
	// apps and files pasted from the clipboard: at is the top-level block
	// they go before, len(Doc.Blocks) for the end, or -1 for the caret.
	// The host decides which files it can insert.
	DropFiles func(paths []string, at int)
	// PasteImage, when set, takes a picture pasted from the clipboard, as
	// PNG.
	PasteImage func(png []byte)
	// Page are the page's colors beyond Theme; empty ones follow Theme.
	Page     Page
	OpenLink func(string)
	// CanRevealLink reports whether url is a local attachment link the host
	// can show in the file manager; RevealLink shows it.
	CanRevealLink func(url string) bool
	RevealLink    func(url string)
	// OpenWiki opens the document a [[link]] names, ⌘-clicked; OpenTag
	// shows the documents of a #tag. WikiSuggest lists the documents to
	// complete a [[link]] being typed with, by what is typed of its name.
	OpenWiki    func(name string)
	OpenTag     func(tag string)
	WikiSuggest func(typed string) []WikiItem
	// WikiHeadingSuggest lists the headings of target, by what is typed
	// after its "#", to complete an embed being typed.
	WikiHeadingSuggest func(target, typed string) []WikiItem
	// EmojiSuggest lists the emoji whose shortcodes match what is typed
	// after a colon, the best first.
	EmojiSuggest func(typed string) []EmojiItem
	// AutoSpace puts a space between Chinese and Latin letters or digits
	// as they are typed next to each other. NoVisualAutoSpace disables the
	// lossless render-time CJK–Latin gap (enabled by default). NoSmartWrap
	// disables balanced heading wraps and runt-free paragraph wraps;
	// ParagraphIndent indents the first line of body paragraphs by 2em.
	AutoSpace         bool
	NoVisualAutoSpace bool
	NoSmartWrap       bool
	ParagraphIndent   bool
	// CopyPlainText puts stripped plain text (without Markdown syntax) on the
	// clipboard during standard copy and omits external HTML/Markdown formats
	// so external apps paste plain text while ArcMD keeps fragmentFormat for
	// in-app rich paste.
	CopyPlainText    bool
	DecodePastedURLs bool
	PreviewWiki      func(name string) WikiPreview
	// Header, when set with HideHeader, draws above the document inside the
	// page's text column and scrolls together with the body.
	Header func()
	// Footer, when set, draws below the document, in the page's text
	// column: the host's backlinks.
	Footer func()
	// DrawAnnotations lets the marks in view draw themselves, one after
	// another, the first time this editor shows its document.
	DrawAnnotations bool
	// Typewriter keeps the caret's line in the middle of the page; Dim
	// fades every block but the caret's.
	Typewriter, Dim bool
	// PickCover, when set, lets the cover be a picture: the host picks one,
	// puts it beside the document and returns its URL.
	PickCover func(done func(url string))
	// Bindings rebind the editor's commands (DefaultBindings) to other
	// keys; a command left out keeps its default.
	Bindings           map[string]Combo
	ColorPreset        func(int) ColorPreset // Loads a preset by slot.
	SaveColorPresets   func([4]ColorPreset)  // Saves presets without editing the document.
	OnCustomizeToolbar func()
	// OnAskAssistant invokes the Space Assistant from the editor context menu.
	// action is one of "polish", "rewrite", "translate", "summarize", or "ask";
	// selection is the editor's current SelectedText() (empty when collapsed).
	OnAskAssistant func(action, selection string)
	// PluginMenuItems returns plugin-contributed editor context menu items for
	// the current selection state (hasSelection is true when Anchor != Caret).
	PluginMenuItems func(hasSelection bool) []PluginMenuItem
	// Outline opens the outline beside the page; SetOutline, when set,
	// shows the outline's buttons and keeps what the reader picks. Without
	// it the page has no outline, as in thumbnails.
	Outline         bool
	SetOutline      func(open bool)
	OutlineWidth    float32
	SetOutlineWidth func(width float32)
	OutlineDensity  string
	OutlineRight    bool
	// Minimap draws a scaled overview of the document at the editor's right
	// edge, with a thumb for the viewport, when there is room beside the page.
	Minimap bool
	// Bookmarks are the top-level blocks bookmarked, by ID, with the label
	// the reader gave each ("" for none). ToggleBookmark, when set, shows
	// them: a mark beside each, which takes it away, and a section of the
	// outline; LabelBookmark names one. BookmarkKey is the key that toggles
	// one, for tooltips.
	BookmarkGeneration uint64
	Bookmarks          map[string]string
	ToggleBookmark     func(id string)
	LabelBookmark      func(id, label string)
	BookmarkKey        string
	// Reserved are keys the host handles, which the page does not take
	// even where it would, as ⌃⌘↑ would move the caret.
	Reserved []Combo
	// Whiteboard integration callbacks. SaveWhiteboard gets the revision of the
	// board that scene was drawn on, and returns the new one, or 0 if scene is
	// not saved, which the user is told.
	LoadWhiteboard        func(url string) (*whiteboard.Scene, uint64, error)
	WhiteboardLocked      func(url string) bool // whether it is locked, which the user is told
	CreateWhiteboard      func(scene *whiteboard.Scene) (url string, err error)
	SaveWhiteboard        func(url string, scene *whiteboard.Scene, base uint64) uint64
	OpenWhiteboard        func(url string, split bool)
	SaveBlockAsWhiteboard func(blockID string, scene *whiteboard.Scene)
	BoardWikiSuggest      func(query string) []string
	OpenWikiSplit         func(name string, split bool)
	UserWhiteboardLib     func() []whiteboard.LibraryItem
	SaveWhiteboardLib     func([]whiteboard.LibraryItem)
	ImportWhiteboardLib   func(onLoad func([]whiteboard.LibraryItem))
	// PDF embed integration callbacks.
	LoadPDF           func(url string) (*pdfdoc.Document, uint64, error)
	LoadNoteSection   func(ref string) (NoteSection, error)
	OpenNoteSection   func(ref string)
	RevealNoteSection func(ref string)
	OpenPDF           func(url string, split bool)
	AttachPDF         func()
	AsyncPDF          bool
	// HTML / EPUB embed integration callbacks.
	LoadBook            func(url string) (*bookdoc.Document, uint64, error)
	OpenBook            func(url string, split bool)
	OpenBookInBrowser   func(url string)
	LoadBookExternalImg func(bookURL, imgSrc string) ImageResource
	HTMLWebView         func(bookURL, slot string, scrollToContainer bool) HTMLWebView
	AttachHTML          func()
	AttachEPUB          func()
	// Reader behavior flags (used by BookView's embedded read-only chapter editors).
	DirectLinks        bool
	DisableFind        bool
	HideReadOnlyNotice bool
	ReadOnlyNotice     string
	HideFrontmatter    bool
	HideHeader         bool
	CompactMargins     bool
	ShowWordBadge      bool
	// Database Linked View embed integration callbacks.
	LoadDatabase     func(target string) (*database.Store, dbview.Options, uint64, error)
	OpenDatabase     func(target, viewID string, split bool)
	ListDatabases    func() []database.SpaceDBInfo
	CreateDatabase   func(title string) (targetRel, viewID, snapshotMD string, err error)
	DatabaseSnapshot func(target, viewID string) string
	// Knowledge Card integration callbacks.
	CreateCard    func(text, imageURL, blockID string)
	PickCard      func()
	EditCardEmbed func(ref string)
	// CardCoverControls mounts the library's controls over the painted cover.
	CardCoverControls func(ref string, cover ui.Element, bitmap *ui.Bitmap)
	ConvertCardEmbed  func(blockID, ref string)
	OpenCardSource    func(ref string)
	RevealCardEmbed   func(ref string)
	RelatedCards      func() []RelatedCardItem
	OpenRelatedCard   func(item RelatedCardItem)
	CardGeneration    uint64
	// Comments overlay, margin badges, and selection trigger callbacks.
	Comments            []CommentSpan
	OnCommentSelection  func(CommentSelection)
	OnCommentClick      func(threadID string, anchor ui.Rect)
	OnCommentBlockClick func(blockID string, anchor ui.Rect)
	OnCommentHover      func(threadID string)
	// Changes highlights added, removed, and format-only diffs on the page.
	Changes Changes
	// Slots reserves vertical space between top-level blocks for host-provided
	// native controls. Empty leaves layout and rendering unchanged.
	Slots []Slot
}

func New(markdown string) *Editor { return FromOwnedDocument(ImportMarkdown(markdown)) }
func FromDocument(doc *document.Document) *Editor {
	return newEditorWithBuffer(newBuffer(doc))
}

// FromOwnedDocument creates an Editor that takes ownership of doc without cloning
// it. Callers must not mutate or reuse doc elsewhere.
func FromOwnedDocument(doc *document.Document) *Editor {
	return newEditorWithBuffer(newOwnedBuffer(doc))
}

func newEditorWithBuffer(buf *Buffer) *Editor {
	// The color button starts out as a yellow highlighter.
	e := &Editor{Buffer: buf, cache: make(map[string]cachedShape), images: make(map[string]ImageResource), lastAnnotation: "wavy",
		wiki: wikiState{dismissed: -1}, complete: completion{dismissed: -1}}
	buf.CaptureTableLine = e.captureTableLine
	buf.OnChange = func() {
		if e.Anchor != e.cellTabSelection.Start || e.Caret != e.cellTabSelection.End {
			e.cellTabSelection = ui.TextInputRange{}
		}
		e.trackLiveEscapes()
		e.RefreshResources()
		if m := e.mount; m != nil && m.options.OnDocumentChange != nil {
			m.options.OnDocumentChange()
			return
		}
		for m := range e.mounts {
			if m.options.OnDocumentChange != nil {
				m.options.OnDocumentChange()
				break
			}
		}
	}
	return e
}

// SelectedText returns the plain text of the current non-empty selection
// (supporting single-block, multi-block, table cell range, and block selection),
// or "" when the selection is collapsed or empty.
func (e *Editor) SelectedText() string {
	if e == nil || e.Buffer == nil || e.Engine == nil {
		return ""
	}
	e.sync()
	if len(e.blocks.ids) > 0 {
		fragment := e.Engine.BlocksFragment(e.BlockSelection())
		if fragment == nil {
			return ""
		}
		fragment.ImportSource = ""
		return exportFragmentPlainText(fragment)
	}
	r := e.Selection().Range
	if r.Start == r.End {
		return ""
	}
	slice := strings.ReplaceAll(e.slice(r.Start, r.End), "\u2028", "\n")
	fragment := e.Engine.Fragment()
	if fragment == nil {
		return slice
	}
	fragment.ImportSource = ""
	return e.selectionPlainText(r, fragment, slice)
}
func (e *Editor) insertParagraphAfterLeaf(leaf document.Leaf) {
	if leaf.Parent == nil {
		return
	}
	e.Engine.Edit(func() {
		next := document.NewBlock("paragraph", "")
		next.Indent = leaf.Block.Indent
		*leaf.Parent = append((*leaf.Parent)[:leaf.Index+1], append([]*document.Block{next}, (*leaf.Parent)[leaf.Index+1:]...)...)
		e.Engine.FocusBlock(next.ID)
	})
	e.sync()
}

func (e *Editor) revealFoldedCodeForEdit(r *ui.TextInputRange) {
	unfoldAt := func(pos int) {
		if leaf := e.Engine.LeafAt(pos); e.isCodeFolded(leaf.Block) {
			if e.Engine.Reveal(leaf.Block.ID) {
				e.unfoldPending = true
				e.sync()
				e.ready = false
			}
		}
	}
	unfoldAt(e.Caret)
	if e.Anchor != e.Caret {
		unfoldAt(e.Anchor)
	}
	if r != nil {
		unfoldAt(r.Start)
		if r.End != r.Start {
			unfoldAt(r.End)
		}
	}
}

func (e *Editor) ReplaceText(r *ui.TextInputRange, text string) {
	if e.tableSel.ok || e.passiveTableHint() {
		return
	}
	e.tableHint = tableSelection{}
	defer e.invalidate()
	if e.ReadOnly {
		if e.readOnlySpace && text == " " && r == nil {
			e.readOnlySpace = false
			return
		}
		e.readOnlySpace = false
		e.refused = true
		return
	}
	e.noteTextInput()
	e.readOnlySpace = false
	e.sourcePreview = sourcePreview{}
	e.revealFoldedCodeForEdit(r)
	if !e.Composing() && r == nil && e.Anchor == e.Caret && text != "" {
		if leaf := e.Engine.LeafAt(e.Caret); isAtomicVisualBlock(leaf.Block) {
			e.insertParagraphAfterLeaf(leaf)
		}
	}
	e.editImageCaption()
	e.clearBlocks()
	e.clearTableCellSel()
	if e.autoSpace {
		// Typed at the caret, or committed by an input method in place of
		// what it was composing.
		if m, composing := e.MarkedRange(); composing && (r == nil || *r == m) {
			text = e.spaced(text, m.Start)
		} else if r == nil && e.Anchor == e.Caret {
			text = e.spaced(text, e.Caret)
		}
	}
	e.continueInlineFill(r, text == "")
	typedEscape := text == "\\" && e.caretCommit(r)
	typedCloser := strings.HasSuffix(text, ")") && e.caretCommit(r)
	if e.insideEscape() && e.caretCommit(r) && !strings.ContainsAny(text, "\r\n") {
		e.editEscape(text, text != "")
	} else if !e.skipNoteSectionCloser(r, text) && !e.pairInput(r, text) {
		e.Buffer.ReplaceText(r, text)
	}
	if strings.HasSuffix(text, ")") {
		e.compileTypedImage(e.Caret)
		if typedCloser {
			e.compileTypedLink()
		}
	}
	e.advanceInlineFill()
	e.promoteNoteSection()
	e.reveal, e.vertical = true, false
	leaf := e.Engine.LeafAt(e.Caret)
	e.typingBlockID = leaf.Block.ID
	if typedEscape && !runDisallowsInlineToken(e.CurrentStyle()) {
		e.startEscape(leaf)
	}
	if e.isSlashDismissed(leaf.Block.ID) && (!strings.HasPrefix(leaf.Block.Text(), "/") || (text == "/" && leaf.Block.Text() == "/")) {
		e.clearSlashDismissed(leaf.Block.ID)
	}
	if text != "" {
		e.emitActivity(ActivityType)
	}
}
func (e *Editor) SetMarkedText(r *ui.TextInputRange, text string, selected ui.TextInputRange) {
	if e.tableSel.ok || e.passiveTableHint() {
		return
	}
	e.tableHint = tableSelection{}
	defer e.invalidate()
	if e.ReadOnly {
		e.readOnlySpace = false
		e.refused = e.refused || text != ""
		return
	}
	e.noteTextInput()
	e.readOnlySpace = false
	e.sourcePreview = sourcePreview{}
	e.revealFoldedCodeForEdit(r)
	if !e.Composing() && r == nil && e.Anchor == e.Caret && text != "" {
		if leaf := e.Engine.LeafAt(e.Caret); isAtomicVisualBlock(leaf.Block) {
			e.insertParagraphAfterLeaf(leaf)
		}
	}
	e.editImageCaption()
	e.clearTableCellSel()
	// The IME edits the visible preedit range before it commits. Keep a
	// surrounding auto-pair at its new offsets during each replacement.
	trackPairs := len(e.pairs) > 0 && e.pairRevision == e.Revision()
	cancelAtCaret := text == "" && r == nil && e.mark != nil && e.markAtCaret
	if trackPairs {
		if _, ok := e.pendingImagePair(); ok && !e.Composing() {
			// Capture the committed path before the IME displays its preedit.
			e.Committed()
		}
		target := e.Selection().Range
		if e.mark != nil {
			target = *e.mark
		}
		if r != nil {
			target = e.validRange(*r)
		}
		e.shiftPairs(target, document.Len(text))
	}
	// An IME starting between a slash and its control moves the slash
	// into the preview. Keep it outside the marked range so cancellation
	// restores the pair and subsequent updates replace only the preedit.
	inside := text != "" && e.insideEscape() && e.caretCommit(r)
	if inside {
		text = `\` + text
		selected.Start++
		selected.End++
	}
	e.Buffer.SetMarkedText(r, text, selected)
	if inside && e.mark != nil {
		e.mark.Start++
		l := e.LeafAt(e.mark.End)
		removeEscape(l.Block, document.ByteOffset(l.Block.Text(), e.mark.End-l.Start))
	}
	if trackPairs && (e.Composing() || cancelAtCaret) {
		e.pairRevision = e.Revision()
	}
	e.reveal = true
	if leaf := e.Engine.LeafAt(e.Caret); leaf.Block != nil {
		e.typingBlockID = leaf.Block.ID
	}
	if text != "" {
		e.emitActivity(ActivityType)
	}
}

// Native text and IME commits can arrive without a preceding key event.
func (e *Editor) noteTextInput() {
	if e.mount != nil && e.services != nil {
		e.lastInput = e.services.Now()
	}
}

func (e *Editor) emitActivity(kind InputActivity) {
	if e.onActivity != nil {
		e.onActivity(kind)
	}
}

func View(e *Editor, o Options) ui.Element {
	c := ui.Current()

	e.services = c
	mount := e.bindView()
	mount.options = o
	mount.applyOptions = func() {
		o = mount.options
		e.asyncPDF = o.AsyncPDF && !c.Instant()
		e.noAutoPair, e.autoSpace, e.copyPlainText, e.codeNoWrap = o.NoAutoPair, o.AutoSpace, o.CopyPlainText, o.CodeNoWrap
		e.noVisualAutoSpace, e.noSmartWrap, e.paragraphIndent = o.NoVisualAutoSpace, o.NoSmartWrap, o.ParagraphIndent
		e.latinXHeightRatio = o.LatinXHeightRatio
		e.decodePastedURLs = o.DecodePastedURLs
		e.noCodeAutoFormat = o.NoCodeAutoFormat
		e.codeMaxHeight, e.imageMaxHeight = o.CodeMaxHeight, o.ImageMaxHeight
		if e.ReadOnly {
			o.Attach = nil
			o.DropFiles = nil
			o.PasteImage = nil
			o.ReplaceImage = nil
			o.ReplaceInlineImage = nil
			o.PickCover = nil
			o.DownloadImageLocal = nil
			o.UploadImageToHost = nil
			o.CanTrashImage = nil
			o.TrashImageFile = nil
		}
		e.page = pageOf(o.Page, o.Theme)
		e.attach = o.Attach
		e.viewerOpts = o
		e.probeImage = o.ProbeImage
		e.loadRawImage = o.LoadRawImage
		e.dropFiles, e.pasteImage = o.DropFiles, o.PasteImage
		e.typewriter, e.dim, e.bindings = o.Typewriter, o.Dim, o.Bindings
		e.onCustomizeToolbar = o.OnCustomizeToolbar
		e.onZoom = o.OnZoom
		e.onActivity = o.OnActivity
		if !e.openReveal.checked {
			e.openReveal = openReveal{checked: true, pending: o.DrawAnnotations && hasAnnotations(e.Doc.Blocks)}
		}
		e.loadLink = o.LoadLink
		e.openWiki, e.openTag, e.openLink = o.OpenWiki, o.OpenTag, o.OpenLink
		e.canRevealLink, e.revealLink = o.CanRevealLink, o.RevealLink
		e.directLinks, e.disableFind, e.hideReadOnlyNotice, e.hideFrontmatter, e.hideHeader, e.compactMargins = o.DirectLinks, o.DisableFind, o.HideReadOnlyNotice, o.HideFrontmatter, o.HideHeader, o.CompactMargins
		e.readOnlyNotice, e.placeholder = o.ReadOnlyNotice, o.Placeholder
		e.loadWhiteboard = o.LoadWhiteboard
		e.whiteboardLocked = o.WhiteboardLocked
		e.createWhiteboard = o.CreateWhiteboard
		e.saveWhiteboard = o.SaveWhiteboard
		e.openWhiteboard = o.OpenWhiteboard
		e.saveBlockAsWhiteboard = o.SaveBlockAsWhiteboard
		e.boardWikiSuggest = o.BoardWikiSuggest
		e.openWikiSplit = o.OpenWikiSplit
		e.loadPDF = o.LoadPDF
		e.loadNoteSection, e.openNoteSection = o.LoadNoteSection, o.OpenNoteSection
		e.openPDF = o.OpenPDF
		e.attachPDF = o.AttachPDF
		e.loadBook = o.LoadBook
		e.openBook = o.OpenBook
		e.openBookInBrowser = o.OpenBookInBrowser
		e.loadBookExternalImg = o.LoadBookExternalImg
		e.htmlWebView = o.HTMLWebView
		e.attachHTML = o.AttachHTML
		e.attachEPUB = o.AttachEPUB
		e.loadDatabase = o.LoadDatabase
		e.openDatabase = o.OpenDatabase
		e.listDatabases = o.ListDatabases
		e.createDatabase = o.CreateDatabase
		e.databaseSnapshot = o.DatabaseSnapshot
		e.createCard = o.CreateCard
		e.pickCard = o.PickCard
		e.editCardEmbed = o.EditCardEmbed
		e.convertCardEmbed = o.ConvertCardEmbed
		e.openCardSource = o.OpenCardSource
		e.revealCardEmbed = o.RevealCardEmbed
		e.relatedCards = o.RelatedCards
		e.openRelatedCard = o.OpenRelatedCard
		if e.cardGen != o.CardGeneration {
			e.cardGen = o.CardGeneration
			e.outlineState.version++
		}
		e.header.pickCover = o.PickCover
		e.bookmarks.marks, e.bookmarks.toggle, e.bookmarks.label, e.bookmarks.key = o.Bookmarks, o.ToggleBookmark, o.LabelBookmark, o.BookmarkKey
		e.reserved = o.Reserved
		e.comments = slices.Clone(o.Comments)
		e.onCommentSelection = o.OnCommentSelection
		e.onCommentClick = o.OnCommentClick
		e.onCommentBlockClick = o.OnCommentBlockClick
		e.onCommentHover = o.OnCommentHover
		e.setChanges(o.Changes)
		e.setSlots(o.Slots)
		e.staticPreview = o.StaticPreviewHeight > 0

		if cb := o.SetOutline; cb != nil {
			o.SetOutline = func(open bool) { mount.options.Outline = open; cb(open) }
		}
		if cb := o.SetOutlineWidth; cb != nil {
			o.SetOutlineWidth = func(w float32) { mount.options.OutlineWidth = w; cb(w) }
		}
	}
	mount.applyOptions()
	pane := ui.Column().Style(s.Grow(1), s.MinHeight(0), s.MinWidth(0))
	pane.ObserveInput(func(ui.InputEvent) { e.invalidate() })
	// The outline, open, takes room beside the page: the page slides over
	// as it opens, keeping offscreen shaping while it moves.
	e.reduceMotion = ui.Untrack(func() bool { return c.Preferences().ReduceMotion })
	ui.Watch(func() bool { return c.Preferences().ReduceMotion }, func(v, _ bool) { e.reduceMotion = v })
	if e.viewport <= 0 {

		e.viewport = c.Size().Peek().Height
	}
	paneWidth := o.Width
	var reserve, leftReserve, rightReserve, minimapRoom float32
	geometry := ui.NewSignal([5]float32{})
	paneSize := pane.Size()
	layoutUpdate := ui.NewSignal(uint64(0))
	var surface ui.Element
	pane.Children(func() {
		scroll := ui.ScrollView().Key("page-scroll").Style(s.Grow(1), s.MinHeight(0))
		scroll.Scrollbars(false).TrackScroll(e.Scroll.Track())
		scrollSize := scroll.Size()
		windowSize := c.Size()
		scroll.Children(func() {
			content := ui.Box().Key("page-content").Style(s.NoShrink(true))
			content.Children(func() {
				surface = ui.Box().Key("writing-surface").Style(s.NoShrink(true)).TextInputClient(e).Role(ui.RoleTextField).Label(i18n.T("文档")).FocusRing(false)
				mount.surface = surface
				surface.OnPressOutside(func() {
					if e.tableHint.ok {
						e.tableHint = tableSelection{}
						e.invalidate()
					}
				})
				accessTextValue(surface.Access, e.accessText)
				sink := ui.Box().Key("blur-sink").Style(s.Position(s.Absolute), s.Width(0), s.Height(0), s.Opacity(0)).PassThrough(true).AccessHidden(true).FocusRing(false)
				surface.OnFocus(func(focused bool) {
					e.focused = focused
					if focused {
						e.lastInput = c.Now()
					} else if e.colors != nil && e.colors.picker == nil {
						e.colors = nil
					}
					e.invalidate()
				})
				ui.Effect(func() {
					mount.revision.Get()
					if e.RequestFocus {
						e.blurStage = blurIdle
						if e.boardModalID != "" {
							e.boardModalFocusPending = true
						} else if e.boardEditing != "" {
							e.boardFocusPending = true
						} else if e.pdfModalID != "" {
							e.pdfModalFocusPending = true
						} else if e.pdfBrowsing != "" {
							e.pdfFocusPending = true
						} else if e.bookModalID != "" {
							e.bookModalFocusPending = true
						} else if e.bookBrowsing != "" {
							e.bookFocusPending = true
						} else {
							surface.Focus(ui.FocusOptions{PreventScroll: true})
							e.lastInput = c.Now()
						}
						e.RequestFocus = false
					}

					switch e.blurStage {
					case blurHold:
						if surface.Focused() {
							// Hold focus on a 0x0 non-text sink for one frame so any
							// dismissed overlay (selection bar, slash menu, etc.) prunes
							// without restoreFocus snapping focus back to the surface.

							sink.Hidden(false).Focus(ui.FocusOptions{PreventScroll: true})
							e.blurStage = blurClear

							e.updateAfter(0)
						} else {
							e.blurStage = blurIdle
						}
					case blurClear:
						sink.Hidden(true)
						e.blurStage = blurIdle
					}
				})
				content.OnHover(func(inside bool) {
					headerActive := !e.ReadOnly || e.hasPictureCover()
					prevHeaderShown := headerActive && e.headerShown()
					prevCoverHover := headerActive && !e.header.moving && e.hovered(e.header.coverRect, 0)
					prevHoverID := e.hoverID
					e.pointerInside = inside
					if !inside {
						e.hoverID = ""
						e.boardHoverID = ""
						if e.web.hover.target.id != "" || prevHeaderShown || prevCoverHover || (e.bookmarks.toggle != nil && prevHoverID != "") || e.wikiHover.open || e.wikiHover.name != "" {
							e.invalidate()
							return
						}
					} else {
						curHeaderShown := headerActive && e.headerShown()
						curCoverHover := headerActive && !e.header.moving && e.hovered(e.header.coverRect, 0)
						if prevHeaderShown != curHeaderShown || prevCoverHover != curCoverHover {
							e.invalidate()
							return
						}
					}
					surface.Repaint()
				})
				e.fileOver = -1
				if o.DropFiles != nil {
					var dropAt int
					surface.OnFileDragMove(func(at ui.Point) {
						bounds := surface.Bounds()
						dropAt, e.fileOver = e.fileDropAt(at.Y - bounds.Y)
						e.fileDragInside = true
						surface.Repaint()
					})
					surface.OnFileDragOver(func(over bool) {
						if !over {
							e.fileOver = -1
							e.fileDragInside = false
							surface.Repaint()
						}
					})
					surface.OnFileDrop(func(files []string) { o.DropFiles(files, dropAt); e.invalidate() })
				}
				sectionTick := ui.NewSignal(uint64(0))
				motionFrames := ui.OnFrame(func(f ui.Frame) bool {
					edge := e.stepBlockDragScroll(scroll, f.Delta)
					e.updateMotion(f.Now, o)
					sectionTick.Set(sectionTick.Peek() + 1)
					surface.Repaint()
					return edge || e.motion.moving
				})
				motionFrames.Stop()
				var lastCursor s.CursorShape
				hasCursor := false
				updatePointer := func(px, py float32) bool {
					headerActive := !e.ReadOnly || e.hasPictureCover()
					prevBookmark := e.hoveredBookmarkID()
					prevHeaderShown := headerActive && e.headerShown()
					prevCoverHover := headerActive && !e.header.moving && e.hovered(e.header.coverRect, 0)
					inside := surface.Bounds().Contains(ui.Point{X: surface.Bounds().X + px, Y: surface.Bounds().Y + py})
					e.pointer = ui.Point{X: px, Y: py}
					e.pointerWindow = ui.Point{X: surface.Bounds().X + px, Y: surface.Bounds().Y + py}
					e.hoverID = ""
					e.boardHoverID = ""
					if inside {
						if i := sort.Search(len(e.handles), func(i int) bool { return e.indexedHandle(i).top > py+4 }) - 1; i >= 0 {
							if e.handles[i].pairSide > 0 && px < e.padding+e.bodyWidth()/2 {
								i--
							}
							e.hoverID = e.indexedHandle(i).id
						}
					}
					var web webTarget
					var anchor ui.Rect
					if inside && !e.dragging && !e.dragActive && !e.printing {
						web, anchor = e.webAt(px, py)
					}
					hoveredLink := web.id != ""
					if inside && !hoveredLink {
						if e.ReadOnly && e.directLinks {
							if span, ok := e.linkAtPoint(px, py, false); ok && safeLinkURL(span.url) {
								hoveredLink = true
							}
						} else if obj, _, ok := e.inlineImageAtPoint(px, py); ok && safeLinkURL(obj.imageLink) {
							hoveredLink = true
						}
					}
					_, hoveredEndParagraph := e.hoveredEndParagraph()
					_, hoveredFold := e.foldControlAt(px, py)
					_, hoveredEllipsis := e.foldedHeadingEllipsisAt(px, py)
					hoveredHandle := !e.ReadOnly && e.hoveredHandleButton(px, py)
					hoveredToggle := hoveredFold || hoveredEllipsis || hoveredHandle || e.hoveredToggleSummary(px, py)
					hoveredCommentBadge, _, hasCommentBadge := "", ui.Rect{}, false
					hoveredCommentID := ""
					if inside {
						hoveredCommentBadge, _, hasCommentBadge = e.commentBadgeAt(px, py)
						if !hasCommentBadge {
							hoveredCommentID, _ = e.commentAtPoint(px, py)
						}
					}
					prevBadge := e.commentHoverBadge
					prevCommentHover := e.commentHoverID
					e.commentHoverBadge = hoveredCommentBadge
					e.commentHoverID = hoveredCommentID
					if prevCommentHover != hoveredCommentID && e.onCommentHover != nil {
						e.onCommentHover(hoveredCommentID)
					}
					cursor := s.CursorText
					switch {
					case e.dragging:
						// Keep the text cursor while dragging a text selection across margins.
					case e.resizing != nil || e.hoveredResizer() != nil:
						res := e.resizing
						if res == nil {
							res = e.hoveredResizer()
						}
						if res != nil && res.isRowHeight {
							cursor = s.CursorResizeNS
						} else {
							cursor = s.CursorResizeEW
						}
					case e.dragID != "" || e.tableDrag.holding || e.tableColDrag.holding || e.blocks.marquee || e.codeBarDrag != "" || e.codeVBarDrag != "":
						cursor = s.CursorDefault
					case hasCommentBadge:
						cursor = s.CursorPointer
					case hoveredLink || hoveredToggle:
						cursor = s.CursorPointer
					case !e.ReadOnly && e.hoveredNumberedMarker() != nil:
						cursor = s.CursorPointer
					case hoveredEndParagraph:
						cursor = s.CursorPointer
					case !e.ReadOnly && inside && func() bool { _, _, ok := e.tableCellEdgeAt(px, py); return ok }():
						cursor = s.CursorPointer
					case inside && !e.inInlineMathPopover(px, py):
						if cur, ok := e.codeCardCursor(px, py); ok {
							cursor = cur
						} else if e.inSideMargin(px, py) {
							cursor = s.CursorDefault
						}
					}
					if !hasCursor || cursor != lastCursor {
						surface.Style(s.Cursor(cursor))
						hasCursor, lastCursor = true, cursor
					}
					curHeaderShown := headerActive && e.headerShown()
					curCoverHover := headerActive && !e.header.moving && e.hovered(e.header.coverRect, 0)
					return e.updateWebHover(web, anchor) || prevHeaderShown != curHeaderShown ||
						prevCoverHover != curCoverHover ||
						prevBadge != hoveredCommentBadge ||
						prevCommentHover != hoveredCommentID ||
						(e.bookmarks.toggle != nil && prevBookmark != e.hoveredBookmarkID()) ||
						(o.PreviewWiki != nil && (e.wikiHover.open || e.wikiHover.name != "" || (inside && e.wikiAtPoint(px, py) != "")))
				}
				services := c

				handleCanvasInput := canvasinput.Handler(func(ev canvasinput.Event) bool {
					needTreeUpdate := false
					if ev.Kind == canvasinput.PointerMove || ev.Kind == canvasinput.PointerDown || ev.Kind == canvasinput.PointerUp {
						needTreeUpdate = updatePointer(ev.X, ev.Y)
					}
					if e.dragging {
						switch ev.Kind {
						case canvasinput.Scroll:
							e.selectionDrag.manual = true
						case canvasinput.PointerMove:
							e.selectionDrag.manual = false
						}
					}
					handled := e.input(ev, services.Clipboard().Text, services.WriteClipboard, o.OpenLink)
					if !handled && ev.Kind == canvasinput.Scroll && e.scrollVirtualPage(ev) {
						mount.scrollbars.NotifyScroll(ev.DX, ev.DY)
						if o.OnVirtualWheel != nil {
							o.OnVirtualWheel()
						}
						return true
					}
					if handled && ev.Kind == canvasinput.PointerMove && e.dragActive {
						// A drag only changes visual offsets. Avoid re-resolving every
						// embedded file and rebuilding the view for each pointer sample.
						motionFrames.Start()
						surface.Repaint()
					} else if handled {
						e.invalidate()
					} else if ev.Kind == canvasinput.PointerMove {
						if needTreeUpdate {
							e.invalidate()
						} else {
							surface.Repaint()
						}
					}
					return handled
				})
				handleCanvasInput.Keys(surface)
				handleCanvasInput.Gestures(surface)
				handleCanvasInput.PointerEvents(surface)
				winActive := c.WindowActive()
				winHidden := c.WindowHidden()
				ui.Effect(func() {
					inactive := !winActive.Get() || winHidden.Get()
					if e.windowInactive != inactive {
						e.windowInactive = inactive
						if !inactive && e.focused {
							e.lastInput = c.Now()
						}
						surface.Repaint()
					}
				})
				e.bodyContextMenu(surface, o, services.Clipboard().Text, services.WriteClipboard)
				surface.Draw(func(p *ui.Painter, r ui.Rect) {
					// Visible marks this viewport-dependent display list for redraw
					// when it moves, even when the previous viewport was blank.
					p.Visible()
					e.Scroll.paintY = max(0, scroll.LayoutBounds().Y-surface.LayoutBounds().Y)
					e.Scroll.drawingIn = scroll
					defer func() { e.Scroll.drawingIn = ui.Element{} }()
					if len(e.noteSectionRows) == 0 || !e.motion.at.Equal(p.Now()) {
						e.updateMotion(p.Now(), o)
					}
					e.paint(p, r, o.Theme, !e.windowInactive)
				})
				scrollStyled := false
				lastRightReserve := float32(0)
				lastVScroll := false
				contentStyled := false
				lastContentW, lastContentH, lastLeftReserve := float32(0), float32(0), float32(0)
				lastHeight := float32(0)
				tellHeight := func(height float32) {
					if height != lastHeight && o.OnHeight != nil {
						o.OnHeight(height)
					}
					lastHeight = height
				}
				hasPrev := false
				bookmarkScroll := ui.NewSignal(uint64(0))
				lastBookmarkBucket := 0
				lastRowsLaid := uint64(0)
				type layoutTrigger struct {
					rev                    uint64
					reduceMotion           bool
					scrollSize             ui.Size
					windowSize             ui.Size
					paneSize               ui.Size
					scrollX, scrollY       float32
					scrollMaxX, scrollMaxY float32
				}
				ui.Watch(func() layoutTrigger {
					var maxX, maxY float32
					if st := e.Scroll.Track(); st != nil {
						maxX, maxY = st.MaxX(), st.MaxY()
					}
					return layoutTrigger{
						rev:          mount.revision.Get(),
						reduceMotion: c.Preferences().ReduceMotion,
						scrollSize:   scrollSize.Get(),
						windowSize:   windowSize.Get(),
						paneSize:     paneSize.Get(),
						scrollX:      e.Scroll.X(),
						scrollY:      e.Scroll.Y(),
						scrollMaxX:   maxX,
						scrollMaxY:   maxY,
					}
				}, func(in, prev layoutTrigger) {
					if e.dragActive && in.scrollY != prev.scrollY {
						// The pointer stays put during wheel and edge scrolling.
						y := e.pointerWindow.Y - scroll.Bounds().Y
						e.dragScrolling = true
						e.updateBlockDrag(e.dragX, in.scrollY+min(max(y, 0), e.viewport))
						motionFrames.Start()
						surface.Repaint()
					}
					_, _, hasCellRange := e.cellRange()
					hasOpenOverlay := e.web.hover.target.id != "" || e.slashOpen || e.colorOpen || e.menuOpen || e.wiki.open || e.complete.open ||
						e.dbPickerOpen || e.markPop.open || e.selMenuOpen() || e.cellFillOpen || e.annotatePanel ||
						e.wikiHover.open || e.wikiHover.name != "" || e.tableSel.ok || hasCellRange
					pureScroll := hasPrev &&
						in.rev == prev.rev &&
						in.reduceMotion == prev.reduceMotion &&
						in.scrollSize == prev.scrollSize &&
						in.windowSize == prev.windowSize &&
						in.paneSize == prev.paneSize &&
						in.scrollMaxX == prev.scrollMaxX &&
						(in.scrollMaxY == prev.scrollMaxY || e.shouldVirtualize()) &&
						e.ready &&
						!e.resizePending &&
						!e.reveal &&
						e.revealAt == nil &&
						!e.dragging &&
						e.bookmarks.reveal == "" &&
						!hasOpenOverlay
					hasPrev = true
					if pureScroll {
						if e.hasDBEmbeds || e.hasMediaEmbeds || len(e.laidSlots) > 0 {
							e.materializeViewport(o) // which changes the height below
						}
						if e.shouldVirtualize() && o.Theme != nil {
							e.ensureVisibleShaped(40, o.Theme)
							e.trimShapeCache(e.virtualWindow())
							height := e.scrollContentHeight(o.Footer != nil)
							e.outlineState.scrollMax = max(0, height-e.viewport)
							tellHeight(height)
							targetH := max(height, e.viewport)
							if abs32(targetH-lastContentH) >= 0.5 {
								lastContentH = targetH
								content.Style(s.Width(o.Width), s.Height(targetH), s.MarginStart(leftReserve))
								surface.Style(s.Width(o.Width), s.Height(targetH))
							}
						}
						if e.rowsLaid != lastRowsLaid {
							lastRowsLaid = e.rowsLaid
							layoutUpdate.Set(layoutUpdate.Peek() + 1)
						}
						if e.syncViewportImages(o) {
							surface.Repaint()
						}
						if len(e.bookmarks.marks) > 0 {
							bucket := int(in.scrollY / 400)
							if bucket != lastBookmarkBucket {
								lastBookmarkBucket = bucket
								bookmarkScroll.Set(bookmarkScroll.Peek() + 1)
							}
						}
						return
					}
					e.reduceMotion = in.reduceMotion
					e.viewport = in.scrollSize.Height
					if e.viewport <= 0 {
						e.viewport = in.windowSize.Height
					}
					paneWidth = mount.options.Width
					if size := in.paneSize; size.Width > 0 {
						paneWidth = size.Width
					}
					o.Width, o.Resizing = paneWidth, mount.options.Resizing
					o.Outline, o.OutlineWidth = mount.options.Outline, mount.options.OutlineWidth
					reserve = e.outlineReserve(o)
					leftReserve, rightReserve = reserve, 0
					if e.outlineState.right {
						leftReserve, rightReserve = 0, reserve
					}
					o.Width -= reserve
					if reserve != e.outlineState.target || e.outlineState.resizing {
						o.Resizing = true
					}
					minimapRoom = e.minimapReserve(o)
					o.Width -= minimapRoom
					if !scrollStyled || rightReserve != lastRightReserve || (minimapRoom == 0) != lastVScroll {
						scrollStyled = true
						lastRightReserve = rightReserve
						lastVScroll = minimapRoom == 0
						scroll.Style(s.MarginEnd(rightReserve))
					}
					geometry.Set([5]float32{paneWidth, reserve, leftReserve, rightReserve, minimapRoom})
					e.scrollBounds = scroll.Bounds()
					e.surfaceReserve = leftReserve
					opts := o
					// Native window drags do not go through a split divider or the host's
					// panel animation. Detect them here, including in detached windows.
					if e.windowResize.active(e.updateAfter) {
						e.windowResize.pending = true
						opts.Resizing = true
					}
					if p, ok := e.pendingImagePair(); ok && (e.Caret <= p.start || e.Caret > p.end) {
						e.compileTypedImage(p.end + 1)
					}
					e.promoteIdleNoteSection()
					e.sync()
					if e.imageCaptionID != "" && e.Engine.LeafAt(e.Caret).Block.ID != e.imageCaptionID {
						e.imageCaptionID, e.ready = "", false
					}

					e.revealCaret()
					e.watchSourcePreview()
					e.watchMath()
					e.watchMermaid()
					e.watchInline()
					e.layoutForView(opts)
					e.holdMermaidSource()
					if e.dragCardHeight > 0 {
						// The first move may already be over a newly exposed row.
						e.updateBlockDrag(e.dragX, e.Scroll.Y()+e.dragViewportY)
					}

					e.pruneBlocks()
					e.announceBlocks()
					e.watchSlash()
					e.watchWiki(o.WikiSuggest, o.WikiHeadingSuggest)
					e.watchComplete(c.Now(), o.EmojiSuggest, o.WikiSuggest)
					e.watchCalc()
					if e.viewport > 0 {
						height := e.scrollContentHeight(o.Footer != nil)
						e.outlineState.scrollMax = max(0, max(height, e.viewport)-e.viewport)
					}
					if e.shouldVirtualize() && o.Theme != nil {
						e.ensureVisibleShaped(40, o.Theme)
						e.trimShapeCache(e.virtualWindow())
					}
					if e.revealAt != nil && e.viewport > 0 {
						e.revealCodeOffsetV(e.revealAt.Start)
						// A find match scrolls to a third of the way down the page.
						if r, _, ok := e.BoundsForRange(*e.revealAt); ok && (r.Y < e.Scroll.Y()+20 || r.Y+r.H > e.Scroll.Y()+e.viewport-32) {
							e.glideScrollTo(max(0, r.Y-e.viewport/3), 0.055)
						}
						e.revealAt = nil
					} else if e.revealAt != nil {

						e.updateAfter(0)
					}
					if e.reveal && e.viewport > 0 {
						e.revealCodeCaret()
						e.revealCodeOffsetV(e.Caret)
					}
					if e.reveal && e.viewport > 0 && e.typewriter {
						// The caret's line stays in the middle of the page.
						if r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: e.Caret, End: e.Caret}); ok {
							e.glideScrollTo(max(0, r.Y+r.H/2-e.viewport/2), 0.050)
						}
						e.reveal = false
					}
					if e.reveal && e.viewport > 0 {
						r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: e.Caret, End: e.Caret})
						if ok {
							margin := e.caretTopMargin()
							if r.Y < e.Scroll.Y()+margin {
								e.glideScrollTo(max(0, r.Y-margin), 0.042)
							} else if r.Y+r.H > e.Scroll.Y()+e.viewport-32 {
								e.glideScrollTo(max(0, r.Y+r.H-e.viewport+32), 0.042)
							}
						}
						e.reveal = false
					}

					e.stepSelectionDrag(scroll, leftReserve)
					e.syncViewportImages(o)
					height := e.scrollContentHeight(o.Footer != nil)
					e.outlineState.scrollMax = max(0, height-e.viewport)
					tellHeight(height)
					e.revealPending()
					e.runPendingScroll()
					targetH := max(height, e.viewport)
					if !contentStyled || o.Width != lastContentW || targetH != lastContentH || leftReserve != lastLeftReserve {
						contentStyled = true
						lastContentW, lastContentH, lastLeftReserve = o.Width, targetH, leftReserve
						content.Style(s.Width(o.Width), s.Height(targetH), s.MarginStart(leftReserve))
						surface.Style(s.Width(o.Width), s.Height(targetH))
					}
					surface.Repaint()
					lastBookmarkBucket = int(in.scrollY / 400)
					e.watchWikiPreview(o.PreviewWiki)
					e.watchWebLink()
					if len(e.noteSectionRows) > 0 || e.hasDBEmbeds {
						e.updateMotion(c.Now(), o)
						if e.motion.moving {
							motionFrames.Start()
						}
					}
					layoutUpdate.Set(layoutUpdate.Peek() + 1)
				})
				gripItems := ui.NewSignalFunc([]embedGrip(nil), func(a, b []embedGrip) bool { return len(a) == 0 && len(b) == 0 })
				type starterState struct {
					visible, files   bool
					top, left, width float32
				}
				ui.DynamicOn(func() starterState {
					layoutUpdate.Get()
					return starterState{!e.ReadOnly && !e.compactCardMode() && e.Blank() && e.mark == nil && !e.slashOpen, e.dropFiles != nil, e.contentEnd, e.padding, e.bodyWidth()}
				}, func(v starterState) {
					if v.visible {
						e.starter()
					}
				})
				type headerControls struct {
					visible, coverHover, moving, editable, fm, movable, picCover, dark bool
					accent                                                             s.Color
					icon, cover                                                        ui.Rect
					left, right                                                        float32
				}
				ui.DynamicOn(func() headerControls {
					layoutUpdate.Get()
					h := &e.header
					t := c.Theme()
					picCover := e.Doc.Cover != "" && !strings.HasPrefix(e.Doc.Cover, "gradient:") && h.coverRes.HasVisual()
					return headerControls{e.headerShown(), !h.moving && (e.hovered(h.coverRect, 0) || h.coverOpen), h.moving, !e.ReadOnly, !e.hideFrontmatter && e.Doc.Frontmatter == "" && !h.fmEditing, h.coverMovable(), picCover, t != nil && t.Dark, e.page.MenuAccent, h.iconRect, h.coverRect, e.padding, e.rightPadding}
				}, func(v headerControls) {
					if v.editable || v.picCover {
						e.headerControls(surface, o)
					}
				})
				e.noteSectionControls(&o, layoutUpdate, sectionTick)
				e.mountDatabaseControls(&o, layoutUpdate, sectionTick, gripItems)
				e.bookmarkMarks(layoutUpdate, bookmarkScroll, sectionTick)
				if o.Header != nil {
					hdr := ui.Column().Key("page-header-slot").Style(s.Position(s.Absolute),
						s.Left(func() float32 { layoutUpdate.Get(); return e.padding }),
						s.Top(2),
						s.Width(func() float32 { layoutUpdate.Get(); return e.bodyWidth() })).Children(func() {
						o.Header()
					})
					hSize := hdr.Size()
					ui.Watch(func() float32 { return hSize.Get().Height }, func(h, _ float32) {
						if abs32(h-e.headerSlotH) >= 0.5 {
							e.headerSlotH = h
							e.updateAfter(0)
						}
					})
				} else if e.headerSlotH != 0 {
					e.headerSlotH = 0
				}
				if o.Footer != nil {
					footer := ui.Column().Key("page-footer").Style(s.Position(s.Absolute),
						s.Left(func() float32 { layoutUpdate.Get(); return e.padding }),
						s.Top(func() float32 { layoutUpdate.Get(); return e.footerTop() }),
						s.Width(func() float32 { layoutUpdate.Get(); return e.bodyWidth() })).Children(func() {
						o.Footer()
					})
					size := footer.Size()
					ui.Watch(func() float32 { return size.Get().Height }, func(h, _ float32) {
						if h != e.footerH {
							e.footerH = h
							e.updateAfter(0)
						}
					})
				}
				type metadataState struct {
					bounds                             ui.Rect
					bar, zoom                          float32
					editing, collapsed, locked, hidden bool
					content                            string
					copied                             bool
				}
				ui.DynamicOn(func() metadataState {
					layoutUpdate.Get()
					h := &e.header
					return metadataState{h.fmRect, h.fmBarH, e.zoomFactor(), h.fmEditing, h.fmCollapsed, e.ReadOnly, e.hideFrontmatter, e.Doc.Frontmatter, !h.fmCopiedAt.IsZero() && c.Now().Sub(h.fmCopiedAt) < 1500*time.Millisecond}
				}, func(metadataState) { e.frontmatterControls() })
				e.imageControls(surface, &o)
				e.mountSlotControls(layoutUpdate)
				e.mountEmbeddedControls(o, mount, layoutUpdate)
				e.mountEmbedGrips(gripItems)
			})
		})
		if !e.disableFind {
			ui.DynamicOn(func() bool { layoutUpdate.Get(); return e.find.open }, func(bool) { e.findShortcuts() })
			ui.DynamicOn(func() [3]bool {
				layoutUpdate.Get()
				return [3]bool{e.find.open, e.find.replace, e.ReadOnly}
			}, func([3]bool) {
				e.findBox(func() float32 { layoutUpdate.Get(); return paneSize.Get().Width })
			})
		}
		ui.DynamicOn(func() [4]float32 {
			layoutUpdate.Get()
			geometry.Get()
			hide := float32(0)
			if e.outlineState.right && e.outlineState.mode == outlineFloating && e.outlineState.floating {
				hide = 1
			}
			return [4]float32{rightReserve, e.minimap.room, e.viewport, hide}
		}, func([4]float32) { e.minimapView(pane, o.Theme, rightReserve) })
		type outlinePanel struct {
			mode               outlineMode
			floating, right    bool
			height, top, width float32
			paneWidth, reserve float32
		}
		ui.DynamicOn(func() outlinePanel {
			layoutUpdate.Get()
			s := &e.outlineState
			return outlinePanel{s.mode, s.floating, s.right, e.viewport, s.buttonTop, s.width, paneWidth, reserve}
		}, func(panel outlinePanel) {
			e.outlineView(panel.reserve, panel.paneWidth, func() {
				// Update the entries inside the mounted scroll view. Replacing the
				// panel here would replay its fade-in on every heading or bookmark edit.
				type entries struct {
					rev, marks         uint64
					metrics            outlineMetrics
					count              int
					dragging, renaming string
					readOnly           bool
				}
				ui.DynamicOn(func() entries {
					layoutUpdate.Get()
					s := &e.outlineState
					return entries{s.version, mount.options.BookmarkGeneration, s.metrics, len(e.outline), s.dragging, e.bookmarks.renaming, e.ReadOnly}
				}, func(entries) { e.outlineRows() })
			})
		})
		type countBadge struct {
			enabled          bool
			offset           float32
			words, goal      int
			selStart, selEnd int
			selRevision      uint64
		}
		ui.DynamicOn(func() countBadge {
			layoutUpdate.Get()
			geometry.Get()
			if !o.ShowWordBadge {
				return countBadge{}
			}
			var selStart, selEnd int
			var selRev uint64
			if e.Anchor != e.Caret {
				selStart, selEnd, selRev = e.Anchor, e.Caret, e.Revision()
			}
			return countBadge{true, rightReserve + minimapRoom, e.wordCount(), e.Doc.Goal, selStart, selEnd, selRev}
		}, func(badge countBadge) {
			if badge.enabled {
				e.wordCornerBadge(badge.offset)
			}
		})
		mount.scrollbars = uiscroll.Attach(scroll, uiscroll.Options{
			Vertical:   true,
			Horizontal: true,
			Track:      e.Scroll.Track(),
			InsetsFn: func() s.Edges {
				g := geometry.Get()
				return s.Edges{Right: g[3] + g[4]}
			},
			VerticalEnabledFn: func() bool {
				return geometry.Get()[4] == 0
			},
		})
		ui.DynamicOn(func() bool {
			layoutUpdate.Get()
			geometry.Get()
			s := &e.outlineState
			return s.mode == outlineBeside && s.open && s.setWidth != nil
		}, func(shown bool) {
			if shown {
				e.outlineResizeHandle(func() float32 { return geometry.Get()[0] }, func() float32 { return geometry.Get()[1] })
			}
		})

	})
	for _, modal := range []struct {
		open func() bool
		view func()
	}{
		{func() bool { return e.imageViewer.open }, e.imagePreview},
		{func() bool { return e.mermaidViewer.open }, e.mermaidPreview},
		{func() bool { return e.listNumOpen }, func() { e.listNumPopover(surface) }},
		{func() bool { return e.linkOpen }, func() { e.linkPopover(surface) }},
	} {
		ui.DynamicOn(func() bool { layoutUpdate.Get(); return modal.open() }, func(bool) { modal.view() })
	}
	type langPickerState struct {
		open bool
		id   string
	}
	ui.DynamicOn(func() langPickerState {
		layoutUpdate.Get()
		if e.ReadOnly || !e.langOpen || e.langID == "" {
			return langPickerState{}
		}
		return langPickerState{open: true, id: e.langID}
	}, func(st langPickerState) {
		if st.open {
			e.codeLanguagePopover(surface)
		}
	})
	type headerPopup struct {
		icon, cover        string
		pos                ui.Rect
		coverHeight, right float32
	}
	ui.DynamicOn(func() headerPopup {
		layoutUpdate.Get()
		if e.ReadOnly || !(e.header.iconOpen || e.header.coverOpen) {
			return headerPopup{}
		}
		state := headerPopup{pos: surface.Bounds(), coverHeight: e.header.coverRect.H, right: e.rightPadding}
		if e.header.iconOpen {
			state.icon = e.Doc.Icon
		}
		if e.header.coverOpen {
			state.cover = e.Doc.Cover
		}
		return state
	}, func(state headerPopup) {
		if state.icon != "" || state.cover != "" {
			e.headerPopups(surface)
		}
	})
	type blockMenuState struct {
		id, sub  string
		selected int
		bounds   ui.Rect
		window   ui.Size
		revision uint64
	}
	ui.DynamicOn(func() blockMenuState {
		layoutUpdate.Get()
		if e.ReadOnly || !e.menuOpen {
			return blockMenuState{}
		}
		return blockMenuState{e.menuID, e.menuSub, len(e.blocks.ids), e.surfaceBounds(surface), c.Size().Get(), e.Revision()}
	}, func(state blockMenuState) {
		if state.id != "" {
			e.blockMenu(surface)
		}
	})
	type popupState struct {
		rev    uint64
		bounds ui.Rect
	}
	ui.DynamicOn(func() popupState {
		rev := layoutUpdate.Get()
		sel := e.Selection().Range
		hasPopup := !e.ReadOnly && (e.slashOpen || e.colorOpen || e.wiki.open || e.complete.open || e.calc.open || e.dbPickerOpen || e.markPop.open || e.selMenuOpen() || ((e.focused || e.ctxMenuOpen) && sel.Start != sel.End))
		if !hasPopup {
			return popupState{}
		}
		return popupState{rev: rev, bounds: e.surfaceBounds(surface)}
	}, func(st popupState) {
		if st.rev == 0 {
			return
		}
		e.popups(surface)
		e.wikiMenu(surface)
		e.completeMenu(surface)
		e.calcPopover(surface)
		e.databasePickerControl(surface, o)
	})
	// Preserve input focus and pointer capture while a custom color is edited.
	type colorMenuState struct {
		panel  *inlineColorPanel
		picker *inlinePicker
		rev    uint64
	}
	ui.DynamicOn(func() colorMenuState {
		rev := layoutUpdate.Get()
		p := e.colors
		if p == nil {
			return colorMenuState{}
		}
		if !e.colorTargetActive(p.target) {
			e.colors = nil
			return colorMenuState{}
		}
		if p.picker != nil {
			rev = 0
		}
		return colorMenuState{p, p.picker, rev}
	}, func(st colorMenuState) {
		if st.panel != nil {
			st.panel.menu(surface, layoutUpdate)
		}
	})
	ui.DynamicOn(func() tableToolbarKey {
		layoutUpdate.Get()
		return e.tableToolbarState()
	}, func(st tableToolbarKey) {
		e.tableToolbar(surface, layoutUpdate, st)
	})
	// Keep the preview button mounted between press and release. Entering
	// the panel invalidates the editor, even though the preview hasn't changed.
	ui.DynamicOn(func() wikiPreviewPanel {
		layoutUpdate.Get()
		return e.wikiPreviewPanel(surface)
	}, e.wikiPreview)
	ui.DynamicOn(func() linkPanel { layoutUpdate.Get(); return e.webPanel(surface) }, e.drawWebPanel)
	ui.DynamicOn(func() string { layoutUpdate.Get(); return e.boardModalID }, func(string) { e.boardModalView(o) })
	ui.DynamicOn(func() string { layoutUpdate.Get(); return e.pdfModalID }, func(string) { e.pdfModalView(o) })
	ui.DynamicOn(func() string { layoutUpdate.Get(); return e.bookModalID }, func(string) { e.bookModalView(o) })
	return pane
}

// footerTop is where the host's footer goes: below the last block, and
// the starter when it shows.
// compactCardMode reports whether the editor is embedded inside a compact,
// headerless card container (such as the Library card detail column) where
// full-page bottom breathing room (140 DIP) and starter prompt room would
// create awkward empty space at the end of the scroll view.
func (e *Editor) compactCardMode() bool {
	return e.compactMargins && e.hideHeader
}

func (e *Editor) bottomMargin() float32 {
	if e.compactCardMode() {
		return 10
	}
	return pageBottom
}

func (e *Editor) footerTop() float32 {
	if e.compactCardMode() {
		return e.contentEnd + 10
	}
	top := e.contentEnd + 40
	if e.laidBlank {
		top += starterRoom
	}
	return top
}

// surfaceBounds returns the writing surface's window-space bounds adjusted for
// the current frame's Scroll.Y and outline reserve, avoiding a one-frame lag
// when popovers open or reposition on the same frame the editor scrolls.
func (e *Editor) surfaceBounds(surface ui.Element) ui.Rect {
	b := surface.Bounds()
	if e.scrollBounds.H > 0 {
		sy := min(max(0, e.Scroll.Y()), e.outlineState.scrollMax)
		b.X = e.scrollBounds.X + e.surfaceReserve
		b.Y = e.scrollBounds.Y - sy
		if b.W == 0 {
			b.W = e.width
		}
	}
	return b
}

func clampPageZoom(z float32) float32 {
	if math.IsNaN(float64(z)) || math.IsInf(float64(z), 0) || z <= 0 {
		return 1
	}
	if z < 0.5 {
		return 0.5
	}
	if z > 2.0 {
		return 2.0
	}
	return float32(math.Round(float64(z)*100)) / 100
}

func (e *Editor) zoomFactor() float32 {
	if e.printing && !e.noteSectionChild || e.mapTablePreview || e.pageZoom <= 0 {
		return 1
	}
	return clampPageZoom(e.pageZoom)
}

// HasZoomModal reports whether an overlay or active embedded surface with its
// own zoom controls (image lightbox, Mermaid viewer, or interactive embedded
// PDF/book/whiteboard) is open.
func (e *Editor) HasZoomModal() bool {
	return e.HasFullscreenModal() || e.boardEditing != "" || e.pdfBrowsing != ""
}

// HasFullscreenModal reports whether an editor-owned full-window modal or
// lightbox (web link editor, image viewer, image cropper, Mermaid preview, or fullscreen
// embedded whiteboard/PDF/book modal) covers the window chrome.
func (e *Editor) HasFullscreenModal() bool {
	return e.webLinkDialogOpen() || e.imageViewer.open || e.mermaidViewer.open ||
		e.boardModalID != "" || e.pdfModalID != "" || e.bookModalID != ""
}

func (e *Editor) layout(o Options) {
	e.suspended = false
	if o.Theme != nil {
		e.page = pageOf(o.Page, o.Theme)
	}
	e.collectNotes()
	if o.LoadImage != nil {
		e.loadImage = o.LoadImage
	}
	e.probeImage = o.ProbeImage
	e.loadRawImage = o.LoadRawImage
	e.readingSize, e.readingLine, e.fontFamily = o.FontSize, o.LineHeight, o.FontFamily
	e.latinFontFamily = o.LatinFontFamily
	e.latinXHeightRatio = o.LatinXHeightRatio
	e.codeFontFamily = o.CodeFontFamily
	e.fontRevision = o.FontRevision
	e.noVisualAutoSpace, e.noSmartWrap, e.paragraphIndent = o.NoVisualAutoSpace, o.NoSmartWrap, o.ParagraphIndent
	e.compactMargins, e.hideHeader = o.CompactMargins, o.HideHeader
	e.pdfBodyFont, e.pdfBodyLatinFont, e.pdfCodeFont = o.PDFBodyFont, o.PDFBodyLatinFont, o.PDFCodeFont
	e.staticPreview = o.StaticPreviewHeight > 0
	e.pageZoom = clampPageZoom(o.Zoom)
	if e.typingBlockID != "" {
		if e.ReadOnly || e.printing || !e.focused || e.Engine.LeafAt(e.Caret).Block == nil || e.Engine.LeafAt(e.Caret).Block.ID != e.typingBlockID {
			e.typingBlockID = ""
		}
	}
	z := e.zoomFactor()
	e.setSlots(o.Slots)
	defer func() {
		e.laidInline, e.laidEscape, e.laidTypingBlock = e.inlineEditing, e.showingEscape(), e.typingBlockID
	}()
	pageKey := layoutPageKey{
		has:               true,
		page:              e.page,
		fontSize:          o.FontSize,
		lineHeight:        o.LineHeight,
		fontFamily:        o.FontFamily,
		latinFontFamily:   o.LatinFontFamily,
		latinXHeightRatio: o.LatinXHeightRatio,
		codeFontFamily:    o.CodeFontFamily,
		fontRevision:      o.FontRevision,
		column:            o.Column,
		zoom:              z,
		fullWidth:         o.FullWidth,
		noteKey:           e.noteKey(),
		codeNoWrap:        e.codeNoWrap,
		noVisualAutoSpace: o.NoVisualAutoSpace,
		noSmartWrap:       o.NoSmartWrap,
		paragraphIndent:   o.ParagraphIndent,
		codeMaxHeight:     o.CodeMaxHeight,
		imageMaxHeight:    o.ImageMaxHeight,
		compactMargins:    o.CompactMargins,
		hideHeader:        o.HideHeader,
		cardDigest:        e.cardDigest,
		cardExpanded:      e.cardExpanded,
	}
	finishResize := e.resizePending && (!o.Resizing || e.resizeBatch)
	refreshResize := e.resizePending && e.resizeScroll != e.Scroll.Y()
	zoomChanged := e.laidPage.has && e.laidPage.zoom != pageKey.zoom
	slotsSame, slotsHeightsOnly := e.classifySlotChange(o)
	anchor := resizeAnchor{}
	if e.resizePending || o.Resizing || zoomChanged {
		anchor = e.resizeAnchor()
	} else if !slotsSame && e.ready && e.Scroll.Y() > 0 {
		anchor = e.materializeAnchor()
	}
	pageSame := sameLayoutPageKey(e.laidPage, pageKey)
	findKey := ""
	if e.find.open {
		findKey = e.find.query
	}
	// A forced layout already reloads each section. Probing the same
	// files first doubles the I/O on every card size change.
	embedStale := e.ready && e.noteSectionsStale() || e.boardsStale()
	e.followBoards()
	if !embedStale && e.loadPDF != nil && len(e.embedPDFs) > 0 {
		for url, cached := range e.embedPDFs {
			if _, rev, err := e.loadPDF(url); err == nil && rev != cached.rev {
				embedStale = true
				break
			}
		}
	}
	if !embedStale && e.loadBook != nil && len(e.embedBooks) > 0 {
		for url, cached := range e.embedBooks {
			if _, rev, err := e.loadBook(url); err == nil && rev != cached.rev {
				embedStale = true
				break
			}
		}
	}
	fmKey := e.frontmatterLayoutState(o)
	headerSlotH := float32(0)
	if o.Header != nil {
		headerSlotH = e.headerSlotH
	}
	same := !finishResize && !refreshResize && !embedStale && e.ready && e.width == o.Width && e.cacheTheme == *o.Theme && pageSame && e.laidFM == fmKey && e.laidHeaderSlotH == headerSlotH && e.laidMath == e.mathEditing && e.laidMermaid == e.mermaidEditing && e.laidBoard == e.boardEditing && e.laidModalBoard == e.boardModalID && e.laidPDF == e.pdfBrowsing && e.laidModalPDF == e.pdfModalID && e.laidBook == e.bookBrowsing && e.laidModalBook == e.bookModalID && e.laidFindKey == findKey && e.laidInline == e.inlineEditing && maps.Equal(e.laidNotes, e.changes.Notes) && e.layoutInputs.own == e.changes.Numbers
	sameTyping := e.laidTypingBlock == e.typingBlockID
	canRelayoutTyping := sameTyping || e.laidTypingBlock == ""
	line := e.activeEscapeLine()
	if line != e.laidEscapeLine {
		same = false
		e.laidEscapeLine = line
	}
	if same && slotsSame && sameTyping && e.cacheRevision == e.Revision() && e.laidEscape == e.showingEscape() {
		return
	}
	if same && slotsHeightsOnly && sameTyping && e.cacheRevision == e.Revision() && e.laidEscape == e.showingEscape() {
		if e.relayoutSlots(o) {
			return
		}
	}
	if same && slotsSame && canRelayoutTyping && e.relayoutText(o) {
		e.cacheRevision = e.Revision()
		return
	}
	if e.cacheTheme != *o.Theme || !pageSame {
		clear(e.cache)
		clear(e.heightHints)
		clear(e.mathGlyphs)
		clear(e.maths)
		clear(e.tableWidths)
		clear(e.mermaidLayouts)
		clear(e.mermaids)
		clear(e.boardScenes)
		clear(e.codeLex)
		clear(e.spaceWidths)
		clear(e.uiTextCache)
		clear(e.codeLineStarts)
		pageKey.page = clonePage(e.page)
	} else {
		pageKey.page = e.laidPage.page
	}
	wasReady := e.ready
	if !e.ready {
		e.Engine.InvalidateIndex()
	}
	inputs := &e.layoutInputs
	inputs.refresh(e.Engine, e.ready, e.changes.Numbers)
	e.resizePending = false
	e.resizeScroll = e.Scroll.Y()
	e.ready, e.width, e.cacheRevision, e.cacheTheme, e.laidPage = true, o.Width, e.Revision(), *o.Theme, pageKey
	e.laidFM = fmKey
	e.laidNotes = e.changes.Notes
	e.laidHeaderSlotH = headerSlotH
	e.laidMath = e.mathEditing
	e.laidMermaid = e.mermaidEditing
	e.laidBoard = e.boardEditing
	e.laidModalBoard = e.boardModalID
	e.laidPDF = e.pdfBrowsing
	e.laidModalPDF = e.pdfModalID
	e.laidBook = e.bookBrowsing
	e.laidModalBook = e.bookModalID
	e.laidFindKey = findKey
	// The text column is 820 wide unless the reader picked another,
	// or FullWidth spans the viewport keeping only the side gutters.
	// Zooming in grows the column proportionally up to the viewport width
	// so enlarged headings, tables and code remain spacious without overflowing.
	baseSize := float32(16)
	if o.FontSize >= 12 && o.FontSize <= 28 {
		baseSize = o.FontSize
	}
	e.column = columnWidth(o.Column) * (baseSize / 16)
	if !o.FullWidth && z > 1 {
		e.column *= z
	}
	var centerPad float32
	if o.FullWidth {
		e.column = max(80, o.Width)
		centerPad = 0
	} else {
		centerPad = (o.Width - e.column) / 2
	}
	if e.noteSectionChild {
		e.padding = sectionInsetX
		e.rightPadding = sectionInsetX
	} else if e.printing {
		e.padding = max(46, centerPad)
		e.rightPadding = e.padding
	} else if o.CompactMargins && o.HideHeader {
		e.padding = max(4, centerPad)
		e.rightPadding = max(uiscroll.Gutter+4, centerPad)
	} else if o.CompactMargins {
		e.padding = max(24, centerPad)
		e.rightPadding = max(24, centerPad)
	} else {
		e.padding = max(80, centerPad)
		minRight := min(float32(46), max(24, o.Width*0.12))
		// Reserve the right bookmark, grip and add button before a size
		// change so pairing cards never reflows the whole document.
		const cardMargin = 12 + bookmarkMark + 6 + marginBtnStep + marginBtnSize + uiscroll.Gutter
		if e.loadNoteSection != nil && centerPad < cardMargin && o.Width-e.padding-minRight >= cardPairMinWidth {
			for _, b := range e.Doc.Blocks {
				if b.Kind == "image" && wiki.IsCardEmbedRef(b.URL) {
					minRight = cardMargin
					break
				}
			}
		}
		e.rightPadding = max(minRight, centerPad)
	}
	width := e.bodyWidth()
	clear(e.rows)
	clear(e.decorations)
	clear(e.handles)
	clear(e.resizers)
	clear(e.embedBoards)
	e.rows = e.rows[:0]
	e.decorations = e.decorations[:0]
	e.handles = e.handles[:0]
	e.resizers = e.resizers[:0]
	e.hasColumnResizers = false
	e.hasLayoutImages = false
	e.hasDBEmbeds = false
	e.hasMediaEmbeds = false
	hidden, foldable := inputs.hidden, inputs.foldable
	if e.printing {
		hidden = nil
	}
	wantLazyY := e.shouldVirtualize()
	if cap(e.rows) == 0 && wantLazyY && len(hidden) == 0 {
		// Lazy shaping still records geometry for offscreen leaves. Allocate
		// that space once instead of copying increasingly large row slices.
		e.rows = make([]row, 0, e.Engine.LeafCount())
	}
	reindexed := !wasReady
	leafOf := func(id string) document.Leaf {
		if l, ok := e.Engine.LeafByID(id); ok {
			return l
		}
		if !reindexed {
			reindexed = true
			e.Engine.InvalidateIndex()
			if l, ok := e.Engine.LeafByID(id); ok {
				return l
			}
		}
		return document.Leaf{}
	}
	blockLayout := e.blockLayouter(o, leafOf, hidden, false)
	y := e.layoutHeader(o)
	anchorPlaced := false
	e.outline = e.outline[:0]
	e.foldButtons = e.foldButtons[:0]
	e.handleEnds = e.handleEnds[:0]
	e.laidSlots = e.laidSlots[:0]
	clear(e.rowNotes)
	slotGroups := e.buildSlotGroups(o)
	for i := 0; i < len(e.Doc.Blocks); i++ {
		b := e.Doc.Blocks[i]
		if hidden[b.ID] != "" {
			continue
		}
		if e.printing && b.Kind == "raw" && isHTMLCommentBlock(b.Text()) {
			continue
		}
		e.emitSlotsBefore(slotGroups, b.ID, &y, z)
		// Lay out two consecutive compact knowledge card embeds side by side
		// ONLY when the user explicitly paired them via manual drag (pair=1);
		// a lone or unpaired compact card sits at half-width on its own row.
		if !e.noteSectionChild && width >= cardPairMinWidth && e.compactCardEmbedAt(b) {
			colW := (width - cardPairGap) / 2
			nextIdx := -1
			for j := i + 1; j < len(e.Doc.Blocks); j++ {
				nb := e.Doc.Blocks[j]
				if hidden[nb.ID] != "" {
					continue
				}
				if e.printing && nb.Kind == "raw" && isHTMLCommentBlock(nb.Text()) {
					continue
				}
				if len(slotGroups[nb.ID]) == 0 && e.compactCardEmbedAt(nb) && hasCardPairLabel(nb.Text()) {
					nextIdx = j
				}
				break
			}
			start1 := len(e.rows)
			if b.ID == anchor.id && len(b.Children) == 0 {
				e.Scroll.SetY(max(0, y+anchor.offset))
				anchorPlaced = true
			}
			bx1 := e.padding
			if nextIdx < 0 {
				bx1 = e.compactCardX(b, width)
			}
			h1 := blockLayout(b, bx1, y, colW)
			rowH := h1
			var start2 int
			var nb *document.Block
			if nextIdx >= 0 {
				nb = e.Doc.Blocks[nextIdx]
				start2 = len(e.rows)
				if nb.ID == anchor.id && len(nb.Children) == 0 {
					e.Scroll.SetY(max(0, y+anchor.offset))
					anchorPlaced = true
				}
				h2 := blockLayout(nb, e.padding+colW+cardPairGap, y, colW)
				rowH = max(h1, h2)
				if start1 < len(e.rows) {
					e.rows[start1].rect.H = rowH
				}
				if start2 < len(e.rows) {
					e.rows[start2].rect.H = rowH
				}
			}
			if (b.ID == anchor.id || (nb != nil && nb.ID == anchor.id)) && anchorPlaced {
				e.Scroll.SetY(max(0, y+min(anchor.offset, max(0, rowH-1))))
			}
			hy1 := y + 2
			if start1 < len(e.rows) {
				hy1 = e.blockHandleY(y, e.rows[start1])
			}
			e.handles = append(e.handles, blockHandle{
				id:    b.ID,
				index: i,
				rect:  ui.Rect{X: bx1 - 28, Y: hy1, W: marginBtnSize, H: marginBtnSize},
				top:   y,
			})
			if wantLazyY {
				endRow1 := len(e.rows)
				if nb != nil {
					endRow1 = start2
				}
				e.handleEnds = append(e.handleEnds, blockSliceEnd{
					rowEnd:  endRow1,
					decEnd:  len(e.decorations),
					resEnd:  len(e.resizers),
					foldEnd: len(e.foldButtons),
					outEnd:  len(e.outline),
				})
			}
			if nb != nil {
				e.handles[len(e.handles)-1].pairSide = -1
				hy2 := y + 2
				if start2 < len(e.rows) {
					hy2 = e.blockHandleY(y, e.rows[start2])
				}
				// Place the right paired card's handle to the right of the
				// bookmark icon with the same 6px spacing as the left margin.
				rightHandleX := e.width - e.rightPadding + 12 + bookmarkMark + 6
				e.handles = append(e.handles, blockHandle{
					id:       nb.ID,
					pairSide: 1,
					index:    nextIdx,
					rect:     ui.Rect{X: rightHandleX, Y: hy2, W: marginBtnSize, H: marginBtnSize},
					top:      y,
				})
				if wantLazyY {
					e.handleEnds = append(e.handleEnds, blockSliceEnd{
						rowEnd:  len(e.rows),
						decEnd:  len(e.decorations),
						resEnd:  len(e.resizers),
						foldEnd: len(e.foldButtons),
						outEnd:  len(e.outline),
					})
				}
				i = nextIdx
			}
			y += rowH
			continue
		}
		start := len(e.rows)
		if b.ID == anchor.id && len(b.Children) == 0 {
			// Place a top-level reading anchor before shaping the viewport.
			// Otherwise a large width change first shapes around the old
			// absolute offset and needs another whole layout after restoring it.
			e.Scroll.SetY(max(0, y+anchor.offset))
			anchorPlaced = true
		}
		bx, bw := e.padding, width
		if b.Kind == "table" {
			bx, bw = e.tableSpan(b, o.Width, width)
		}
		h := blockLayout(b, bx, y, bw)
		if b.ID == anchor.id && anchorPlaced {
			e.Scroll.SetY(max(0, y+min(anchor.offset, max(0, h-1))))
		}
		// The handle sits beside the block's first line.
		hy := y + 2
		if start < len(e.rows) {
			hy = e.blockHandleY(y, e.rows[start])
		}
		hx := e.padding - 28
		if b.Kind == "table" {
			// A table's handle sits left of its column bar, clear of the
			// row bar.
			hx, hy = bx-48, y+22-21
		}
		if (foldable[b.ID] && b.Kind != "code") || b.Kind == "heading" {
			// The fold triangle (or heading H1..H6 badge) sits just left of the
			// block; the handle further out. All margin controls share one
			// 22x22 cube size so hover/active backgrounds match cleanly.
			fx := e.padding - 25
			w := marginBtnSize
			tri := marginBtnSize
			fy := hy
			headingLevel := 0
			canFold := foldable[b.ID] && b.Kind != "code"
			if b.Kind == "heading" {
				headingLevel = max(1, min(6, b.Level))
			}
			if isList(b.Kind) {
				fx += float32(b.Indent) * 24 * z
			}
			if b.Kind == "toggle" {
				// A toggle's triangle is its marker, always shown.
				fx = e.padding + float32(b.Indent)*20*z - z
				tri = 16 * z
				w = tri
				fy = hy + marginBtnSize/2 - tri/2
			}
			e.foldButtons = append(e.foldButtons, foldButton{
				id:           b.ID,
				rect:         ui.Rect{X: fx, Y: fy, W: w, H: tri},
				folded:       canFold && !e.printing && e.IsFolded(b),
				always:       b.Kind == "toggle",
				headingLevel: headingLevel,
				foldable:     canFold,
			})
			if fx-hx < marginBtnStep {
				hx = fx - marginBtnStep
			}
		}
		if b.Kind == "heading" {
			if title := e.outlineBlock(b).VisibleText(); title != "" {
				e.outline = append(e.outline, outlineItem{b.ID, title, b.Level, y, 0})
			}
		}
		e.handles = append(e.handles, blockHandle{
			id:    b.ID,
			index: i,
			rect:  ui.Rect{X: hx, Y: hy, W: marginBtnSize, H: marginBtnSize},
			top:   y,
		})
		if wantLazyY {
			e.handleEnds = append(e.handleEnds, blockSliceEnd{
				rowEnd:  len(e.rows),
				decEnd:  len(e.decorations),
				resEnd:  len(e.resizers),
				foldEnd: len(e.foldButtons),
				outEnd:  len(e.outline),
			})
		}
		y += h
	}
	e.emitSlotsBefore(slotGroups, "", &y, z)
	if len(e.laidSlots) > 0 {
		if e.slotIDs == nil {
			e.slotIDs = make(map[string]int, len(e.laidSlots))
		}
		clear(e.slotIDs)
		for i, sl := range e.laidSlots {
			e.slotIDs[sl.key] = i
		}
	} else if e.slotIDs != nil {
		clear(e.slotIDs)
	}
	e.recordLaidSlotSpec(o)
	if !slotsSame || len(e.laidSlots) > 0 {
		e.slotLayoutRev++
	}
	outlineDigest := fnvMixUint64(14695981039346656037, uint64(len(e.outline)))
	for _, item := range e.outline {
		outlineDigest = fnvMixString(outlineDigest, item.id)
		outlineDigest = fnvMixString(outlineDigest, item.text)
		outlineDigest = fnvMixString(outlineDigest, inputs.headingNumbers[item.id])
		outlineDigest = fnvMixUint64(outlineDigest, uint64(item.level))
	}
	if len(e.bookmarks.marks) > 0 {
		for _, b := range e.Doc.Blocks {
			if _, marked := e.bookmarks.marks[b.ID]; marked {
				outlineDigest = fnvMixString(outlineDigest, b.ID)
				outlineDigest = fnvMixString(outlineDigest, b.Text())
			}
		}
	}
	if !e.outlineState.hasDigest || e.outlineState.digest != outlineDigest {
		e.outlineState.digest = outlineDigest
		e.outlineState.hasDigest = true
		e.outlineState.version++
	}
	if e.handleIDs == nil {
		e.handleIDs = make(map[string]int, len(e.handles))
	}
	clear(e.handleIDs)
	for i, h := range e.handles {
		e.handleIDs[h.id] = i
	}
	if e.decorationIDs == nil {
		e.decorationIDs = make(map[string]int, len(e.decorations))
	}
	clear(e.decorationIDs)
	for i, d := range e.decorations {
		e.decorationIDs[d.id] = i
	}
	if e.rowIDs == nil {
		e.rowIDs = make(map[string]int, len(e.rows))
	}
	clear(e.rowIDs)
	// Text-only relayout preserves row order and cannot add or remove embeds.
	e.noteSectionRows = e.noteSectionRows[:0]
	for i := range e.rows {
		r := &e.rows[i]
		if r.leaf.Block != nil {
			e.rowIDs[r.leaf.Block.ID] = i
		}
		if r.noteSection != nil {
			e.noteSectionRows = append(e.noteSectionRows, i)
		}
	}
	for id := range e.cache {
		if _, ok := e.rowIDs[id]; !ok {
			delete(e.cache, id)
		}
	}
	e.pruneNoteSections()
	if len(e.heightHints) > len(e.rows)+cacheTrimHysteresis {
		for id := range e.heightHints {
			if _, hasDec := e.decorationIDs[id]; !hasDec && !e.Engine.HasLeaf(id) {
				delete(e.heightHints, id)
			}
		}
	}
	e.hasLazyY = wantLazyY
	if e.hasLazyY {
		e.rowYOff.reset(len(e.rows))
		e.decYOff.reset(len(e.decorations))
		e.handleYOff.reset(len(e.handles))
		e.foldYOff.reset(len(e.foldButtons))
		e.resizerYOff.reset(len(e.resizers))
		e.outlineYOff.reset(len(e.outline))
		e.slotYOff.reset(len(e.laidSlots))
	} else {
		e.rowYOff.reset(0)
		e.decYOff.reset(0)
		e.handleYOff.reset(0)
		e.foldYOff.reset(0)
		e.resizerYOff.reset(0)
		e.outlineYOff.reset(0)
		e.slotYOff.reset(0)
	}
	e.rowSpace.reset(len(e.rows), func(i int) ui.Rect { return e.indexedRow(i).rect })
	e.decorationSpace.reset(len(e.decorations), func(i int) ui.Rect { return e.indexedDecoration(i).rect })
	e.restoreResizeAnchor(anchor)
	if !slotsSame {
		e.motion.ready = false
	}
	if anchorPlaced {
		e.resizeScroll = e.Scroll.Y()
	}
	e.contentEnd = y
	e.height = y + e.bottomMargin()
	e.laidBlank = e.Blank()
	if e.laidBlank && !e.compactCardMode() {
		e.height += starterRoom
	}
}

// blockHandleY returns the vertical position of a top-level block's 24x24
// margin handle, aligning with the picture top for images (or vertically
// centered when shorter than 24 DIP) and with the first line otherwise.
func (e *Editor) blockHandleY(y float32, r row) float32 {
	half := marginBtnSize / 2
	if r.noteSection != nil && r.noteSection.card != nil {
		return y + cardEmbedLayoutOf(r.noteSection.cardSize).headerH/2 - half
	}
	if r.codeFolded {
		return y + codeHeaderHeight(e.zoomFactor())/2 - half
	}
	if r.picture != nil {
		if r.picture.bounds.H < marginBtnSize {
			return r.picture.bounds.Y + r.picture.bounds.H/2 - half
		}
		return r.picture.bounds.Y
	}
	if r.layout != nil {
		c := r.layout.Caret(0)
		return r.y + c.Y + max(c.H, 20)/2 - half
	}
	return y + 2
}

func (e *Editor) layoutOptions() Options {
	return Options{
		Theme:             &e.cacheTheme,
		Page:              e.page,
		Width:             e.width,
		FontSize:          e.readingSize,
		LineHeight:        e.readingLine,
		Zoom:              e.pageZoom,
		FontFamily:        e.fontFamily,
		LatinFontFamily:   e.latinFontFamily,
		LatinXHeightRatio: e.latinXHeightRatio,
		CodeFontFamily:    e.codeFontFamily,
		FontRevision:      e.fontRevision,
		PDFBodyFont:       e.pdfBodyFont,
		PDFBodyLatinFont:  e.pdfBodyLatinFont,
		PDFCodeFont:       e.pdfCodeFont,
		Column:            e.laidPage.column,
		FullWidth:         e.laidPage.fullWidth,
		CodeNoWrap:        e.codeNoWrap,
		NoVisualAutoSpace: e.noVisualAutoSpace,
		NoSmartWrap:       e.noSmartWrap,
		ParagraphIndent:   e.paragraphIndent,
		CodeMaxHeight:     e.codeMaxHeight,
		ImageMaxHeight:    e.imageMaxHeight,
		LoadImage:         e.loadImage,
		ProbeImage:        e.probeImage,
		LoadRawImage:      e.loadRawImage,
		LoadWhiteboard:    e.loadWhiteboard,
		LoadNoteSection:   e.loadNoteSection,
		Slots:             e.slots,
	}
}

func (e *Editor) blockLayouter(o Options, leafOf func(string) document.Leaf, hidden map[string]string, forceShape bool) func(*document.Block, float32, float32, float32) float32 {
	// Each open ordered list keeps its counter while its children are laid out.
	var counters []int
	header := false
	// cellTop is where the table row being laid out starts. Cells are laid
	// out at y 0 and moved afterwards, so resize deferral needs the real
	// position to tell whether a cell is on screen.
	cellTop := float32(0)
	virtualize := !forceShape && e.shouldVirtualize()
	inColumns := false
	var quoteItem *document.Block
	var winTop, winBottom float32
	var caretID, anchorID, revealID, caretOwner, anchorOwner, revealOwner string
	if virtualize {
		winTop, winBottom = e.virtualWindow()
		caretID, anchorID, revealID, caretOwner, anchorOwner, revealOwner = e.activeBlockOwners()
	}
	var blockLayout func(*document.Block, float32, float32, float32) float32
	blockLayout = func(b *document.Block, x, y, w float32) float32 {
		if e.printing && b.Kind == "raw" && isHTMLCommentBlock(b.Text()) {
			return 0
		}
		if b.Kind != "bullet" && b.Kind != "numbered" && b.Kind != "task" && b.Kind != "toggle" && b.Indent > 0 {
			indent := min(float32(b.Indent)*20, max(0, w-80))
			x += indent
			w -= indent
		}
		if b.IsQuoteContainer() {
			outerCounters, _ := document.AdvanceListCounters(b, counters)
			outerItem := quoteItem
			counters = nil
			m := e.blockMetrics(b, w, header)
			kind := "quote"
			if b.Kind == "callout" {
				kind = "callout"
			}
			// Paint the shared background before any child decorations.
			di := len(e.decorations)
			e.decorations = append(e.decorations, decoration{kind: kind, id: b.ID, ownerID: b.ID,
				tone: b.Color, label: b.Emoji, rect: ui.Rect{X: x, Y: y, W: w}})
			height := m.top
			for _, child := range b.Children {
				if hidden[child.ID] == "" {
					if outerItem == nil || outerItem == b {
						quoteItem = child
					}
					height += blockLayout(child, x+m.left, y+height, m.shapeWidth)
				}
			}
			height += m.bottom - m.gap
			e.decorations[di].rect.H = max(0, height-m.gap)
			counters, quoteItem = outerCounters, outerItem
			return height
		}
		if b.Kind == "columns" {
			prev := inColumns
			inColumns = true
			h := e.layoutColumns(b, x, y, w, hidden, o, blockLayout)
			inColumns = prev
			return h
		}
		if b.Kind == "table" {
			tableActive := virtualize && (b.ID == e.dragID || b.ID == caretOwner || b.ID == anchorOwner || b.ID == revealOwner)
			counters = nil
			maxTableW := w
			bodyW := w
			if !inColumns && quoteItem == nil && b.Indent == 0 && !e.printing && !e.mapTablePreview {
				bodyW = e.bodyWidth()
				maxTableW = max(bodyW, o.Width-160)
			}
			return e.layoutTable(b, x, y, w, maxTableW, bodyW, virtualize && !tableActive && !inColumns && quoteItem == nil, winTop, winBottom, leafOf, &cellTop, &header, blockLayout)
		}
		m := e.blockMetrics(b, w, header)
		font := m.font
		left, top, bottom, gap, shapeWidth := m.left, m.top, m.bottom, m.gap, m.shapeWidth
		var number int
		counters, number = document.AdvanceListCounters(b, counters)
		if label, ok := e.layoutInputs.listNumbers[b.ID]; ok {
			number = label.ordinal
		}
		if b.Kind == "numbered" && e.mapListNumber > 0 {
			number = e.mapListNumber
		}
		leaf := leafOf(b.ID)
		if leaf.Block == nil {
			return 0
		}
		key := e.blockShapeKey(b, font, header)
		cached, ok := e.cache[b.ID]
		sameShape := ok && cached.key == key && slices.Equal(cached.runs, b.Runs)
		active := virtualize && (b.ID == caretID || b.ID == anchorID || b.ID == revealID || b.ID == e.dragID || b.ID == e.mathEditing || b.ID == e.mermaidEditing || strings.HasPrefix(e.inlineEditing, b.ID+":"))
		q := e.web.pending
		loading := q != nil && q.view == viewCard && q.target.id == b.ID && q.target.from == 0 && q.target.to == leaf.End-leaf.Start
		webCard := !e.printing && (loading || isWebCard(b))
		deferShape := !webCard && virtualize && !active && leaf.Owner == b.ID && canDeferKind(b.Kind) && !(b.Kind == "code" && e.codeMaxHeight > 0) && !isDatabaseBlock(b)

		var laid *textLayout
		var h float32
		if sameShape {
			if cached.width == shapeWidth {
				cached.lastUsed = e.nextCacheClock()
				e.cache[b.ID] = cached
				laid = cached.layout
			} else if deferShape {
				_, oldHeight := cached.layout.Size()
				offscreen := y+top+oldHeight+bottom < winTop || y > winBottom
				if offscreen {
					if o.Resizing {
						e.resizePending = true
						laid = cached.layout
					} else {
						delete(e.cache, b.ID)
					}
				}
			} else {
				_, oldHeight := cached.layout.Size()
				if e.deferResizeShape(o, cellTop+y, oldHeight+top+bottom) {
					e.resizePending = true
					laid = cached.layout
				}
			}
		}
		if laid == nil && deferShape {
			estH := e.estimateBlockHeight(b, font, e.hintWidthFor(b, shapeWidth))
			total := top + max(estH, font.Size*font.LineHeight) + bottom
			if b.Kind == "math" || isMermaidBlock(b) || isWhiteboardBlock(b) || e.isCodeFolded(b) {
				total = estH
			}
			if y+total < winTop || y > winBottom {
				if ok {
					delete(e.cache, b.ID)
				}
				row := row{leafRevision: e.Revision(), leaf: leaf, rect: ui.Rect{X: x, Y: y, W: w, H: total}, x: x + left, y: y + top, number: number, size: font.Size, tableHeader: header, quoteItem: quoteItem}
				if b.Kind == "math" {
					row.mathHidden = true
				} else if isMermaidBlock(b) {
					row.mermaidHidden = true
				} else if e.isCodeFolded(b) {
					row.codeFolded = true
				}
				e.rows = append(e.rows, row)
				if b.Kind == "code" || b.Kind == "raw" || b.Kind == "math" || b.Kind == "quote" || b.Kind == "callout" || isWhiteboardEmbed(b) || isPDFEmbed(b) || isBookEmbed(b) {
					d := decoration{kind: b.Kind, id: b.ID, ownerID: leaf.Owner, rect: ui.Rect{X: x, Y: y, W: w, H: total - gap}}
					if isWhiteboardEmbed(b) {
						d.kind, d.id, d.boardEmbed, d.boardURL, d.boardEditing = "whiteboard-embed", b.ID, true, b.URL, row.boardEditing
						e.hasMediaEmbeds = true
					} else if isPDFEmbed(b) {
						d.kind, d.id, d.pdfEmbed, d.pdfURL, d.pdfBrowsing = "pdf-embed", b.ID, true, b.URL, row.pdfBrowsing
						e.hasMediaEmbeds = true
					} else if isBookEmbed(b) {
						d.kind, d.id, d.bookEmbed, d.bookURL, d.bookBrowsing = "book-embed", b.ID, true, b.URL, row.bookBrowsing
						e.hasMediaEmbeds = true
					} else if isWhiteboardBlock(b) {
						d.kind, d.label, d.id = "whiteboard", b.Language, b.ID
						e.hasMediaEmbeds = true
					} else if isMermaidBlock(b) {
						d.kind, d.label, d.id, d.mermaidHidden = "mermaid", b.Language, b.ID, true
					} else if b.Kind == "code" {
						e.populateCodeDecoration(&d, b, row)
					} else if isDatabaseBlock(b) {
						d.kind, d.id, d.dbEmbed = "database", b.ID, true
						e.hasDBEmbeds = true
					} else if b.Kind == "raw" && isHTMLCommentBlock(b.Text()) {
						d.label = i18n.T("HTML 注释")
					}
					if b.Kind == "callout" {
						d.tone, d.id, d.label = b.Color, b.ID, b.Emoji
					}
					if b.Kind == "quote" && b.Background != "" {
						d.bg, d.inColumn = b.Background, leaf.Owner != "" && leaf.Owner != b.ID
					}
					e.decorations = append(e.decorations, d)
				} else if b.Background != "" && document.AllowsBlockBackground(b.Kind) {
					e.decorations = append(e.decorations, decoration{
						kind:     "block-bg",
						id:       b.ID,
						ownerID:  leaf.Owner,
						rect:     blockBackgroundRect(b, x, y, w, top, bottom, total, gap, e.zoomFactor()),
						bg:       b.Background,
						inColumn: leaf.Owner != "" && leaf.Owner != b.ID,
					})
				}
				return total
			}
		}
		if laid == nil {
			cached = e.shapeBlock(b, key, shapeWidth, o.Theme)
			e.cache[b.ID] = cached
			laid = cached.layout
		}
		_, h = laid.Size()
		h = max(h, font.Size*font.LineHeight)
		rowX := x + left + e.opticalRowShift(b, header, font.Size, shapeWidth, laid)
		row := row{leafRevision: e.Revision(), leaf: leaf, layout: laid, rect: ui.Rect{X: x, Y: y, W: w}, x: rowX, y: y + top, number: number, size: font.Size, tableHeader: header, quoteItem: quoteItem}
		if laid != nil && laid.hasImages {
			e.hasLayoutImages = true
		}
		total := e.applyCodeCompact(&row, top, bottom, gap, h)
		if webCard {
			row.webCard = &webCardLayout{loading: loading}
			if !loading {
				st := b.Runs[0].Style
				row.webCard.compact = st.Web.Display().Summary == "" && e.web.cache[st.Link].Bitmap == nil && b.Text() == linkHost(st.Link)
				if o.CachedLinkIcon != nil {
					row.webCard.icon = o.CachedLinkIcon(st.Link)
				}
			}
			total = row.webCard.height(e.zoomFactor()) + gap
			row.rect.H = total
		}
		if more := e.layoutChangeNote(row, shapeWidth); more > 0 {
			total += more
			row.rect.H = total
		}
		if isNoteSectionEmbed(b) {
			total = e.layoutNoteSection(&row, o, gap)
			// Collapse only this occurrence. Shared section caches and the
			// document retain the full card, even for duplicate references.
			if e.dragCardHeight > 0 && b.ID == e.dragID {
				total = min(total, e.dragCardHeight+gap)
				row.rect.H = total
			}
		} else if isWhiteboardEmbed(b) {
			total = e.layoutWhiteboardEmbed(&row, o, gap)
		} else if isPDFEmbed(b) {
			total = e.layoutPDFEmbed(&row, o, gap)
		} else if isBookEmbed(b) {
			total = e.layoutBookEmbed(&row, o, gap)
		} else if isDatabaseBlock(b) {
			total = e.layoutDatabaseBlock(&row, o, gap)
		} else if b.Kind == "image" {
			total = e.layoutImage(&row, o)
		}
		if b.Kind == "rule" {
			total = 25 + gap
			row.rect.H = total
		}
		if b.Kind == "math" {
			total = e.mathRow(&row, h)
			row.rect.H = total
		}
		var mermaidWellOff float32
		if isMermaidBlock(b) {
			total, mermaidWellOff = e.mermaidRow(&row, h, gap)
			row.rect.H = total
		}
		if isWhiteboardBlock(b) {
			total = e.whiteboardRow(&row, o, gap)
		}
		if virtualize && leaf.Owner == b.ID && canDeferKind(b.Kind) {
			hintH := h
			if b.Kind == "math" || isMermaidBlock(b) || isWhiteboardBlock(b) {
				hintH = total
			}
			e.recordExactHeight(b.ID, e.hintWidthFor(b, shapeWidth), hintH, font, b.Runs)
		}
		e.rows = append(e.rows, row)
		if b.Kind == "code" || b.Kind == "raw" || b.Kind == "math" || b.Kind == "quote" || b.Kind == "callout" || b.Kind == "rule" || isWhiteboardEmbed(b) || isPDFEmbed(b) || isBookEmbed(b) {
			d := decoration{kind: b.Kind, id: b.ID, ownerID: leaf.Owner, rect: ui.Rect{X: x, Y: y, W: w, H: total - gap}}
			if isWhiteboardEmbed(b) {
				d.kind, d.id, d.boardEmbed, d.boardURL, d.boardEditing = "whiteboard-embed", b.ID, true, b.URL, row.boardEditing
				d.rect = row.boardRect
			} else if isPDFEmbed(b) {
				d.kind, d.id, d.pdfEmbed, d.pdfURL, d.pdfBrowsing = "pdf-embed", b.ID, true, b.URL, row.pdfBrowsing
				d.rect = row.pdfRect
			} else if isBookEmbed(b) {
				d.kind, d.id, d.bookEmbed, d.bookURL, d.bookBrowsing = "book-embed", b.ID, true, b.URL, row.bookBrowsing
				d.rect = row.bookRect
			} else if isWhiteboardBlock(b) {
				d.kind, d.label, d.id = "whiteboard", b.Language, b.ID
				d.boardEditing = row.boardEditing
				d.rect = row.boardRect
			} else if isMermaidBlock(b) {
				d.kind, d.label, d.id = "mermaid", b.Language, b.ID
				d.mermaidHidden, d.mermaidWellOff = row.mermaidHidden, mermaidWellOff
			} else if b.Kind == "code" {
				e.populateCodeDecoration(&d, b, row)
			} else if isDatabaseBlock(b) {
				d.kind, d.id, d.dbEmbed = "database", b.ID, true
				d.rect = row.dbRect
			} else if b.Kind == "raw" && isHTMLCommentBlock(b.Text()) {
				d.label = i18n.T("HTML 注释")
			}
			if b.Kind == "callout" {
				d.tone, d.id, d.label = b.Color, b.ID, b.Emoji
			}
			if b.Kind == "quote" && b.Background != "" {
				d.bg, d.inColumn = b.Background, leaf.Owner != "" && leaf.Owner != b.ID
			}
			e.decorations = append(e.decorations, d)
		} else if b.Background != "" && document.AllowsBlockBackground(b.Kind) {
			e.decorations = append(e.decorations, decoration{
				kind:     "block-bg",
				id:       b.ID,
				ownerID:  leaf.Owner,
				rect:     blockBackgroundRect(b, x, y, w, top, bottom, total, gap, e.zoomFactor()),
				bg:       b.Background,
				inColumn: leaf.Owner != "" && leaf.Owner != b.ID,
			})
		}
		return total
	}
	return blockLayout
}

// moveY moves everything the row has a place on the page for by dy.
func (r *row) moveY(dy float32) {
	r.rect.Y += dy
	r.y += dy
	if f := r.picture; f != nil {
		f.bounds.Y += dy
		for k := range f.actions {
			f.actions[k].bounds.Y += dy
		}
	}
	if r.boardRect.W > 0 {
		r.boardRect.Y += dy
	}
	if r.pdfRect.W > 0 {
		r.pdfRect.Y += dy
	}
	if r.dbRect.W > 0 {
		r.dbRect.Y += dy
	}
	if r.bookRect.W > 0 {
		r.bookRect.Y += dy
	}
}

// indexedRow resolves absolute text offsets only when a row is used. Geometry
// and shaping stay cached, so text edits need not rewrite every later row.
func (e *Editor) indexedRow(i int) *row {
	r := &e.rows[i]
	if e.hasLazyY {
		if off := e.rowYOff.query64(i); off != r.yApplied {
			r.moveY(float32(off - r.yApplied))
			r.yApplied = off
		}
	}
	if r.leafRevision != e.Revision() {
		if r.leaf.Block != nil {
			if leaf, ok := e.Engine.LeafByID(r.leaf.Block.ID); ok {
				r.leaf = leaf
			}
		}
		r.leafRevision = e.Revision()
	}
	return r
}
func (e *Editor) rowIndexAt(at int) int {
	if len(e.rows) == 0 {
		return -1
	}
	leaf := e.Engine.LeafAt(at)
	if i, ok := e.rowIDs[leaf.Block.ID]; ok {
		return i
	}
	// A folded leaf has no row: retain the previous next-visible-row behavior.
	i := sort.Search(len(e.rows), func(i int) bool { return at <= e.indexedRow(i).leaf.End })
	return min(i, len(e.rows)-1)
}

func (e *Editor) rowAt(at int) *row {
	i := e.rowIndexAt(at)
	if i < 0 {
		return nil
	}
	return e.indexedRow(i)
}

func (e *Editor) BoundsForRange(r ui.TextInputRange) (ui.Rect, ui.TextInputRange, bool) {
	idx := e.rowIndexAt(r.Start)
	if idx < 0 {
		return ui.Rect{}, r, false
	}
	row := e.ensureRow(idx)
	local := max(0, min(r.Start-row.leaf.Start, row.leaf.End-row.leaf.Start))
	if row.webCard != nil {
		return row.webCardBounds(e.zoomFactor()), ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.End}, true
	}
	if row.picture != nil && !e.captionVisible(row.leaf.Block) {
		rect := row.picture.bounds
		rect.H = min(26, rect.H)
		return rect, ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.Start}, true
	}
	if row.mermaidHidden && row.mermaid != nil {
		mw := row.mermaid.W * row.mermaidScale
		rect := ui.Rect{X: row.rect.X + (row.rect.W-mw)/2, Y: row.rect.Y + row.mermaidTop, W: 2, H: 20}
		return rect, ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.Start}, true
	}
	if isWhiteboardBlock(row.leaf.Block) || row.boardEmbed {
		rect := ui.Rect{X: row.boardRect.X, Y: row.boardRect.Y, W: 2, H: 20}
		return rect, ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.Start}, true
	}
	if row.dbEmbed {
		rect := ui.Rect{X: row.dbRect.X, Y: row.dbRect.Y, W: 2, H: 20}
		return rect, ui.TextInputRange{Start: row.leaf.Start, End: row.leaf.Start}, true
	}
	if row.codeFolded {
		z := e.zoomFactor()
		rect := ui.Rect{X: row.rect.X + 16*z, Y: row.rect.Y + codeHeaderHeight(z) + 6*z, W: 2, H: 20 * z}
		return rect, ui.TextInputRange{Start: row.leaf.Start + local, End: row.leaf.Start + local}, true
	}
	rect := row.layout.Caret(local)
	if e.insideEscape() && row.leaf.Start+local == e.Caret && len(row.layout.slashes) > 0 {
		rect = row.layout.TextLayout.Caret(row.layout.visual(local, false) + 1)
	}
	rect.X += row.x
	rect.Y += row.y
	if row.tableHeader {
		if d, ok := e.tableDecoration(row.leaf.Owner); ok && row.rect.Y == d.rect.Y {
			if top, h := e.stickyTableTop(d); h > 0 {
				rect.Y += top - d.rect.Y
			}
		}
	}
	rect.H = max(20, rect.H)
	if _, _, availW, _, scrollX, noWrap := e.codeScrollFor(*row); noWrap {
		rect.X = min(max(row.x, rect.X-scrollX), row.x+availW)
	}
	if _, _, viewH, _, scrollY, compact := e.codeVScrollFor(*row); compact {
		rect.Y = min(max(row.y, rect.Y-scrollY), row.y+max(0, viewH-rect.H))
	}
	return rect, ui.TextInputRange{Start: row.leaf.Start + local, End: row.leaf.Start + local}, true
}
func (e *Editor) IndexForPoint(point ui.Point) (int, bool) {
	if len(e.rows) == 0 {
		return 0, false
	}
	point.Y = e.headerPoint(point.X, point.Y)
	best := e.ensureRow(e.rowSpace.nearest(point))
	if (best.picture != nil && !e.captionVisible(best.leaf.Block)) || best.mermaidHidden || isWhiteboardBlock(best.leaf.Block) || best.boardEmbed || best.dbEmbed || best.codeFolded {
		return best.leaf.Start, true
	}
	px := point.X - best.x
	if _, _, _, _, scrollX, noWrap := e.codeScrollFor(*best); noWrap {
		px += scrollX
	}
	py := point.Y - best.y
	if _, _, _, _, scrollY, compact := e.codeVScrollFor(*best); compact {
		py += scrollY
	}
	return best.leaf.Start + best.layout.IndexAt(ui.Point{X: px, Y: py}), true
}

func (e *Editor) decorationOffset(d decoration) (dx, dy float32) {
	if e.printing || e.reduceMotion {
		return 0, 0
	}
	dy = e.ownerVisualDY(d.ownerID)
	if d.id != "" {
		if ind, ok := e.motion.indents[d.id]; ok {
			dx += ind.dx
		}
	}
	if d.kind == "cell" && d.ownerID != "" {
		dy += e.tableRowVisualDY(d.ownerID, d.rowIdx)
		if e.tableDrag.active && e.tableDrag.id == d.ownerID && e.tableDrag.from == d.rowIdx {
			dy += e.tableDrag.y - e.tableDrag.startY
		}
		dx += e.tableColVisualDX(d.ownerID, d.colIdx)
		if e.tableColDrag.active && e.tableColDrag.id == d.ownerID && e.tableColDrag.from == d.colIdx {
			dx += e.tableColDrag.x - e.tableColDrag.startX
		}
	}
	return dx, dy
}

// KeepSlotHeights takes the heights of the Header and Footer slots from the
// editor that showed the document before. Without them the page is too short
// until its slots are measured, and one scrolled to its end moves up.
func (e *Editor) KeepSlotHeights(before *Editor) {
	e.headerSlotH, e.footerH = before.headerSlotH, before.footerH
}

func (e *Editor) scrollContentHeight(hasFooter bool) float32 {
	height := e.height
	if hasFooter && e.footerH > 0 {
		height = max(height, e.footerTop()+e.footerH+e.bottomMargin())
	}
	if e.typewriter {
		// Room for the last line to come to the middle.
		height += e.viewport / 2
	}
	// The trailing space has no ink. Whole-DIP bounds keep full and
	// incremental layouts from clamping scroll at different float tails.
	return float32(math.Round(float64(height)))
}

func (e *Editor) paint(p *ui.Painter, bounds ui.Rect, t *ui.Theme, caret bool) {
	if !e.printing {
		e.stepMotion(p.Now())
	}
	plan := e.currentDragPlan()
	if !e.printing {
		rowSlack := float32(40)
		if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
			rowSlack = 200
		}
		beforeY := e.Scroll.Y()
		e.ensureVisibleShaped(rowSlack, t)
		if dy := e.Scroll.Y() - beforeY; abs32(dy) > 0.01 {
			bounds.Y -= dy
		}
	}
	offset := func(r ui.Rect) ui.Rect { r.X += bounds.X; r.Y += bounds.Y; return r }
	e.paintHeader(p, bounds)
	if plan.active && !e.printing {
		slot, slotR := e.dragSlotRect(bounds, plan)
		p.Fill(slot, t.Accent.Alpha(0.055), slotR)
		p.StrokeDashed(slot, t.Accent.Alpha(0.65), slotR, 1.25)
	}
	decSlack := max(float32(8), 4*e.zoomFactor())
	if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
		decSlack = 160
	}
	cellSelTable, cellSelRange, hasCellSel := e.cellRange()
	changeProgress := e.beginChangePaint(p)
	paintDecorationPass := func(bounds ui.Rect, draggedOnly bool, header *decoration) {
		top, bottom := e.dragPaintWindow(plan, draggedOnly, decSlack)
		if header != nil {
			top, bottom = header.rows[0], header.rows[1]
		}
		for i := range e.decorationSpace.between(top, bottom) {
			d := *e.indexedDecoration(i)
			if header != nil && (d.ownerID != header.id || !(d.headerRow || d.kind == "table")) {
				continue
			}
			if d.rect.Y+d.rect.H < top || d.rect.Y > bottom {
				continue
			}
			if plan.active && e.isDraggedOwner(d.ownerID, plan) != draggedOnly {
				continue
			}
			ddx, ddy := e.decorationOffset(d)
			r := d.rect
			r.X += bounds.X + ddx
			r.Y += bounds.Y + ddy
			switch d.kind {
			case "column":
				if !e.printing {
					e.paintColumn(p, r, d)
				}
			case "code":
				e.paintCodeCardDecoration(p, bounds, d, ddx, ddy)
			case "raw":
				pg := e.page
				p.Fill(r, pg.CodeFill, 8)
				p.Border(r, pg.CodeBorder, 1, 8)
				if d.label != "" {
					tl := e.cachedTextLayout(d.label, textlayout.Font{Family: "system-ui", Size: 11})
					lw, _ := tl.Size()
					tl.Draw(p, r.X+r.W-lw-14, r.Y+10, pg.Caption)
				}
			case "mermaid":
				e.paintMermaidDecoration(p, bounds, d, ddx, ddy, t)
			case "math":
				if e.hasTexBlockFill() {
					if ri, ok := e.rowIDs[d.id]; ok {
						mr := e.indexedRow(ri)
						if mr.mathHidden && mr.math != nil {
							fill := e.page.TexBlockFill
							border := e.page.MathBorder
							if !e.reduceMotion && e.motion.foldFade != nil {
								if op, ok := e.motion.foldFade[d.ownerID]; ok && op < 1 {
									fill = fill.Alpha(float32(fill.A) / 255 * op)
									border = border.Alpha(float32(border.A) / 255 * op)
								}
							}
							frame := ui.Rect{X: r.X, Y: r.Y + mathMargin/2, W: r.W, H: max(0, mr.rect.H-mathMargin)}
							p.Fill(frame, fill, 8)
							p.Border(frame, border, 1, 8)
						}
					}
				}
			case "callout":
				look := e.page.Callouts[d.tone]
				if !e.printing && !e.reduceMotion && e.motion.callouts != nil {
					if cm, ok := e.motion.callouts[d.id]; ok {
						look = Callout{Fill: cm.fill, Border: cm.border, Icon: cm.icon}
					}
				}
				p.Fill(r, look.Fill, 8)
				e.paintCalloutChangeFill(p, r, d.id, d.ownerID, changeProgress)
				p.Border(r, look.Border, 1, 8)
				icon := e.calloutIconBox(d)
				icon.X += bounds.X + ddx
				icon.Y += bounds.Y + ddy
				if d.id == e.colorID && e.colorOpen || e.hovered(e.calloutIconBox(d), 0) {
					p.Fill(icon, e.page.Hover, 4)
				}
				cz := e.zoomFactor()
				if d.label != "" {
					span := ui.Span{Text: d.label, Style: s.FontSize(18 * cz)}
					w, h := measureSpan(p, span)
					p.RichText(icon.X+(icon.W-w)/2, icon.Y+(icon.H-h)/2, 0, span)
				} else {
					p.Icon(calloutIcon(d.tone), ui.Rect{X: icon.X + 3*cz, Y: icon.Y + 3*cz, W: 18 * cz, H: 18 * cz}, look.Icon)
				}
			case "block-bg":
				if fill, ok := e.page.CellFills[d.bg]; ok && fill.A > 0 {
					bgRect, rad := blockBackgroundPaintRect(r, e.zoomFactor(), d.inColumn)
					p.Fill(bgRect, fill, rad)
				}
			case "quote":
				if d.bg != "" {
					if fill, ok := e.page.CellFills[d.bg]; ok && fill.A > 0 {
						bgRect, rad := blockBackgroundPaintRect(r, e.zoomFactor(), d.inColumn)
						p.Fill(bgRect, fill, rad)
					}
				}
				e.paintQuoteChangeFill(p, r, d.id, d.ownerID, d.inColumn, changeProgress)
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: 2, H: r.H}, e.page.QuoteBar, 1)
			case "rule":
				p.Line(r.X, r.Y+12.5, r.X+r.W, r.Y+12.5, 1, e.page.Rule)
			case "cell":
				tb := d.table
				tb.X += bounds.X
				tb.Y += bounds.Y + e.ownerVisualDY(d.ownerID)
				rad := tableCornerRadius(d.tableStyle)
				pal := tableStylePalette(e.page, t)
				if tableCellShowsHeaderFill(d) {
					p.Clip(tb, rad, func() { p.Fill(r, e.page.TableHeader, 0) })
				} else if tableCellShowsStripeFill(d, e.page) && !e.isTableCellSelected(d, hasCellSel, cellSelTable, cellSelRange) {
					p.Clip(tb, rad, func() { p.Fill(r, pal.stripe, 0) })
				}
				if fill, ok := e.page.CellFills[d.tone]; ok {
					p.Clip(tb, rad, func() { p.Fill(r, fill, 0) })
				}
				e.paintTableCellChangeFill(p, r, d, tb, rad, changeProgress)
			case "table":
				e.paintTableOuterFrame(p, r, d, t)
			}
		}
		for i := range e.decorationSpace.between(top, bottom) {
			d := *e.indexedDecoration(i)
			if header != nil && (d.ownerID != header.id || !(d.headerRow || d.kind == "table")) {
				continue
			}
			if d.kind != "cell" || d.rect.Y+d.rect.H < top || d.rect.Y > bottom {
				continue
			}
			if plan.active && e.isDraggedOwner(d.ownerID, plan) != draggedOnly {
				continue
			}
			ddx, ddy := e.decorationOffset(d)
			r := d.rect
			r.X += bounds.X + ddx
			r.Y += bounds.Y + ddy
			pal := tableStylePalette(e.page, t)
			if sw, col, ok := tableCellRightRule(d, pal); ok {
				p.Line(r.X+r.W, r.Y, r.X+r.W, r.Y+r.H, sw, col)
			}
			if sw, col, ok := tableCellBelowRule(d, pal); ok {
				p.Line(r.X, r.Y+r.H, r.X+r.W, r.Y+r.H, sw, col)
			}
		}
	}
	paintDecorationPass(bounds, false, nil)
	rowSlack := float32(40)
	if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
		rowSlack = 200
	}
	e.paintWholeBlockChangeFills(p, bounds, rowSlack, plan, false, changeProgress)
	e.paintChangeLeftBars(p, bounds, rowSlack, plan, false, t, changeProgress)
	e.seedOpenRevealOrder(rowSlack)
	for i := range e.visibleRows(rowSlack) {
		r := *e.indexedRow(i)
		if r.rect.Y+r.rect.H < e.Scroll.Y()-rowSlack || r.rect.Y > e.Scroll.Y()+e.viewport+rowSlack {
			continue
		}
		if plan.active && e.isDraggedOwner(r.leaf.Owner, plan) {
			continue
		}
		if e.isTableLiftedRow(r) || !e.rowShowsInlineText(r) {
			continue
		}
		dx, dy := e.visualOffset(r)
		e.paintRowInlineBackgrounds(p, ui.Rect{X: bounds.X + dx, Y: bounds.Y + dy, W: bounds.W, H: bounds.H}, r)
	}
	e.paintBlockSelection(p, bounds, t)
	if !e.printing {
		e.paintHoverControls(p, bounds, t)
		e.paintEndParagraph(p, bounds)
		e.paintTables(p, bounds)
		e.paintColumnsResizers(p, bounds)
		e.paintMatches(p, bounds)
		e.paintFlash(p, bounds)
	}
	selection := e.Selection().Range
	paintRowPass := func(bounds ui.Rect, draggedOnly bool, header *decoration) {
		top, bottom := e.dragPaintWindow(plan, draggedOnly, rowSlack)
		if header != nil {
			top, bottom = header.rows[0], header.rows[1]
		}
		for i := range e.rowSpace.between(top, bottom) {
			r := *e.indexedRow(i)
			if header != nil && (r.leaf.Owner != header.id || r.rect.Y != top) {
				continue
			}
			if r.rect.Y+r.rect.H < top || r.rect.Y > bottom {
				continue
			}
			if plan.active && e.isDraggedOwner(r.leaf.Owner, plan) != draggedOnly {
				continue
			}
			if r.layout == nil {
				if !e.printing {
					p.AnimationFrame()
				}
				continue
			}
			dx, dy := e.visualOffset(r)
			if r.webCard != nil {
				e.paintWebCard(p, bounds, r, t, dx, dy)
				continue
			}
			if r.picture != nil {
				e.paintImage(p, bounds, r, t)
				if !e.captionVisible(r.leaf.Block) {
					continue
				}
			}
			e.paintMarker(p, bounds, r, t)
			paintRowBody := func(scrollX, scrollY float32) {
				shiftedBounds := ui.Rect{X: bounds.X + dx - scrollX, Y: bounds.Y + dy - scrollY, W: bounds.W, H: bounds.H}
				if (header != nil || draggedOnly || e.isTableLiftedRow(r)) && e.rowShowsInlineText(r) {
					e.paintRowInlineBackgrounds(p, shiftedBounds, r)
				}
				if r.leaf.Block.Kind == "math" && !r.mathHidden {
					// The source well is a background, below the selection and TeX.
					e.paintMath(p, bounds, r, t)
				}
				e.paintRowChangeSpansBackground(p, bounds, r, dx, dy, scrollX, scrollY, changeProgress)
				previewSelected := e.sourcePreview.selected && r.leaf.Block.ID == e.sourcePreview.id && (r.mathHidden && r.math != nil || r.mermaidHidden && r.mermaid != nil) && (e.focused || e.ctxMenuOpen) && !e.ReadOnly && !e.printing
				textSelected := !hasCellSel && (e.focused || e.ctxMenuOpen || e.selMenuOpen()) && selection.End > r.leaf.Start && selection.Start < r.leaf.End && e.inlineMath.blockID != r.leaf.Block.ID
				if len(e.blocks.ids) == 0 && (previewSelected || textSelected) {
					if r.mathHidden && r.math != nil {
						w, h := r.math.W*r.mathScale, (r.math.Ascent+r.math.Descent)*r.mathScale
						p.Fill(ui.Rect{X: bounds.X + r.rect.X + dx + (r.rect.W-w)/2 - 3, Y: bounds.Y + r.rect.Y + dy + r.mathTop - 2, W: w + 6, H: h + 4}, t.Selection, 3)
					} else if r.mermaidHidden && r.mermaid != nil && !textSelected {
						// A frame, as around a selected picture: a fill would drown
						// the diagram's own tints. It leaves room for the buttons.
						mh := r.mermaid.H * r.mermaidScale
						p.Border(ui.Rect{X: bounds.X + r.rect.X + dx - 3, Y: bounds.Y + r.rect.Y + dy, W: r.rect.W + 6, H: mh + 2*mermaidMargin}, t.Accent, 2, 10)
					} else if r.mermaidHidden && r.mermaid != nil {
						mw, mh := r.mermaid.W*r.mermaidScale, r.mermaid.H*r.mermaidScale
						p.Fill(ui.Rect{X: bounds.X + r.rect.X + dx + (r.rect.W-mw)/2 - 3, Y: bounds.Y + r.rect.Y + dy + r.mermaidTop - 2, W: mw + 6, H: mh + 4}, t.Selection, 4)
					} else if !isWhiteboardBlock(r.leaf.Block) && !r.boardEmbed && !r.pdfEmbed && !r.bookEmbed && !r.dbEmbed && r.noteSection == nil {
						local := ui.TextInputRange{Start: max(0, selection.Start-r.leaf.Start), End: min(r.leaf.End, selection.End) - r.leaf.Start}
						for _, rect := range r.layout.HighlightRects(local) {
							rect.X += bounds.X + r.x + dx - scrollX - 1.5
							rect.Y += bounds.Y + r.y + dy - scrollY
							rect.W += 3
							p.Fill(rect, t.Selection, 3.5)
						}
					}
				}
				if r.mathHidden {
					e.paintMath(p, bounds, r, t)
					return
				}
				if e.paintMermaid(p, bounds, r, t) {
					return
				}
				if e.paintWhiteboardRow(p, bounds, r, t) {
					return
				}
				if e.paintPDFRow(p, bounds, r, t) {
					return
				}
				if e.paintBookRow(p, bounds, r, t) {
					return
				}
				if e.paintNoteSection(p, bounds, r, t) {
					return
				}
				if e.paintDatabaseRow(p, bounds, r, t) {
					return
				}
				e.paintRowComments(p, bounds, r, dx, dy, scrollX, scrollY)
				textColor := t.Text
				if r.quoteItem != nil || r.leaf.Block.Kind == "image" && e.imageCaptionID != r.leaf.Block.ID {
					textColor = e.page.Caption
				} else if r.leaf.Block.Kind == "raw" && isHTMLCommentBlock(r.leaf.Block.Text()) {
					textColor = e.page.Caption
				}
				if !e.printing && !e.reduceMotion && e.motion.foldFade != nil {
					if op, ok := e.motion.foldFade[r.leaf.Owner]; ok && op < 1 {
						textColor = textColor.Alpha(float32(textColor.A) / 255 * op)
					}
				}
				e.drawRowForeground(p, r, bounds.X+r.x+dx-scrollX, bounds.Y+r.y+dy-scrollY, textColor, changeProgress)
				e.paintInline(p, bounds, r, t)
				e.paintAnnotations(p, shiftedBounds, r, false)
				e.paintRowChangeSpansForeground(p, bounds, r, dx, dy, scrollX, scrollY, t, changeProgress)
				e.paintChangeNote(p, bounds, r, dx, dy, t, changeProgress)
				if !e.printing {
					e.paintFoldedHeadingEllipsis(p, bounds, r, dx-scrollX, dy-scrollY, t)
					e.paintHint(p, bounds, r, t)
				}
				if e.mark != nil && e.mark.End >= r.leaf.Start && e.mark.Start <= r.leaf.End {
					for _, rect := range r.layout.SelectionRects(ui.TextInputRange{Start: max(0, e.mark.Start-r.leaf.Start), End: min(r.leaf.End, e.mark.End) - r.leaf.Start}) {
						p.Line(bounds.X+r.x+dx-scrollX+rect.X, bounds.Y+r.y+dy-scrollY+rect.Y+rect.H-2, bounds.X+r.x+dx-scrollX+rect.X+rect.W, bounds.Y+r.y+dy-scrollY+rect.Y+rect.H-2, 1, t.Accent)
					}
				}
			}
			_, hClipBox, _, _, scrollX, noWrap := e.codeScrollFor(r)
			_, vClipBox, _, _, scrollY, compact := e.codeVScrollFor(r)
			var cardClip ui.Rect
			hasCardClip := false
			if isNormalCodeBlock(r.leaf.Block) {
				if di, ok := e.decorationIDs[r.leaf.Block.ID]; ok {
					dc := *e.indexedDecoration(di)
					cardH, openT, _ := e.codeVisualMetrics(dc)
					if openT <= 0.01 {
						continue
					}
					if openT < 0.999 || math.Abs(float64(cardH-dc.rect.H)) > 0.5 {
						hh := codeHeaderHeight(codeDecZoom(dc))
						cardClip = ui.Rect{
							X: dc.rect.X + 1,
							Y: dc.rect.Y + hh,
							W: max(0, dc.rect.W-2),
							H: max(0, cardH-hh-1),
						}
						hasCardClip = true
					}
				}
			}
			if noWrap || compact || hasCardClip {
				var clip ui.Rect
				switch {
				case noWrap && compact:
					clip = intersectRect(hClipBox, vClipBox)
				case noWrap:
					clip = hClipBox
				case compact:
					clip = vClipBox
				default:
					clip = cardClip
				}
				if hasCardClip && (noWrap || compact) {
					clip = intersectRect(clip, cardClip)
				}
				if clip.W <= 0 || clip.H <= 0 {
					continue
				}
				clip.X += bounds.X + dx
				clip.Y += bounds.Y + dy
				p.Clip(clip, 0, func() {
					paintRowBody(scrollX, scrollY)
				})
			} else {
				paintRowBody(0, 0)
			}
		}
	}
	paintRowPass(bounds, false, nil)
	if !e.printing {
		e.paintCodeCardOverlays(p, bounds, t, plan, false)
		e.paintCommentBadges(p, bounds)
	}
	if plan.active && !e.printing {
		card := e.dragFloatRect(bounds, plan)
		p.Shadow(card, 10, 0, 8, 24, 0, e.page.MathShadow)
		bg := e.page.Popover
		if e.dragCard == nil {
			bg = bg.Alpha(.94)
		}
		p.Fill(card, bg, 10)
		p.Border(card, t.Accent.Alpha(0.45), 1.25, 10)
		if e.dragCard != nil && plan.first == plan.last {
			e.paintDraggedCard(p, card, t)
		} else {
			paintDecorationPass(bounds, true, nil)
			paintRowPass(bounds, true, nil)
			e.paintCodeCardOverlays(p, bounds, t, plan, true)
		}
	}
	e.paintDim(p, bounds, t)
	if e.printing {
		return
	}
	// Repaint only the first row through the ordinary rich text and table
	// passes. The underlying document layout and scroll extent stay intact.
	for i := range e.decorationSpace.between(e.Scroll.Y(), e.Scroll.Y()+tableStickyInset) {
		d := *e.indexedDecoration(i)
		if d.kind != "table" {
			continue
		}
		top, h := e.stickyTableTop(d)
		if top <= d.rect.Y {
			continue
		}
		pinned := bounds
		pinned.Y += top - d.rect.Y

		cover := ui.Rect{X: bounds.X + d.rect.X, Y: bounds.Y + e.Scroll.Y(), W: d.rect.W, H: top + h - e.Scroll.Y()}
		p.Fill(cover, t.Background, 0)
		if !e.ReadOnly && e.barsShown(d) {
			p.Fill(ui.Rect{X: cover.X - tableStickyInset, Y: cover.Y, W: tableStickyInset, H: cover.H}, t.Background, 0)
		}
		if h > 0 {
			clip := ui.Rect{X: cover.X, Y: bounds.Y + top, W: cover.W, H: h}
			p.Clip(clip, 0, func() {
				paintDecorationPass(pinned, false, &d)
				if e.barsShown(d) {
					e.paintTableOverlay(p, pinned, d.id)
				}
				paintRowPass(pinned, false, &d)
			})
		}
		if !e.ReadOnly && e.barsShown(d) {
			controls := e.columnControls(d)
			bars := ui.Rect{X: cover.X, Y: cover.Y, W: cover.W, H: top - e.Scroll.Y()}
			p.Clip(bars, 0, func() { e.paintTableOverlay(p, pinned, d.id) })
			if cols, k, ok := e.hoveredPin(d); ok && cols {
				r := offset(pin(controls, true, k))
				p.Fill(r, e.page.Marker, 8)
				p.Icon(iconPlus, ui.Rect{X: r.X + 3, Y: r.Y + 3, W: 10, H: 10}, e.page.OnMarker)
			}
		}
	}
	e.paintActivePair(p, bounds, t)
	e.paintReadOnlyNotice(p, bounds, t)
	for i := sort.Search(len(e.foldButtons), func(i int) bool { return e.indexedFold(i).rect.Y+marginBtnSize >= e.Scroll.Y() }); i < len(e.foldButtons) && e.indexedFold(i).rect.Y <= e.Scroll.Y()+e.viewport; i++ {
		f := *e.indexedFold(i)
		if !f.folded && !f.always && f.id != e.hoverID {
			continue
		}
		fr := offset(f.rect)
		fr.Y += e.ownerVisualDY(f.id)
		hotPad := float32(1)
		if f.always {
			hotPad = 3
		}
		hot := f.foldable && e.hovered(f.rect, hotPad)
		if f.headingLevel > 0 && !hot {
			// Show clean borderless H1..H6 label both when hovering a heading
			// row and at rest on a folded heading; hovering directly on the
			// label reveals the unified 22x22 cube background and morphs into
			// the fold/unfold triangle below.
			label := "H" + strconv.Itoa(f.headingLevel)
			ink := e.page.Caption
			if f.folded {
				ink = t.TextMuted
			}
			tl := textlayout.ShapeText(label, s.Of(s.Font("system-ui"), s.FontSize(11), s.FontWeight(600)), 0)
			tw, th := tl.Size()
			tl.Draw(p, fr.X+(fr.W-tw)/2, fr.Y+(fr.H-th)/2, ink)
			continue
		}
		if !f.foldable {
			continue
		}
		color := t.TextMuted.Alpha(.72)
		if f.always {
			color = e.page.Caption
		}
		if hot {
			color = t.Text
		}
		iconRect := fr
		if !f.always {
			if hot || f.folded {
				p.Fill(fr, t.Text.Alpha(.07), marginBtnRadius)
			}
			iconRect = ui.Rect{X: fr.X + (fr.W-16)/2, Y: fr.Y + (fr.H-16)/2, W: 16, H: 16}
		}
		angle := float32(0)
		if f.folded {
			angle = -90
		}
		if !e.reduceMotion && e.motion.foldAngles != nil {
			if a, ok := e.motion.foldAngles[f.id]; ok {
				angle = a
			}
		}
		switch angle {
		case 0:
			p.Icon(iconTriangleDown, iconRect, color)
		case -90:
			p.Icon(iconTriangleRight, iconRect, color)
		default:
			p.Transform(ui.Rotation(angle).Around(iconRect.X+iconRect.W/2, iconRect.Y+iconRect.H/2), func() {
				p.Icon(iconTriangleDown, iconRect, color)
			})
		}
	}
	firstGrip := max(0, sort.Search(len(e.handles), func(i int) bool { return e.indexedHandle(i).top > e.Scroll.Y() })-2)
	lastGrip := len(e.handles)
	if plan.active {
		// The lifted grip can be several screens away from its original row.
		firstGrip = e.handleIndex(e.dragID)
		lastGrip = firstGrip + 1
	}
	for i := firstGrip; i < lastGrip && (plan.active || e.indexedHandle(i).top <= e.Scroll.Y()+e.viewport); i++ {
		h := *e.indexedHandle(i)
		if e.ReadOnly {
			break
		}
		pairHover := h.pairSide != 0 && e.handles[i-h.pairSide].id == e.hoverID
		if !pairHover && h.id != e.hoverID && h.id != e.dragID && !(e.menuOpen && e.menuID == h.id) && !(len(e.blocks.ids) > 0 && e.blocks.ids[0] == h.id) {
			continue
		}
		if !plan.active && (h.rect.Y < e.Scroll.Y() || h.rect.Y > e.Scroll.Y()+e.viewport) {
			continue
		}
		hdy := e.ownerVisualDY(h.id)
		hr := offset(h.rect)
		hr.Y += hdy
		gripHot := e.hovered(h.rect, 0)
		gripActive := h.id == e.dragID || (e.menuOpen && e.menuID == h.id)
		if gripActive || gripHot {
			p.Fill(hr, t.Text.Alpha(.07), marginBtnRadius)
		}
		gripInk := t.TextMuted.Alpha(.72)
		if gripActive || gripHot {
			gripInk = t.Accent
		}
		p.Icon(iconGrip, ui.Rect{X: hr.X + (hr.W-16)/2, Y: hr.Y + (hr.H-16)/2, W: 16, H: 16}, gripInk)
		if e.dragID == "" {
			prDoc := h.plus()
			pr := offset(prDoc)
			pr.Y += hdy
			plusHot := e.hovered(prDoc, 0)
			if plusHot {
				p.Fill(pr, t.Text.Alpha(.07), marginBtnRadius)
			}
			plusInk := t.TextMuted.Alpha(.72)
			if plusHot {
				plusInk = t.Accent
			}
			p.Icon(iconPlus, ui.Rect{X: pr.X + (pr.W-16)/2, Y: pr.Y + (pr.H-16)/2, W: 16, H: 16}, plusInk)
		}
	}
	if e.dragActive && e.dragID != "" && !plan.active && e.handleImageDrop.mode == imageDropNone && !e.handleCardDrop.active {
		if ti := e.handleIndex(e.dropID); ti >= 0 {
			y := bounds.Y + e.indexedHandle(ti).top - 4
			p.Fill(ui.Rect{X: bounds.X + e.padding, Y: y - 1, W: e.bodyWidth(), H: 2}, t.Accent, 1)
		}
	}
	e.paintImageDragOverlay(p, bounds, t)
	e.paintCardDragOverlay(p, bounds, t)
	if !e.printing {
		e.paintActiveColumnResizer(p, bounds)
	}
	if e.fileOver >= 0 {
		e.paintFileDropPreview(p, bounds, t)
	}
	if len(e.Doc.Blocks) == 1 && e.Doc.Blocks[0].Kind == "paragraph" && e.Len() == 0 && !e.focused && e.placeholder == "" {
		// The starter below says the rest.
		p.Text(p.ShapeText(i18n.T("开始写作"), s.FontSize(16*e.zoomFactor()), 0), bounds.X+e.padding, bounds.Y+e.header.titleTop+4, t.TextMuted.Alpha(.8))
	}
	inlineCaretDoc, hasInlineCaret := e.paintInlineMathPopover(p, bounds, t)
	caretMoving := false
	caretBlock := e.Engine.LeafAt(e.Caret).Block
	if !e.ReadOnly && e.focused && !e.blocks.marqueeArm && len(e.blocks.ids) == 0 && !e.tableSel.ok && !e.tableCellSel.ok && !e.tableHint.ok && selection.Start == selection.End && (caretBlock.Kind != "image" || e.captionVisible(caretBlock)) && !isAtomicVisualBlock(caretBlock) && !e.isCodeFolded(caretBlock) && e.sourcePreview.id != caretBlock.ID {
		var targetDoc ui.Rect
		hasTarget := false
		if hasInlineCaret {
			targetDoc, hasTarget = inlineCaretDoc, true
		} else if r, _, ok := e.BoundsForRange(selection); ok {
			if cr := e.rowAt(selection.Start); cr != nil {
				cdx, cdy := e.visualOffset(*cr)
				r.X += cdx
				r.Y += cdy
			}
			r.W = 1.75
			targetDoc, hasTarget = r, true
			if cr := e.rowAt(selection.Start); cr != nil && cr.leaf.Block.Kind == "cell" {
				if d, ok := e.tableDecoration(cr.leaf.Owner); ok && cr.rect.Y > d.rect.Y && e.behindTableHeader(d, r.Y) {
					hasTarget = false
				}
			}
		}
		if hasTarget {
			cur, moving := e.stepCaretGlide(p.Now(), targetDoc)
			caretMoving = moving
			if moving || (caret && e.caretVisible(p, cur)) {
				cur = offset(cur)
				if hasInlineCaret {
					p.Clip(offset(e.inlinePopSource), 0, func() { p.Fill(cur, t.Text, 0.85) })
				} else {
					p.Fill(cur, t.Text, 0.85)
				}
			}
		}
	}
	if e.motion.moving || caretMoving {
		p.AnimationFrame()
	}
}

// Keep an idle caret steady so the window can retire its GPU frame buffers.
// Only a visible insertion point needs to wake the renderer for a blink.
const caretIdleSteadyDelay = 15 * time.Second

func (e *Editor) caretVisible(p *ui.Painter, r ui.Rect) bool {
	if r.Y+r.H < e.Scroll.Y() || r.Y > e.Scroll.Y()+e.viewport {
		return false
	}
	const halfPeriod = 530 * time.Millisecond
	elapsed := max(time.Duration(0), p.Now().Sub(e.lastInput))
	if e.reduceMotion || elapsed >= caretIdleSteadyDelay {
		return true
	}
	p.RepaintAfter(halfPeriod - elapsed%halfPeriod)
	return elapsed < time.Second || elapsed/halfPeriod%2 == 0
}

// paintHoverControls draws the controls a block shows under the pointer:
// code card overlays and controls. Tables draw their bars in paintTables.
func (e *Editor) paintHoverControls(p *ui.Painter, bounds ui.Rect, t *ui.Theme) {
	// The copied indicator expires even if its code block was scrolled away.
	if i, ok := e.decorationIDs[e.copiedID]; ok {
		if dc := e.indexedDecoration(i); (dc.kind == "code" || dc.kind == "mermaid") && p.Now().Sub(e.copiedAt) < 1500*time.Millisecond {
			p.RepaintAfter(1500*time.Millisecond - p.Now().Sub(e.copiedAt))
		}
	}
	for i := range e.visibleDecorations(1) {
		d := *e.indexedDecoration(i)
		switch {
		case d.kind == "mermaid" && d.id != "":
			e.paintMermaidHover(p, bounds, d, t)
		case (d.kind == "whiteboard" || d.kind == "whiteboard-embed") && d.id != "":
			e.paintWhiteboardHover(p, bounds, d, t)
		case d.kind == "pdf-embed" && d.id != "":
			e.paintPDFHover(p, bounds, d, t)
		case d.kind == "book-embed" && d.id != "":
			e.paintBookHover(p, bounds, d, t)
		}
	}
}

func (e *Editor) paintCodeCardOverlays(p *ui.Painter, bounds ui.Rect, t *ui.Theme, plan dragPlan, draggedOnly bool) {
	decSlack := max(float32(8), 4*e.zoomFactor())
	if e.motion.moving || plan.active || e.tableDrag.active || e.tableColDrag.active {
		decSlack = 160
	}
	top, bottom := e.dragPaintWindow(plan, draggedOnly, decSlack)
	for i := range e.decorationSpace.between(top, bottom) {
		d := *e.indexedDecoration(i)
		if d.kind != "code" || d.id == "" {
			continue
		}
		if d.rect.Y+d.rect.H < top || d.rect.Y > bottom {
			continue
		}
		if plan.active && e.isDraggedOwner(d.ownerID, plan) != draggedOnly {
			continue
		}
		e.paintCodeCardOverlay(p, bounds, d, t)
	}
}

func (e *Editor) foldControlAt(x, y float32) (foldButton, bool) {
	fs, fe := e.visibleFoldRange(y-24, y+24)
	for i := fs; i < fe; i++ {
		f := *e.indexedFold(i)
		pad := float32(1)
		if f.always {
			pad = 3
		}
		if f.foldable && (f.folded || f.always || f.id == e.hoverID) &&
			x >= f.rect.X-pad && x <= f.rect.X+f.rect.W+pad &&
			y >= f.rect.Y-pad && y <= f.rect.Y+f.rect.H+pad {
			return f, true
		}
	}
	return foldButton{}, false
}

func (e *Editor) hoveredHandleButton(x, y float32) bool {
	if e.hoverID == "" && e.dragID == "" {
		return false
	}
	hs, he := e.visibleHandleRange(y-48, y+48)
	pt := ui.Point{X: x, Y: y}
	for hi := hs; hi < he; hi++ {
		h := *e.indexedHandle(hi)
		if h.id != e.hoverID && h.id != e.dragID && !(e.menuOpen && e.menuID == h.id) {
			continue
		}
		if h.rect.Contains(pt) || (e.dragID == "" && h.plus().Contains(pt)) {
			return true
		}
	}
	return false
}

// foldedHeadingEllipsisRect returns the document-space hit & hover-box rect
// for the three trailing dots aligned along the bottom baseline of a folded
// heading's last visual line.
func (e *Editor) foldedHeadingEllipsisRect(r row) (ui.Rect, bool) {
	if e.printing || r.layout == nil || r.leaf.Block == nil || r.leaf.Block.Kind != "heading" || !e.IsFolded(r.leaf.Block) {
		return ui.Rect{}, false
	}
	lines := r.layout.Lines()
	if len(lines) == 0 {
		return ui.Rect{}, false
	}
	last := lines[len(lines)-1]
	z := e.zoomFactor()
	pillW := 24 * z
	pillH := 18 * z
	endX := r.x + last.Rect.X + last.Rect.W
	maxRight := r.rect.X + r.rect.W + 4*z
	if r.rect.W <= 0 {
		maxRight = e.padding + e.bodyWidth() + 4*z
	}
	pillX := min(endX+6*z, maxRight)
	// MyGo's text.Line.Baseline already includes line.Y (layout-relative),
	// so do not add last.Rect.Y again or multi-line wrapped headings shift
	// the trailing ellipsis down onto a phantom extra line.
	baselineY := r.y + last.Baseline
	if last.Baseline <= 0 {
		baselineY = r.y + last.Rect.Y + last.Rect.H*0.82
	}
	// Anchor the three dots near the bottom baseline of the last visual line.
	dotCenterY := baselineY - 2*z
	return ui.Rect{X: pillX, Y: dotCenterY - pillH/2, W: pillW, H: pillH}, true
}

func (e *Editor) foldedHeadingEllipsisAt(x, y float32) (string, bool) {
	for i := range e.rowSpace.between(y-48, y+48) {
		r := *e.indexedRow(i)
		er, ok := e.foldedHeadingEllipsisRect(r)
		if !ok {
			continue
		}
		if x >= er.X-2 && x <= er.X+er.W+2 && y >= er.Y-2 && y <= er.Y+er.H+2 {
			return r.leaf.Block.ID, true
		}
	}
	return "", false
}

func (e *Editor) paintFoldedHeadingEllipsis(p *ui.Painter, bounds ui.Rect, r row, dx, dy float32, t *ui.Theme) {
	er, ok := e.foldedHeadingEllipsisRect(r)
	if !ok {
		return
	}
	z := e.zoomFactor()
	sr := ui.Rect{X: bounds.X + er.X + dx, Y: bounds.Y + er.Y + dy, W: er.W, H: er.H}
	hot := e.hovered(er, 2)
	dotInk := t.TextMuted.Alpha(.72)
	if hot {
		p.Fill(sr, t.Text.Alpha(.07), marginBtnRadius*z)
		dotInk = t.Text
	}
	dotD := 3.2 * z
	dotR := dotD / 2
	step := 5.2 * z
	cx := sr.X + sr.W/2
	cy := sr.Y + sr.H/2
	for _, off := range [3]float32{-step, 0, step} {
		p.Fill(ui.Rect{X: cx + off - dotR, Y: cy - dotR, W: dotD, H: dotD}, dotInk, dotR)
	}
}

func (e *Editor) clickFoldControl(x, y float32) bool {
	if f, ok := e.foldControlAt(x, y); ok {
		e.toggleFold(f.id)
		return true
	}
	if id, ok := e.foldedHeadingEllipsisAt(x, y); ok {
		e.toggleFold(id)
		return true
	}
	return false
}

func (e *Editor) hoveredToggleSummary(x, y float32) bool {
	if !e.ReadOnly {
		return false
	}
	left, right := e.contentSpanAt(y)
	if x < left || x > right {
		return false
	}
	at, ok := e.IndexForPoint(ui.Point{X: x, Y: y})
	if !ok {
		return false
	}
	r := e.rowAt(at)
	return r != nil && r.leaf.Block != nil && r.leaf.Block.Kind == "toggle" && e.Doc.CanFold(r.leaf.Block.ID)
}

// hoverControl runs the hover control under a press, if any.
func (e *Editor) hoverControl(x, y float32, clicks int, mods ui.Modifiers) bool {
	in := func(r ui.Rect) bool { return x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H }
	if e.clickFoldControl(x, y) {
		return true
	}
	for i := range e.decorationSpace.between(y-28, y+28) {
		d := *e.indexedDecoration(i)
		switch {
		case d.kind == "callout" && d.id != "" && in(e.calloutIconBox(d)):
			e.colorOpen = !(e.colorOpen && e.colorID == d.id)
			e.colorID, e.colorAt = d.id, e.calloutIconBox(d)
			return true
		case d.kind == "code" && d.id != "" && e.handleCodeCardPointer(d, x, y, clicks):
			return true
		case d.kind == "mermaid" && d.id != "" && !d.mermaidHidden && in(mermaidLanguageButton(d)):
			e.toggleLangPicker(d.id, mermaidLanguageButton(d))
			return true
		case d.kind == "mermaid" && d.id != "" && d.mermaidHidden && in(mermaidZoomButton(d, e.ReadOnly)) && e.hovered(d.rect, 0):
			return e.openMermaidPreview(d.id)
		case d.kind == "mermaid" && d.id != "" && d.mermaidHidden && in(mermaidEditButton(d)) && e.hovered(d.rect, 0):
			return e.focusBlockStart(d.id)
		case d.kind == "mermaid" && d.id != "" && in(mermaidCopyButton(d)) && e.hovered(d.rect, 0):
			e.copyBlock(d.id)
			return true
		case (d.kind == "whiteboard" || d.kind == "whiteboard-embed") && d.id != "" && e.whiteboardControl(d, x, y):
			return true
		case d.kind == "pdf-embed" && d.id != "" && e.pdfControl(d, x, y):
			return true
		case d.kind == "table" && e.tableControl(d, x, y, mods):
			return true
		}
	}
	return false
}

// copyBlock copies the text of a code block, as its copy button does.
func (e *Editor) copyBlock(id string) {
	for _, leaf := range e.Doc.Leaves() {
		if leaf.Block.ID == id {

			if e.services != nil {
				e.services.WriteClipboard(leaf.Block.Text())
			}
			e.copiedID, e.copiedAt = id, e.lastInput
			return
		}
	}
}

func (e *Editor) isPageTitle(b *document.Block) bool {
	if e.compactCardMode() || e.cardDigest || e.cardExpanded {
		return false
	}
	return e.isFirstBlock(b) && b.Kind == "heading" && b.Level <= 1
}

// isFirstBlock reports whether the page begins with b.
func (e *Editor) isFirstBlock(b *document.Block) bool {
	blocks := e.Doc.Blocks
	if len(blocks) > 1 && blocks[0].ID == comparedYAML {
		blocks = blocks[1:]
	}
	return b != nil && len(blocks) > 0 && blocks[0].ID == b.ID
}

func (e *Editor) isTableCellSelected(d decoration, hasCellSel bool, rangeTableID string, cr document.CellRange) bool {
	if e.printing {
		return false
	}
	if e.blockSelected(d.ownerID) {
		return true
	}
	rSpan, cSpan := max(1, d.rowSpan), max(1, d.colSpan)
	if e.tableSel.ok && e.tableSel.id == d.ownerID {
		if e.tableSel.rows {
			return e.tableSel.intersects(d.rowIdx, rSpan)
		}
		return e.tableSel.intersects(d.colIdx, cSpan)
	}
	if hasCellSel && rangeTableID == d.ownerID {
		if d.rowIdx <= cr.Row1 && d.rowIdx+rSpan > cr.Row0 && d.colIdx <= cr.Col1 && d.colIdx+cSpan > cr.Col0 {
			return true
		}
	}
	return false
}

// paintHint shows what an empty block is for, as Notion does: the type
// of an empty heading, and on the empty line being written, the slash menu.
func (e *Editor) paintHint(p *ui.Painter, bounds ui.Rect, r row, t *ui.Theme) {
	if e.ReadOnly {
		return
	}
	b := r.leaf.Block
	if r.leaf.Start != r.leaf.End || e.mark != nil || r.emptyColumn {
		return
	}
	hint := ""
	size := float32(16)
	switch {
	case b.Kind == "heading":
		if e.compactCardMode() {
			size, _, _, _ = compactCardHeadingMetrics(b.Level)
			hint = blockLabel(b)
		} else {
			size = []float32{26, 22, 20, 18, 16, 16}[max(1, min(6, b.Level))-1]
			if e.isPageTitle(b) {
				size, hint = 34, i18n.T("请输入标题")
			} else {
				hint = blockLabel(b)
			}
		}
	case b.Kind == "toggle":
		hint = i18n.T("折叠块")
	case e.focused && e.Caret == r.leaf.Start && (b.Kind == "paragraph" || b.Kind == "bullet" || b.Kind == "numbered" || b.Kind == "task"):
		hint = i18n.T("输入「/」插入内容")
	}
	if e.placeholder != "" {
		hint = ""
		if len(e.Doc.Blocks) == 1 && e.Len() == 0 {
			hint = e.placeholder
		}
	}
	if hint == "" {
		return
	}
	line := r.layout.Caret(0)
	span := ui.Span{Text: hint, Style: s.Of(s.FontSize(size*e.zoomFactor()), s.TextColor(e.page.Placeholder))}
	if b.Kind == "heading" {
		span.Style = s.Of(span.Style, s.FontWeight(s.Weight(e.page.HeadingFontWeight())))
	}
	_, h := measureSpan(p, span)
	dx, dy := e.visualOffset(r)
	p.RichText(bounds.X+r.x+dx, bounds.Y+r.y+dy+line.Y+(max(line.H, h)-h)/2, 0, span)
}

func (e *Editor) markerLayout(label string, font textlayout.Font) *textlayout.TextLayout {
	key := markerLayoutKey{label: label, font: font}
	if layout := e.markerLayouts[key]; layout != nil {
		return layout
	}
	if e.markerLayouts == nil {
		e.markerLayouts = make(map[markerLayoutKey]*textlayout.TextLayout, 32)
	} else if len(e.markerLayouts) >= 256 {
		clear(e.markerLayouts)
	}
	layout := textlayout.ShapeText(label, font.Style(), 0)
	e.markerLayouts[key] = layout
	return layout
}

// paintMarker draws a heading number or list marker before the first line.
func (e *Editor) paintMarker(p *ui.Painter, bounds ui.Rect, r row, t *ui.Theme) {
	kind := r.leaf.Block.Kind
	if kind == "heading" {
		e.paintHeadingNumber(p, bounds, r)
		return
	}
	if kind != "bullet" && kind != "numbered" && kind != "task" {
		return
	}
	z := e.zoomFactor()
	dx, dy := e.visualOffset(r)
	line := r.layout.Caret(0)
	compact := e.cardDigest || e.compactCardMode()
	baseSize := float32(16)
	if e.readingSize >= 12 && e.readingSize <= 28 {
		baseSize = e.readingSize
	}
	cy := bounds.Y + r.y + dy + line.Y + max(line.H, 26*z)/2
	if compact {
		cy = bounds.Y + r.y + dy + line.Y + line.H/2
	}
	x := bounds.X + r.x + dx
	pg := e.page
	markerInk, taskBorderInk := pg.Marker, pg.TaskBorder
	if chInk, ok := e.rowMarkerChangeColor(r, e.changes.revealProgress()); ok {
		markerInk, taskBorderInk = chInk, chInk
	}
	switch kind {
	case "bullet":
		// Nested lists cycle disc, circle and square.
		dotSize := 5.5 * z
		dotOffset := 20 * z
		if compact {
			dotSize = 4.5 * z
			if e.cardDigest {
				dotOffset = 14 * z
			}
		}
		dot := ui.Rect{X: x - dotOffset, Y: cy - dotSize/2, W: dotSize, H: dotSize}
		switch r.leaf.Block.Indent % 3 {
		case 0:
			p.Fill(dot, markerInk, dotSize/2)
		case 1:
			p.Border(dot, markerInk, max(1, z), dotSize/2)
		default:
			sq := dotSize - 0.5*z
			p.Fill(ui.Rect{X: x - dotOffset + 0.25*z, Y: cy - sq/2, W: sq, H: sq}, markerInk, 0)
		}
	case "numbered":
		label := e.numberedMarkerLabel(r)
		fg := markerInk
		if !e.printing && !e.ReadOnly {
			marker := numberedMarkerLine(r, line, z)
			open := e.listNumOpen && e.listNumID == r.leaf.Block.ID
			py := marker.Y + dy
			if open || (e.pointerInside && !e.dragging && e.dragID == "" && e.pointer.X <= marker.X+dx && e.pointer.Y >= py && e.pointer.Y <= py+marker.H) {
				mr := numberedMarkerBox(marker, label, z)
				mr.X += dx
				mr.Y = py
				if open || e.hovered(mr, 0) {
					p.Fill(ui.Rect{X: mr.X + bounds.X, Y: mr.Y + bounds.Y, W: mr.W, H: mr.H}, e.page.Hover, 4)
					fg = t.Accent
				}
			}
		}
		fontSize := 16 * z
		numGap := 6 * z
		if compact {
			fontSize = min(16, baseSize) * z
			numGap = 5 * z
		}
		font := ""
		if pt := p.Theme(); pt != nil {
			font = pt.Font
		}
		l := e.markerLayout(label, textlayout.Font{Family: font, Size: fontSize, Features: "tnum"})
		w, h := l.Size()
		l.Draw(p, x-numGap-w, cy-h/2, fg)
	case "task":
		boxSize := 16 * z
		boxGap := 8 * z
		if compact {
			boxSize = max(12, min(16, baseSize)) * z
			if e.cardDigest {
				boxGap = 5 * z
			}
		}
		box := ui.Rect{X: x - boxSize - boxGap, Y: cy - boxSize/2, W: boxSize, H: boxSize}
		if r.leaf.Block.Checked {
			scale := float32(1)
			iconSize := max(8, boxSize-4*z)
			revealW := iconSize
			if !e.printing && !e.reduceMotion && e.taskAnim != nil {
				if at, ok := e.taskAnim[r.leaf.Block.ID]; ok {
					if at.IsZero() {
						at = p.Now()
						e.taskAnim[r.leaf.Block.ID] = at
					}
					elapsed := p.Now().Sub(at)
					if elapsed >= 0 && elapsed < 200*time.Millisecond {
						u := float64(elapsed) / float64(200*time.Millisecond)
						scale = 1 + 0.14*float32(math.Sin(math.Pi*u)*math.Exp(-1.6*u))
						checkP := min(1, float32(u*1.45))
						revealW = iconSize * checkP
						p.AnimationFrame()
					} else {
						delete(e.taskAnim, r.leaf.Block.ID)
					}
				}
			}
			drawChecked := func() {
				p.Fill(box, markerInk.Alpha(0.10), 4*z)
				p.Border(box, markerInk, max(1, 1.2*z), 4*z)
				iconRect := ui.Rect{X: box.X + 2*z, Y: box.Y + 2*z, W: iconSize, H: iconSize}
				if revealW < iconSize-0.1 {
					p.Clip(ui.Rect{X: iconRect.X, Y: iconRect.Y, W: max(0.5, revealW), H: iconRect.H}, 0, func() {
						p.Icon(iconCheck, iconRect, markerInk)
					})
				} else {
					p.Icon(iconCheck, iconRect, markerInk)
				}
			}
			if scale != 1 {
				p.Transform(ui.Scaling(scale, scale).Around(box.X+box.W/2, box.Y+box.H/2), drawChecked)
			} else {
				drawChecked()
			}
		} else {
			if !e.rowHasWholeBlockFill(r) {
				p.Fill(box, t.Background, 4*z)
			}
			p.Border(box, taskBorderInk, max(1, z), 4*z)
		}
	}
}

// paintLineNumbers numbers a Mermaid source well's lines in its left 36; a
// wrapped line keeps one number.
func (e *Editor) paintLineNumbers(p *ui.Painter, bounds ui.Rect, d decoration) {
	e.paintGutterLineNumbers(p, bounds, d, 14, 36, e.page.Caption)
}

func (e *Editor) paintCodeLineNumbers(p *ui.Painter, bounds ui.Rect, d decoration, alpha float32) {
	e.paintGutterLineNumbers(p, bounds, d, 12, 38, scaleColorAlpha(e.page.CodeCard.LineNumber, alpha))
}

func (e *Editor) paintGutterLineNumbers(p *ui.Painter, bounds ui.Rect, d decoration, baseFontSize, baseGutterX float32, numColor s.Color) {
	idx, ok := e.rowIDs[d.id]
	if !ok {
		return
	}
	r := e.ensureRow(idx)
	if r.layout == nil {
		return
	}
	starts := e.codeBlockLineStarts(r.leaf.Block)
	if len(starts) == 0 {
		return
	}
	clip := !e.printing && e.viewport > 0
	visTop := e.Scroll.Y() - 40
	visBot := e.Scroll.Y() + e.viewport + 40
	z := e.zoomFactor()
	lineSize := baseFontSize * z
	lineH := 22 * z
	gutterX := max(float32(28), baseGutterX*z)
	clipW := max(float32(40), 54*z)
	_, vClipBox, viewH, _, scrollY, compact := e.codeVScrollFor(*r)
	numFont := textlayout.Font{Family: e.codeFamily(), Features: "tnum", Size: lineSize}
	drawNums := func() {
		startIdx := 0
		if compact {
			startIdx = sort.Search(len(starts), func(i int) bool {
				caret := r.layout.Caret(starts[i])
				return caret.Y+max(caret.H, lineH) >= scrollY-24
			})
			if startIdx > 0 {
				startIdx--
			}
		} else if clip {
			startIdx = sort.Search(len(starts), func(i int) bool {
				caret := r.layout.Caret(starts[i])
				return r.y+caret.Y+max(caret.H, lineH) >= visTop
			})
			if startIdx > 0 {
				startIdx--
			}
		}
		for i := startIdx; i < len(starts); i++ {
			caret := r.layout.Caret(starts[i])
			lineY := r.y + caret.Y - scrollY
			if compact {
				if caret.Y > scrollY+viewH+24 {
					break
				}
				if caret.Y+max(caret.H, lineH) >= scrollY-24 {
					tl := e.cachedTextLayout(e.codeLineLabel(d.id, i), numFont)
					w, h := tl.Size()
					tl.Draw(p, bounds.X+d.rect.X+gutterX-w, bounds.Y+lineY+(lineH-h)/2, numColor)
				}
			} else {
				if clip && lineY > visBot {
					break
				}
				if !clip || lineY+max(caret.H, lineH) >= visTop {
					tl := e.cachedTextLayout(e.codeLineLabel(d.id, i), numFont)
					w, h := tl.Size()
					tl.Draw(p, bounds.X+d.rect.X+gutterX-w, bounds.Y+lineY+(lineH-h)/2, numColor)
				}
			}
		}
	}
	if compact {
		p.Clip(ui.Rect{X: bounds.X + d.rect.X, Y: bounds.Y + vClipBox.Y, W: clipW, H: vClipBox.H}, 0, drawNums)
		return
	}
	drawNums()
}

// insertAfter opens the block menu's insertion picker in a paragraph below id.
func (e *Editor) insertAfter(id string) {
	end := -1
	for _, leaf := range e.Doc.Leaves() {
		if leaf.Block.ID == id || leaf.Owner == id {
			end = leaf.End
		}
	}
	if end < 0 {
		return
	}
	e.UnmarkText()
	e.SetSelection(end, end)
	e.Engine.Insert(document.NewBlock("paragraph", "/"))
	_, caret := e.Engine.Positions()
	e.SetSelection(caret+1, caret+1)
	e.slashDismissed = [2]string{}
	e.RequestFocus, e.reveal = true, true
	e.sync()
}

func (e *Editor) linkAt(at int) string {
	if span, ok := e.linkSpanAt(at); ok {
		return span.url
	}
	return ""
}
func (e *Editor) toggleTask(at int, x float32) bool {
	r := e.rowAt(at)
	if r == nil || r.leaf.Block.Kind != "task" || x > r.x || x < r.x-max(float32(28), 28*e.zoomFactor()) {
		return false
	}
	wasChecked := r.leaf.Block.Checked
	id := r.leaf.Block.ID
	e.Engine.ToggleTask(id)
	if !wasChecked && !e.reduceMotion {
		if e.taskAnim == nil {
			e.taskAnim = make(map[string]time.Time)
		}
		e.taskAnim[id] = time.Time{}
	} else if e.taskAnim != nil {
		delete(e.taskAnim, id)
	}
	return true
}

func (e *Editor) structuralPointer(ev canvasinput.Event) bool {
	if e.ReadOnly {
		if ev.Kind == canvasinput.PointerDown && ev.Button == 0 {
			if e.clickFoldControl(ev.X, ev.Y) {
				return true
			}
			in := func(r ui.Rect) bool { return ev.X >= r.X && ev.X <= r.X+r.W && ev.Y >= r.Y && ev.Y <= r.Y+r.H }
			for i := range e.decorationSpace.between(ev.Y-28, ev.Y+28) {
				d := *e.indexedDecoration(i)
				if d.id == "" {
					continue
				}
				if d.kind == "mermaid" {
					if d.mermaidHidden && in(mermaidZoomButton(d, true)) && e.hovered(d.rect, 0) {
						return e.openMermaidPreview(d.id)
					}
					if in(mermaidCopyButton(d)) && e.hovered(d.rect, 0) {
						e.copyBlock(d.id)
						return true
					}
					if d.mermaidHidden && ev.Clicks >= 2 && in(d.rect) {
						return e.openMermaidPreview(d.id)
					}
					continue
				}
				if d.kind == "code" && e.handleCodeCardPointer(d, ev.X, ev.Y, ev.Clicks) {
					return true
				}
			}
		}
		return false
	}
	if ev.Kind == canvasinput.PointerDown && ev.Button == 0 {
		e.commitFrontmatterEdit()
		e.closeHeader()
		if e.hoverControl(ev.X, ev.Y, ev.Clicks, ev.Mods) {
			return true
		}
		if hit := e.resizerAt(ev.X, ev.Y); hit != nil {
			e.colorOpen = false
			e.closeLangPicker()
			e.leaveLineForTableGesture()
			e.clearTableCellSel()
			resize := *hit
			if ev.Clicks >= 2 {
				switch {
				case resize.isRowHeight:
					e.Engine.SetTableRowHeight(resize.id, resize.row, 0)
					e.resizing = nil
					e.resizeMoved = false
					return true
				case resize.isImageRow && resize.col >= 0 && resize.col+1 < len(resize.widths):
					e.seedImageMotion(nil)
					e.Engine.SetWidths(resize.id, nil)
					e.resizing = nil
					e.resizeMoved = false
					return true
				case resize.isTable && resize.col == len(resize.widths)-1:
					if resize.bodyW > 0 && abs32(resize.width-resize.bodyW) > 1 {
						widths := append([]float32(nil), resize.widths...)
						diff := resize.bodyW - resize.width
						if widths[resize.col]+diff >= 48 {
							widths[resize.col] += diff
							widths, total := roundTablePixelWidths(widths)
							e.Engine.SetTableWidths(resize.id, widths, total)
						} else {
							e.Engine.SetTableWidths(resize.id, widths, 0)
						}
					} else {
						e.Engine.ResetTableSize(resize.id)
					}
					e.resizing = nil
					e.resizeMoved = false
					return true
				case resize.col >= 0 && resize.col+1 < len(resize.widths):
					widths := append([]float32(nil), resize.widths...)
					half := (widths[resize.col] + widths[resize.col+1]) * 0.5
					widths[resize.col], widths[resize.col+1] = half, half
					if resize.isTable {
						widths, total := roundTablePixelWidths(widths)
						e.Engine.SetTableWidths(resize.id, widths, total)
					} else {
						e.Engine.SetWidths(resize.id, widths)
					}
					e.resizing = nil
					e.resizeMoved = false
					return true
				}
			}
			value := resize
			e.resizing = &value
			e.resizeX = ev.X
			e.resizeY = ev.Y
			e.resizeMoved = false
			return true
		}
		if ev.Mods == 0 && e.endParagraphHit(ev.X, ev.Y) {
			e.insertEmptyParagraphAt(len(e.Doc.Blocks))
			return true
		}
		e.colorOpen = false
		e.closeLangPicker()
		e.tableSel = tableSelection{}
		if ev.Clicks == 1 && ev.Mods == 0 {
			if tableID, cellID, ok := e.tableCellEdgeAt(ev.X, ev.Y); ok {
				if e.SelectTableCell(tableID, cellID) {
					return true
				}
			}
		}
		e.clearTableCellSel()
		hs, he := e.visibleHandleRange(ev.Y-64, ev.Y+64)
		for hi := hs; hi < he; hi++ {
			h := *e.indexedHandle(hi)
			if p := h.plus(); p.Contains(ui.Point{X: ev.X, Y: ev.Y}) {
				if h.index >= 0 && h.index < len(e.Doc.Blocks) && e.Doc.Blocks[h.index].ID == h.id {
					e.insertEmptyParagraphAt(h.index + 1)
				}
				return true
			}
			if ev.X >= h.rect.X && ev.X <= h.rect.X+h.rect.W && ev.Y >= h.rect.Y && ev.Y <= h.rect.Y+h.rect.H {
				if !e.blockSelected(h.id) {
					e.clearBlocks()
				}
				e.dragID, e.dropID = h.id, h.id
				e.dragGrabY = ev.Y - h.top
				e.dragScrolling = false
				e.dragCard = nil
				if ri, ok := e.rowIDs[h.id]; ok {
					if section := e.indexedRow(ri).noteSection; section != nil {
						e.dragCard = section.card
					}
				}
				e.dragStartX, e.dragStartY, e.dragX, e.dragY, e.dragActive = ev.X, ev.Y, ev.X, ev.Y, false
				e.handleImageDrop = imageDropTarget{}
				e.handleCardDrop = cardDropTarget{}
				return true
			}
		}
	}
	if e.tableDragPointer(ev) {
		return true
	}
	if e.resizing != nil {
		if ev.Kind == canvasinput.PointerMove {
			e.resizeX = ev.X
			e.resizeY = ev.Y
			if e.resizing.isRowHeight {
				if abs32(ev.Y-e.resizing.y) > 8 {
					e.resizeMoved = true
				}
			} else if abs32(ev.X-e.resizing.x) > 8 {
				e.resizeMoved = true
			}
			if e.resizing.isImageRow {
				e.ready = false
			}
			return true
		}
		if ev.Kind == canvasinput.PointerUp {
			r := e.resizing
			switch {
			case r.isRowHeight:
				newH, _ := computeTableRowResize(r, e.resizeY)
				e.Engine.SetTableRowHeight(r.id, r.row, float32(math.Round(float64(newH))))
			case r.isTable:
				widths, totalW, _, _, _ := computeTableColResize(r, e.resizeX, e.resizeMoved)
				widths, totalW = roundTablePixelWidths(widths)
				e.Engine.SetTableWidths(r.id, widths, totalW)
			default:
				widths := append([]float32(nil), r.widths...)
				delta, _, equalSnap := clampedResizeDeltaEx(r, e.resizeX, e.resizeMoved)
				if r.isImageRow && equalSnap {
					e.seedImageMotion(nil)
					e.Engine.SetWidths(r.id, nil)
				} else {
					widths[r.col] += delta
					widths[r.col+1] -= delta
					e.Engine.SetWidths(r.id, widths)
				}
			}
			e.resizing = nil
			e.resizeMoved = false
			e.ready = false
			return true
		}
	}
	if e.dragID != "" {
		if ev.Kind == canvasinput.PointerMove {
			if !e.dragActive && (abs32(ev.Y-e.dragStartY) > 4 || (abs32(ev.X-e.dragStartX) > 4 && e.compactCardEmbedAt(e.blockByID(e.dragID)))) {
				e.dragActive = true
				e.collapseDraggedCard()
			}
			e.dragScrolling = false
			e.updateBlockDrag(ev.X, ev.Y)
			return true
		}
		if ev.Kind == canvasinput.PointerUp {
			if ev.Canceled {
				// Release capture without committing a canceled drop.
			} else if !e.dragActive {
				e.menuOpen, e.menuID, e.menuSub = true, e.dragID, ""
				e.menuScroll = scrollPosition{}
			} else if e.handleCardDrop.active {
				e.PairCompactCards(e.dragID, e.handleCardDrop.targetID, e.handleCardDrop.right)
			} else if e.handleImageDrop.mode == imageDropSide || e.handleImageDrop.mode == imageDropInRow {
				e.applyImageDropTarget(e.dragID, e.handleImageDrop, ui.Rect{})
			} else if plan := e.currentDragPlan(); plan.active {
				e.commitBlockDragMotion(plan)
				if plan.insertAt >= 0 {
					// Even one handle can own a whole folded section.
					ids := []string{e.dragID}
					if plan.first != plan.last {
						ids = e.BlockSelection()
					}
					e.Engine.Edit(func() {
						if plan.first == plan.last && e.isCompactCardInPair(e.dragID) {
							e.unpairCompactCardLocked(e.dragID)
							if e.handles[plan.first].pairSide > 0 {
								e.Doc.Blocks[e.handles[plan.first].index].Align = "right"
							}
						}
						e.Engine.MoveBlocks(ids, plan.insertAt)
					})
				}
			}
			e.clearBlockDrag()
			e.Focus()
			return true
		}
	}
	return false
}

// fileDropAt is where files dropped at y on the page go: before the
// top-level block whose upper half y is in, or after the last, and the y
// of the line showing it.
func (e *Editor) fileDropAt(y float32) (int, float32) {
	end := e.contentEnd
	for j := range e.handles {
		h := *e.indexedHandle(j)
		bottom := end
		if j+1 < len(e.handles) {
			bottom = e.indexedHandle(j + 1).top
		}
		if y < (h.top+bottom)/2 {
			return h.index, h.top
		}
	}
	return len(e.Doc.Blocks), end + 4
}

func blockLabel(b *document.Block) string {
	switch b.Kind {
	case "heading":
		return fmt.Sprintf(i18n.T("标题 %d"), b.Level)
	case "code":
		return i18n.T("代码块")
	case "cell":
		return i18n.T("表格")
	case "quote", "blockquote":
		return i18n.T("引用")
	case "task":
		return i18n.T("任务")
	case "bullet":
		return i18n.T("无序列表")
	case "numbered":
		return i18n.T("有序列表")
	case "callout":
		return i18n.T("高亮块")
	case "toggle":
		return i18n.T("折叠块")
	}
	return i18n.T("正文")
}

func (e *Editor) Focused() bool { return e.focused }

// contentSpanAt returns the horizontal bounds of editable content at y in
// surface coordinates: the standard prose column, widened for any wide table
// spanning past the column margins at that vertical position.
func (e *Editor) contentSpanAt(y float32) (left, right float32) {
	left = e.padding
	right = e.padding + e.bodyWidth()
	for i := range e.decorationSpace.between(y-2, y+2) {
		d := *e.indexedDecoration(i)
		if d.kind == "table" && y >= d.rect.Y && y <= d.rect.Y+d.rect.H {
			left = min(left, d.rect.X)
			right = max(right, d.rect.X+d.rect.W)
		}
	}
	return left, right
}

// inSideMargin reports whether (x, y) lies in the left or right page margin
// outside the editable content column at y.
func (e *Editor) inSideMargin(x, y float32) bool {
	left, right := e.contentSpanAt(y)
	return x < left || x > right
}

// inInlineMathPopover reports whether (x, y) lies inside the active inline
// math editor popover.
func (e *Editor) inInlineMathPopover(x, y float32) bool {
	pop := e.inlinePopRect
	return e.inlinePopLayout != nil && pop.W > 0 &&
		x >= pop.X && x <= pop.X+pop.W && y >= pop.Y && y <= pop.Y+pop.H
}

// blur exits active editing on the writing surface, hiding the caret and
// dismissing transient block, formula, and menu states.
func (e *Editor) blur() {
	e.escapes.inner = 0
	e.tableHint = tableSelection{}
	e.UnmarkText()
	if p, ok := e.pendingImagePair(); ok {
		e.compileTypedImage(p.end + 1)
	}
	e.FlushNoteSection()
	if e.Anchor != e.Caret {
		e.SetSelection(e.Caret, e.Caret)
	}
	e.clearBlocks()
	e.blocks.marquee, e.blocks.marqueeArm = false, false
	e.dragging = false
	e.clearBlockDrag()
	e.pressedCodeID = ""
	e.pendingLink = linkSpan{}
	e.web.pressedCard = webTarget{}
	e.pendingToggleID = ""
	e.inlineEditing = ""
	e.inlineMath = inlineMathEdit{}
	e.inlinePopRect = ui.Rect{}
	e.inlinePopLayout = nil
	e.inlineScroll = inlineSourceScroll{}
	e.sourcePreview = sourcePreview{}
	e.mathEditing, e.mermaidEditing = "", ""
	e.slashOpen = false
	e.resetSlashSub()
	e.wiki.open = false
	e.complete.open = false
	e.menuOpen, e.menuID, e.menuSub = false, "", ""
	if e.contextOpen != nil {
		e.contextOpen.Set(false)
	}
	e.ctxMenuOpen = false
	e.selTurnOpen, e.selAlignOpen = false, false
	e.colorOpen, e.listNumOpen = false, false
	e.closeLangPicker()
	e.linkOpen = false
	e.markPop = markPopover{}
	e.annotatePanel = false
	e.colors = nil
	e.tableSel = tableSelection{}
	e.clearTableCellSel()
	e.cellFillOpen = false
	e.closeHeader()
	e.commitFrontmatterEdit()
	if e.imageCaptionID != "" {
		e.imageCaptionID = ""
		e.ready = false
	}
	e.focused = false
	e.RequestFocus = false
	e.blurStage = blurHold
}

// listNumber writes n as nested ordered lists count: 1, a, i by depth.
func listNumber(n, indent int) string {
	switch indent % 3 {
	case 1:
		out := ""
		for n > 0 {
			n--
			out = string(rune('a'+n%26)) + out
			n /= 26
		}
		return out
	case 2:
		var out strings.Builder
		for _, v := range []struct {
			value int
			digit string
		}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for n >= v.value {
				out.WriteString(v.digit)
				n -= v.value
			}
		}
		return out.String()
	}
	return fmt.Sprint(n)
}

// toggleFold folds or unfolds block id; a caret folded away moves to the
// end of the block that hides it.
func (e *Editor) toggleFold(id string) {
	if b := e.blockByID(id); b != nil && e.IsFolded(b) {
		e.unfoldPending = true
	}
	e.Engine.ToggleFold(id)
	e.sync()
	leaf := e.Engine.LeafAt(e.Caret)
	hidden := e.HiddenBlocks()
	if hidden[leaf.Owner] == id || hidden[leaf.Block.ID] == id {
		for _, l := range e.Doc.Leaves() {
			if l.Block.ID == id {
				e.SetSelection(l.End, l.End)
			}
		}
	}
}

// revealCaret unfolds a section the caret has moved into, as by arrow keys,
// undo or a search, so the caret is never inside folded text.
func (e *Editor) revealCaret() {
	key := [2]uint64{e.Revision(), uint64(e.Caret)}
	if key == e.revealKey {
		return
	}
	e.revealKey = key
	leaf := e.Engine.LeafAt(e.Caret)
	if e.Engine.Reveal(leaf.Owner) || e.Engine.Reveal(leaf.Block.ID) {
		e.unfoldPending = true
		e.sync()
		e.ready = false
		e.revealKey = [2]uint64{e.Revision(), uint64(e.Caret)}
	}
}

// ToggleFoldAtCaret folds or unfolds the heading, list item, toggle or code
// block holding the caret.
func (e *Editor) ToggleFoldAtCaret() {
	leaf := e.Engine.LeafAt(e.Caret)
	if isNormalCodeBlock(leaf.Block) {
		e.ToggleCodeFold(leaf.Block.ID)
		return
	}
	e.toggleFold(leaf.Block.ID)
}

// UnfoldAll opens every folded heading, list item, toggle and code block.
func (e *Editor) UnfoldAll() {
	changed := false
	var walk func([]*document.Block)
	walk = func(blocks []*document.Block) {
		for _, b := range blocks {
			if e.IsFolded(b) {
				e.unfoldPending = true
				e.Engine.ToggleFold(b.ID)
				changed = true
			}
			walk(b.Children)
		}
	}
	walk(e.Doc.Blocks)
	if changed {
		e.ready = false
	}
	e.sync()
}

// columnWidth is the text column's width: the reader's, kept between 560
// and 1200, or 820.
func columnWidth(w float32) float32 {
	if w <= 0 {
		return 820
	}
	return max(560, min(1200, w))
}

// bodyFamily is the family list body text is set in.
func bodyFamily(family string) string {
	if family == "" {
		return "system-ui"
	}
	return family
}

// Padding is the left margin of the page's text column, as last laid out.
func (e *Editor) Padding() float32 { return e.padding }

// BodyWidth is the width of the prose column between the page margins, as last laid out.
func (e *Editor) BodyWidth() float32 { return e.bodyWidth() }

// bodyWidth returns the prose column width between the left and right page margins.
func (e *Editor) bodyWidth() float32 {
	return max(80, e.width-e.padding-e.rightPadding)
}

// rowShowsInlineText reports whether row r paints ordinary inline text (and
// therefore may carry inline backgrounds such as inline code, highlights, tag
// badges, keycaps, inline TeX fills, or under-text annotations).
func (e *Editor) rowShowsInlineText(r row) bool {
	if r.layout == nil || r.leaf.Block == nil {
		return false
	}
	if r.leaf.Block.Kind == "code" || r.leaf.Block.Kind == "math" {
		return false
	}
	if r.picture != nil && !e.captionVisible(r.leaf.Block) {
		return false
	}
	return !r.mathHidden && !r.mermaidHidden && !isWhiteboardBlock(r.leaf.Block) && !r.boardEmbed && !r.pdfEmbed && !r.bookEmbed && !r.dbEmbed && r.noteSection == nil
}

// isTableLiftedRow reports whether row r belongs to a table row or column
// currently lifted onto its floating drag card by paintTables.
func (e *Editor) isTableLiftedRow(r row) bool {
	if e.printing || r.leaf.Block == nil || r.leaf.Block.Kind != "cell" {
		return false
	}
	ownerID := r.leaf.Owner
	if !(e.tableDrag.active && e.tableDrag.id == ownerID) && !(e.tableColDrag.active && e.tableColDrag.id == ownerID) {
		return false
	}
	_, rowIdx, colIdx, ok := e.Engine.CellAt(r.leaf.Block.ID)
	if !ok {
		return false
	}
	return (e.tableDrag.active && e.tableDrag.id == ownerID && e.tableDrag.from == rowIdx) ||
		(e.tableColDrag.active && e.tableColDrag.id == ownerID && e.tableColDrag.from == colIdx)
}

// seedOpenRevealOrder numbers visible annotations in page order before the
// split under/over annotation passes draw them.
func (e *Editor) seedOpenRevealOrder(rowSlack float32) {
	e.openReveal.order = nil
	if e.printing || e.reduceMotion || (!e.openReveal.pending && e.openReveal.at.IsZero()) {
		return
	}
	for i := range e.visibleRows(rowSlack) {
		r := *e.indexedRow(i)
		if !e.rowShowsInlineText(r) || r.rect.Y+r.rect.H < e.Scroll.Y()-rowSlack || r.rect.Y > e.Scroll.Y()+e.viewport+rowSlack {
			continue
		}
		for _, run := range annotationRuns(r.leaf.Block.Runs) {
			if _, ok := lookOf(run.variant); !ok {
				continue
			}
			if e.openReveal.order == nil {
				e.openReveal.order = map[int]int{}
			}
			a := r.leaf.Start + run.start
			if _, dup := e.openReveal.order[a]; !dup {
				e.openReveal.order[a] = len(e.openReveal.order)
			}
		}
	}
}

// paintRowInlineBackgrounds draws all inline fills that belong below
// block/cell/text selection and find highlights, and below text glyphs.
func (e *Editor) paintRowInlineBackgrounds(p *ui.Painter, shiftedBounds ui.Rect, r row) {
	e.paintInlineTexBackgrounds(p, shiftedBounds, r)
	e.paintKeycaps(p, shiftedBounds, r)
	r.layout.TextLayout.DrawBackgrounds(p, shiftedBounds.X+r.x, shiftedBounds.Y+r.y)
	e.paintAnnotations(p, shiftedBounds, r, true)
}

// paintKeycaps draws 3-layer rounded 3D keycap surfaces behind Style.Kbd stretches.
func (e *Editor) paintKeycaps(p *ui.Painter, bounds ui.Rect, r row) {
	if r.layout == nil || r.mathHidden || r.mermaidHidden || r.leaf.Block == nil || r.leaf.Block.Kind == "code" || r.leaf.Block.Kind == "math" || r.leaf.Block.Kind == "raw" {
		return
	}
	runs := kbdRuns(r.leaf.Block.Runs)
	if len(runs) == 0 {
		return
	}
	size := r.size
	if size <= 0 {
		size = 16
	}
	for _, kr := range runs {
		rects := r.layout.SelectionRects(ui.TextInputRange{Start: kr.start, End: kr.end})
		if k := len(rects) - 1; k >= 0 && kr.trimLast {
			rects[k].W -= e.trailingPadAtBlock(r.leaf.Block, kr.end, size)
		}
		for _, rect := range rects {
			if rect.W < 1 || rect.H <= 0 {
				continue
			}
			faceX := bounds.X + r.x + rect.X - 3.5
			faceW := rect.W + 7
			faceH := min(rect.H-1, max(15, size*0.84*1.55))
			faceY := bounds.Y + r.y + rect.Y + (rect.H-faceH)/2 - 0.5
			const rad = float32(4.5)
			p.Fill(ui.Rect{X: faceX, Y: faceY + 1.5, W: faceW, H: faceH}, e.page.CodeBorder, rad)
			p.Fill(ui.Rect{X: faceX, Y: faceY, W: faceW, H: faceH}, e.page.Popover, rad)
			p.Border(ui.Rect{X: faceX, Y: faceY, W: faceW, H: faceH}, e.page.CodeBorder, 1, rad)
		}
	}
}
