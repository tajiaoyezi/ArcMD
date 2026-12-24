package editor

import "slices"

// A line set stores disjoint indices in ascending order. Treat the slice
// as immutable so toolbar snapshots can safely share the selection.
type tableLineSet struct {
	anchor  int
	indices []int
}

func (sel tableSelection) indices() []int {
	if sel.multi != nil {
		return sel.multi.indices
	}
	return []int{sel.index}
}

func (sel tableSelection) intersects(start, span int) bool {
	if sel.multi == nil {
		return sel.index >= start && sel.index < start+span
	}
	lines := sel.multi.indices
	i, _ := slices.BinarySearch(lines, start)
	return i < len(lines) && lines[i] < start+span
}

func (sel tableSelection) matches(id string, rows bool, index int) bool {
	return sel.ok && sel.id == id && sel.rows == rows && sel.intersects(index, 1)
}
