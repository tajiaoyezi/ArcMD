package editor

import "github.com/egoist/mygo/ui"

// tableBodyTop accounts for the displayed header position rather than
// assuming that every visible body row starts at the viewport edge.
func (e *Editor) tableBodyTop(d decoration) float32 {
	top := e.Scroll.Y()
	if !d.hasHeaderRow || len(d.rows) < 2 {
		return top
	}
	table := e.Engine.BlockByID(d.id)
	if table == nil || len(table.Children) == 0 || len(table.Children[0].Children) == 0 {
		return top
	}
	leaf, ok := e.Engine.LeafByID(table.Children[0].Children[0].ID)
	if !ok {
		return top
	}
	row := e.rowAt(leaf.Start)
	rect, _, ok := e.BoundsForRange(ui.TextInputRange{Start: leaf.Start, End: leaf.Start})
	if !ok || row == nil || row.layout == nil {
		return top
	}
	dy := rect.Y - row.y - row.layout.Caret(0).Y
	return max(top, d.rows[1]+dy)
}
