package database

import "slices"

const maxHistoryEntries = 100

// UndoBlockKind identifies why the step at the top of History cannot be undone.
type UndoBlockKind string

const (
	UndoBlockedCreateRecord UndoBlockKind = "create_record"
	UndoBlockedDeleteRecord UndoBlockKind = "delete_record"
)

type historyStep struct {
	label   string
	blocked UndoBlockKind
	gone    []goneRecord // the records that the blocked step deleted
	undo    func(s *Store) []string
	redo    func(s *Store) []string
	rows    []string // the rows that come back when the step is undone
	moved   int      // the moves in History before the step
	// took is what Store.takeOverAgain changed when the step was last undone or
	// done again, with the moves in History before that. The next time takes it
	// back.
	took      []cellDelta
	tookMoved int
}

// goneRecord is a record that was deleted and the moves in History before that.
type goneRecord struct {
	id    string
	moved int
}

// History maintains a bounded undo/redo stack for database cell edits,
// schema changes, view updates, and inline row mutations.
type History struct {
	entries []historyStep
	pos     int
	seq     uint64
	moved   []followedMove
	since   int // the moves before the step being undone or redone
	// known has what is in the database by its name of now while a step is undone
	// or redone, see run.
	known map[string]bool
}

// followedMove is a move and the path that the database had before it.
type followedMove struct {
	Moved
	rel string
}

// CanUndo reports whether there is a step to undo.
func (h *History) CanUndo() bool {
	return h != nil && h.pos > 0
}

// UndoBlocked reports why the next undo step cannot be undone, or "" when undo
// is not stopped at a barrier.
func (h *History) UndoBlocked() UndoBlockKind {
	if h == nil || h.pos <= 0 {
		return ""
	}
	return h.entries[h.pos-1].blocked
}

// CanRedo reports whether there is a step to redo.
func (h *History) CanRedo() bool {
	return h != nil && h.pos < len(h.entries)
}

// Len returns the number of recorded undo steps.
func (h *History) Len() int {
	if h == nil {
		return 0
	}
	return h.pos
}

func (h *History) push(step historyStep) {
	if h.pos < len(h.entries) {
		h.entries = h.entries[:h.pos]
	}
	if step.blocked != "" && len(h.entries) > 0 && h.entries[len(h.entries)-1].blocked == step.blocked {
		last := &h.entries[len(h.entries)-1]
		last.gone = append(last.gone, step.gone...)
		h.seq++
		return
	}
	step.moved = len(h.moved)
	h.entries = append(h.entries, step)
	if len(h.entries) > maxHistoryEntries {
		drop := len(h.entries) - maxHistoryEntries
		copy(h.entries, h.entries[drop:])
		h.entries = h.entries[:maxHistoryEntries]
	}
	h.pos = len(h.entries)
	h.seq++
}

// cameBack forgets the deletions of records that are all there again, and undo
// goes on with the steps before them.
func (h *History) cameBack(there func(id string) bool) {
	for i := len(h.entries) - 1; i >= 0; i-- {
		step := &h.entries[i]
		if step.blocked != UndoBlockedDeleteRecord || slices.ContainsFunc(step.gone, func(rec goneRecord) bool { return !there(rec.id) }) {
			continue
		}
		h.entries = slices.Delete(h.entries, i, i+1)
		if i < h.pos {
			h.pos--
		}
	}
}

// goneSince is the number of moves before the record was deleted, which its
// document knows.
func (h *History) goneSince(id string) int {
	since := len(h.moved)
	for _, step := range h.entries {
		for _, rec := range step.gone {
			if rec.id == id {
				since = rec.moved
			}
		}
	}
	return since
}

func (h *History) undo(s *Store) ([]string, bool) {
	if !h.CanUndo() {
		return nil, false
	}
	if h.entries[h.pos-1].blocked != "" {
		return nil, false
	}
	h.pos--
	return h.step(s, &h.entries[h.pos], h.entries[h.pos].undo), true
}

func (h *History) redo(s *Store) ([]string, bool) {
	if !h.CanRedo() {
		return nil, false
	}
	h.pos++
	return h.step(s, &h.entries[h.pos-1], h.entries[h.pos-1].redo), true
}

func (h *History) step(s *Store, step *historyStep, change func(s *Store) []string) (paths []string) {
	if len(step.took) > 0 {
		paths = h.run(s, func(s *Store) []string { return s.applyCellDeltasLocked(step.took, false) }, step.tookMoved)
	}
	return append(paths, h.run(s, change, step.moved)...)
}

// follow notes a move for the steps there are.
func (h *History) follow(m Moved, rel string) {
	if len(h.entries) > 0 {
		h.moved = append(h.moved, followedMove{m, rel})
		h.since = len(h.moved)
	}
}

// run undoes or redoes a step from before the later moves in h: it finds the
// records under their names now, and what it brings back gets the names of
// now. What the database has already keeps its names.
func (h *History) run(s *Store, change func(s *Store) []string, moved int) []string {
	later := h.moved[moved:]
	if len(later) == 0 || s.db == nil {
		return change(s)
	}
	known := map[string]bool{}
	h.known = known
	note := func(name string) string {
		known[name] = true
		return name
	}
	s.renameLocked(names{note, note, func(prop, ref string) string {
		note(prop + "\x00" + ref)
		return ref
	}})
	title := s.db.Title

	h.since = moved
	paths := change(s)
	h.since, h.known = len(h.moved), nil

	now := func(name func(Moved, string) string) func(string) string {
		return func(ref string) string {
			if known[ref] {
				return ref
			}
			for _, m := range later {
				ref = name(m.Moved, ref)
			}
			return ref
		}
	}
	s.renameLocked(names{now(Moved.Target), now(Moved.path), func(prop, ref string) string {
		if known[prop+"\x00"+ref] {
			return ref
		}
		for _, m := range later {
			ref = m.recordOf(prop, ref)
		}
		return ref
	}})
	if s.db.Title != title {
		for _, m := range later {
			s.db.Title = m.title(m.rel, s.db.Title)
		}
	}
	return paths
}

// now is the name of a record that the step being undone or redone knows.
func (h *History) now(id string) string {
	for _, m := range h.moved[h.since:] {
		id = m.path(id)
	}
	return id
}

// linksNow are links of the relation prop, which are from before the moves but
// the first since, by their names now.
func (h *History) linksNow(prop string, links []string, since int) []string {
	links = slices.Clone(links)
	for i := range links {
		for _, m := range h.moved[since:] {
			links[i] = m.recordOf(prop, links[i])
		}
		if h.known != nil {
			h.known[prop+"\x00"+links[i]] = true
		}
	}
	return links
}
