package editor

import (
	"math"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/canvasinput"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

var dismissCanceledIME = DismissNativeIME

// StubIMEDismissal has tests of other packages see when the input method is
// told to end its composition. The returned function undoes it.
func StubIMEDismissal(told func()) (restore func()) {
	old := dismissCanceledIME
	dismissCanceledIME = told
	return func() { dismissCanceledIME = old }
}

// Only editor-initiated cancellation needs to notify the input method.
// Clear our marked range first: AppKit can call back synchronously.
func (e *Editor) cancelPreedit() {
	e.cancelComposition()
	if e.focused {
		dismissCanceledIME()
	}
}

// LeavePreedit keeps what an input method composes as it is, and has the input
// method end there too, or it puts the text in again at the next caret.
func (e *Editor) LeavePreedit() {
	if e.Composing() {
		e.UnmarkText()
		dismissCanceledIME()
	}
}

func (e *Editor) handleZoomInput(ev canvasinput.Event) bool {
	if e.onZoom == nil || e.printing || e.HasZoomModal() {
		return false
	}

	if ev.Kind == canvasinput.Zoom {
		if ev.Scale > 0 && !math.IsNaN(float64(ev.Scale)) && !math.IsInf(float64(ev.Scale), 0) {
			next := clampPageZoom(e.zoomFactor() * ev.Scale)
			if next != e.zoomFactor() {
				e.onZoom(next)
			}
		}
		return true
	}
	if ev.Kind == canvasinput.Scroll && ev.Mods&(ui.Cmd|ui.Ctrl) != 0 {
		delta := -ev.DY
		if delta == 0 {
			delta = ev.DX
		}
		if delta == 0 {
			return true
		}
		if e.zoomWheelAccum != 0 && (delta > 0) != (e.zoomWheelAccum > 0) {
			e.zoomWheelAccum = 0
		}
		e.zoomWheelAccum += delta
		const notch = float32(24)
		steps := 0
		switch {
		case e.zoomWheelAccum >= notch:
			steps = 1
			e.zoomWheelAccum = 0
		case e.zoomWheelAccum <= -notch:
			steps = -1
			e.zoomWheelAccum = 0
		}
		if steps != 0 {
			curPct := int(math.Round(float64(e.zoomFactor()) * 100))
			var targetPct int
			if steps > 0 {
				targetPct = ((curPct / 10) + 1) * 10
			} else {
				targetPct = ((curPct - 1) / 10) * 10
			}
			next := clampPageZoom(float32(targetPct) / 100)
			if next != e.zoomFactor() {
				e.onZoom(next)
			}
		}
		return true
	}
	return false
}

func (e *Editor) handleContextMenuPress(x, y float32) {
	e.tableHint = tableSelection{}
	e.pointer = ui.Point{X: x, Y: y}
	e.LeavePreedit()
	if e.inInlineMathPopover(x, y) {
		return
	}
	if e.Anchor == e.Caret && len(e.blocks.ids) == 0 && !e.inSideMargin(x, y) {
		if at, ok := e.IndexForPoint(ui.Point{X: x, Y: y}); ok {
			if e.clickSourcePreview(canvasinput.Event{Kind: canvasinput.PointerDown, Button: 1, X: x, Y: y}, at) {
				e.invalidate()
				return // The normal context menu still owns the click.
			}
			if e.tableCellSel.ok {
				if leaf := e.Engine.LeafAt(at); leaf.Block == nil || leaf.Block.ID != e.tableCellSel.cellID {
					e.clearTableCellSel()
				}
			}
			e.UnmarkText()
			e.SetSelection(at, at)
			e.vertical = false
			if leaf := e.Engine.LeafAt(e.Caret); e.isCodeFolded(leaf.Block) {
				e.revealKey = [2]uint64{e.Revision(), uint64(e.Caret)}
			}
		}
	}
	e.invalidate()
}

func (e *Editor) input(ev canvasinput.Event, read func() string, write func(string), open func(string)) bool {
	e.lastInput = ev.Time
	if ev.Kind == canvasinput.PointerDown && e.tableHint.ok {
		// A handle press needs to know if it followed a passive marker.
		passive := !e.tableCellSel.focusOnly
		defer func() {
			if e.tableSel.ok && passive {
				e.tableSel.withoutCaret = true
			}
			e.tableHint = tableSelection{}
		}()
	}
	if e.handleZoomInput(ev) || e.scrollInlineMathSource(ev) {
		return true
	}
	e.sync()
	if ev.Kind == canvasinput.PointerDown {
		e.LeavePreedit()
	}
	if ev.Button == 0 {
		switch ev.Kind {
		case canvasinput.PointerDown:
			e.pressedCodeID = e.codeCardAt(ev.X, ev.Y)
		case canvasinput.PointerUp:
			e.pressedCodeID = ""
		}
	}
	if ev.Kind == canvasinput.PointerDown && ev.Button == 0 && e.inInlineMathPopover(ev.X, ev.Y) {
		e.UnmarkText()
		e.clearBlocks()
		e.pendingLink = linkSpan{}
		e.pendingToggleID = ""
		e.markPop = markPopover{}
		at := e.inlineMathSourceIndex(ev.X)
		e.startTextSelection(ev, at)
		e.selectionDrag.inlineMath = true
		start, end := e.inlinePopStart, e.inlinePopStart+e.inlinePopLen
		switch {
		case ev.Clicks == 2:
			e.selectWordInRange(at, start, end)
		case ev.Clicks >= 3:
			e.SetSelection(start, end)
		}
		return true
	}
	if ev.Kind == canvasinput.PointerDown && e.web.hover.target.id != "" {
		e.dismissWebHover()
	}
	if e.webCardPointer(ev, open) {
		return true
	}
	if e.blockPointer(ev) {
		return true
	}
	if e.handleCodeScrollInput(ev) {
		return true
	}
	if e.handleCompactScrollInput(ev) {
		return true
	}
	if ev.Kind == canvasinput.PointerDown && ev.Button == 0 {
		e.clickSeq++
		e.clickPoint = ui.Point{X: ev.X, Y: ev.Y}
	}
	// Shift extends from a text anchor only when the previous selection was
	// text. A handle or deletion marker may retain a caret outside the table.
	fromLine := e.tableSel.ok || e.tableHint.ok
	if e.structuralPointer(ev) {
		return true
	}

	switch ev.Kind {
	case canvasinput.PointerDown:
		if ev.Button == 1 {
			e.handleContextMenuPress(ev.X, ev.Y)
			return false
		}
		if ev.Button != 0 {
			return false
		}
		if left, right := e.contentSpanAt(ev.Y); ev.X < left || ev.X > right {
			if e.onCommentBlockClick != nil {
				if blockID, anchor, ok := e.commentBadgeAt(ev.X, ev.Y); ok {
					e.blurStage = blurIdle
					e.onCommentBlockClick(blockID, anchor)
					return true
				}
			}
			if e.clickNumberedMarker(ev.X, ev.Y) {
				e.blurStage = blurIdle
				return true
			}
			if ev.X < left && ev.Mods == 0 && len(e.handles) > 0 && ev.Y >= e.indexedHandle(0).top-8 && ev.Y <= e.contentEnd {
				e.blocks.marqueeArm = true
				e.blocks.marquee = false
				e.blocks.x0, e.blocks.y0 = ev.X, ev.Y
				return true
			}
			e.blur()
			return true
		}
		e.blurStage = blurIdle
		e.pendingLink = linkSpan{}
		e.pendingToggleID = ""
		e.UnmarkText()
		e.clearBlocks()
		at, ok := e.IndexForPoint(ui.Point{X: ev.X, Y: ev.Y})
		if !ok {
			return false
		}
		if e.clickSourcePreview(ev, at) {
			return true
		}
		if ev.Mods&ui.Cmd != 0 {
			if span, ok := e.linkAtPoint(ev.X, ev.Y, false); ok && open != nil && safeLinkURL(span.url) {
				open(strings.TrimSpace(span.url))
				return true
			}
			if name := e.wikiAtPoint(ev.X, ev.Y); name != "" && e.openWiki != nil {
				e.openWiki(name)
				return true
			}
			if tag := e.tagAtPoint(ev.X, ev.Y); tag != "" && e.openTag != nil {
				e.openTag(tag)
				return true
			}
		}
		if e.inlineClick(ev.X, ev.Y) {
			return true
		}
		if e.toggleTask(at, ev.X) {
			return true
		}
		if e.clickNumberedMarker(ev.X, ev.Y) {
			return true
		}
		if ev.Mods == 0 && ev.Clicks < 2 {
			if span, ok := e.linkAtPoint(ev.X, ev.Y, !e.directLinks); ok && (!e.ReadOnly || e.directLinks || webURL(span.url) || e.isLinkedInlineImagePoint(ev.X, ev.Y)) {
				e.pendingLink = span
				e.pendingLinkDown = ui.Point{X: ev.X, Y: ev.Y}
			}
		}
		if e.ReadOnly && e.pendingLink.url == "" && ev.Mods == 0 && ev.Clicks < 2 {
			if r := e.rowAt(at); r != nil && r.leaf.Block != nil && r.leaf.Block.Kind == "toggle" && e.Doc.CanFold(r.leaf.Block.ID) {
				e.pendingToggleID = r.leaf.Block.ID
				e.pendingToggleDown = ui.Point{X: ev.X, Y: ev.Y}
			}
		}
		e.markPop = markPopover{}
		if ev.Mods == 0 && ev.Clicks < 2 {
			if run, ok := e.annotationAt(at); ok && e.pointInTextRange(ev.X, ev.Y, run.start, run.end) {
				e.openMarkPopover(at)
			}
		}
		if fromLine {
			ev.Mods &^= ui.Shift
		}
		e.startTextSelection(ev, at)
		if ev.Mods == 0 && ev.Clicks < 2 {
			e.clickEscape(at, ev.X, ev.Y)
		}
		if ev.Clicks == 2 {
			if r := e.rowAt(at); r != nil && isPDFEmbed(r.leaf.Block) && !r.pdfBrowsing && r.pdfError == nil {
				e.openPDFModal(r.leaf.Block.ID)
				return true
			}
			if r := e.rowAt(at); r != nil && isBookEmbed(r.leaf.Block) && !r.bookBrowsing && r.bookError == nil {
				e.openBookModal(r.leaf.Block.ID)
				return true
			}
			if !e.ReadOnly {
				if r := e.rowAt(at); r != nil && !r.boardEditing &&
					(isWhiteboardBlock(r.leaf.Block) || (isWhiteboardEmbed(r.leaf.Block) && e.saveWhiteboard != nil)) {
					e.startBoardEditing(r.leaf.Block.ID)
					return true
				}
			}
			e.selectWord(at)
		}
		if ev.Clicks >= 3 {
			a, z := e.lineRange(at)
			e.SetSelection(a, z)
		}
		return true
	case canvasinput.PointerMove:
		if !e.dragging {
			return false
		}
		if !e.selectionDrag.moved {
			e.selectionDrag.at = ev.Time
		}
		e.selectionDrag.moved = true
		dx, dy := ev.X-e.pendingLinkDown.X, ev.Y-e.pendingLinkDown.Y
		if dx*dx+dy*dy > 9 {
			e.pendingLink = linkSpan{}
		}
		if e.pendingToggleID != "" {
			tdx, tdy := ev.X-e.pendingToggleDown.X, ev.Y-e.pendingToggleDown.Y
			if tdx*tdx+tdy*tdy > 9 {
				e.pendingToggleID = ""
			}
		}
		e.extendSelection(ev.X, min(max(ev.Y, e.Scroll.Y()), e.Scroll.Y()+e.viewport))
		if e.Anchor != e.Caret {
			e.pendingLink = linkSpan{}
			e.pendingToggleID = ""
		}
		return true
	case canvasinput.PointerUp:
		if !e.dragging {
			return false
		}
		e.dragging = false
		if !e.ReadOnly && e.selectionDrag.crossedCell && e.selectionDrag.startCellID != "" {
			if leaf := e.Engine.LeafAt(e.Caret); leaf.Block != nil && leaf.Block.ID == e.selectionDrag.startCellID {
				if table, _, _, ok := e.Engine.CellAt(leaf.Block.ID); ok {
					e.selectionDrag.startCellID, e.selectionDrag.crossedCell = "", false
					e.pendingLink = linkSpan{}
					e.pendingToggleID = ""
					e.SelectTableCell(table.ID, leaf.Block.ID)
					return true
				}
			}
		}
		e.selectionDrag.startCellID, e.selectionDrag.crossedCell = "", false
		if span := e.pendingLink; span.url != "" {
			e.pendingLink = linkSpan{}
			if e.Anchor == e.Caret {
				if hit, ok := e.linkAtPoint(ev.X, ev.Y, !e.directLinks); ok && hit == span {
					// Only plain web links use direct navigation in the editor.
					// Image links and local attachments keep their own actions.
					web := webTargetAt(e.Engine.LeafAt(span.start), span)
					direct := web.id != "" || e.ReadOnly && (e.directLinks || e.isLinkedInlineImagePoint(ev.X, ev.Y))
					if direct {
						if open != nil && safeLinkURL(span.url) {
							open(strings.TrimSpace(span.url))
						}
					} else if !e.ReadOnly {
						e.openLinkSpan(span)
					}
				}
			}
		}
		if id := e.pendingToggleID; id != "" {
			e.pendingToggleID = ""
			if e.Anchor == e.Caret {
				e.toggleFold(id)
				return true
			}
		}
		if e.Anchor == e.Caret && e.onCommentClick != nil {
			if id, anchor := e.commentAtPoint(ev.X, ev.Y); id != "" {
				e.onCommentClick(id, anchor)
			}
		}
		return true
	case canvasinput.Command:
		return e.command(ev.Text, read, write)
	case canvasinput.KeyDown:
		return e.key(ev, read, write)
	}
	return false
}

// Wrap toggles an inline format mark. When a rectangular table cell range
// or selected table row/column is active, it applies strictly to those cells.
func (e *Editor) Wrap(marker string) {
	if e.ReadOnly {
		e.refused = true
		return
	}
	marks := map[string]string{"**": "bold", "*": "italic", "~~": "strike", "`": "code", "_": "underline", "==": "highlight", "<kbd>": "kbd"}
	if mark, ok := marks[marker]; ok {
		if id, r, ok := e.formattingCellRange(); ok {
			e.UnmarkText()
			e.Engine.ToggleCells(id, r, mark)
			e.sync()
			return
		}
		if d, ok := e.selectedLine(); ok {
			sel := e.tableSel
			r := document.CellRange{Row0: 0, Col0: sel.index, Row1: len(d.rows) - 2, Col1: sel.index}
			if sel.rows {
				r = document.CellRange{Row0: sel.index, Col0: 0, Row1: sel.index, Col1: len(d.cols) - 2}
			}
			e.UnmarkText()
			e.Engine.ToggleCells(sel.id, sel.formatTarget(r), mark)
			e.reveal = false
			e.sync()
			return
		}
	}
	e.Buffer.Wrap(marker)
}

// ClearFormatting strips inline formatting (including links, colors,
// highlights and hand-drawn annotations) from the active text selection,
// multi-block selection, table cell selection, or typing style at a collapsed caret.
func (e *Editor) ClearFormatting() {
	if e.ReadOnly {
		e.refused = true
		return
	}
	e.UnmarkText()
	if len(e.blocks.ids) > 0 {
		e.Engine.ClearBlocksFormatting(e.BlockSelection())
	} else if id, r, ok := e.formattingCellRange(); ok {
		e.Engine.ClearCellsFormatting(id, r)
	} else if d, ok := e.selectedLine(); ok {
		sel := e.tableSel
		r := document.CellRange{Row0: 0, Col0: sel.index, Row1: len(d.rows) - 2, Col1: sel.index}
		if sel.rows {
			r = document.CellRange{Row0: sel.index, Col0: 0, Row1: sel.index, Col1: len(d.cols) - 2}
		}
		e.Engine.ClearCellsFormatting(sel.id, sel.formatTarget(r))
	} else {
		e.Engine.ClearFormatting()
	}
	e.annotatePanel = false
	e.markPop.open = false
	e.drawIn = annotationReveal{}
	e.sync()
	e.reveal = !e.tableSel.ok
	e.Focus()
}

// CopyPlainText copies the active text or block selection to the clipboard
// as plain text with Markdown syntax and inline styling stripped.
func (e *Editor) CopyPlainText() {
	var write func(string)

	if e.services != nil {
		write = e.services.WriteClipboard
	}
	e.command("copyPlain", nil, write)
}

func (e *Editor) command(command string, read func() string, write func(string)) bool {
	if (e.tableSel.ok || e.tableHint.ok) && (command == "undo" || command == "redo") {
		if e.ReadOnly || (command == "undo" && !e.Engine.CanUndo()) || (command == "redo" && !e.Engine.CanRedo()) {
			return true
		}
		e.tableSel = tableSelection{}
	}
	if e.tableSel.ok {
		switch command {
		case "copy", "copyPlain", "cut", "paste", "pasteAndMatchStyle":
			// Clipboard commands have no row or column representation yet.
			return true
		}
	}
	if e.tableHint.ok && command != "undo" && command != "redo" {
		if e.passiveTableHint() {
			if command == "selectAll" {
				e.selectDocumentText()
			}
			return true
		}
		e.tableHint = tableSelection{}
	}
	// A focus border preserves an insertion point, not a cell selection.
	// Pasting resumes text editing. Empty copy and cut leave focus intact.
	if e.tableCellSel.focusOnly {
		switch command {
		case "copy", "copyPlain", "cut":
			if e.Anchor == e.Caret {
				return true
			}
			e.clearTableCellSel()
		case "paste", "pasteAndMatchStyle":
			e.clearTableCellSel()
		}
	}
	// Copy leaves the page where the reader scrolled, even when the
	// selected text is now offscreen.
	if command == "copy" {
		if len(e.blocks.ids) > 0 {
			e.copyBlocks(e.BlockSelection(), write)
			return true
		}
		if _, _, cell, ok := e.selectedTableCell(); ok && cell != nil {
			if leaf, ok := e.Engine.LeafByID(cell.ID); ok && write != nil {
				write(e.slicePlainText(ui.TextInputRange{Start: leaf.Start, End: leaf.End}, leaf))
			}
			return true
		}
		if e.Anchor == e.Caret {
			if leaf := e.Engine.LeafAt(e.Caret); isAtomicVisualBlock(leaf.Block) {
				e.copySingleBlock(leaf.Block, write)
				return true
			}
		}
		e.copySelection(write)
		return true
	}
	if command == "copyPlain" {
		if len(e.blocks.ids) > 0 {
			e.copyBlocksPlain(e.BlockSelection(), write)
			return true
		}
		if _, _, cell, ok := e.selectedTableCell(); ok && cell != nil {
			if leaf, ok := e.Engine.LeafByID(cell.ID); ok && write != nil {
				write(e.slicePlainText(ui.TextInputRange{Start: leaf.Start, End: leaf.End}, leaf))
			}
			return true
		}
		e.copyPlainSelection(write)
		return true
	}
	if command == "cut" && e.tableCellSel.ok {
		if _, _, cell, ok := e.selectedTableCell(); ok && cell != nil {
			if leaf, ok := e.Engine.LeafByID(cell.ID); ok && write != nil {
				write(e.slicePlainText(ui.TextInputRange{Start: leaf.Start, End: leaf.End}, leaf))
			}
			if !e.ReadOnly {
				e.clearSelectedTableCellText()
			}
			return true
		}
	}
	if command == "cut" && len(e.blocks.ids) > 0 {
		e.copyBlocks(e.BlockSelection(), write)
		if !e.ReadOnly {
			e.Engine.DeleteBlocks(e.BlockSelection())
			e.clearBlocks()
			e.sync()
		}
		return true
	}
	if command == "cut" && e.Anchor == e.Caret && len(e.blocks.ids) == 0 {
		if leaf := e.Engine.LeafAt(e.Caret); isAtomicVisualBlock(leaf.Block) {
			e.copySingleBlock(leaf.Block, write)
			if e.ReadOnly {
				e.refused = true
			} else {
				e.deleteAtomicBlock(leaf.Block.ID, true)
			}
			return true
		}
	}
	if command == "selectAll" {
		if len(e.blocks.ids) > 0 {
			e.SelectAllBlocks()
			return true
		}
		if e.tableSel.ok {
			// A handle selection has no active text leaf to expand.
			e.selectDocumentText()
		} else {
			e.selectAll()
			e.vertical = false
		}
		return true
	}
	e.reveal, e.vertical = true, false
	switch command {
	case "cut":
		e.copySelection(write)
		e.ReplaceText(nil, "")
	case "paste":
		if _, _, cell, ok := e.selectedTableCell(); ok && cell != nil {
			if leaf, ok := e.Engine.LeafByID(cell.ID); ok {
				e.SetSelection(leaf.Start, leaf.End)
			}
			e.clearTableCellSel()
		}
		startID := e.Engine.LeafAt(e.Caret).Block.ID
		e.pasteSelection(read)
		e.dismissInlineMenusOnPaste(startID)
	case "pasteAndMatchStyle":
		if e.ReadOnly {
			return true
		}
		if _, _, cell, ok := e.selectedTableCell(); ok && cell != nil {
			if leaf, ok := e.Engine.LeafByID(cell.ID); ok {
				e.SetSelection(leaf.Start, leaf.End)
			}
			e.clearTableCellSel()
		}
		startID := e.Engine.LeafAt(e.Caret).Block.ID
		e.pastePlainSelection(read)
		e.promoteNoteSection()
		e.dismissInlineMenusOnPaste(startID)
	case "undo":
		e.Undo()
	case "redo":
		e.Redo()
	case "bold":
		e.Wrap("**")
	case "italic":
		e.Wrap("*")
	case "underline":
		e.Wrap("_")
	case "strikethrough":
		e.Wrap("~~")
	case "highlight":
		e.Wrap("==")
	case "clearFormatting":
		e.ClearFormatting()
	case "delete":
		if e.tableCellSel.focusOnly {
			e.reveal = false
			return true
		}
		e.delete(-1, false, false)
	default:
		return false
	}
	return true
}

func isTableLineCommand(cmd string) bool {
	switch cmd {
	case "move-line-up", "move-line-down",
		"inline-color", "inline-color-1", "inline-color-2", "inline-color-3", "inline-color-4",
		"bold", "italic", "underline", "strike", "highlight", "code", "clear-format":
		return true
	}
	return false
}

func validNavMods(mods ui.Modifiers) bool {
	m := mods &^ ui.Shift
	if runtime.GOOS != "darwin" {
		return m == 0 || m == ui.Ctrl
	}
	return m == 0 || m == ui.Alt || m == ui.Cmd
}

func (e *Editor) key(ev canvasinput.Event, read func() string, write func(string)) bool {
	mods, key := ev.Mods, ev.Key
	e.readOnlySpace = false
	for _, r := range e.reserved {
		if r.Mods == mods && r.Key == key {
			return false
		}
	}
	if e.webLinkKey(ev) {
		return true
	}
	if e.tableHint.ok && !e.passiveTableHint() && (key != ui.KeyZ || mods&ui.Cmd == 0) {
		e.tableHint = tableSelection{}
	}
	if e.tableHint.ok && mods&^ui.Shift == 0 {
		switch key {
		case ui.KeyEscape:
			e.blur()
			return true
		case ui.KeyTab, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyEnter, ui.KeyF2:
			backward := key == ui.KeyLeft || key == ui.KeyUp || (key == ui.KeyTab && mods == ui.Shift)
			if !e.enterTableHint(backward) {
				e.blur()
				return false
			}
			if key != ui.KeyEnter && key != ui.KeyF2 {
				return true
			}
			// Enter and F2 use the normal focused-cell editing path below.
		case ui.KeyDelete, ui.KeyBackspace:
			return true
		default:
			return false
		}
	} else if e.tableHint.ok && key != ui.KeyZ && key != ui.KeyA {
		return false
	}
	if e.inlineColorKey(mods, key) || e.slashKeys(ev) || e.wikiKeys(ev) || e.completeKeys(ev) || e.calcKeys(ev) {
		return true
	}
	if e.blockKeys(ev, write) {
		return true
	}
	if key == ui.KeyEscape && (e.imgDrag.holding || e.imgDrag.active) {
		e.cancelImageDrag()
		return true
	}
	if key == ui.KeyEscape && e.closeHeader() {
		return true
	}
	// Standalone modifier presses (Cmd, Shift, Alt, Ctrl) arrive as KeyUnknown
	// on native platforms before the shortcut key itself; never clear table
	// selections or popups on a lone modifier press.
	if key == ui.KeyUnknown {
		return false
	}
	cmd := e.boundCommand(mods, key)
	// Single-line commands must not silently act on just the last handle.
	if e.tableSel.multi != nil && (cmd == "move-line-up" || cmd == "move-line-down") {
		return true
	}
	if e.tableSel.ok && !isTableLineCommand(cmd) {
		// Keep the handles active through clipboard dispatch. The same
		// commands can also arrive directly from a menu.
		if mods&ui.Cmd != 0 {
			switch key {
			case ui.KeyA, ui.KeyC, ui.KeyX, ui.KeyV, ui.KeyZ:
				goto handleTableSelPassedThrough
			}
		}
		switch key {
		case ui.KeyBackspace, ui.KeyDelete:
			if !validNavMods(mods) {
				return false
			}
			if !e.ReadOnly {
				e.deleteTableLine()
			}
			return true
		case ui.KeyEscape:
			e.enterSelectedLine(false)
			return true
		}
		if mods&(ui.Cmd|ui.Ctrl|ui.Alt) != 0 {
			return false
		}
		switch key {
		case ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown, ui.KeyTab:
			backward := key == ui.KeyLeft || key == ui.KeyUp || key == ui.KeyHome || key == ui.KeyPageUp || key == ui.KeyTab && mods&ui.Shift != 0
			e.enterSelectedLine(backward)
			return true
		default:
			// A printable key can be followed by a separate text event.
			return true
		}
	}
handleTableSelPassedThrough:
	if e.tableCellSel.ok && !isTableLineCommand(cmd) {
		// An explicitly selected single table cell takes Escape (step out to
		// select the whole table block), Enter/F2 (edit cell text), arrows and
		// Tab (move between cells), Backspace/Delete (clear cell text), and
		// clipboard/undo/redo commands; inline formatting commands pass through.
		if mods&ui.Cmd != 0 {
			switch key {
			case ui.KeyC, ui.KeyX, ui.KeyV, ui.KeyZ:
				// Let standard command dispatch handle clipboard and undo/redo.
				goto handleTableCellPassedThrough
			}
		}
		if mods&(ui.Cmd|ui.Ctrl|ui.Alt) != 0 {
			return false
		}
		switch key {
		case ui.KeyEscape:
			if e.tableCellSel.focusOnly {
				e.blur()
				return true
			}
			e.clearTableCellSel()
			e.SelectCaretBlock()
			return true
		case ui.KeyEnter, ui.KeyF2:
			if _, _, cell, ok := e.selectedTableCell(); ok && cell != nil {
				if leaf, ok := e.Engine.LeafByID(cell.ID); ok {
					if !e.tableCellSel.focusOnly {
						e.SetSelection(leaf.End, leaf.End)
					}
					e.clearTableCellSel()
					e.reveal = true
					return true
				}
			}
			e.clearTableCellSel()
			return true
		case ui.KeyBackspace, ui.KeyDelete:
			if !validNavMods(mods) {
				return false
			}
			// A repeated delete must not erase the newly focused neighbor.
			if e.tableCellSel.focusOnly {
				return true
			}
			return e.clearSelectedTableCellText()
		case ui.KeyLeft:
			if mods == 0 {
				return e.moveSelectedTableCell(0, -1)
			}
		case ui.KeyRight:
			if mods == 0 {
				return e.moveSelectedTableCell(0, 1)
			}
		case ui.KeyUp:
			if mods == 0 {
				return e.moveSelectedTableCell(-1, 0)
			}
		case ui.KeyDown:
			if mods == 0 {
				return e.moveSelectedTableCell(1, 0)
			}
		case ui.KeyTab:
			if mods == 0 {
				return e.stepSelectedTableCell(1)
			}
			if mods == ui.Shift {
				return e.stepSelectedTableCell(-1)
			}
		}
		e.clearTableCellSel()
	}
handleTableCellPassedThrough:
	if (e.annotatePanel || e.markPop.open) && key == ui.KeyEscape {
		e.annotatePanel, e.markPop.open = false, false
		return true
	}
	if e.menuOpen && key == ui.KeyEscape {
		e.menuOpen, e.menuSub = false, ""
		return true
	}
	if e.listNumOpen && key == ui.KeyEscape {
		e.listNumOpen = false
		return true
	}
	if e.colorOpen || e.langOpen {
		// Any key puts a picker away; Escape does nothing else.
		e.colorOpen = false
		e.closeLangPicker()
		if key == ui.KeyEscape {
			return true
		}
	}
	if _, composing := e.MarkedRange(); !composing && key == ui.KeyEscape && mods == 0 && e.focused && e.rollbackMathFence() {
		return true
	}
	if _, composing := e.MarkedRange(); !composing && key == ui.KeyEscape && mods == 0 && e.focused && e.escapeInlineMath() {
		return true
	}
	if _, composing := e.MarkedRange(); !composing && key == ui.KeyEscape && mods == 0 && e.focused && !e.ReadOnly && !e.compactCardMode() {
		// Inside a table cell, the first Escape selects that cell; a second
		// Escape (handled above) steps out to select the whole table block.
		if leaf := e.Engine.LeafAt(e.Caret); leaf.Block != nil && leaf.Block.Kind == "cell" {
			if table, _, _, ok := e.Engine.CellAt(leaf.Block.ID); ok && e.SelectTableCell(table.ID, leaf.Block.ID) {
				return true
			}
		}
		if e.SelectCaretBlock() {
			// Escape with nothing open selects the caret's block, as Notion's.
			return true
		}
	}
	// The focused text client already prevents Space from scrolling. Leave
	// the key to native text input so it can type a space or commit an IME
	// candidate. A read-only page handles the key itself to scroll.
	if key == ui.KeySpace && mods & ^ui.Shift == 0 {
		if !e.ReadOnly {
			return false
		}
		dy := max(e.viewport-40, e.viewport/2)
		if mods == ui.Shift {
			dy = -dy
		}
		e.scrollGlide = scrollGlideState{}
		e.outlineState.jump = outlineJump{}
		e.Scroll.SetY(min(e.outlineState.scrollMax, max(0, e.Scroll.Y()+dy)))
		e.notifyScrollbars(0, dy)
		e.readOnlySpace = true
		return true
	}
	if _, composing := e.MarkedRange(); composing {
		if key == ui.KeyEscape || (mods == ui.Cmd && key == ui.KeyZ && !e.ReadOnly) {
			e.cancelPreedit()
			return true
		}
		return false
	}
	if level, ok := headingCommandLevel(cmd); ok {
		if e.ReadOnly {
			e.refused = true
			return true
		}
		prefix := ""
		if level > 0 {
			prefix = strings.Repeat("#", level) + " "
		}
		e.Prefix(prefix)
		e.reveal = true
		return true
	}
	switch cmd {
	case "bold":
		return e.command("bold", read, write)
	case "italic":
		return e.command("italic", read, write)
	case "underline":
		return e.command("underline", read, write)
	case "strike":
		return e.command("strikethrough", read, write)
	case "inline-color":
		e.OpenInlineColors()
		return true
	case "inline-color-1", "inline-color-2", "inline-color-3", "inline-color-4":
		e.ApplyColorPreset(int(cmd[len(cmd)-1] - '1'))
		return true
	case "highlight":
		e.Wrap("==")
		e.reveal = !e.tableSel.ok
		return true
	case "code":
		e.Wrap("`")
		e.reveal = !e.tableSel.ok
		return true
	case "clear-format":
		e.ClearFormatting()
		return true
	case "copy-plain":
		return e.command("copyPlain", read, write)
	case "newline":
		if e.compactCardMode() {
			return false
		}
		if e.ReadOnly {
			e.refused = true
			return true
		}
		e.UnmarkText()
		e.clearBlocks()
		e.tableSel = tableSelection{}
		e.clearTableCellSel()
		e.Engine.Insert(document.NewBlock("paragraph", ""))
		e.sync()
		e.reveal, e.vertical = true, false
		return true
	case "move-line-up":
		e.MoveLines(-1)
		return true
	case "move-line-down":
		e.MoveLines(1)
		return true
	case "find", "replace":
		// The find box takes them through the window's shortcuts.
		return false
	}
	if mods&ui.Cmd != 0 {
		commands := map[ui.Key]string{ui.KeyA: "selectAll", ui.KeyC: "copy", ui.KeyX: "cut", ui.KeyV: "paste", ui.KeyZ: "undo"}
		if mods == ui.Cmd|ui.Shift && key == ui.KeyZ {
			return e.command("redo", read, write)
		}
		if mods == ui.Cmd|ui.Shift && key == ui.KeyV {
			return e.command("pasteAndMatchStyle", read, write)
		}
		if mods == ui.Cmd|ui.Alt && key == ui.KeyC {
			if e.TriggerCommentSelection() {
				return true
			}
		}
		if mods == ui.Cmd {
			if name, ok := commands[key]; ok {
				return e.command(name, read, write)
			}
		}
	}
	shift := mods&ui.Shift != 0
	word := mods&ui.Alt != 0
	line := mods&ui.Cmd != 0
	if runtime.GOOS != "darwin" {
		word, line = mods&ui.Ctrl != 0, false
	}
	position := e.Caret
	switch key {
	case ui.KeyLeft, ui.KeyRight:
		if !validNavMods(mods) {
			return false
		}
		direction := -1
		if key == ui.KeyRight {
			direction = 1
		}
		selection := e.Selection().Range
		if mods == 0 && e.stepEscape(direction) {
			return true
		}
		if mods == 0 && direction > 0 && e.exitFilledInline() {
			return true
		}
		if !shift && !word && !line && selection.Start == selection.End {
			l := e.LeafAt(position)
			if direction < 0 && position == l.Start {
				if next, changed := exitCapsuleMarks(e.Engine.CurrentStyle(), document.Style{}); changed {
					e.Engine.Typing, e.Engine.Explicit = next, true
					e.reveal = true
					return true
				}
			} else if direction > 0 {
				var nextAt document.Style
				if position < l.End {
					nextAt = runStyleAfter(l, position)
				}
				if next, changed := exitCapsuleMarks(e.Engine.CurrentStyle(), nextAt); changed {
					e.Engine.Typing, e.Engine.Explicit = next, true
					e.reveal = true
					return true
				}
			}
		}
		switch {
		case !shift && selection.Start != selection.End:
			// Do not glide from the previous cell when collapsing a Tab selection.
			if mods == 0 && selection == e.cellTabSelection {
				e.motion.caret = caretGlide{}
			}
			position = selection.Start
			if direction > 0 {
				position = selection.End
			}
		case line:
			a, z := e.lineRange(position)
			position = a
			if direction > 0 {
				position = z
			}
		case word:
			position = e.wordBoundary(position, direction)
		default:
			position = e.boundary(position, direction)
		}
		e.vertical = false
	case ui.KeyUp, ui.KeyDown, ui.KeyPageUp, ui.KeyPageDown:
		if !validNavMods(mods) {
			return false
		}
		if line {
			position = 0
			if key == ui.KeyDown {
				position = e.Len()
			}
		} else {
			dir := 1
			if key == ui.KeyUp || key == ui.KeyPageUp {
				dir = -1
			}
			page := key == ui.KeyPageUp || key == ui.KeyPageDown
			if key == ui.KeyDown && mods == 0 && e.exitTrailingTableDown(position) {
				return true
			}
			next, ok := e.moveVertical(position, dir, page)
			if !ok {
				return false
			}
			if key == ui.KeyDown && mods == 0 && next == position && e.focusBlockAfterTable(position) {
				return true
			}
			if page {
				e.notifyScrollbars(0, float32(dir))
			}
			position = next
			e.vertical = true
		}
	case ui.KeyHome, ui.KeyEnd:
		if m := mods &^ ui.Shift; m != 0 && m != ui.Ctrl {
			return false
		}
		a, z := e.lineRange(position)
		if mods&ui.Ctrl != 0 {
			a, z = 0, e.Len()
		}
		position = a
		if key == ui.KeyEnd {
			position = z
		}
		e.vertical = false
	case ui.KeyBackspace, ui.KeyDelete:
		if !validNavMods(mods) {
			return false
		}
		direction := -1
		if key == ui.KeyDelete {
			direction = 1
		}
		e.delete(direction, word, line)
		if !e.ReadOnly {
			e.emitActivity(ActivityDelete)
		}
		e.reveal, e.vertical = true, false
		return true
	case ui.KeyEnter:
		if mods&^ui.Shift != 0 {
			return false
		}
		if mods == 0 && !e.ReadOnly && e.sourcePreview.id != "" {
			e.sourcePreview, e.reveal = sourcePreview{}, true
			return true
		}
		if !e.ReadOnly {
			e.emitActivity(ActivityEnter)
		}
		e.UnmarkText()
		e.FlushNoteSection()
		if p, ok := e.pendingImagePair(); ok && e.Anchor == e.Caret && p.end == e.Caret {
			e.compileTypedImage(p.end + 1)
		}
		e.refused = e.refused || e.ReadOnly
		if e.insideEscape() {
			l := e.LeafAt(e.Caret)
			pos := document.ByteOffset(l.Block.Text(), e.Caret-l.Start)
			br := "\n"
			if shift || l.Block.Kind == "cell" {
				br = "\u2028"
			}
			e.Engine.Edit(func() {
				removeEscape(l.Block, pos)
				e.Engine.ReplaceLiteral(e.Caret, e.Caret, `\`+br)
			})
			e.sync()
			e.reveal, e.vertical = true, false
			return true
		}
		if !shift && mods == 0 && !e.ReadOnly {
			if e.canRetryEscape() {
				l := e.LeafAt(e.Caret)
				e.retryEscape(l, true)
				if l.Block.Kind == "cell" {
					e.cellEnter()
				}
				e.reveal, e.vertical = true, false
				return true
			}
			if e.consumeMathFenceEnter() || e.exitInlineMath() || e.cellEnter() {
				e.vertical = false
				return true
			}
		}
		e.Engine.Enter(shift)
		e.sync()
		e.reveal, e.vertical = true, false
		return true
	case ui.KeyTab:
		if mods & ^ui.Shift != 0 {
			return false
		}
		// A page that only shows something has nothing to indent: the key goes
		// on to its buttons and what is around it.
		if e.ReadOnly && (len(e.laidSlots) > 0 || e.hideReadOnlyNotice) {
			return false
		}
		if !shift && e.Anchor == e.Caret && !e.ReadOnly {
			if e.exitInlineMath() || e.exitFilledInline() || e.tabOutPair() || e.exitDisplayMath() || e.tabFromMermaidPreview() {
				e.vertical = false
				return true
			}
		}
		if e.cellTab(shift) || e.columnTab(shift) {
			return true
		}
		if e.ReadOnly {
			e.refused = true
			return true
		}
		e.tab(shift)
		e.reveal = true
		return true
	default:
		return false
	}
	if shift {
		e.SetSelection(e.Anchor, position)
	} else {
		e.SetSelection(position, position)
	}
	e.reveal = true
	return true
}

func (e *Editor) isAtomicOrHiddenImage(b *document.Block) bool {
	return isAtomicVisualBlock(b) || (b != nil && b.Kind == "image" && !e.captionVisible(b))
}

func (e *Editor) delete(direction int, word, line bool) {
	if e.ReadOnly {
		e.refused = true
		return
	}
	e.sourcePreview = sourcePreview{}
	if !word && !line && e.escapeAt(e.Caret) {
		if (direction < 0) == e.insideEscape() {
			e.editEscape("", false)
			return
		}
		if direction > 0 {
			e.editEscape("", true)
			e.startEscape(e.LeafAt(e.Caret))
			return
		}
	}
	if direction < 0 && !word && !line && (e.rollbackSmartInput() || e.deletePair()) {
		return
	}
	r := e.Selection().Range
	first := e.Engine.LeafAt(r.Start)
	last := e.Engine.LeafAt(r.End)
	if first.Block.ID == last.Block.ID && e.isAtomicOrHiddenImage(first.Block) {
		e.deleteAtomicBlock(first.Block.ID, direction < 0)
		return
	}
	if r.Start != r.End && first.Block.ID != last.Block.ID {
		if e.isAtomicOrHiddenImage(first.Block) {
			r.Start = first.Start
		}
		if e.isAtomicOrHiddenImage(last.Block) {
			r.End = last.End
		}
	}
	if r.Start == r.End {
		// At a block edge the engine decides: tables, columns and attachments
		// are removed when empty or stepped over, never merged into text.
		if _, composing := e.MarkedRange(); !composing && e.Engine.Join(direction < 0) {
			e.sync()
			return
		}
		at := e.boundary(e.Caret, direction)
		if word {
			at = e.wordBoundary(e.Caret, direction)
		}
		if line {
			a, z := e.lineRange(e.Caret)
			at = a
			if direction > 0 {
				at = z
			}
		}
		r.Start, r.End = min(e.Caret, at), max(e.Caret, at)
		nextFirst, nextLast := e.Engine.LeafAt(r.Start), e.Engine.LeafAt(r.End)
		if nextFirst.Block.ID != nextLast.Block.ID {
			if e.isAtomicOrHiddenImage(nextFirst.Block) {
				r.Start = nextFirst.Start
			}
			if e.isAtomicOrHiddenImage(nextLast.Block) {
				r.End = nextLast.End
			}
		}
	}
	e.ReplaceText(&r, "")
}

func (e *Editor) indent(remove bool) {
	delta := 1
	if remove {
		delta = -1
	}
	e.Engine.Indent(delta)
	e.sync()
}

func (e *Editor) tab(shift bool) {
	a, z := min(e.Anchor, e.Caret), max(e.Anchor, e.Caret)
	first := e.Engine.LeafAt(a)
	last := e.Engine.LeafAt(z)
	if (first.Block.Kind == "code" || first.Block.Kind == "raw") && first.Block.ID == last.Block.ID && !isWhiteboardBlock(first.Block) {
		if shift || (a < z && strings.ContainsRune(e.slice(a, z), '\n')) {
			if e.Engine.IndentCode(shift) {
				e.sync()
			}
			return
		}
		e.ReplaceText(nil, "\t")
		return
	}
	if a == z {
		switch first.Block.Kind {
		case "bullet", "numbered", "task", "toggle":
			e.indent(shift)
			return
		}
		if !shift {
			e.ReplaceText(nil, "\t")
			return
		}
		if first.Block.Indent > 0 {
			e.indent(true)
			return
		}
		if a > first.Start && e.slice(a-1, a) == "\t" {
			r := ui.TextInputRange{Start: a - 1, End: a}
			e.ReplaceText(&r, "")
			return
		}
		ls, _ := e.lineRange(a)
		if ls < first.End && e.slice(ls, ls+1) == "\t" {
			r := ui.TextInputRange{Start: ls, End: ls + 1}
			e.ReplaceText(&r, "")
			next := max(ls, a-1)
			e.SetSelection(next, next)
		}
		return
	}
	e.indent(shift)
}

func blockContainsID(b *document.Block, id string) bool {
	if b.ID == id {
		return true
	}
	for _, c := range b.Children {
		if blockContainsID(c, id) {
			return true
		}
	}
	return false
}

func (e *Editor) selectDocumentText() {
	e.tableSel = tableSelection{}
	e.tableHint = tableSelection{}
	e.clearTableCellSel()
	e.SetSelection(0, e.Len())
	e.vertical = false
}

// selectAll widens the selection step by step: inline math formula, current
// leaf block, enclosing column or table, and finally the entire document.
func (e *Editor) selectAll() {
	total := e.Len()
	if total == 0 {
		e.SetSelection(0, 0)
		return
	}
	sel := e.Selection().Range
	var candidates []ui.TextInputRange

	if e.inlineEditing != "" && e.inlineMath.blockID != "" {
		if l, ok := e.Engine.LeafByID(e.inlineMath.blockID); ok {
			bodyStart := l.Start + e.inlineMath.start + 1
			bodyEnd := l.Start + e.inlineMath.end - 1
			if bodyStart < bodyEnd && sel.Start >= l.Start+e.inlineMath.start && sel.End <= l.Start+e.inlineMath.end {
				candidates = append(candidates, ui.TextInputRange{Start: bodyStart, End: bodyEnd})
			}
		}
	}

	first := e.Engine.LeafAt(sel.Start)
	last := e.Engine.LeafAt(sel.End)
	if first.Block.ID == last.Block.ID && first.Start < first.End {
		b := first.Block
		editable := !isWhiteboardBlock(b) && !isWhiteboardEmbed(b) && !isPDFEmbed(b) && !isBookEmbed(b) && !isDatabaseBlock(b) && !(b.Kind == "image" && !e.captionVisible(b)) && !(e.ReadOnly && (b.Kind == "math" || isMermaidBlock(b)))
		if editable {
			candidates = append(candidates, ui.TextInputRange{Start: first.Start, End: first.End})
		}
	}

	if first.Owner != "" && first.Owner == last.Owner {
		var owner *document.Block
		for _, b := range e.Doc.Blocks {
			if b.ID == first.Owner {
				owner = b
				break
			}
		}
		if owner != nil {
			switch owner.Kind {
			case "columns":
				for _, col := range owner.Children {
					if !blockContainsID(col, first.Block.ID) || !blockContainsID(col, last.Block.ID) {
						continue
					}
					colStart, colEnd := -1, -1
					for _, leaf := range e.Doc.Leaves() {
						if leaf.Owner == owner.ID && blockContainsID(col, leaf.Block.ID) {
							if colStart < 0 {
								colStart = leaf.Start
							}
							colEnd = leaf.End
						}
					}
					if colStart >= 0 && colStart < colEnd {
						candidates = append(candidates, ui.TextInputRange{Start: colStart, End: colEnd})
					}
					break
				}
			case "table":
				tableStart, tableEnd := -1, -1
				for _, leaf := range e.Doc.Leaves() {
					if leaf.Owner == owner.ID {
						if tableStart < 0 {
							tableStart = leaf.Start
						}
						tableEnd = leaf.End
					}
				}
				if tableStart >= 0 && tableStart < tableEnd {
					candidates = append(candidates, ui.TextInputRange{Start: tableStart, End: tableEnd})
				}
			}
		}
	}

	candidates = append(candidates, ui.TextInputRange{Start: 0, End: total})
	for _, c := range candidates {
		if c.Start <= sel.Start && c.End >= sel.End && (c.Start < sel.Start || c.End > sel.End) {
			e.SetSelection(c.Start, c.End)
			return
		}
	}
	e.SetSelection(0, total)
}

func (e *Editor) selectWord(at int) {
	at = e.clamp(at)
	a, z := e.lineRange(at)
	e.selectWordInRange(at, a, z)
}

func (e *Editor) selectWordInRange(at, a, z int) {
	// lineRange excludes a trailing CR. A click between CR and LF keeps
	// that position, just as selection in the flattened text did.
	if at > z {
		e.SetSelection(at, at)
		return
	}
	text := e.slice(a, z)
	start := ui.UTF16ByteOffset(text, at-a)
	end := start
	for start > 0 {
		r, n := utf8.DecodeLastRuneInString(text[:start])
		if strings.ContainsRune(" \t\r\n", r) {
			break
		}
		start -= n
	}
	for end < len(text) {
		r, n := utf8.DecodeRuneInString(text[end:])
		if strings.ContainsRune(" \t\r\n", r) {
			break
		}
		end += n
	}
	e.SetSelection(a+ui.UTF16Len(text[:start]), a+ui.UTF16Len(text[:end]))
}

func runStyleAfter(l document.Leaf, docPos int) document.Style {
	local := docPos - l.Start
	at := 0
	for _, r := range l.Block.Runs {
		n := document.Len(r.Text)
		if at+n > local {
			return r.Style
		}
		at += n
	}
	return document.Style{}
}

func exitCapsuleMarks(cur, nextAfter document.Style) (document.Style, bool) {
	changed := false
	if cur.Kbd && !nextAfter.Kbd {
		cur.Kbd = false
		changed = true
	}
	if cur.Code && !nextAfter.Code {
		cur.Code = false
		changed = true
	}
	if cur.Script != "" && nextAfter.Script == "" {
		cur.Script = ""
		changed = true
	}
	if cur.Link != "" && nextAfter.Link != cur.Link {
		cur.Link = ""
		cur.Web = document.WebLink{}
		changed = true
	}
	return cur, changed
}

func (e *Editor) moveVertical(position, dir int, page bool) (int, bool) {
	r, _, ok := e.BoundsForRange(ui.TextInputRange{Start: position, End: position})
	if !ok {
		return position, false
	}
	if !e.vertical {
		e.preferredX = r.X
	}
	if page {
		distance := max(r.H, e.viewport-48)
		if dir < 0 {
			distance = -distance
		}
		next, _ := e.IndexForPoint(ui.Point{X: e.preferredX, Y: r.Y + r.H/2 + distance})
		if next != position {
			return next, true
		}
	}
	idx := e.rowIndexAt(position)
	if idx < 0 {
		return position, false
	}
	cur := e.ensureRow(idx)
	opaque := func(row *row) bool {
		return (row.picture != nil && !e.captionVisible(row.leaf.Block)) || row.mermaidHidden || isWhiteboardBlock(row.leaf.Block) || row.boardEmbed
	}
	if !opaque(cur) && cur.layout != nil {
		lines := cur.layout.Lines()
		if len(lines) > 1 {
			local := max(0, min(position-cur.leaf.Start, cur.leaf.End-cur.leaf.Start))
			lineIdx, _ := visualLineIndex(cur.layout, local)
			targetLine := lineIdx + dir
			if targetLine >= 0 && targetLine < len(lines) {
				px := e.preferredX - cur.x
				if _, _, _, _, scrollX, noWrap := e.codeScrollFor(*cur); noWrap {
					px += scrollX
				}
				ln := lines[targetLine]
				return cur.leaf.Start + cur.layout.IndexAt(ui.Point{X: px, Y: ln.Rect.Y + ln.Rect.H/2}), true
			}
		}
	}
	boundY := cur.rect.Y
	if dir > 0 {
		boundY = cur.rect.Y + cur.rect.H
	}
	nextIdx := e.rowSpace.nearestVertical(e.preferredX, boundY, dir, idx)
	if nextIdx < 0 {
		return position, true
	}
	next := e.ensureRow(nextIdx)
	if opaque(next) || next.layout == nil {
		return next.leaf.Start, true
	}
	px := e.preferredX - next.x
	if _, _, _, _, scrollX, noWrap := e.codeScrollFor(*next); noWrap {
		px += scrollX
	}
	lines := next.layout.Lines()
	var py float32
	if len(lines) > 0 {
		ln := lines[0]
		if dir < 0 {
			ln = lines[len(lines)-1]
		}
		py = ln.Rect.Y + ln.Rect.H/2
	} else if dir < 0 {
		_, h := next.layout.Size()
		py = max(0, h-1)
	}
	return next.leaf.Start + next.layout.IndexAt(ui.Point{X: px, Y: py}), true
}

func visualLineIndex(layout *textLayout, local int) (lineIdx, count int) {
	lines := layout.Lines()
	count = len(lines)
	if count <= 1 {
		return 0, count
	}
	caret := layout.Caret(local)
	cy := caret.Y + caret.H/2
	bestDist := float32(math.MaxFloat32)
	for i, ln := range lines {
		d := max(ln.Rect.Y-cy, cy-(ln.Rect.Y+ln.Rect.H), 0)
		if d < bestDist {
			bestDist = d
			lineIdx = i
		}
	}
	return lineIdx, count
}
