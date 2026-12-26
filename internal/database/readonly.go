package database

import "slices"

// RecordGuard knows the records whose documents must stay as they are, such as
// those that the user locked.
type RecordGuard interface {
	// RecordReadOnly reports whether the document at path must not change. The
	// store asks in the middle of its work, so this must not use the store.
	RecordReadOnly(path string) bool
	// TellReadOnly gives the user the reason why records did not change.
	TellReadOnly(records []*Record)
}

// SetRecordGuard attaches the host's guard. The values of the records that it
// names stay as they are, in the store as in their documents.
func (s *Store) SetRecordGuard(g RecordGuard) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.guard = g
}

// RecordReadOnly reports whether the values of recordID must stay as they are.
func (s *Store) RecordReadOnly(recordID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.readOnlyLocked(s.byID[recordID])
}

// RefuseEdit is RecordReadOnly for a view that is about to edit recordID. It
// gives the user the reason before they enter what could not be saved.
func (s *Store) RefuseEdit(recordID string) bool {
	s.mu.Lock()
	defer s.unlock()
	rec := s.byID[recordID]
	if !s.readOnlyLocked(rec) {
		return false
	}
	s.refuseLocked(rec)
	return true
}

func (s *Store) readOnlyLocked(rec *Record) bool {
	return s.guard != nil && rec != nil && rec != s.settled && rec.Path != "" && s.guard.RecordReadOnly(rec.Path)
}

func (s *Store) refuseLocked(rec *Record) {
	if !slices.Contains(s.refused, rec) {
		s.refused = append(s.refused, rec)
	}
}

// unlock ends an operation that may have left read-only records as they are.
func (s *Store) unlock() {
	refused, guard := s.refused, s.guard
	s.refused = nil
	for i, rec := range refused {
		refused[i] = rec.Clone()
	}
	s.mu.Unlock()
	if len(refused) > 0 {
		guard.TellReadOnly(refused)
	}
}
