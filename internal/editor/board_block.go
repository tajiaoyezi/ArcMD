package editor

import (
	"errors"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/pdf"
	"github.com/Ciao1019/ArcMD/internal/textlayout"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	boardDefaultEditH = float32(440)
	boardMinEditH     = float32(260)
	boardMaxEditH     = float32(760)
	boardRestMaxH     = float32(420)
	boardMargin       = float32(14)
)

type boardSceneCache struct {
	src   string
	scene *whiteboard.Scene
	err   error
}

type embedBoardCache struct {
	rev   uint64
	scene *whiteboard.Scene
	err   error
	// looked is the resourceGeneration in which it was loaded.
	looked uint64
}

// boardSync is what the canvas of an embedded board has of its file: the
// revision of the file, and the version of the canvas that showed it. A canvas
// with another version has drawings that the file does not have.
type boardSync struct{ rev, version uint64 }

func isWhiteboardBlock(b *document.Block) bool {
	if b == nil || b.Kind != "code" {
		return false
	}
	lang := strings.TrimSpace(b.Language)
	return strings.EqualFold(lang, "excalidraw") || strings.EqualFold(lang, "whiteboard")
}

func isWhiteboardURL(raw string) bool {
	clean, _, _ := strings.Cut(strings.TrimSpace(raw), "#")
	clean, _, _ = strings.Cut(clean, "?")
	base := path.Base(strings.ReplaceAll(clean, `\`, "/"))
	low := strings.ToLower(base)
	return (len(low) > len(".excalidraw.svg") && strings.HasSuffix(low, ".excalidraw.svg")) ||
		(len(low) > len(".excalidraw") && strings.HasSuffix(low, ".excalidraw"))
}

func isWhiteboardEmbed(b *document.Block) bool {
	if b == nil || b.Kind != "image" {
		return false
	}
	return isWhiteboardURL(b.URL)
}

func isAtomicVisualBlock(b *document.Block) bool {
	return isWebCard(b) || isWhiteboardEmbed(b) || isWhiteboardBlock(b) || isPDFEmbed(b) || isBookEmbed(b) || isDatabaseBlock(b) || isNoteSectionEmbed(b)
}

func (e *Editor) deleteAtomicBlock(id string, backward bool) {
	if e.ReadOnly || id == "" {
		return
	}
	if e.boardEditing == id {
		e.boardEditing = ""
	}
	if e.boardModalID == id {
		e.boardModalID = ""
	}
	if e.pdfBrowsing == id {
		e.pdfBrowsing = ""
	}
	if e.pdfModalID == id {
		e.pdfModalID = ""
	}
	if e.bookBrowsing == id {
		e.bookBrowsing = ""
	}
	if e.bookModalID == id {
		e.bookModalID = ""
	}
	if e.imageCaptionID == id {
		e.imageCaptionID = ""
	}
	e.clearBlocks()
	e.Engine.RemoveBlock(id, backward)
	e.sync()
	e.ready = false
	e.reveal = true
	e.vertical = false
}

func (e *Editor) copySingleBlock(b *document.Block, write func(string)) {
	if b == nil {
		return
	}
	doc := document.New()
	doc.Blocks = []*document.Block{b.Clone()}
	e.writeFragment(doc, "", write)
}

// boardOpens reports whether the board of the block id can be drawn on. One
// that cannot be read keeps its card, which tells why: the first stroke on an
// empty canvas would replace all that is on the board. One without a file gets
// it with the first stroke. A locked one could not be saved.
func (e *Editor) boardOpens(id string) bool {
	b := e.blockByID(id)
	if b == nil {
		return true
	}
	if isWhiteboardEmbed(b) && e.whiteboardLocked != nil && e.whiteboardLocked(b.URL) {
		return false
	}
	var err error
	if isWhiteboardEmbed(b) && e.loadWhiteboard != nil {
		_, _, err = e.loadWhiteboard(b.URL)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) || e.boardForBlock(b) == nil {
		e.ready = false
		e.updateAfter(0)
		return false
	}
	return true
}

func (e *Editor) startBoardEditing(id string) {
	if id != "" && !e.boardOpens(id) {
		return
	}
	e.boardEditing = id
	e.boardFocusPending = id != ""
	e.ready = false
	e.updateAfter(0)
}

func (e *Editor) openBoardModal(id string) {
	if e.ReadOnly || id == "" || !e.boardOpens(id) {
		return
	}
	e.boardModalID = id
	e.boardModalFocusPending = true
	e.ready = false
	if b := e.blockByID(id); b != nil {
		if board := e.boardForBlock(b); board != nil {
			board.RequestFit()
		}
	}
	e.updateAfter(0)
}

func (e *Editor) closeBoardModal(id string, board *Board) {
	if board != nil {
		e.commitBoardToBlock(id, board)
	}
	e.boardModalID = ""
	e.ready = false
	if e.boardEditing == id {
		if board != nil {
			board.RequestFit()
		}
		e.boardFocusPending = true
	} else {
		e.Focus()
	}
	e.updateAfter(0)
}

// EditWhiteboardBlock opens the inline interactive whiteboard editor for block id.
func (e *Editor) EditWhiteboardBlock(id string) {
	if e.ReadOnly {
		return
	}
	e.startBoardEditing(id)
}

// InsertWhiteboard inserts a starter hand-drawn whiteboard at the caret and
// opens it directly in interactive editing mode. When CreateWhiteboard is wired,
// it creates an amphibious *.excalidraw.svg image asset so standard Markdown
// viewers (Typora, GitHub, browsers) render the vector drawing directly.
func (e *Editor) InsertWhiteboard() {
	if e.ReadOnly {
		return
	}
	starter := whiteboard.StarterScene()
	var targetID string
	if e.createWhiteboard != nil {
		if url, err := e.createWhiteboard(starter); err == nil && url != "" {
			b := document.NewBlock("image", i18n.T("手绘白板"))
			b.URL = url
			targetID = b.ID
			e.Engine.Insert(b)
			e.startBoardEditing(targetID)
			e.sync()
			e.reveal = true
			return
		}
	}
	src, err := starter.Encode()
	if err != nil {
		return
	}
	b := document.NewBlock("code", src)
	b.Language = "excalidraw"
	targetID = b.ID
	e.Engine.Insert(b)
	e.startBoardEditing(targetID)
	e.sync()
	e.reveal = true
}

func (e *Editor) whiteboardSceneFor(id, src string) (*whiteboard.Scene, error) {
	if e.boardScenes == nil {
		e.boardScenes = map[string]boardSceneCache{}
	}
	if c, ok := e.boardScenes[id]; ok && c.src == src {
		return c.scene, c.err
	}
	scene, err := whiteboard.Decode(src)
	e.boardScenes[id] = boardSceneCache{src: src, scene: scene, err: err}
	return scene, err
}

// boardForBlock is the canvas of the board of b with what its file, or the
// block, has now, or nil when that cannot be read.
func (e *Editor) boardForBlock(b *document.Block) *Board {
	if b == nil {
		return nil
	}
	if e.boards == nil {
		e.boards = map[string]*Board{}
	}
	if isWhiteboardEmbed(b) {
		if e.boardSyncs == nil {
			e.boardSyncs = map[string]boardSync{}
		}
		var scene *whiteboard.Scene
		var rev uint64
		var err error
		if e.loadWhiteboard != nil {
			scene, rev, err = e.loadWhiteboard(b.URL)
		}
		board, ok := e.boards[b.ID]
		if !ok {
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			board = NewBoard(scene.Clone())
			e.boards[b.ID] = board
			e.boardSyncs[b.ID] = boardSync{rev, board.Version()}
			return board
		}
		// What is drawn and not in the file yet stays: saving it settles which
		// of the two the file gets.
		synced := e.boardSyncs[b.ID]
		if err == nil && scene != nil && rev != synced.rev && board.Version() == synced.version && !board.busy() {
			board.follow(scene)
			e.boardSyncs[b.ID] = boardSync{rev, board.Version()}
		}
		return board
	}
	if e.boardSynced == nil {
		e.boardSynced = map[string]string{}
	}
	src := b.Text()
	board, ok := e.boards[b.ID]
	if !ok || e.boardSynced[b.ID] != src {
		scene, err := whiteboard.Decode(src)
		if err != nil {
			return nil
		}
		if !ok {
			board = NewBoard(scene)
			e.boards[b.ID] = board
		} else {
			board.ReplaceScene(scene, false)
		}
		e.boardSynced[b.ID] = src
	}
	return board
}

func (e *Editor) commitBoardToBlock(id string, b *Board) {
	if b == nil || e.ReadOnly {
		return
	}
	blk := e.blockByID(id)
	if blk == nil {
		return
	}
	if isWhiteboardEmbed(blk) {
		if e.saveWhiteboard != nil {
			if b.Version() == e.boardSyncs[id].version {
				e.boardForBlock(blk) // the file may have changed, the canvas did not
			}
			rev := e.saveWhiteboard(blk.URL, b.SceneSnapshot(), e.boardSyncs[id].rev)
			if rev == 0 {
				return // the canvas still has what could not be saved
			}
			if e.boardSyncs == nil {
				e.boardSyncs = map[string]boardSync{}
			}
			e.boardSyncs[id] = boardSync{rev, b.Version()}
			delete(e.embedBoards, blk.URL)
		}
		return
	}
	encoded, err := b.SceneSnapshot().Encode()
	if err != nil {
		return
	}
	if e.boardSynced == nil {
		e.boardSynced = map[string]string{}
	}
	if e.boardSynced[id] == encoded {
		return
	}
	e.boardSynced[id] = encoded
	e.Engine.Edit(func() {
		blk.Runs = []document.Run{{Text: encoded}}
	})
	e.sync()
}

func (e *Editor) whiteboardRow(r *row, o Options, gap float32) float32 {
	b := r.leaf.Block
	src := b.Text()
	editing := !e.printing && !e.ReadOnly && e.boardEditing == b.ID && e.boardModalID != b.ID && e.boardForBlock(b) != nil
	r.boardEditing = editing
	r.boardEmbed = false
	e.hasMediaEmbeds = true
	r.boardErr = ""
	r.boardError = nil
	r.boardScene = nil

	if editing {
		h := boardDefaultEditH
		if custom, ok := e.boardHeights[b.ID]; ok {
			h = max(boardMinEditH, min(boardMaxEditH, custom))
		}
		r.boardRect = ui.Rect{X: r.rect.X, Y: r.rect.Y + boardMargin, W: r.rect.W, H: h}
		r.rect.H = 2*boardMargin + h + gap
		return r.rect.H
	}

	scene, err := e.whiteboardSceneFor(b.ID, src)
	if err != nil {
		r.boardErr = i18n.T("白板无法打开") + ": " + err.Error()
		r.boardError = textlayout.ShapeText(r.boardErr, style.Of(style.Font("system-ui"), style.FontSize(13)), max(40, r.rect.W-24))
		_, eh := r.boardError.Size()
		h := max(48, eh+24)
		r.boardRect = ui.Rect{X: r.rect.X, Y: r.rect.Y + boardMargin, W: r.rect.W, H: h}
		r.rect.H = 2*boardMargin + h + gap
		return r.rect.H
	}
	r.boardScene = scene
	h := boardPreviewHeight(scene, r.rect.W, e.printing)
	r.boardRect = ui.Rect{X: r.rect.X, Y: r.rect.Y + boardMargin, W: r.rect.W, H: h}
	r.rect.H = 2*boardMargin + h + gap
	return r.rect.H
}

func (e *Editor) layoutWhiteboardEmbed(r *row, o Options, gap float32) float32 {
	b := r.leaf.Block
	r.boardEmbed = true
	e.hasMediaEmbeds = true
	editing := !e.printing && !e.ReadOnly && e.saveWhiteboard != nil && e.boardEditing == b.ID && e.boardModalID != b.ID && e.boardForBlock(b) != nil
	r.boardEditing = editing
	r.boardErr = ""
	r.boardError = nil
	r.boardScene = nil

	if editing {
		availW := r.rect.W
		if b.ImageWidth > 120 {
			availW = min(availW, b.ImageWidth)
		}
		h := boardDefaultEditH
		if custom, ok := e.boardHeights[b.ID]; ok {
			h = max(boardMinEditH, min(boardMaxEditH, custom))
		}
		x := r.rect.X + (r.rect.W-availW)/2
		r.boardRect = ui.Rect{X: x, Y: r.rect.Y + boardMargin, W: availW, H: h}
		r.rect.H = 2*boardMargin + h + gap
		return r.rect.H
	}

	if e.loadWhiteboard == nil {
		r.boardErr = i18n.T("白板无法打开")
		r.boardError = textlayout.ShapeText(r.boardErr, style.Of(style.Font("system-ui"), style.FontSize(13)), max(40, r.rect.W-24))
		r.boardRect = ui.Rect{X: r.rect.X, Y: r.rect.Y + boardMargin, W: r.rect.W, H: 64}
		r.rect.H = 2*boardMargin + 64 + gap
		return r.rect.H
	}
	scene, rev, err := e.loadWhiteboard(b.URL)
	if e.embedBoards == nil {
		e.embedBoards = map[string]embedBoardCache{}
	}
	e.embedBoards[b.URL] = embedBoardCache{rev: rev, scene: scene, err: err, looked: e.resourceGeneration}
	if err != nil || scene == nil {
		msg := i18n.T("白板无法打开")
		if err != nil {
			msg += ": " + err.Error()
		}
		r.boardErr = msg
		r.boardError = textlayout.ShapeText(msg, style.Of(style.Font("system-ui"), style.FontSize(13)), max(40, r.rect.W-24))
		_, eh := r.boardError.Size()
		h := max(64, eh+28)
		r.boardRect = ui.Rect{X: r.rect.X, Y: r.rect.Y + boardMargin, W: r.rect.W, H: h}
		r.rect.H = 2*boardMargin + h + gap
		return r.rect.H
	}
	r.boardScene = scene

	availW := r.rect.W
	if b.ImageWidth > 120 {
		availW = min(availW, b.ImageWidth)
	}
	h := boardPreviewHeight(scene, availW, e.printing)
	x := r.rect.X + (r.rect.W-availW)/2
	r.boardRect = ui.Rect{X: x, Y: r.rect.Y + boardMargin, W: availW, H: h}
	r.rect.H = 2*boardMargin + h + gap
	return r.rect.H
}

// boardLocked reports whether err is for a board whose file is there but could
// not be read, as while a sync has it open. That passes without a change of the
// file.
func boardLocked(err error) bool {
	var file *fs.PathError
	return errors.As(err, &file) && !errors.Is(err, fs.ErrNotExist)
}

// awaitBoards looks again in a moment for the boards on the page that are
// locked.
func (e *Editor) awaitBoards() {
	for _, cached := range e.embedBoards {
		if boardLocked(cached.err) {
			e.updateAfter(time.Second)
			return
		}
	}
}

// boardsStale reports whether the file of a board on the page changed since it
// was laid out, or can be read by now. One that could not be read for another
// reason than a lock needs a change first, and looking for a file that is not
// there goes through the whole space.
func (e *Editor) boardsStale() bool {
	if e.loadWhiteboard == nil {
		return false
	}
	for url, cached := range e.embedBoards {
		if cached.err != nil && !boardLocked(cached.err) {
			if cached.looked == e.resourceGeneration {
				continue
			}
			cached.looked = e.resourceGeneration
			e.embedBoards[url] = cached
		}
		if _, rev, err := e.loadWhiteboard(url); err == nil && (cached.err != nil || rev != cached.rev) {
			return true
		}
	}
	return false
}

// followBoards has the canvases that are open take in what changed in the
// files of their boards.
func (e *Editor) followBoards() {
	for _, id := range []string{e.boardEditing, e.boardModalID} {
		if id == "" {
			continue
		}
		if b := e.blockByID(id); b != nil && isWhiteboardEmbed(b) {
			e.boardForBlock(b)
		}
	}
}

func boardPreviewHeight(scene *whiteboard.Scene, width float32, printing bool) float32 {
	if scene == nil || len(scene.Elements) == 0 {
		return 140
	}
	sb := whiteboard.SceneBounds(scene)
	if sb.Empty() {
		return 140
	}
	pad := float32(24)
	availW := max(40, width-2*pad)
	scale := min(1.0, availW/sb.W)
	h := sb.H*scale + 2*pad
	if printing {
		return max(96, min(680, h))
	}
	return max(120, min(boardRestMaxH, h))
}

func (e *Editor) paintWhiteboardRow(p *ui.Painter, bounds ui.Rect, r row, t *ui.Theme) bool {
	if !isWhiteboardBlock(r.leaf.Block) && !r.boardEmbed {
		return false
	}
	if r.boardEditing {
		return true // painted by interactive BoardView overlay in boardControls
	}
	dx, dy := e.visualOffset(r)
	box := r.boardRect
	box.X += bounds.X + dx
	box.Y += bounds.Y + dy

	hovered := !e.printing && (e.hovered(r.boardRect, 0) || e.boardHoverID == r.leaf.Block.ID)
	caretSelected := !e.printing && e.focused && len(e.blocks.ids) == 0 && e.Anchor == e.Caret && e.Engine.LeafAt(e.Caret).Block.ID == r.leaf.Block.ID
	sel := e.Selection().Range
	rangeSelected := !e.printing && e.focused && len(e.blocks.ids) == 0 && e.Anchor != e.Caret && sel.End > r.leaf.Start && sel.Start < r.leaf.End

	if r.boardError != nil {
		p.StrokeDashed(box, e.page.Caption, 8, 1)
		ew, eh := r.boardError.Size()
		r.boardError.Draw(p, box.X+(box.W-ew)/2, box.Y+(box.H-eh)/2, t.Danger)
		if caretSelected {
			p.Border(box, t.Accent, 2, 8)
		}
		if rangeSelected {
			p.Fill(box, t.Selection, 8)
		}
		return true
	}

	wb := e.page.Whiteboard
	if r.boardEmbed || hovered || caretSelected {
		p.Fill(box, wb.Canvas, 10)
		border := e.page.CodeBorder
		strokeW := float32(1)
		switch {
		case caretSelected:
			border = t.Accent
			strokeW = 2
		case hovered:
			border = t.Accent.Alpha(0.45)
		}
		p.Border(box, border, strokeW, 10)
	}
	if r.boardScene != nil && len(r.boardScene.Elements) > 0 {
		PaintSceneFit(p, box, r.boardScene, wb, t, 20)
	} else if !e.printing {
		hint := textlayout.ShapeText(i18n.T("白板暂无图形"), style.Of(style.Font("system-ui"), style.FontSize(13)), 0)
		hw, hh := hint.Size()
		hint.Draw(p, box.X+(box.W-hw)/2, box.Y+(box.H-hh)/2, e.page.Placeholder)
	}

	if r.boardEmbed && !e.printing {
		badge := textlayout.ShapeText(path.Base(r.leaf.Block.URL), style.Of(style.Font("system-ui"), style.FontSize(11), style.FontWeight(500)), 0)
		bw, bh := badge.Size()
		pill := ui.Rect{X: box.X + 10, Y: box.Y + box.H - bh - 14, W: min(box.W-20, bw+14), H: bh + 6}
		p.Fill(pill, wb.IslandFill, 6)
		p.Border(pill, wb.IslandBorder, 1, 6)
		badge.Draw(p, pill.X+7, pill.Y+3, e.page.Caption)
	}
	if rangeSelected {
		p.Fill(box, t.Selection, 10)
	}
	return true
}

func boardEditButtonRect(d decoration) ui.Rect {
	return ui.Rect{X: d.rect.X + d.rect.W - 244, Y: d.rect.Y + 8, W: 76, H: 24}
}

func boardExpandButtonRect(d decoration) ui.Rect {
	return ui.Rect{X: d.rect.X + d.rect.W - 162, Y: d.rect.Y + 8, W: 76, H: 24}
}

func boardSaveFileButtonRect(d decoration) ui.Rect {
	return ui.Rect{X: d.rect.X + d.rect.W - 350, Y: d.rect.Y + 8, W: 100, H: 24}
}

func boardCopySVGButtonRect(d decoration) ui.Rect {
	return ui.Rect{X: d.rect.X + d.rect.W - 80, Y: d.rect.Y + 8, W: 72, H: 24}
}

func boardEmbedOpenRect(d decoration) ui.Rect {
	return ui.Rect{X: d.rect.X + d.rect.W - 170, Y: d.rect.Y + 8, W: 74, H: 24}
}

func boardEmbedSplitRect(d decoration) ui.Rect {
	return ui.Rect{X: d.rect.X + d.rect.W - 90, Y: d.rect.Y + 8, W: 82, H: 24}
}

type boardHoverAction uint8

const (
	hoverNone boardHoverAction = iota
	hoverEdit
	hoverExpand
	hoverOpen
	hoverSplit
)

type boardHoverPill struct {
	rect   ui.Rect
	icon   *ui.SVG
	label  string
	action boardHoverAction
}

func (e *Editor) embedHoverPills(d decoration) []boardHoverPill {
	var pills []boardHoverPill
	rx := d.rect.X + d.rect.W - 8
	push := func(w float32, icon *ui.SVG, label string, act boardHoverAction) {
		if rx-w < d.rect.X+8 {
			return
		}
		rx -= w
		pills = append(pills, boardHoverPill{
			rect:   ui.Rect{X: rx, Y: d.rect.Y + 8, W: w, H: 24},
			icon:   icon,
			label:  label,
			action: act,
		})
		rx -= 6
	}
	if e.openWhiteboard != nil {
		push(84, iconExternalSplit, i18n.T("在分屏中编辑"), hoverSplit)
		push(74, iconWhiteboard, i18n.T("打开白板"), hoverOpen)
	}
	if !e.ReadOnly && e.saveWhiteboard != nil {
		push(76, iconMaximize, i18n.T("放大画布"), hoverExpand)
		push(76, iconPencil, i18n.T("编辑画布"), hoverEdit)
	}
	return pills
}

func (e *Editor) paintWhiteboardHover(p *ui.Painter, bounds ui.Rect, d decoration, t *ui.Theme) {
	// Hover action pills are rendered as interactive buttons in boardControls.
	_, _, _, _ = p, bounds, d, t
}

func (e *Editor) whiteboardControl(d decoration, x, y float32) bool {
	in := func(r ui.Rect) bool { return x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H }
	if d.boardEditing {
		return false
	}
	if d.boardEmbed {
		for _, pill := range e.embedHoverPills(d) {
			if !in(pill.rect) {
				continue
			}
			switch pill.action {
			case hoverEdit:
				e.startBoardEditing(d.id)
				return true
			case hoverExpand:
				e.openBoardModal(d.id)
				return true
			case hoverOpen:
				if e.openWhiteboard != nil {
					e.openWhiteboard(d.boardURL, false)
					return true
				}
			case hoverSplit:
				if e.openWhiteboard != nil {
					e.openWhiteboard(d.boardURL, true)
					return true
				}
			}
		}
		return false
	}
	if !e.ReadOnly && e.saveBlockAsWhiteboard != nil && d.rect.W >= 370 && in(boardSaveFileButtonRect(d)) {
		if b := e.blockByID(d.id); b != nil {
			if scene, err := e.whiteboardSceneFor(d.id, b.Text()); err == nil {
				e.saveBlockAsWhiteboard(d.id, scene.Clone())
			}
		}
		return true
	}
	if !e.ReadOnly && in(boardEditButtonRect(d)) {
		e.startBoardEditing(d.id)
		return true
	}
	if !e.ReadOnly && in(boardExpandButtonRect(d)) {
		e.openBoardModal(d.id)
		return true
	}
	if in(boardCopySVGButtonRect(d)) {
		if b := e.blockByID(d.id); b != nil {

			if scene, err := e.whiteboardSceneFor(d.id, b.Text()); err == nil && e.services != nil {
				e.services.WriteClipboard(whiteboard.ExportSVG(scene, whiteboard.DefaultLightPalette()))
				e.copiedID, e.copiedAt = d.id, e.lastInput
			}
		}
		return true
	}
	return false
}

// boardControls renders interactive inline BoardView overlays and rest-mode hit
// boxes, context menus, and hover action pills for visible whiteboards,
// returning the block ID rendered inline in this build pass (if any).
func (e *Editor) boardControls(o Options, r row, bounds func() ui.Rect, m *editorMount) {
	c := ui.Current()
	t := o.Theme
	services := c
	box := ui.Untrack(bounds)
	b := r.leaf.Block
	id := b.ID

	if !e.ReadOnly && r.boardEditing && id == e.boardEditing && e.boardModalID != id {
		board := e.boardForBlock(b)
		if board == nil {
			return
		}

		if e.boardFocusPending {
			board.Focus()
			e.boardFocusPending = false
		}

		card := ui.Column().Key("inline-board:"+id).Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Radius(10), style.Background(e.page.Whiteboard.Canvas), style.BorderWidth(1.25), style.BorderColor(t.Accent.Alpha(0.45)), style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 18, Spread: 0, Color: e.page.MathShadow}), style.Overflow(style.Clip)).Style(style.Width(box.W), style.Height(box.H))

		ui.Watch(bounds, func(box, _ ui.Rect) {
			card.Style(style.Left(box.X), style.Top(box.Y), style.Width(box.W), style.Height(box.H))
		})
		card.Children(func() {
			BoardView(board, BoardOptions{
				Theme:             t,
				Page:              e.page,
				Compact:           true,
				ReadOnly:          e.ReadOnly,
				WikiSuggest:       e.boardWikiSuggest,
				OpenWiki:          e.openWikiSplit,
				UserLibrary:       o.UserWhiteboardLib,
				SaveUserLibrary:   o.SaveWhiteboardLib,
				ImportLibraryFile: o.ImportWhiteboardLib,
				ExpandModal:       func() { e.openBoardModal(id) },
				Done: func() {
					e.commitBoardToBlock(id, board)
					e.boardEditing = ""
					e.ready = false
					e.Focus()
				},
				OnChange: func() {
					e.commitBoardToBlock(id, board)
				},
			})
		})

		// Bottom resize handle bar to adjust inline canvas height.
		return
	}

	label := i18n.T("手绘白板")
	if r.boardEmbed && b.URL != "" {
		label = i18n.T("手绘白板") + ": " + path.Base(b.URL)
	}
	hit := ui.Box().Key("board-rest:"+id).Style(style.Position(style.Absolute), style.Left(box.X), style.Top(box.Y), style.Cursor(style.CursorPointer)).Style(style.Width(box.W), style.Height(max(24, box.H))).Focusable().Role(ui.RoleButton).
		Label(label)
	hit.OnClick(func() {
		e.clearBlocks()
		if e.imageCaptionID != "" {
			e.imageCaptionID, e.ready = "", false
		}
		e.FocusBlock(id)
	})
	hit.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 0 && ev.Clicks == 2 {
			defer e.invalidate()
			if !e.ReadOnly && (isWhiteboardBlock(b) || (isWhiteboardEmbed(b) && e.saveWhiteboard != nil)) {
				e.startBoardEditing(id)
			} else if r.boardEmbed && e.openWhiteboard != nil {
				e.openWhiteboard(b.URL, false)
			}
		}
	})
	radius := float32(10)
	if r.boardError != nil {
		radius = 8
	}
	hit.Style(style.Focused(style.BorderWidth(2), style.BorderColor(t.Accent), style.Radius(radius)))

	handleCanvasInput := canvasinput.Handler(func(ev canvasinput.Event) bool {
		switch ev.Kind {
		case canvasinput.Command:
			switch ev.Text {
			case "delete":
				if e.ReadOnly {
					e.refused = true
					e.invalidate()
					return true
				}
				e.deleteAtomicBlock(id, true)
				e.Focus()
				return true
			case "cut":
				e.copySingleBlock(b, services.WriteClipboard)
				if e.ReadOnly {
					e.refused = true
					e.invalidate()
				} else {
					e.deleteAtomicBlock(id, true)
				}
				e.Focus()
				return true
			case "copy":
				e.copySingleBlock(b, services.WriteClipboard)
				return true
			case "undo":
				e.Undo()
				e.Focus()
				return true
			case "redo":
				e.Redo()
				e.Focus()
				return true
			case "selectAll":
				e.selectAll()
				e.Focus()
				return true
			}
			return false
		case canvasinput.KeyDown:
			for _, res := range e.reserved {
				if res.Mods == ev.Mods && res.Key == ev.Key {
					return false
				}
			}
			switch {
			case ev.Key == ui.KeyBackspace || ev.Key == ui.KeyDelete:
				if e.ReadOnly {
					e.refused = true
					e.invalidate()
					return true
				}
				e.deleteAtomicBlock(id, ev.Key == ui.KeyBackspace)
				e.Focus()
				return true
			case ev.Key == ui.KeyEnter && ev.Mods == 0:
				if !e.ReadOnly && (isWhiteboardBlock(b) || (isWhiteboardEmbed(b) && e.saveWhiteboard != nil)) {
					e.startBoardEditing(id)
					return true
				}
				if r.boardEmbed && e.openWhiteboard != nil {
					e.openWhiteboard(b.URL, false)
					return true
				}
				return false
			case ev.Key == ui.KeyEscape && ev.Mods == 0:
				e.Focus()
				return true
			case (ev.Key == ui.KeyLeft || ev.Key == ui.KeyUp) && ev.Mods == 0:
				e.SetSelection(max(0, r.leaf.Start-1), max(0, r.leaf.Start-1))
				e.Focus()
				return true
			case (ev.Key == ui.KeyRight || ev.Key == ui.KeyDown) && ev.Mods == 0:
				e.SetSelection(min(e.Len(), r.leaf.End+1), min(e.Len(), r.leaf.End+1))
				e.Focus()
				return true
			case ev.Mods == ui.Cmd && ev.Key == ui.KeyX:
				e.copySingleBlock(b, services.WriteClipboard)
				if e.ReadOnly {
					e.refused = true
					e.invalidate()
				} else {
					e.deleteAtomicBlock(id, true)
				}
				e.Focus()
				return true
			case ev.Mods == ui.Cmd && ev.Key == ui.KeyC:
				e.copySingleBlock(b, services.WriteClipboard)
				return true
			case ev.Mods == ui.Cmd && ev.Key == ui.KeyZ:
				e.Undo()
				e.Focus()
				return true
			case ev.Mods == ui.Cmd|ui.Shift && ev.Key == ui.KeyZ:
				e.Redo()
				e.Focus()
				return true
			case ev.Mods == ui.Cmd && ev.Key == ui.KeyA:
				e.selectAll()
				e.Focus()
				return true
			}
		}
		return false
	})
	handleCanvasInput.Keys(hit)
	hit.TextClient(commandTextClient{run: func(name string, do bool) bool {
		switch name {
		case "delete", "cut":
			if e.ReadOnly {
				if do {
					handleCanvasInput(canvasinput.Event{Kind: canvasinput.Command, Text: name})
				}
				return false
			}
			if do {
				return handleCanvasInput(canvasinput.Event{Kind: canvasinput.Command, Text: name})
			}
			return true
		case "copy", "selectAll", "undo", "redo":
			if do {
				return handleCanvasInput(canvasinput.Event{Kind: canvasinput.Command, Text: name})
			}
			return true
		}
		return false
	}})
	glassContextMenu(hit, c.Theme(), e.page, func(m *PopupMenu) {
		hasItems := false
		if r.boardEmbed {
			if !e.ReadOnly && e.saveWhiteboard != nil {
				GlassMenuItem(m, iconPencil, i18n.T("编辑画布")).OnClick(func() {
					e.startBoardEditing(id)
				})
				GlassMenuItem(m, iconMaximize, i18n.T("放大画布")).OnClick(func() {
					e.openBoardModal(id)
				})
				hasItems = true
			}
			if e.openWhiteboard != nil {
				GlassMenuItem(m, iconWhiteboard, i18n.T("打开白板")).OnClick(func() {
					e.openWhiteboard(b.URL, false)
				})
				GlassMenuItem(m, iconExternalSplit, i18n.T("在分屏中编辑")).OnClick(func() {
					e.openWhiteboard(b.URL, true)
				})
				hasItems = true
			}
			if o.RevealImage != nil {
				if hasItems {
					m.Separator()
				}
				GlassMenuItem(m, iconExternalLink, i18n.T("在文件夹中显示")).OnClick(func() {
					o.RevealImage(b.URL)
				})
				hasItems = true
			}
		} else {
			if !e.ReadOnly {
				GlassMenuItem(m, iconPencil, i18n.T("编辑画布")).OnClick(func() {
					e.startBoardEditing(id)
				})
				GlassMenuItem(m, iconMaximize, i18n.T("放大画布")).OnClick(func() {
					e.openBoardModal(id)
				})
				hasItems = true
				if e.saveBlockAsWhiteboard != nil && r.boardError == nil {
					GlassMenuItem(m, iconFileDoc, i18n.T("存为独立白板")).OnClick(func() {
						if scene, err := e.whiteboardSceneFor(id, b.Text()); err == nil {
							e.saveBlockAsWhiteboard(id, scene.Clone())
						}
					})
				}
			}
			if r.boardError == nil {
				GlassMenuItem(m, iconCopy, i18n.T("复制 SVG")).OnClick(func() {

					if scene, err := e.whiteboardSceneFor(id, b.Text()); err == nil && services != nil {
						services.WriteClipboard(whiteboard.ExportSVG(scene, whiteboard.DefaultLightPalette()))
						e.copiedID, e.copiedAt = id, c.Now()
					}
				})
				hasItems = true
			}
		}
		if !e.ReadOnly {
			if hasItems {
				m.Separator()
			}
			GlassDangerMenuItem(m, iconTrash, i18n.T("删除")).OnClick(func() {
				e.deleteAtomicBlock(id, true)
				e.Focus()
			})
		}
	})

	type restPill struct {
		key    string
		rect   ui.Rect
		icon   *ui.SVG
		label  string
		isCopy bool
		run    func()
	}
	var items []restPill
	copied := func() bool {
		if m != nil {
			m.revision.Get()
		}
		return id == e.copiedID && ui.Current().Now().Sub(e.copiedAt) < 1500*time.Millisecond
	}
	if ui.Untrack(copied) {
		e.updateAfter(1500*time.Millisecond - c.Now().Sub(e.copiedAt))
	}
	dec := decoration{rect: box}
	if r.boardEmbed {
		embedPills := e.embedHoverPills(dec)
		for j := len(embedPills) - 1; j >= 0; j-- {
			pill := embedPills[j]
			key := "pill"
			var run func()
			switch pill.action {
			case hoverEdit:
				key = "edit"
				run = func() { e.startBoardEditing(id) }
			case hoverExpand:
				key = "expand"
				run = func() { e.openBoardModal(id) }
			case hoverOpen:
				key = "open"
				run = func() {
					if e.openWhiteboard != nil {
						e.openWhiteboard(b.URL, false)
					}
				}
			case hoverSplit:
				key = "split"
				run = func() {
					if e.openWhiteboard != nil {
						e.openWhiteboard(b.URL, true)
					}
				}
			}
			items = append(items, restPill{key: key, rect: pill.rect, icon: pill.icon, label: pill.label, run: run})
		}
	} else {
		if !e.ReadOnly {
			if e.saveBlockAsWhiteboard != nil && box.W >= 370 {
				items = append(items, restPill{
					key:   "save",
					rect:  boardSaveFileButtonRect(dec),
					icon:  iconWhiteboard,
					label: i18n.T("存为独立白板"),
					run: func() {
						if scene, err := e.whiteboardSceneFor(id, b.Text()); err == nil {
							e.saveBlockAsWhiteboard(id, scene.Clone())
						}
					},
				})
			}
			items = append(items,
				restPill{
					key:   "edit",
					rect:  boardEditButtonRect(dec),
					icon:  iconPencil,
					label: i18n.T("编辑画布"),
					run:   func() { e.startBoardEditing(id) },
				},
				restPill{
					key:   "expand",
					rect:  boardExpandButtonRect(dec),
					icon:  iconMaximize,
					label: i18n.T("放大画布"),
					run:   func() { e.openBoardModal(id) },
				},
			)
		}
		items = append(items, restPill{
			key:    "copy",
			rect:   boardCopySVGButtonRect(dec),
			icon:   iconCopy,
			label:  i18n.T("复制 SVG"),
			isCopy: true,
			run: func() {
				if scene, err := e.whiteboardSceneFor(id, b.Text()); err == nil && services != nil {
					services.WriteClipboard(whiteboard.ExportSVG(scene, whiteboard.DefaultLightPalette()))
					e.copiedID, e.copiedAt = id, c.Now()
					e.invalidate()
					e.updateAfter(1500 * time.Millisecond)
				}
			},
		})
	}

	wb := e.page.Whiteboard
	hitHover := hoverSignal(hit)
	pillsHover := ui.NewSignal(false)
	if e.boardModalID == "" && len(items) > 0 {
		minX := items[0].rect.X
		maxX := items[len(items)-1].rect.X + items[len(items)-1].rect.W
		pillsRow := ui.Row().Key("board-pills:"+id).Style(style.Position(style.Absolute), style.Left(minX), style.Top(box.Y+8), style.Width(maxX-minX), style.Height(24), style.Gap(6), style.Align(style.Center))
		pillsRow.OnHover(pillsHover.Set)
		showPills := func() bool { return hitHover.Get() || pillsHover.Get() || hit.Focused() || copied() }
		pillsRow.Hidden(func() bool { return !showPills() })
		pillsRow.Children(func() {
			for _, item := range items {
				it := item
				btn := ui.ButtonBase().Key(it.key).Style(style.Width(it.rect.W), style.Height(it.rect.H)).Style(style.Padding(0, 6, 0, 6), style.Gap(3), style.Radius(6), style.Align(style.Center), style.BorderWidth(1), style.BorderColor(wb.IslandBorder), style.Cursor(style.CursorPointer))
				hover := hoverSignal(btn)
				isActive := func() bool { return it.isCopy && copied() }
				fg := func() style.Color {
					if isActive() {
						return wb.ActiveInk
					}
					if hover.Get() {
						return t.Text
					}
					return e.page.Caption
				}
				btn.Style(style.Dynamic(func() style.Attr {
					if isActive() {
						return style.Background(wb.ActiveFill)
					}
					if hover.Get() {
						return style.Background(e.page.Hover)
					}
					return style.Background(wb.IslandFill)
				}))
				btn.Children(func() {
					if it.isCopy {
						ui.Icon(func() *ui.SVG {
							if ui.Untrack(copied) {
								return iconCheck
							}
							return iconCopy
						}).Style(style.FontSize(13), style.TextColor(fg))
						ui.DynamicOn(copied, func(cp bool) {
							lbl := i18n.T("复制 SVG")
							if cp {
								lbl = i18n.T("已复制")
							}
							ui.Text(lbl).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(fg), style.MinWidth(0), style.SingleLine(true))
						})
					} else {
						ui.Icon(it.icon).Style(style.FontSize(13), style.TextColor(fg))
						ui.Text(it.label).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(fg), style.MinWidth(0), style.SingleLine(true))
					}
				})
				if it.run != nil {
					btn.OnClick(func() { it.run(); e.invalidate() })
				}
			}
		})
	}
	ui.Effect(func() {
		if hitHover.Get() || pillsHover.Get() {
			e.boardHoverID = id
			e.hoverID = r.leaf.Owner
		} else if e.boardHoverID == id {
			e.boardHoverID = ""
		}
	})
}

// boardModalView opens a full-window Excalidraw modal over the document.
func (e *Editor) boardModalView(o Options) {
	c := ui.Current()
	if e.boardModalID == "" || e.printing {
		return
	}
	b := e.blockByID(e.boardModalID)
	if b == nil {
		e.boardModalID = ""
		return
	}
	board := e.boardForBlock(b)
	if board == nil {
		e.boardModalID = ""
		return
	}
	if e.boardModalFocusPending {
		board.Focus()
		e.boardModalFocusPending = false
	}
	t := o.Theme

	winW, winH := c.Size().Get().Width, c.Size().Get().Height
	w := min(float32(1240), max(320, winW-48))
	h := min(float32(840), max(280, winH-48))

	themedOverlay(func() {
		backdrop := ui.Box().Key("board-modal-bg").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(e.page.Scrim), style.Align(style.Center), style.Justify(style.Center)).Modal()
		backdrop.OverlayShortcut(0, ui.KeyEscape, func() {
			e.closeBoardModal(b.ID, board)
			return
		})
		backdrop.Children(func() {
			panel := ui.Column().Key("board-modal-panel").Style(style.Width(w), style.Height(h)).Style(style.Radius(14), style.Background(e.page.Whiteboard.Canvas), style.BorderWidth(1), style.BorderColor(e.page.Whiteboard.IslandBorder), style.Shadow(style.BoxShadow{X: 0, Y: 16, Blur: 48, Spread: 0, Color: e.page.MathShadow}), style.Overflow(style.Clip))
			panel.Children(func() {
				// Top bar with "Save as standalone file" and "Done".
				hdr := ui.Row().Style(style.Height(42), style.Padding(0, 14, 0, 14), style.Gap(8), style.Align(style.Center), style.Background(e.page.Whiteboard.IslandFill), style.BorderWidth(1), style.BorderColor(e.page.Whiteboard.IslandBorder))
				hdr.Children(func() {
					ui.Icon(iconWhiteboard).Style(style.FontSize(16), style.TextColor(e.page.Whiteboard.ActiveInk))
					ui.Text(i18n.T("手绘白板")).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(t.Text), style.Grow(1))
					if isWhiteboardBlock(b) && e.saveBlockAsWhiteboard != nil && !e.ReadOnly {
						saveBtn := ui.ButtonBase().Key("board-save-as").Style(style.Height(28), style.Padding(0, 10, 0, 10), style.Radius(7), style.BorderWidth(1), style.BorderColor(e.page.Whiteboard.IslandBorder), style.Align(style.Center), style.Cursor(style.CursorPointer))
						saveBtn.Style(style.Hover(style.Background(t.SurfaceHover)))
						saveBtn.Children(func() {
							ui.Text(i18n.T("存为独立白板")).Style(style.FontSize(12), style.TextColor(t.Text))
						})
						saveBtn.OnClick(func() {
							e.commitBoardToBlock(b.ID, board)
							snap := board.SceneSnapshot()
							id := b.ID
							e.boardModalID = ""
							e.boardEditing = ""
							e.saveBlockAsWhiteboard(id, snap)
						})
					}
					done := ui.ButtonBase().Key("board-modal-done").Style(style.Height(28), style.Padding(0, 12, 0, 12), style.Radius(7), style.Background(t.Accent), style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer))
					done.Children(func() {
						ui.Text(i18n.T("完成")).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(t.AccentText))
					})
					done.OnClick(func() {
						e.closeBoardModal(b.ID, board)
					})
				})
				ui.Column().Style(style.Grow(1), style.MinHeight(0), style.MinWidth(0)).Children(func() {
					BoardView(board, BoardOptions{
						Theme:             t,
						Page:              e.page,
						Compact:           false,
						ReadOnly:          e.ReadOnly,
						WikiSuggest:       e.boardWikiSuggest,
						OpenWiki:          e.openWikiSplit,
						UserLibrary:       o.UserWhiteboardLib,
						SaveUserLibrary:   o.SaveWhiteboardLib,
						ImportLibraryFile: o.ImportWhiteboardLib,
						OnChange: func() {
							e.commitBoardToBlock(b.ID, board)
						},
					})
				})
			})
		})
	})
}

// ExportWhiteboardPDF draws scene into a vector PDF page mapped inside dst rect.
func ExportWhiteboardPDF(vp *pdf.VectorPage, scene *whiteboard.Scene, pg Page, t *ui.Theme, dstX, dstY, dstW, dstH, sc float64) {
	if vp == nil || scene == nil || dstW <= 0 || dstH <= 0 {
		return
	}
	wb := pg.Whiteboard
	sb := whiteboard.SceneBounds(scene)
	if sb.Empty() {
		return
	}
	pad := 16.0 * sc
	availW := max(8, dstW-2*pad)
	availH := max(8, dstH-2*pad)
	scale := min(availW/float64(sb.W), availH/float64(sb.H))
	ox := dstX + (dstW-float64(sb.W)*scale)/2 - float64(sb.X)*scale
	oy := dstY + (dstH-float64(sb.H)*scale)/2 - float64(sb.Y)*scale

	vp.PushClip(dstX, dstY, dstW, dstH, 6*sc)
	defer vp.PopClip()

	for _, passFrame := range []bool{true, false} {
		for _, el := range scene.Elements {
			if el == nil || (el.Kind == whiteboard.KindFrame) != passFrame {
				continue
			}
			for _, pr := range whiteboard.BuildPrimitives(scene, el) {
				segs := make([]pdf.PathSegment, 0, len(pr.Cmds))
				for _, cmd := range pr.Cmds {
					var s pdf.PathSegment
					switch cmd.Kind {
					case whiteboard.CmdMoveTo:
						s = pdf.PathSegment{Op: 0, X0: ox + float64(cmd.X)*scale, Y0: oy + float64(cmd.Y)*scale}
					case whiteboard.CmdLineTo:
						s = pdf.PathSegment{Op: 1, X0: ox + float64(cmd.X)*scale, Y0: oy + float64(cmd.Y)*scale}
					case whiteboard.CmdQuadTo:
						s = pdf.PathSegment{Op: 2, X0: ox + float64(cmd.C1X)*scale, Y0: oy + float64(cmd.C1Y)*scale, X1: ox + float64(cmd.X)*scale, Y1: oy + float64(cmd.Y)*scale}
					case whiteboard.CmdCubeTo:
						s = pdf.PathSegment{Op: 3, X0: ox + float64(cmd.C1X)*scale, Y0: oy + float64(cmd.C1Y)*scale, X1: ox + float64(cmd.C2X)*scale, Y1: oy + float64(cmd.C2Y)*scale, X2: ox + float64(cmd.X)*scale, Y2: oy + float64(cmd.Y)*scale}
					case whiteboard.CmdClose:
						s = pdf.PathSegment{Op: 4}
					}
					segs = append(segs, s)
				}
				var fill, stroke [4]uint8
				if pr.Filled {
					fill = pdfRGBA(resolveBoardFill(wb, pr.FillColor, t))
				}
				if pr.Stroked {
					if pr.IsHachure {
						fc := resolveBoardFill(wb, pr.StrokeColor, t)
						stroke = pdfRGBA(fc.Mix(resolveBoardStroke(wb, pr.StrokeColor, t), 0.34))
					} else {
						stroke = pdfRGBA(resolveBoardStroke(wb, pr.StrokeColor, t))
					}
				}
				vp.DrawPath(segs, fill, stroke, max(0.4, float64(pr.StrokeWidth)*scale), len(pr.Dash) > 0)
			}
			if txt := strings.TrimSpace(el.Text); txt != "" {
				eb := whiteboard.ShapeTextBox(el)
				fs := float64(max(11, el.FontSize)) * scale
				cx := ox + float64(eb.X+eb.W/2)*scale
				cy := oy + float64(eb.Y+eb.H/2)*scale
				lines := strings.Split(txt, "\n")
				lh := fs * 1.3
				startY := cy - float64(len(lines)-1)*lh/2 + fs*0.35
				col := pdfRGBA(resolveBoardStroke(wb, el.StrokeColor, t))
				for i, line := range lines {
					w := estimateVectorTextWidth(line, fs)
					x := cx - w/2
					if el.Kind == whiteboard.KindText || el.Kind == whiteboard.KindNote {
						x = ox + float64(eb.X+10)*scale
					}
					vp.DrawText(line, x, startY+float64(i)*lh, w, fs, pdf.TextStyle{Family: pdf.FontSans}, col)
				}
			}
		}
	}
}
