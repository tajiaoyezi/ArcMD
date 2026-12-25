package dbview

import (
	"strings"

	"github.com/egoist/mygo/ui"
)

type tableCellKey struct {
	recordID string
	propID   string
}

// tableIMEPreview is the reactive snapshot of an in-flight IME composition
// initiated directly from a focused table cell before handing off to CellInput.
type tableIMEPreview struct {
	recordID string
	propID   string
	prefix   string
	marked   string
	suffix   string
	caret    int // UTF-16 offset inside marked
}

func (p tableIMEPreview) active() bool {
	return p.recordID != "" && p.propID != "" && (p.prefix != "" || p.marked != "" || p.suffix != "")
}

// tableIMEState keeps the single-cell composition buffer while the table grid
// itself holds keyboard focus. Holding the TextInputClient on tableArea keeps
// the OS input context (IMM32 on Windows, NSTextInputClient on macOS, GTK IM on
// Linux) active before the first keystroke and avoids switching native clients
// mid-composition (which would cancel the candidate window across platforms).
type tableIMEState struct {
	recordID  string
	propID    string
	committed string
	// The composition replaces [start, end) in committed, in UTF-8 bytes.
	// Keep that text intact until commit so cancel and blur can restore it.
	start, end     int
	marked         string
	markedSel      ui.TextInputRange // UTF-16 range relative to marked
	handoffQueued  bool
	handoffPending bool
}

func (m *tableIMEState) hasSession() bool {
	return m.recordID != "" && m.propID != "" && (m.committed != "" || m.marked != "")
}

func (m *tableIMEState) hasMarked() bool {
	return m.marked != ""
}

func (m *tableIMEState) preview() tableIMEPreview {
	if !m.hasSession() {
		return tableIMEPreview{}
	}
	return tableIMEPreview{
		recordID: m.recordID,
		propID:   m.propID,
		prefix:   m.committed[:m.start],
		marked:   m.marked,
		suffix:   m.committed[m.end:],
		caret:    m.markedSel.End,
	}
}

func (m *tableIMEState) reset() {
	*m = tableIMEState{}
}

// tableIMEClient bridges OS text/IME input on tableArea into inline cell editing.
type tableIMEClient struct {
	st                *State
	c                 *ui.Context
	tableArea         ui.Element
	items             []tableItem
	recordItemIndices []int
	cols              []tableCol
	opts              Options
}

var (
	_ ui.TextInputClient  = (*tableIMEClient)(nil)
	_ ui.TextInputOptions = (*tableIMEClient)(nil)
)

func (cl *tableIMEClient) targetCell() (recID, propID string, ok bool) {
	if cl == nil || cl.st == nil || cl.opts.ReadOnly {
		return "", "", false
	}
	st := cl.st
	if st.EditPopoverOpen.Peek() || st.FilterOpen.Peek() || st.SortOpen.Peek() ||
		st.GroupOpen.Peek() || st.PropsOpen.Peek() || st.NewViewOpen.Peek() ||
		st.AddPropOpen.Peek() || st.ColorRulesOpen.Peek() || st.TemplatesOpen.Peek() ||
		st.EditPropOpen.Peek() || st.TableColMenuOpen || st.TableRowMenuOpen {
		return "", "", false
	}
	if st.Editing.Peek() {
		// While CellInput is waiting for its AutoFocus on the next layout pass
		// after an IME handoff, keep accepting rapid keystrokes so nothing drops.
		if st.EditFocusPending && st.tableIME.handoffPending {
			return st.EditRecordID.Peek(), st.EditPropID.Peek(), true
		}
		return "", "", false
	}
	if st.tableIME.hasSession() {
		return st.tableIME.recordID, st.tableIME.propID, true
	}
	if st.FocusRow < 0 || st.FocusRow >= len(cl.recordItemIndices) || st.FocusCol < 0 || st.FocusCol >= len(cl.cols) {
		return "", "", false
	}
	rec := cl.items[cl.recordItemIndices[st.FocusRow]].record
	prop := cl.cols[st.FocusCol].prop
	if rec == nil || !isInlineTextProp(prop.Type) {
		return "", "", false
	}
	return rec.ID, prop.ID, true
}

func (cl *tableIMEClient) NoInputMethod() bool { return false }

func (cl *tableIMEClient) ReadOnly() bool {
	_, _, ok := cl.targetCell()
	return !ok
}

func (cl *tableIMEClient) fullText() string {
	m := &cl.st.tableIME
	if m.marked == "" {
		return m.committed
	}
	return m.committed[:m.start] + m.marked + m.committed[m.end:]
}

// A nil range replaces the current composition or inserts at the caret.
// Explicit ranges include marked text and may leave committed text on both sides.
func (cl *tableIMEClient) selectReplacement(r *ui.TextInputRange) {
	if r == nil {
		return
	}
	if marked, ok := cl.MarkedRange(); ok && *r == marked {
		return
	}
	full := cl.fullText()
	start, end := normalizeUTF16Range(*r, ui.UTF16Len(full))
	m := &cl.st.tableIME
	m.committed = full
	m.start = ui.UTF16ByteOffset(full, start)
	m.end = ui.UTF16ByteOffset(full, end)
}

func (cl *tableIMEClient) TextForRange(r ui.TextInputRange) (string, ui.TextInputRange) {
	full := cl.fullText()
	n := ui.UTF16Len(full)
	start, end := normalizeUTF16Range(r, n)
	bStart := ui.UTF16ByteOffset(full, start)
	bEnd := ui.UTF16ByteOffset(full, end)
	actual := ui.TextInputRange{
		Start: ui.UTF16Len(full[:bStart]),
		End:   ui.UTF16Len(full[:bEnd]),
	}
	return full[bStart:bEnd], actual
}

func (cl *tableIMEClient) Selection() ui.TextInputSelection {
	m := &cl.st.tableIME
	base := ui.UTF16Len(m.committed[:m.start])
	if m.marked != "" {
		return ui.TextInputSelection{
			Range: ui.TextInputRange{
				Start: base + m.markedSel.Start,
				End:   base + m.markedSel.End,
			},
		}
	}
	return ui.TextInputSelection{Range: ui.TextInputRange{Start: base, End: base}}
}

func (cl *tableIMEClient) MarkedRange() (ui.TextInputRange, bool) {
	m := &cl.st.tableIME
	if m.marked == "" {
		return ui.TextInputRange{}, false
	}
	base := ui.UTF16Len(m.committed[:m.start])
	return ui.TextInputRange{Start: base, End: base + ui.UTF16Len(m.marked)}, true
}

func (cl *tableIMEClient) SetMarkedText(r *ui.TextInputRange, s string, selected ui.TextInputRange) {
	s = cleanTableIMEText(s)
	st := cl.st
	m := &st.tableIME
	if st.Editing.Peek() {
		// If a second composition begins during the sub-frame gap before the
		// newly created CellInput takes focus, pull the handed-off text back
		// into the active tableArea client so the OS does not cancel the new
		// composition when switching clients.
		if st.EditFocusPending && m.handoffPending && (s != "" || r != nil) {
			recID := st.EditRecordID.Peek()
			propID := st.EditPropID.Peek()
			st.Editing.Set(false)
			st.EditRecordID.Set("")
			st.EditPropID.Set("")
			st.EditText = ""
			st.EditFocusPending = false
			st.EditCaretEnd = false
			st.EditSelectAll = false
			m.handoffPending = false
			m.recordID = recID
			m.propID = propID
		} else {
			return
		}
	}
	if !m.hasSession() {
		if s == "" && r == nil {
			return
		}
		recID, propID, ok := cl.targetCell()
		if !ok || st.refuseEdit(recID) {
			return
		}
		m.recordID = recID
		m.propID = propID
	}

	cl.selectReplacement(r)
	m.marked = s
	mlen := ui.UTF16Len(s)
	selStart, selEnd := normalizeUTF16Range(selected, mlen)
	selStart = ui.UTF16Len(s[:ui.UTF16ByteOffset(s, selStart)])
	selEnd = ui.UTF16Len(s[:ui.UTF16ByteOffset(s, selEnd)])
	m.markedSel = ui.TextInputRange{Start: selStart, End: selEnd}

	if m.marked == "" {
		m.start = m.end
		if m.committed == "" {
			cl.st.clearTableIME()
			return
		}
		cl.st.syncTableIMEPreview()
		cl.scheduleHandoff()
		return
	}
	cl.st.syncTableIMEPreview()
}

func (cl *tableIMEClient) ReplaceText(r *ui.TextInputRange, s string) {
	s = cleanTableIMEText(s)
	st := cl.st
	m := &st.tableIME
	pending := st.Editing.Peek()
	if pending {
		if !st.EditFocusPending || !m.handoffPending {
			return
		}
	} else if !m.hasSession() {
		if s == "" && r == nil {
			return
		}
		recID, propID, ok := cl.targetCell()
		if !ok || st.refuseEdit(recID) {
			return
		}
		m.recordID = recID
		m.propID = propID
	}

	cl.selectReplacement(r)
	m.committed = m.committed[:m.start] + s + m.committed[m.end:]
	m.start += len(s)
	m.end = m.start
	m.marked = ""
	m.markedSel = ui.TextInputRange{}
	if pending {
		st.EditText = m.committed
		return
	}
	if m.committed == "" {
		st.clearTableIME()
		return
	}
	st.syncTableIMEPreview()
	cl.scheduleHandoff()
}

func (cl *tableIMEClient) UnmarkText() {
	m := &cl.st.tableIME
	if m.marked == "" {
		return
	}
	if !cl.tableArea.Valid() || !cl.tableArea.Focused() {
		// Called from clientEditor.blur() before OnFocus(false): discard the
		// unconfirmed preedit while persisting any already-committed segments.
		cl.st.commitTableIMEOnBlur(cl.opts)
		return
	}
	cl.ReplaceText(nil, m.marked)
}

func (cl *tableIMEClient) BoundsForRange(r ui.TextInputRange) (ui.Rect, ui.TextInputRange, bool) {
	full := cl.fullText()
	n := ui.UTF16Len(full)
	start, _ := normalizeUTF16Range(r, n)
	actual := ui.TextInputRange{Start: start, End: start}

	recID, propID, _ := cl.targetCell()
	key := tableCellKey{recordID: recID, propID: propID}
	if el, ok := cl.st.tableCellHandles[key]; ok && el.Valid() && cl.tableArea.Valid() {
		cb := el.Bounds()
		ab := cl.tableArea.Bounds()
		if cb.W > 0 && cb.H > 0 {
			const boxH = float32(32)
			rect := ui.Rect{
				X: cb.X - ab.X + 20,
				Y: cb.Y - ab.Y + max(float32(0), (cb.H-boxH)/2),
				W: 1,
				H: min(boxH, cb.H),
			}
			cl.st.focusedCellRect = rect
			cl.st.focusedCellRectKey = key
			return rect, actual, true
		}
	}
	if cl.st.focusedCellRect.H > 0 && cl.st.focusedCellRectKey == key {
		return cl.st.focusedCellRect, actual, true
	}
	return ui.Rect{X: 12, Y: tableHeaderH + 8, W: 1, H: 20}, actual, true
}

func (cl *tableIMEClient) IndexForPoint(ui.Point) (int, bool) {
	return 0, false
}

func (cl *tableIMEClient) scheduleHandoff() {
	m := &cl.st.tableIME
	if m.handoffQueued || cl.c == nil {
		return
	}
	m.handoffQueued = true
	cl.c.Post(func() {
		m := &cl.st.tableIME
		m.handoffQueued = false
		if m.marked != "" {
			// The IME already started composing the next segment in the same
			// turn (e.g. partial commit of a multi-word Sogou phrase); keep the
			// same TextInputClient active until preedit clears.
			return
		}
		if m.committed == "" || cl.opts.ReadOnly || cl.st.Editing.Peek() {
			if m.committed == "" {
				cl.st.clearTableIME()
			}
			return
		}
		if !cl.tableArea.Valid() || !cl.tableArea.Focused() {
			cl.st.clearTableIME()
			return
		}
		// StartEditCell resets the composition. Keep the insertion point until
		// the field mounts, including any extra input delivered in this turn.
		text, caret := m.committed, m.start
		cl.st.StartEditCell(m.recordID, m.propID, text)
		cl.st.EditCaretEnd = true
		m.committed, m.start, m.end = text, caret, caret
		m.handoffPending = true
	})
}

func normalizeUTF16Range(r ui.TextInputRange, limit int) (int, int) {
	start, end := r.Start, r.End
	if start > end {
		start, end = end, start
	}
	start = max(0, min(start, limit))
	end = max(0, min(end, limit))
	return start, end
}

func cleanTableIMEText(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	prevCR := false
	for _, r := range s {
		switch {
		case r == '\r':
			b.WriteByte(' ')
			prevCR = true
		case r == '\n':
			if !prevCR {
				b.WriteByte(' ')
			}
			prevCR = false
		case r < 0x20 || r == 0x7f:
			prevCR = false
		default:
			b.WriteRune(r)
			prevCR = false
		}
	}
	return b.String()
}
