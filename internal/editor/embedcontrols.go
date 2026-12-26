package editor

import (
	"github.com/Ciao1019/ArcMD/internal/bookdoc"
	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/egoist/mygo/ui"
)

// An embedded viewer owns a native input target. Its lifetime follows the
// visible block and its presentation, independently of the document caret.
type embedControl struct {
	block                           *document.Block
	index, start, end               int
	kind, url                       string
	inline, modal, readOnly, failed bool
	restBox                         ui.Rect
	pdf                             *pdfdoc.Document
	book                            *bookdoc.Document
}

// embedBounds is where the block of r comes to rest. It may still be on its way
// there, but nothing tells its controls when it has arrived.
func (e *Editor) embedBounds(r *row, kind string) ui.Rect {
	switch kind {
	case "board":
		return r.boardRect
	case "pdf":
		return r.pdfRect
	case "book":
		return r.bookRect
	}
	return ui.Rect{}
}

func (e *Editor) mountEmbeddedControls(o Options, m *editorMount, layoutUpdate *ui.Signal[uint64]) {
	scrollBucket := ui.NewMemo(func() int {
		step := max(float32(250), e.viewport*0.5)
		return int(e.Scroll.Y() / step)
	})
	visible := func() []embedControl {
		m.revision.Get()
		layoutUpdate.Get()
		if e.printing || !e.hasMediaEmbeds {
			return nil
		}
		_ = scrollBucket.Get()
		return ui.Untrack(func() []embedControl {
			var items []embedControl
			overscan := max(float32(250), e.viewport*0.5)
			for i := range e.visibleRows(overscan) {
				r := e.indexedRow(i)
				b := r.leaf.Block
				item := embedControl{block: b, index: i, start: r.leaf.Start, end: r.leaf.End, url: b.URL, readOnly: e.ReadOnly}
				switch {
				case (r.boardEmbed || isWhiteboardBlock(b)) && r.boardRect.W > 0:
					item.kind = "board"
					item.modal = e.boardModalID == b.ID
					item.inline = !e.ReadOnly && r.boardEditing && e.boardEditing == b.ID && !item.modal
					item.failed = r.boardError != nil
				case r.pdfEmbed && r.pdfRect.W > 0:
					item.kind = "pdf"
					item.modal = e.pdfModalID == b.ID
					item.inline = e.pdfBrowsing == b.ID && !item.modal
					item.pdf = r.pdfDoc
					item.failed = r.pdfError != nil
				case r.bookEmbed && r.bookRect.W > 0:
					item.kind = "book"
					item.modal = e.bookModalID == b.ID
					item.inline = e.bookBrowsing == b.ID && !item.modal
					item.book = r.bookDoc
					item.failed = r.bookError != nil
				default:
					continue
				}
				if !item.inline {
					item.restBox = e.embedBounds(r, item.kind)
				}
				items = append(items, item)
			}
			return items
		})
	}
	ui.For(visible, func(item embedControl) string { return item.block.ID }, func(item embedControl) {
		r := *e.indexedRow(item.index)
		bounds := func() ui.Rect {
			m.revision.Get()
			layoutUpdate.Get()
			if item.index >= len(e.rows) {
				return ui.Rect{}
			}
			r := e.indexedRow(item.index)
			if r.leaf.Block.ID != item.block.ID {
				return ui.Rect{}
			}
			return e.embedBounds(r, item.kind)
		}
		g := embedGrip{block: item.block.ID, key: item.kind + "-resize:" + item.block.ID, label: "拖动调整阅读框高度", accent: o.Theme.Accent.Alpha(.32)}
		switch item.kind {
		case "board":
			e.boardControls(o, r, bounds, m)
			g.label = "拖动调整画布高度"
			g.heights = &e.boardHeights
			g.minHeight, g.maxHeight = boardMinEditH, boardMaxEditH
			g.accent = o.Theme.Accent.Alpha(.28)
		case "pdf":
			e.pdfControls(o, r, bounds)
			g.heights = &e.pdfHeights
			g.minHeight, g.maxHeight = pdfMinInlineH, pdfMaxInlineH
		case "book":
			e.bookControls(o, r, bounds)
			g.heights = &e.bookHeights
			g.minHeight, g.maxHeight = bookMinInlineH, bookMaxInlineH
		}
		if item.inline {
			grips := ui.NewSignalFunc([]embedGrip{g}, func(a, b []embedGrip) bool { return a[0].box == b[0].box })
			ui.Watch(bounds, func(box, _ ui.Rect) { g.box = box; grips.Set([]embedGrip{g}) })
			e.mountEmbedGrips(grips)
		}
	})
}
