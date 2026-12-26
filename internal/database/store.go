package database

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// CellEdit identifies one property assignment on a record for batch updates.
type CellEdit struct {
	RecordID string
	PropID   string
	Value    Value
}

type fileStatCacheEntry struct {
	size      int64
	modTime   time.Time
	schemaSig [32]byte
	record    *Record
}

type queryCacheKey struct {
	revision uint64
	viewID   string
	search   string
	dateDay  string
}

// Store owns an open Database schema, its indexed records (from folder, space,
// or inline rows), mtime incremental cache, query result cache, and undo history.
type Store struct {
	mu                sync.RWMutex
	spaceRoot         string
	dbRel             string
	file              string // as it was read
	db                *Database
	propMap           map[string]Property
	records           []*Record
	byID              map[string]*Record
	byPath            map[string]*Record
	fileCache         map[string]fileStatCacheEntry
	extCache          map[string]extDBCacheEntry
	relationResolver  RelationResolver
	relationSyncer    RelationSyncer
	guard             RecordGuard
	refused           []*Record                   // which the running operation left as they are
	settled           *Record                     // whose document the running operation does not change, so that it may be locked
	entered           map[*Record]map[string]bool // the properties whose values are not in the documents yet
	relinked          []relinkedCell              // the two-way relations that the running operation changed
	renamed           []map[string]string         // what followRowsLocked found in the running operation
	held              map[string][]*Record        // while several operations tell other databases together: what takers found
	revision          uint64
	revisionListeners map[uint64]func(uint64)
	nextListener      uint64
	computedRev       uint64
	computedDay       string
	history           *History
	cacheMu           sync.RWMutex
	queryCache        map[queryCacheKey]*QueryResult
	rowTitles         map[string]map[string]string // of other databases, see LinkTitle
}

// Open reads the .db.md database file at dbRel under spaceRoot, parses its
// schema, and populates records (including unsaved LiveDoc overlays).
func Open(spaceRoot, dbRel string, live []LiveDoc) (*Store, error) {
	text, err := vault.Read(spaceRoot, dbRel)
	if err != nil {
		return nil, err
	}
	return OpenText(spaceRoot, dbRel, text, live)
}

// OpenText is Open for the text that the caller has read from the file.
func OpenText(spaceRoot, dbRel, text string, live []LiveDoc) (*Store, error) {
	db, err := DecodeDatabaseMarkdown(text)
	if err != nil {
		return nil, err
	}
	st := NewStoreOf(text, spaceRoot, dbRel, db)
	if _, err := st.Refresh(live); err != nil {
		return nil, err
	}
	return st, nil
}

// NewStoreOf is NewStore for a database that was read from text. What else
// stands in that file stays when the store encodes it.
func NewStoreOf(text, spaceRoot, dbRel string, db *Database) *Store {
	st := NewStore(spaceRoot, dbRel, db)
	st.file = text
	return st
}

// NewStore initializes a Store from an in-memory Database schema.
func NewStore(spaceRoot, dbRel string, db *Database) *Store {
	cloned := db.Clone()
	st := &Store{
		spaceRoot:  spaceRoot,
		dbRel:      filepath.ToSlash(dbRel),
		db:         cloned,
		byID:       make(map[string]*Record),
		byPath:     make(map[string]*Record),
		fileCache:  make(map[string]fileStatCacheEntry),
		extCache:   make(map[string]extDBCacheEntry),
		entered:    make(map[*Record]map[string]bool),
		revision:   1,
		history:    &History{},
		queryCache: make(map[queryCacheKey]*QueryResult),
	}
	st.rebuildPropMap()
	if cloned != nil && cloned.Source.Type == SourceInline {
		st.syncInlineIndexLocked()
	}
	return st
}

// Fork returns another store with what s holds now. A change of one of them
// does not reach the other, nor its file.
func (s *Store) Fork() *Store {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fork := NewStoreOf(s.file, s.spaceRoot, s.dbRel, s.db)
	fork.relationResolver = s.relationResolver
	if s.isInlineLocked() {
		return fork // its records are in the schema
	}
	for _, r := range s.records {
		if r = r.Clone(); r == nil {
			continue
		}
		fork.records = append(fork.records, r)
		fork.byID[r.ID] = r
		if r.Path != "" {
			fork.byPath[r.Path] = r
		}
	}
	return fork
}

// Database returns a deep copy of the current Database schema.
func (s *Store) Database() *Database {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.db.Clone()
}

// SchemaSnapshot returns a lightweight deep copy of the Database schema, views,
// and templates without cloning InlineRows.
func (s *Store) SchemaSnapshot() *Database {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.db.CloneSchema()
}

// Revision returns a monotonically increasing counter bumped on any state change.
func (s *Store) Revision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.revision
}

// ObserveRevision registers a wake-up callback and returns the revision at
// registration. Notifications run in revision order under the store lock.
// The callback must only enqueue work, and must not call into the store.
func (s *Store) ObserveRevision(enqueue func(uint64)) (uint64, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revisionListeners == nil {
		s.revisionListeners = make(map[uint64]func(uint64))
	}
	s.nextListener++
	id := s.nextListener
	s.revisionListeners[id] = enqueue
	return s.revision, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.revisionListeners, id)
	}
}

// History returns the store's undo/redo history tracker.
func (s *Store) History() *History {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.history
}

// Records returns a snapshot slice of all currently indexed records.
func (s *Store) Records() []*Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]*Record, len(s.records))
	copy(out, s.records)
	return out
}

// Record returns the record matching id, or nil if not found.
func (s *Store) Record(id string) *Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.byID[id]
}

// RecordByPath returns the record backed by relPath, or nil.
func (s *Store) RecordByPath(relPath string) *Record {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.byPath[filepath.ToSlash(relPath)]
}

// ResolveSourceDir computes the space-relative folder scanned by this database.
// For SourceFolder with empty Dir, it resolves to "<dbDir>/<dbTitle>".
func (s *Store) ResolveSourceDir() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.resolveSourceDirLocked()
}

func (s *Store) resolveSourceDirLocked() string {
	if s.db == nil {
		return ""
	}
	switch s.db.Source.Type {
	case SourceInline:
		return ""
	case SourceSpace:
		dir := path.Clean(strings.TrimPrefix(strings.ReplaceAll(s.db.Source.Dir, `\`, "/"), "/"))
		if dir == "." {
			return ""
		}
		return dir
	case SourceFolder:
		dir := strings.TrimSpace(strings.ReplaceAll(s.db.Source.Dir, `\`, "/"))
		if dir == "" {
			dbDir := path.Dir(s.dbRel)
			if dbDir == "." {
				dbDir = ""
			}
			stem := vault.Title(s.dbRel)
			if stem == "" {
				stem = s.db.Title
			}
			return path.Clean(path.Join(dbDir, stem))
		}
		clean := path.Clean(strings.TrimPrefix(dir, "/"))
		if clean == "." {
			return ""
		}
		return clean
	default:
		return ""
	}
}

func (s *Store) rebuildPropMap() {
	if s.db == nil {
		s.propMap = map[string]Property{}
		return
	}
	m := make(map[string]Property, len(s.db.Properties))
	for _, p := range s.db.Properties {
		m[p.ID] = p
	}
	s.propMap = m
}

func (s *Store) schemaSigLocked() [32]byte {
	if s.db == nil {
		return [32]byte{}
	}
	data, _ := json.Marshal(s.db.Properties)
	return sha256.Sum256(data)
}

func (s *Store) bumpRevisionLocked() {
	s.revision++
	s.cacheMu.Lock()
	clear(s.queryCache)
	clear(s.rowTitles)
	s.cacheMu.Unlock()
	for _, enqueue := range s.revisionListeners {
		enqueue(s.revision)
	}
}

func (s *Store) syncInlineIndexLocked() {
	s.records = make([]*Record, len(s.db.InlineRows))
	clear(s.byID)
	clear(s.byPath)
	for i, r := range s.db.InlineRows {
		if r == nil {
			continue
		}
		s.records[i] = r
		s.byID[r.ID] = r
	}
}

// Refresh reloads backing files under the configured Source, reusing cached
// parsed records whenever file size, modification time, and schema match, and
// overlaying unsaved LiveDoc contents in memory without writing to disk.
func (s *Store) Refresh(live []LiveDoc) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return false, nil
	}
	if s.db.Source.Type == SourceInline {
		return false, nil
	}
	if s.spaceRoot == "" {
		return false, errors.New("database: empty space root")
	}

	sourceDir := s.resolveSourceDirLocked()
	liveMap := make(map[string]LiveDoc, len(live))
	for _, ld := range live {
		clean := filepath.ToSlash(ld.Path)
		if pathInsideSource(clean, sourceDir, s.db.Source.Type == SourceSpace || s.db.Source.Recursive) {
			liveMap[clean] = ld
		}
	}

	var scanRoot string
	if sourceDir == "" {
		scanRoot = s.spaceRoot
	} else {
		var err error
		scanRoot, err = vault.Resolve(s.spaceRoot, sourceDir)
		if err != nil {
			return false, err
		}
	}

	recursive := s.db.Source.Type == SourceSpace || s.db.Source.Recursive
	schemaSig := s.schemaSigLocked()

	type candidate struct {
		rel      string
		full     string
		size     int64
		modTime  time.Time
		hasStat  bool
		fromLive bool
		liveDoc  LiveDoc
	}
	var candidates []candidate
	seenRel := make(map[string]bool)

	info, statErr := os.Stat(scanRoot)
	if statErr == nil && info.IsDir() {
		walkErr := filepath.WalkDir(scanRoot, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != scanRoot {
					name := d.Name()
					if strings.HasPrefix(name, ".") || name == "node_modules" || vault.IsAssetsDirName(name) {
						return filepath.SkipDir
					}
					if !recursive {
						return filepath.SkipDir
					}
				}
				return nil
			}
			name := d.Name()
			if strings.HasPrefix(name, ".") || !vault.IsMarkdown(name) {
				return nil
			}
			relFromRoot, err := filepath.Rel(s.spaceRoot, p)
			if err != nil {
				return nil
			}
			rel := filepath.ToSlash(relFromRoot)
			if rel == s.dbRel {
				return nil
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if _, err := vault.Resolve(s.spaceRoot, rel); err != nil {
					return nil
				}
			}
			fi, err := os.Stat(p)
			if err != nil || !fi.Mode().IsRegular() {
				return nil
			}
			seenRel[rel] = true
			ld, isLive := liveMap[rel]
			candidates = append(candidates, candidate{
				rel:      rel,
				full:     p,
				size:     fi.Size(),
				modTime:  fi.ModTime(),
				hasStat:  true,
				fromLive: isLive,
				liveDoc:  ld,
			})
			return nil
		})
		if walkErr != nil {
			return false, walkErr
		}
	} else if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return false, statErr
	}

	// Include live docs that don't exist on disk yet.
	for rel, ld := range liveMap {
		if !seenRel[rel] && rel != s.dbRel && vault.IsMarkdown(rel) {
			candidates = append(candidates, candidate{
				rel:      rel,
				fromLive: true,
				liveDoc:  ld,
			})
		}
	}

	slices.SortFunc(candidates, func(a, b candidate) int {
		return strings.Compare(strings.ToLower(a.rel), strings.ToLower(b.rel))
	})

	nextRecords := make([]*Record, 0, len(candidates))
	nextFileCache := make(map[string]fileStatCacheEntry, len(candidates))
	tagFilter := s.db.Source.TagFilter

	for _, cand := range candidates {
		var rec *Record
		if cand.fromLive {
			created := cand.modTime
			updated := cand.liveDoc.UpdatedAt
			if updated.IsZero() {
				updated = cand.modTime
			}
			if created.IsZero() {
				created = updated
			}
			rec = ExtractRecordFromMarkdown(s.db.Properties, cand.rel, cand.liveDoc.Text, created, updated)
			rec.FileSize = cand.size
			rec.ModTime = cand.modTime
		} else {
			if cached, ok := s.fileCache[cand.rel]; ok &&
				cached.size == cand.size &&
				cached.modTime.Equal(cand.modTime) &&
				cached.schemaSig == schemaSig &&
				cached.record != nil {
				rec = cached.record
			} else {
				content, err := vault.Read(s.spaceRoot, cand.rel)
				if err != nil {
					continue
				}
				rec = ExtractRecordFromMarkdown(s.db.Properties, cand.rel, content, cand.modTime, cand.modTime)
				rec.FileSize = cand.size
				rec.ModTime = cand.modTime
			}
			nextFileCache[cand.rel] = fileStatCacheEntry{
				size:      cand.size,
				modTime:   cand.modTime,
				schemaSig: schemaSig,
				record:    rec,
			}
		}
		if len(tagFilter) > 0 && !matchesTagFilter(rec.Tags, tagFilter) {
			continue
		}
		nextRecords = append(nextRecords, rec)
	}

	changed := len(nextRecords) != len(s.records)
	if !changed {
		for i := range nextRecords {
			if !nextRecords[i].EqualContent(s.records[i]) {
				changed = true
				break
			}
		}
	}

	s.fileCache = nextFileCache
	clear(s.entered) // the records are as their documents again
	if !changed {
		return false, nil
	}

	s.records = nextRecords
	clear(s.byID)
	clear(s.byPath)
	for _, r := range nextRecords {
		s.byID[r.ID] = r
		if r.Path != "" {
			s.byPath[r.Path] = r
		}
	}
	s.bumpRevisionLocked()
	return true, nil
}

func pathInsideSource(rel, sourceDir string, recursive bool) bool {
	if sourceDir == "" {
		if recursive {
			return true
		}
		return !strings.Contains(rel, "/")
	}
	prefix := sourceDir + "/"
	if !strings.HasPrefix(rel, prefix) {
		return false
	}
	if recursive {
		return true
	}
	rest := strings.TrimPrefix(rel, prefix)
	return !strings.Contains(rest, "/")
}

func matchesTagFilter(recordTags, filter []string) bool {
	for _, want := range filter {
		w := strings.TrimSpace(strings.TrimPrefix(want, "#"))
		if w == "" {
			continue
		}
		for _, have := range recordTags {
			if strings.EqualFold(have, w) || strings.HasPrefix(strings.ToLower(have), strings.ToLower(w)+"/") {
				return true
			}
		}
	}
	return false
}

// --- Cell Mutations ---

type cellDelta struct {
	recordID string
	propID   string
	path     string
	schema   bool // the property changed: the record shows it, its document may stay
	fill     bool // undoing it leaves the other side alone, which had its links before
	auto     bool // see RelationDelta.Auto
	since    int  // the moves in History that the links know, if more than those before the step
	// done is whether the change is made. It stays so when the record cannot change
	// as the step is undone, and then doing the step again leaves two-way relations
	// of that record alone.
	done bool
	// undone is whether that of a two-way relation was undone before, when the cell
	// had some links and was left with others.
	undone    bool
	had, left []string
	isTitle   bool
	oldTitle  string
	newTitle  string
	hadOld    bool
	oldVal    Value
	newVal    Value
}

// SetCell updates a single property cell on recordID, pushes an undo step, and
// returns affected backing file paths.
func (s *Store) SetCell(recordID, propID string, val Value) ([]string, error) {
	return s.SetCellsBatch([]CellEdit{{RecordID: recordID, PropID: propID, Value: val}})
}

// SetCellsBatch updates multiple property cells atomically as one undo step.
func (s *Store) SetCellsBatch(edits []CellEdit) ([]string, error) {
	return s.setCellsBatchInternal(edits, true, false, true)
}

func (s *Store) setCellsBatchInternal(edits []CellEdit, syncRelations, fill, undoable bool) ([]string, error) {
	if len(edits) == 0 {
		return nil, nil
	}
	var takers map[string][]*Record
	if syncRelations {
		takers = s.takers(edits)
	}

	s.mu.Lock()
	deltas, err := s.planCellsLocked(s.takeOverLocked(edits, nil, takers), syncRelations, fill)
	if err != nil {
		s.unlock()
		return nil, err
	}

	if len(deltas) == 0 {
		if len(s.refused) > 0 {
			s.bumpRevisionLocked() // the views show what stays instead of what was entered
		}
		s.unlock()
		return nil, nil
	}

	affected := s.applyCellDeltasLocked(deltas, true)
	if undoable {
		s.history.push(historyStep{
			label: "edit cells",
			undo: func(st *Store) []string {
				return st.applyCellDeltasLocked(deltas, false)
			},
			redo: func(st *Store) []string {
				return st.applyCellDeltasLocked(deltas, true)
			},
		})
	}
	s.bumpRevisionLocked()
	if syncRelations {
		s.unlockAndSync()
	} else {
		s.relinked = nil
		s.unlock()
	}
	return affected, nil
}

// planCellsLocked is what edits change, with the links back that relations of
// the database with itself get for them.
func (s *Store) planCellsLocked(edits []CellEdit, syncRelations, fill bool) ([]cellDelta, error) {
	var deltas []cellDelta
	editedKey := map[string]bool{}
	for _, ed := range edits {
		editedKey[ed.RecordID+"\x00"+ed.PropID] = true
	}
	linkedBack := map[string]int{} // where the other sides of relations with s itself are in deltas

	for _, ed := range edits {
		rec := s.byID[ed.RecordID]
		if rec == nil {
			return nil, fmt.Errorf("database: record %q not found", ed.RecordID)
		}
		prop, ok := s.propMap[ed.PropID]
		if !ok {
			return nil, fmt.Errorf("database: property %q not found", ed.PropID)
		}
		if prop.Type == PropCreatedTime || prop.Type == PropEditedTime || prop.Type == PropRollup || prop.Type == PropFormula {
			return nil, fmt.Errorf("database: property %q (%s) is read-only", prop.ID, prop.Type)
		}
		if rec.Props == nil {
			rec.Props = make(map[string]Value)
		}
		if prop.Type == PropTitle {
			coerced := CoerceValue(prop, ed.Value)
			newTitle := coerced.Text
			oldVal, hadOld := rec.Props[prop.ID]
			if newTitle == rec.Title && (!s.isInlineLocked() || oldVal.Equal(coerced)) {
				continue
			}
			if s.readOnlyLocked(rec) {
				s.refuseLocked(rec)
				continue
			}
			deltas = append(deltas, cellDelta{
				recordID: rec.ID,
				propID:   prop.ID,
				path:     rec.Path,
				isTitle:  true,
				oldTitle: rec.Title,
				newTitle: newTitle,
				hadOld:   hadOld,
				oldVal:   oldVal.Clone(),
				newVal:   coerced.Clone(),
			})
			continue
		}

		coerced := CoerceValue(prop, ed.Value)
		oldVal, hadOld := rec.Props[prop.ID]
		if oldVal.Equal(coerced) && (!coerced.IsEmpty() || !hadOld) {
			continue
		}
		if s.readOnlyLocked(rec) {
			s.refuseLocked(rec)
			continue
		}
		deltas = append(deltas, cellDelta{
			recordID: rec.ID,
			propID:   prop.ID,
			path:     rec.Path,
			fill:     fill,
			hadOld:   hadOld,
			oldVal:   oldVal.Clone(),
			newVal:   coerced.Clone(),
		})

		if syncRelations && prop.Type == PropRelation && prop.Relation != nil && prop.Relation.SyncedPropID != "" {
			addTargets, removeTargets := diffStringSets(oldVal.List, coerced.List)
			if len(addTargets) > 0 || len(removeTargets) > 0 {
				sourceRef := LinkRef(s.records, rec)
				if s.isSelfTargetLocked(prop.Relation.TargetDB) {
					if syncedProp, hasSP := s.propMap[prop.Relation.SyncedPropID]; hasSP && isOtherSide(s.spaceRoot, s.dbRel, syncedProp, s.dbRel, prop.ID) && sourceRef != "" {
						queueSelfDelta := func(targetRef string, add bool) {
							tr := MatchRelationRecord(s.records, targetRef)
							if tr == nil || editedKey[tr.ID+"\x00"+syncedProp.ID] {
								return
							}
							tOld, tHadOld := tr.Props[syncedProp.ID]
							tCur := slices.Clone(tr.ValueFor(syncedProp).List)
							at, again := linkedBack[tr.ID+"\x00"+syncedProp.ID]
							if again {
								tCur = slices.Clone(deltas[at].newVal.List)
							}
							hasIdx := slices.IndexFunc(tCur, func(x string) bool { return strings.EqualFold(x, sourceRef) })
							if add {
								if hasIdx >= 0 {
									return
								}
								if syncedProp.Relation != nil && syncedProp.Relation.LimitOne {
									tCur = []string{sourceRef}
								} else {
									tCur = append(tCur, sourceRef)
								}
							} else {
								if hasIdx < 0 {
									return
								}
								tCur = slices.Delete(tCur, hasIdx, hasIdx+1)
							}
							tNew := ListValue(tCur...)
							if again {
								deltas[at].newVal = tNew
								return
							}
							if tOld.Equal(tNew) && (!tNew.IsEmpty() || !tHadOld) {
								return
							}
							if s.readOnlyLocked(tr) {
								s.refuseLocked(tr)
								return
							}
							linkedBack[tr.ID+"\x00"+syncedProp.ID] = len(deltas)
							deltas = append(deltas, cellDelta{
								recordID: tr.ID,
								propID:   syncedProp.ID,
								path:     tr.Path,
								hadOld:   tHadOld,
								oldVal:   tOld.Clone(),
								newVal:   tNew.Clone(),
							})
						}
						for _, t := range addTargets {
							queueSelfDelta(t, true)
						}
						for _, t := range removeTargets {
							queueSelfDelta(t, false)
						}
					}
				}
			}
		}
	}

	// The links among the edits, new and former, are by the titles from before.
	slices.SortStableFunc(deltas, func(a, b cellDelta) int {
		switch {
		case a.isTitle == b.isTitle:
			return 0
		case a.isTitle:
			return 1
		}
		return -1
	})
	return deltas, nil
}

func (s *Store) isInlineLocked() bool {
	return s.db != nil && s.db.Source.Type == SourceInline
}

// applyCellDeltasLocked is a step of the history done, undone or done again.
// Records that are read-only by then stay as they are, and so do their links the
// next time, when the others go back to what they were.
func (s *Store) applyCellDeltasLocked(deltas []cellDelta, redo bool) []string {
	var paths []string
	seenPath := map[string]bool{}
	var titles []rowTitle
	for i := range deltas {
		d := &deltas[i]
		if !redo {
			d = &deltas[len(deltas)-1-i]
		}
		if !d.isTitle {
			s.followRowsLocked(titles)
			titles = nil
		} else if titles == nil {
			titles = s.rowTitlesLocked()
		}
		rec := s.byID[s.history.now(d.recordID)]
		if rec == nil {
			continue
		}
		twoWay := !d.schema && s.propMap[d.propID].goesBothWays()
		if twoWay && d.done == redo {
			continue
		}
		readOnly := s.readOnlyLocked(rec)
		if readOnly && !d.schema {
			s.refuseLocked(rec)
			continue
		}
		d.done = redo
		if rec.Props == nil {
			rec.Props = make(map[string]Value)
		}
		if twoWay {
			links := slices.Clone(rec.Props[d.propID].List)
			if !d.fill {
				s.relinked = append(s.relinked, relinkedCell{rec: rec, propID: d.propID, was: links, auto: d.auto})
			}
			if val := s.relinkLocked(d, links, redo); val.IsEmpty() {
				delete(rec.Props, d.propID)
			} else {
				rec.Props[d.propID] = val
			}
		} else if d.isTitle {
			if redo {
				rec.Title = d.newTitle
				if d.newVal.IsEmpty() {
					delete(rec.Props, d.propID)
				} else {
					rec.Props[d.propID] = d.newVal.Clone()
				}
			} else {
				rec.Title = d.oldTitle
				if d.hadOld {
					rec.Props[d.propID] = d.oldVal.Clone()
				} else {
					delete(rec.Props, d.propID)
				}
			}
		} else {
			if redo {
				if d.newVal.IsEmpty() {
					delete(rec.Props, d.propID)
				} else {
					rec.Props[d.propID] = d.newVal.Clone()
				}
			} else {
				if d.hadOld {
					rec.Props[d.propID] = d.oldVal.Clone()
				} else {
					delete(rec.Props, d.propID)
				}
			}
		}
		if rec.Path != "" {
			delete(s.fileCache, rec.Path)
			if !readOnly {
				s.enterLocked(rec, d.propID)
			}
			if !readOnly && !seenPath[rec.Path] {
				seenPath[rec.Path] = true
				paths = append(paths, rec.Path)
			}
		}
	}
	s.followRowsLocked(titles)
	for i := range s.relinked {
		if c := &s.relinked[i]; c.ref == "" {
			c.ref = LinkRef(s.records, c.rec)
		}
	}
	return paths
}

// relinkLocked is what the cell of d, a change of a two-way relation, gets in
// place of links when d is done, undone or done again. Links that came or went
// without a step, as those of a record that is deleted or restored do, stay as
// they are. So undoing d may change less than d did, and then doing it again
// takes back only that.
func (s *Store) relinkLocked(d *cellDelta, links []string, redo bool) Value {
	since := max(s.history.since, d.since)
	for _, list := range []*[]string{&d.oldVal.List, &d.newVal.List, &d.had, &d.left} {
		*list = s.history.linksNow(d.propID, *list, since)
	}
	d.since = len(s.history.moved)
	from, to := d.oldVal.List, d.newVal.List
	switch {
	case !redo:
		from, to = to, from
		d.undone, d.had = true, links
		defer func() { d.left = to }()
	case d.undone:
		from, to = d.left, d.had
	}
	if slices.Equal(links, from) {
		return ListValue(slices.Clone(to)...)
	}
	add, remove := diffStringSets(from, to)
	in := func(list []string) func(string) bool {
		return func(link string) bool {
			return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, link) })
		}
	}
	add = slices.DeleteFunc(add, in(links))
	to = slices.DeleteFunc(slices.Clone(links), in(remove))
	if len(add) > 0 && s.propMap[d.propID].Relation.LimitOne {
		to = nil
	}
	to = append(to, add...)
	return ListValue(slices.Clone(to)...)
}

// --- Record Lifecycle ---

// CreateRecord creates a new record either as an inline row or as an exclusive
// Markdown file in the resolved source directory, auto-assigning UniqueIDs.
func (s *Store) CreateRecord(title string, initialProps map[string]Value, body string) (*Record, error) {
	takers := s.takers(cellEdits(initialProps))
	s.mu.Lock()
	defer s.unlockAndSync()

	if s.db == nil {
		return nil, errors.New("database: nil schema")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = "未命名"
	}

	props := make(map[string]Value, len(initialProps)+1)
	for pid, val := range initialProps {
		if prop, ok := s.propMap[pid]; ok {
			if prop.Type == PropCreatedTime || prop.Type == PropEditedTime || prop.Type == PropRollup || prop.Type == PropFormula || prop.Type == PropTitle {
				continue
			}
			coerced := CoerceValue(prop, val)
			if !coerced.IsEmpty() {
				props[pid] = coerced
			}
		}
	}

	// Auto-assign UniqueID values and track uniqueID increments for rollback.
	type uidBump struct {
		propIdx int
		oldNext int
		newNext int
	}
	var bumps []uidBump
	for i := range s.db.Properties {
		p := &s.db.Properties[i]
		if p.Type != PropUniqueID {
			continue
		}
		if p.UniqueID == nil {
			p.UniqueID = &UniqueIDConfig{Next: 1}
		}
		oldNext := p.UniqueID.Next
		// A record that came from another device has a number already that this
		// database may not know of yet.
		used := map[string]bool{}
		for _, r := range s.records {
			if r != nil {
				used[r.Props[p.ID].Text] = true
			}
		}
		seq := p.UniqueID.free(used)
		props[p.ID] = TextValue(p.UniqueID.number(seq))
		p.UniqueID.Next = seq + 1
		bumps = append(bumps, uidBump{propIdx: i, oldNext: oldNext, newNext: seq + 1})
	}
	if len(bumps) > 0 {
		s.rebuildPropMap()
	}

	now := time.Now()
	if s.db.Source.Type == SourceInline {
		rec := &Record{
			ID:        NewID(),
			Title:     title,
			Props:     props,
			Body:      body,
			Excerpt:   extractExcerpt(body, 200),
			CreatedAt: now,
			UpdatedAt: now,
		}
		idx := len(s.db.InlineRows)
		s.db.InlineRows = append(s.db.InlineRows, rec)
		s.syncInlineIndexLocked()

		links := s.takeLinksLocked(rec)
		recSnap := rec.Clone()
		linked := s.linkBackLocked(links, takers)
		var later []cellDelta // the links that it got without a step
		s.history.push(historyStep{
			label: "create record",
			undo: func(st *Store) []string {
				st.applyCellDeltasLocked(linked, false)
				later = st.unlinkLocked(st.byID[recSnap.ID])
				if idx < len(st.db.InlineRows) {
					st.db.InlineRows = slices.Delete(st.db.InlineRows, idx, idx+1)
				}
				for _, b := range bumps {
					if b.propIdx < len(st.db.Properties) && st.db.Properties[b.propIdx].UniqueID != nil {
						st.db.Properties[b.propIdx].UniqueID.Next = b.oldNext
					}
				}
				st.rebuildPropMap()
				st.syncInlineIndexLocked()
				return nil
			},
			redo: func(st *Store) []string {
				pos := min(idx, len(st.db.InlineRows))
				st.db.InlineRows = slices.Insert(st.db.InlineRows, pos, recSnap.Clone())
				for _, b := range bumps {
					if b.propIdx < len(st.db.Properties) && st.db.Properties[b.propIdx].UniqueID != nil {
						st.db.Properties[b.propIdx].UniqueID.Next = b.newNext
					}
				}
				st.rebuildPropMap()
				st.syncInlineIndexLocked()
				st.applyCellDeltasLocked(later, false)
				st.applyCellDeltasLocked(linked, true)
				return nil
			},
		})
		s.bumpRevisionLocked()
		return rec, nil
	}

	if s.spaceRoot == "" {
		return nil, errors.New("database: empty space root")
	}
	dir := s.resolveSourceDirLocked()
	fm := &FrontmatterDoc{}
	WritePropsToFrontmatter(s.db.Properties, fm, props)

	var md strings.Builder
	if !fm.IsEmpty() {
		md.WriteString("---\n")
		md.WriteString(fm.Format())
		md.WriteString("\n---\n\n")
	}
	trimmedBody := strings.TrimLeft(body, "\r\n")
	if strings.HasPrefix(trimmedBody, "# ") {
		md.WriteString(trimmedBody)
		if !strings.HasSuffix(trimmedBody, "\n") {
			md.WriteByte('\n')
		}
	} else {
		md.WriteString("# ")
		md.WriteString(title)
		md.WriteString("\n\n")
		if trimmedBody != "" {
			md.WriteString(trimmedBody)
			if !strings.HasSuffix(trimmedBody, "\n") {
				md.WriteByte('\n')
			}
		}
	}

	content := md.String()
	rel, err := vault.CreateFile(s.spaceRoot, dir, title, ".md", content)
	if err != nil {
		return nil, err
	}
	rel = filepath.ToSlash(rel)

	var fiSize int64
	var fiMod time.Time
	if full, rerr := vault.Resolve(s.spaceRoot, rel); rerr == nil {
		if fi, serr := os.Stat(full); serr == nil {
			fiSize = fi.Size()
			fiMod = fi.ModTime()
		}
	}
	if fiMod.IsZero() {
		fiMod = now
	}

	rec := ExtractRecordFromMarkdown(s.db.Properties, rel, content, fiMod, fiMod)
	rec.FileSize = fiSize
	rec.ModTime = fiMod

	s.records = append(s.records, rec)
	s.byID[rec.ID] = rec
	s.byPath[rec.Path] = rec
	// The links of the record can be undone, but not the file.
	s.history.push(historyStep{
		label:   "create record",
		blocked: UndoBlockedCreateRecord,
	})
	if linked := s.linkBackLocked(s.takeLinksLocked(rec), takers); len(linked) > 0 {
		s.history.push(historyStep{
			label: "link new record",
			undo:  func(st *Store) []string { return st.applyCellDeltasLocked(linked, false) },
			redo:  func(st *Store) []string { return st.applyCellDeltasLocked(linked, true) },
		})
	}
	delete(s.entered, rec) // its document has everything
	s.fileCache[rel] = fileStatCacheEntry{
		size:      fiSize,
		modTime:   fiMod,
		schemaSig: s.schemaSigLocked(),
		record:    rec,
	}
	// Pin newly created file-backed records to the end of unsorted views so
	// subsequent Refresh reloads never reshuffle them into the middle by filename.
	if s.db != nil {
		for vi := range s.db.Views {
			v := &s.db.Views[vi]
			if len(v.Sorts) > 0 {
				continue
			}
			if s.db.Source.Type == SourceFolder || len(v.ManualOrder) > 0 {
				v.ManualOrder = SpliceManualOrder(v.ManualOrder, s.records, rec.ID, "", "")
			}
		}
	}
	s.bumpRevisionLocked()
	return rec, nil
}

// DeleteRecord removes recordID from the database index (and InlineRows when inline).
// For file-backed databases it never deletes disk files directly; it returns the
// space-relative backing path so the caller can move it safely to Trash.
//
// The other sides of its two-way relations no longer link to the record. Where
// they are records of this database too, Unwritten has their documents.
func (s *Store) DeleteRecord(recordID string) (backingPath string, err error) {
	s.mu.Lock()
	defer s.unlockAndSync()

	rec := s.byID[recordID]
	if rec == nil {
		return "", fmt.Errorf("database: record %q not found", recordID)
	}

	if s.isInlineLocked() {
		idx := -1
		for i, r := range s.db.InlineRows {
			if r != nil && r.ID == recordID {
				idx = i
				break
			}
		}
		if idx < 0 {
			return "", fmt.Errorf("database: record %q not found", recordID)
		}
		unlinked := s.unlinkLocked(rec)
		removed := s.db.InlineRows[idx].Clone()
		titles := s.rowTitlesLocked()
		s.db.InlineRows = slices.Delete(s.db.InlineRows, idx, idx+1)
		s.syncInlineIndexLocked()
		s.followRowsLocked(titles)
		s.history.push(historyStep{
			label: "delete record",
			rows:  []string{recordID},
			undo: func(st *Store) []string {
				pos := min(idx, len(st.db.InlineRows))
				titles, back := st.rowTitlesLocked(), removed.Clone()
				props := back.Props
				back.Props = nil // its own links are right as they were
				st.db.InlineRows = slices.Insert(st.db.InlineRows, pos, back)
				st.syncInlineIndexLocked()
				st.followRowsLocked(titles)
				back.Props = props
				st.applyCellDeltasLocked(unlinked, false)
				return nil
			},
			redo: func(st *Store) []string {
				// The row may have links by now that it got without a step.
				if row := st.byID[recordID]; row != nil {
					unlinked, removed = st.unlinkLocked(row), row.Clone()
					st.history.entries[st.history.pos-1].moved = len(st.history.moved)
				}
				titles := st.rowTitlesLocked()
				if idx < len(st.db.InlineRows) && st.db.InlineRows[idx].ID == removed.ID {
					st.db.InlineRows = slices.Delete(st.db.InlineRows, idx, idx+1)
				} else {
					for i, r := range st.db.InlineRows {
						if r.ID == removed.ID {
							st.db.InlineRows = slices.Delete(st.db.InlineRows, i, i+1)
							break
						}
					}
				}
				st.syncInlineIndexLocked()
				st.followRowsLocked(titles)
				return nil
			},
		})
		s.bumpRevisionLocked()
		return "", nil
	}

	backingPath = rec.Path
	s.unlinkLocked(rec)
	delete(s.entered, rec)
	for i, r := range s.records {
		if r.ID == recordID {
			s.records = slices.Delete(s.records, i, i+1)
			break
		}
	}
	delete(s.byID, recordID)
	if backingPath != "" {
		delete(s.byPath, backingPath)
		delete(s.fileCache, backingPath)
	}
	if s.db != nil {
		for vi := range s.db.Views {
			if mo := s.db.Views[vi].ManualOrder; len(mo) > 0 {
				s.db.Views[vi].ManualOrder = slices.DeleteFunc(slices.Clone(mo), func(id string) bool {
					return id == recordID
				})
			}
		}
	}
	s.history.push(historyStep{
		label:   "delete record",
		blocked: UndoBlockedDeleteRecord,
		gone:    []goneRecord{{recordID, len(s.history.moved)}},
	})
	s.bumpRevisionLocked()
	return backingPath, nil
}

// DeleteRecords is DeleteRecord for each of recordIDs, except that other
// databases hear of it once: the file of one that is not open is read and
// written each time. It returns the backing paths of the records that are gone.
func (s *Store) DeleteRecords(recordIDs []string) (backingPaths []string) {
	defer s.holdRelationSyncs()()
	for _, id := range recordIDs {
		if rel, err := s.DeleteRecord(id); err == nil && rel != "" {
			backingPaths = append(backingPaths, rel)
		}
	}
	return backingPaths
}

// Edits are the values that were entered into a record and are not in its
// document yet.
type Edits struct {
	Title   string // "" where it stays
	schema  []Property
	props   map[string]Value
	entered []string
}

// Apply writes the values into the frontmatter of the document. The others in
// it stay as they are.
func (e Edits) Apply(fm *FrontmatterDoc) { WritePropsToFrontmatter(e.schema, fm, e.props) }

// TakeEdits returns the edits of recordID for the caller to write into the
// document. The store does not hold them after that.
func (s *Store) TakeEdits(recordID string) Edits {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.byID[recordID]
	if len(s.entered[rec]) == 0 {
		return Edits{}
	}
	edits := Edits{props: map[string]Value{}}
	for _, prop := range s.db.Properties {
		switch {
		case !s.entered[rec][prop.ID]:
			continue
		case prop.Type == PropTitle:
			edits.Title = rec.Title
		default:
			edits.schema = append(edits.schema, prop.Clone())
			edits.props[prop.ID] = rec.Props[prop.ID].Clone()
		}
		edits.entered = append(edits.entered, prop.ID)
	}
	delete(s.entered, rec)
	return edits
}

func (s *Store) enterLocked(rec *Record, propIDs ...string) {
	if s.entered[rec] == nil {
		s.entered[rec] = map[string]bool{}
	}
	for _, id := range propIDs {
		s.entered[rec][id] = true
	}
}

// Unwritten are the paths of the records with values that are not in their
// documents yet and may go there.
func (s *Store) Unwritten() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var paths []string
	for rec, props := range s.entered {
		if len(props) > 0 && rec.Path != "" && s.byPath[rec.Path] == rec && !s.readOnlyLocked(rec) {
			paths = append(paths, rec.Path)
		}
	}
	slices.Sort(paths)
	return paths
}

// FlushRecord writes what was entered into recordID into its backing .md file.
// The rest of the file stays: others may have written it since it was read,
// which Refresh shows then.
func (s *Store) FlushRecord(recordID string) error {
	rec := s.Record(recordID)
	if rec == nil {
		return fmt.Errorf("database: record %q not found", recordID)
	}
	edits := s.TakeEdits(recordID)
	if len(edits.entered) == 0 {
		return nil
	}
	_, err := vault.Rewrite(s.spaceRoot, rec.Path, func(text string) (string, error) {
		return syncMarkdownH1(ApplyFrontmatter(text, edits.Apply), rec.Path, edits.Title), nil
	})
	if err != nil {
		s.mu.Lock()
		s.enterLocked(rec, edits.entered...)
		s.mu.Unlock()
	}
	return err
}

// InvalidateComputed clears cached external relation targets and forces computed
// Rollup and Formula columns to re-evaluate on the next query.
func (s *Store) InvalidateComputed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.extCache)
	s.computedRev = 0
	s.cacheMu.Lock()
	clear(s.queryCache)
	clear(s.rowTitles)
	s.cacheMu.Unlock()
}

func (s *Store) ensureComputed(now time.Time) {
	if now.IsZero() {
		now = time.Now()
	}
	day := now.Format("2006-01-02")

	s.mu.RLock()
	db := s.db
	if db == nil {
		s.mu.RUnlock()
		return
	}
	var computedProps []Property
	for _, p := range db.Properties {
		if p.Type == PropRollup || p.Type == PropFormula {
			computedProps = append(computedProps, p)
		}
	}
	if len(computedProps) == 0 {
		s.mu.RUnlock()
		return
	}
	if s.computedRev == s.revision && s.computedDay == day {
		s.mu.RUnlock()
		return
	}
	snapRev := s.revision
	propMap := make(map[string]Property, len(s.propMap))
	for k, v := range s.propMap {
		propMap[k] = v
	}
	records := make([]*Record, len(s.records))
	copy(records, s.records)
	dbSnap := db.Clone()
	s.mu.RUnlock()

	ctx := newEvalContext(s, dbSnap, propMap, records, now)
	computedByRec := make(map[string]map[string]Value, len(records))
	for _, rec := range records {
		if rec == nil {
			continue
		}
		m := make(map[string]Value, len(computedProps))
		// Evaluate Rollups first so dependent Formulas can read them immediately.
		for _, p := range computedProps {
			if p.Type == PropRollup {
				v := ctx.propValue(rec, p, 0)
				if !v.IsEmpty() || v.Kind == ValError {
					m[p.ID] = v
				}
			}
		}
		for _, p := range computedProps {
			if p.Type == PropFormula {
				v := ctx.propValue(rec, p, 0)
				if !v.IsEmpty() || v.Kind == ValError {
					m[p.ID] = v
				}
			}
		}
		computedByRec[rec.ID] = m
	}

	s.mu.Lock()
	if s.revision == snapRev {
		for _, rec := range s.records {
			if rec == nil {
				continue
			}
			rec.Computed = computedByRec[rec.ID]
		}
		s.computedRev = snapRev
		s.computedDay = day
	}
	s.mu.Unlock()
}

// EncodeMarkdown serializes the database schema and its active view's GFM
// snapshot table into the amphibious .db.md format, in the file that the store
// was read from.
func (s *Store) EncodeMarkdown(now time.Time) (string, error) {
	s.ensureComputed(now)

	s.mu.RLock()
	db, file := s.db.Clone(), s.file
	dbDir := path.Dir(s.dbRel)
	if dbDir == "." {
		dbDir = ""
	}
	s.mu.RUnlock()

	var snap *QueryResult
	if db != nil {
		snap = s.Query(db.ActiveView, QueryOptions{Now: now})
	}
	return encodeInto(file, dbDir, db, snap)
}

// RefreshSnapshot returns text, the database file dbRel, with its heading and
// its table written anew from its schema and the records in the space.
func RefreshSnapshot(spaceRoot, dbRel, text string, now time.Time) (string, error) {
	db, err := DecodeDatabaseMarkdown(text)
	if err != nil {
		return "", err
	}
	store := NewStore(spaceRoot, dbRel, db)
	if _, err := store.Refresh(nil); err != nil {
		return "", err
	}
	fresh, err := store.EncodeMarkdown(now)
	if err != nil {
		return "", err
	}
	if strings.Contains(text, "\r\n") {
		fresh = strings.ReplaceAll(fresh, "\n", "\r\n")
	}
	return withHeading(withSpanOf(text, fresh, snapshotSpan), db.Title), nil
}

// --- Schema & View Mutations ---

// AddProperty appends prop to the schema and adds it to all views.
func (s *Store) AddProperty(prop Property) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return errors.New("database: nil schema")
	}
	if strings.TrimSpace(prop.ID) == "" {
		prop.ID = "prop_" + NewID()[:8]
	}
	if strings.TrimSpace(prop.Key) == "" {
		prop.Key = prop.ID
	}
	if prop.Type == PropTitle {
		return errors.New("database: cannot add a second title property")
	}

	nextDB := s.db.Clone()
	propSnap := prop.Clone()
	nextDB.Properties = append(nextDB.Properties, propSnap.Clone())
	primaryID := nextDB.PrimaryViewID()
	for vi := range nextDB.Views {
		// Show newly added properties automatically in the primary table view and
		// the currently active view; keep other derived views' column visibility
		// undisturbed so editing one view does not clutter unrelated views.
		vID := nextDB.Views[vi].ID
		visible := vID == primaryID || vID == nextDB.ActiveView
		nextDB.Views[vi].Properties = append(nextDB.Views[vi].Properties, ViewProperty{
			PropertyID: propSnap.ID,
			Visible:    visible,
			Width:      propSnap.Width,
			Wrap:       propSnap.Wrap,
		})
	}
	if err := nextDB.Validate(); err != nil {
		return err
	}

	oldViews := cloneViews(s.db.Views)
	newViews := cloneViews(nextDB.Views)
	idx := len(s.db.Properties)

	s.db.Properties = append(s.db.Properties, propSnap.Clone())
	s.db.Views = cloneViews(newViews)
	s.rebuildPropMap()
	s.history.push(historyStep{
		label: "add property",
		undo: func(st *Store) []string {
			st.db.Properties = slices.Delete(st.db.Properties, idx, idx+1)
			st.db.Views = cloneViews(oldViews)
			st.rebuildPropMap()
			return nil
		},
		redo: func(st *Store) []string {
			st.db.Properties = slices.Insert(st.db.Properties, idx, propSnap.Clone())
			st.db.Views = cloneViews(newViews)
			st.rebuildPropMap()
			return nil
		},
	})
	s.bumpRevisionLocked()
	return nil
}

func cloneViews(views []ViewConfig) []ViewConfig {
	if views == nil {
		return nil
	}
	out := make([]ViewConfig, len(views))
	for i, v := range views {
		out[i] = v.Clone()
	}
	return out
}

// UpdateProperty replaces property prop.ID, coercing existing record values if
// its PropertyType changed, and records a lossless undo step.
func (s *Store) UpdateProperty(prop Property) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return nil, errors.New("database: nil schema")
	}
	oldProp, idx := s.db.PropertyByID(prop.ID)
	if idx < 0 {
		return nil, fmt.Errorf("database: property %q not found", prop.ID)
	}
	if oldProp.Type == PropTitle && prop.Type != PropTitle {
		return nil, errors.New("database: cannot change title property type")
	}
	if oldProp.Type != PropTitle && prop.Type == PropTitle {
		return nil, errors.New("database: cannot convert property to title")
	}

	oldViews := cloneViews(s.db.Views)
	nextDB := s.db.Clone()
	nextDB.Properties[idx] = prop.Clone()
	if oldProp.Type != prop.Type {
		sanitizeViewBindingsForPropertyType(nextDB.Views, prop)
	}
	if err := nextDB.Validate(); err != nil {
		return nil, err
	}

	var deltas []cellDelta
	if oldProp.Type != prop.Type {
		for _, rec := range s.records {
			if rec == nil {
				continue
			}
			oldVal, hadOld := rec.Props[prop.ID]
			newVal := CoerceValue(prop, rec.ValueFor(*oldProp))
			if oldVal.Equal(newVal) && (!newVal.IsEmpty() || !hadOld) {
				continue
			}
			deltas = append(deltas, cellDelta{
				recordID: rec.ID,
				propID:   prop.ID,
				path:     rec.Path,
				schema:   true,
				hadOld:   hadOld,
				oldVal:   oldVal.Clone(),
				newVal:   newVal.Clone(),
			})
		}
	}

	oldPropSnap := oldProp.Clone()
	newPropSnap := prop.Clone()
	newViews := cloneViews(nextDB.Views)
	s.db.Properties[idx] = newPropSnap.Clone()
	s.db.Views = cloneViews(newViews)
	s.rebuildPropMap()
	affected := s.applyCellDeltasLocked(deltas, true)

	s.history.push(historyStep{
		label: "update property",
		undo: func(st *Store) []string {
			st.db.Properties[idx] = oldPropSnap.Clone()
			st.db.Views = cloneViews(oldViews)
			st.rebuildPropMap()
			return st.applyCellDeltasLocked(deltas, false)
		},
		redo: func(st *Store) []string {
			st.db.Properties[idx] = newPropSnap.Clone()
			st.db.Views = cloneViews(newViews)
			st.rebuildPropMap()
			return st.applyCellDeltasLocked(deltas, true)
		},
	})
	s.bumpRevisionLocked()
	return affected, nil
}

// DeleteProperty removes property propID from the schema, view layouts, and all
// records, keeping an undo step that restores all cell values.
func (s *Store) DeleteProperty(propID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return nil, errors.New("database: nil schema")
	}
	oldProp, idx := s.db.PropertyByID(propID)
	if idx < 0 {
		return nil, fmt.Errorf("database: property %q not found", propID)
	}
	if oldProp.Type == PropTitle {
		return nil, errors.New("database: cannot delete title property")
	}

	oldViews := make([]ViewConfig, len(s.db.Views))
	for i, v := range s.db.Views {
		oldViews[i] = v.Clone()
	}

	nextDB := s.db.Clone()
	nextDB.Properties = slices.Delete(nextDB.Properties, idx, idx+1)
	for vi := range nextDB.Views {
		pruneDeletedPropertyFromView(&nextDB.Views[vi], propID)
	}

	var deltas []cellDelta
	for _, rec := range s.records {
		if rec == nil {
			continue
		}
		if oldVal, ok := rec.Props[propID]; ok {
			deltas = append(deltas, cellDelta{
				recordID: rec.ID,
				propID:   propID,
				path:     rec.Path,
				schema:   true,
				hadOld:   true,
				oldVal:   oldVal.Clone(),
				newVal:   EmptyValue(),
			})
		}
	}

	oldPropSnap := oldProp.Clone()
	newViews := cloneViews(nextDB.Views)

	s.db.Properties = slices.Delete(s.db.Properties, idx, idx+1)
	s.db.Views = cloneViews(newViews)
	s.rebuildPropMap()
	affected := s.applyCellDeltasLocked(deltas, true)

	s.history.push(historyStep{
		label: "delete property",
		undo: func(st *Store) []string {
			st.db.Properties = slices.Insert(st.db.Properties, idx, oldPropSnap.Clone())
			st.db.Views = cloneViews(oldViews)
			st.rebuildPropMap()
			return st.applyCellDeltasLocked(deltas, false)
		},
		redo: func(st *Store) []string {
			st.db.Properties = slices.Delete(st.db.Properties, idx, idx+1)
			st.db.Views = cloneViews(newViews)
			st.rebuildPropMap()
			return st.applyCellDeltasLocked(deltas, true)
		},
	})
	s.bumpRevisionLocked()
	return affected, nil
}

// AddView adds a view to the database and optionally makes it active.
func (s *Store) AddView(v ViewConfig, activate bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return errors.New("database: nil schema")
	}
	if strings.TrimSpace(v.ID) == "" {
		v.ID = "view_" + NewID()[:8]
	}
	if s.db.PrimaryViewID() != "" {
		v.Primary = false
	}
	nextDB := s.db.Clone()
	nextDB.Views = append(nextDB.Views, v.Clone())
	if activate || nextDB.ActiveView == "" {
		nextDB.ActiveView = v.ID
	}
	if err := nextDB.Validate(); err != nil {
		return err
	}
	s.commitViewsLocked("add view", nextDB.Views, nextDB.ActiveView)
	return nil
}

// UpdateView replaces an existing ViewConfig with v without affecting other views.
func (s *Store) UpdateView(v ViewConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return errors.New("database: nil schema")
	}
	existing, idx := s.db.ViewByID(v.ID)
	if idx < 0 {
		return fmt.Errorf("database: view %q not found", v.ID)
	}
	v.Primary = existing.Primary
	nextDB := s.db.Clone()
	nextDB.Views[idx] = v.Clone()
	if err := nextDB.Validate(); err != nil {
		return err
	}
	s.commitViewsLocked("update view", nextDB.Views, nextDB.ActiveView)
	return nil
}

// DeleteView removes viewID (preventing deletion of the protected primary view
// or the last remaining view).
func (s *Store) DeleteView(viewID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return errors.New("database: nil schema")
	}
	if len(s.db.Views) <= 1 {
		return errors.New("database: cannot delete the last remaining view")
	}
	if s.db.IsPrimaryView(viewID) {
		return errors.New("database: cannot delete primary table view")
	}
	_, idx := s.db.ViewByID(viewID)
	if idx < 0 {
		return fmt.Errorf("database: view %q not found", viewID)
	}
	nextDB := s.db.Clone()
	nextDB.Views = slices.Delete(nextDB.Views, idx, idx+1)
	if nextDB.ActiveView == viewID {
		if pid := nextDB.PrimaryViewID(); pid != "" {
			nextDB.ActiveView = pid
		} else {
			nextDB.ActiveView = nextDB.Views[0].ID
		}
	}
	s.commitViewsLocked("delete view", nextDB.Views, nextDB.ActiveView)
	return nil
}

// DuplicateView clones viewID with a fresh ID and activates it.
func (s *Store) DuplicateView(viewID string) (*ViewConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return nil, errors.New("database: nil schema")
	}
	orig, idx := s.db.ViewByID(viewID)
	if idx < 0 {
		return nil, fmt.Errorf("database: view %q not found", viewID)
	}
	dup := orig.Clone()
	dup.ID = "view_" + NewID()[:8]
	dup.Name = orig.Name + " 副本"
	dup.Primary = false
	nextDB := s.db.Clone()
	nextDB.Views = slices.Insert(nextDB.Views, idx+1, dup)
	nextDB.ActiveView = dup.ID
	s.commitViewsLocked("duplicate view", nextDB.Views, nextDB.ActiveView)
	res := dup.Clone()
	return &res, nil
}

// SetActiveView selects viewID as the database's active view.
func (s *Store) SetActiveView(viewID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return errors.New("database: nil schema")
	}
	if _, idx := s.db.ViewByID(viewID); idx < 0 {
		return fmt.Errorf("database: view %q not found", viewID)
	}
	if s.db.ActiveView == viewID {
		return nil
	}
	s.db.ActiveView = viewID
	s.bumpRevisionLocked()
	return nil
}

// SetTitle updates the database's display title with an undoable history step.
func (s *Store) SetTitle(title string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return errors.New("database: nil schema")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("database: empty title")
	}
	if title == s.db.Title {
		return nil
	}
	oldTitle := s.db.Title
	s.db.Title = title
	s.history.push(historyStep{
		label: "rename database",
		undo: func(st *Store) []string {
			st.db.Title = oldTitle
			return nil
		},
		redo: func(st *Store) []string {
			st.db.Title = title
			return nil
		},
	})
	s.bumpRevisionLocked()
	return nil
}

// SpliceManualOrder builds a complete ordered slice of non-empty record IDs
// starting from existingOrder followed by any unseen allRecords IDs, removes
// movedID, and inserts movedID immediately before beforeID or after afterID
// (falling back to appending at the end).
func SpliceManualOrder(existingOrder []string, allRecords []*Record, movedID, beforeID, afterID string) []string {
	if movedID == "" {
		return nil
	}
	capHint := len(existingOrder) + len(allRecords) + 1
	seen := make(map[string]bool, capHint)
	ids := make([]string, 0, capHint)
	for _, id := range existingOrder {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if id != movedID {
			ids = append(ids, id)
		}
	}
	for _, r := range allRecords {
		if r == nil || r.ID == "" || seen[r.ID] {
			continue
		}
		seen[r.ID] = true
		if r.ID != movedID {
			ids = append(ids, r.ID)
		}
	}
	if beforeID != "" && beforeID != movedID {
		if idx := slices.Index(ids, beforeID); idx >= 0 {
			return slices.Insert(ids, idx, movedID)
		}
	}
	if afterID != "" && afterID != movedID {
		if idx := slices.Index(ids, afterID); idx >= 0 {
			return slices.Insert(ids, idx+1, movedID)
		}
	}
	return append(ids, movedID)
}

// SetManualOrder updates the manual row order of viewID.
func (s *Store) SetManualOrder(viewID string, order []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.db == nil {
		return errors.New("database: nil schema")
	}
	_, idx := s.db.ViewByID(viewID)
	if idx < 0 {
		return fmt.Errorf("database: view %q not found", viewID)
	}
	nextDB := s.db.CloneSchema()
	nextDB.Views[idx].ManualOrder = slices.Clone(order)
	s.commitViewsLocked("manual order", nextDB.Views, nextDB.ActiveView)
	return nil
}

// SetCellsAndManualOrder atomically applies cell edits and an optional manual
// order update for viewID as a single undoable history step. A record that is
// read-only stays where it is.
func (s *Store) SetCellsAndManualOrder(edits []CellEdit, viewID string, order []string) ([]string, error) {
	if slices.ContainsFunc(edits, func(ed CellEdit) bool { return s.RecordReadOnly(ed.RecordID) }) {
		order = nil
	}
	if len(edits) == 0 {
		if viewID == "" || len(order) == 0 {
			return nil, nil
		}
		return nil, s.SetManualOrder(viewID, order)
	}
	if viewID == "" || len(order) == 0 {
		return s.SetCellsBatch(edits)
	}

	s.mu.Lock()
	prevSeq := s.history.seq
	s.mu.Unlock()

	affected, err := s.SetCellsBatch(edits)
	if err != nil {
		return nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return affected, nil
	}
	_, idx := s.db.ViewByID(viewID)
	if idx < 0 {
		return affected, nil
	}
	oldOrder := slices.Clone(s.db.Views[idx].ManualOrder)
	newOrder := slices.Clone(order)
	if slices.Equal(oldOrder, newOrder) {
		return affected, nil
	}
	if s.history.seq > prevSeq && s.history.pos > 0 {
		s.db.Views[idx].ManualOrder = slices.Clone(newOrder)
		// The step stays the one of the cells, which knows the moves before it.
		step := &s.history.entries[s.history.pos-1]
		undo, redo := step.undo, step.redo
		step.undo = func(st *Store) []string {
			paths := undo(st)
			st.restoreOrderLocked(viewID, oldOrder)
			return paths
		}
		step.redo = func(st *Store) []string {
			paths := redo(st)
			st.restoreOrderLocked(viewID, newOrder)
			return paths
		}
	} else {
		nextDB := s.db.CloneSchema()
		nextDB.Views[idx].ManualOrder = slices.Clone(newOrder)
		s.commitViewsLocked("manual order", nextDB.Views, nextDB.ActiveView)
		return affected, nil
	}
	s.bumpRevisionLocked()
	return affected, nil
}

// restoreOrderLocked goes with the cells that a step of the history restored.
// It leaves the order alone when they are read-only and did not change.
func (s *Store) restoreOrderLocked(viewID string, order []string) {
	if s.db == nil || len(s.refused) > 0 {
		return
	}
	if _, i := s.db.ViewByID(viewID); i >= 0 {
		s.db.Views[i].ManualOrder = slices.Clone(order)
	}
}

func (s *Store) commitViewsLocked(label string, nextViews []ViewConfig, nextActive string) {
	oldViews := make([]ViewConfig, len(s.db.Views))
	for i, v := range s.db.Views {
		oldViews[i] = v.Clone()
	}
	oldActive := s.db.ActiveView

	newViews := make([]ViewConfig, len(nextViews))
	for i, v := range nextViews {
		newViews[i] = v.Clone()
	}

	s.db.Views = newViews
	s.db.ActiveView = nextActive
	s.history.push(historyStep{
		label: label,
		undo: func(st *Store) []string {
			st.db.Views = make([]ViewConfig, len(oldViews))
			for i, v := range oldViews {
				st.db.Views[i] = v.Clone()
			}
			st.db.ActiveView = oldActive
			return nil
		},
		redo: func(st *Store) []string {
			st.db.Views = make([]ViewConfig, len(newViews))
			for i, v := range newViews {
				st.db.Views[i] = v.Clone()
			}
			st.db.ActiveView = nextActive
			return nil
		},
	})
	s.bumpRevisionLocked()
}

// UndoBlockedMessage returns a localized explanation when Undo is stopped at a
// file-backed record creation or deletion barrier, or "" when not blocked.
func (s *Store) UndoBlockedMessage() string {
	s.mu.RLock()
	kind := s.history.UndoBlocked()
	s.mu.RUnlock()
	switch kind {
	case UndoBlockedCreateRecord:
		return i18n.T("新建记录无法撤销，请从行菜单移到废纸篓。")
	case UndoBlockedDeleteRecord:
		return i18n.T("删除记录无法在此撤销，请从「最近删除」恢复。")
	default:
		return ""
	}
}

// Undo reverts the most recent recorded database mutation and returns affected backing paths.
func (s *Store) Undo() ([]string, bool) {
	s.mu.Lock()
	paths, ok := s.history.undo(s)
	var rows []string
	if ok {
		if len(paths) == 0 && len(s.refused) > 0 {
			s.history.pos++ // the step stays for when its records can change again
		} else {
			step := &s.history.entries[s.history.pos]
			paths, rows = append(paths, s.takeOverAgain(step)...), step.rows
		}
		s.bumpRevisionLocked()
	}
	s.unlockAndSync()
	s.LinkBack(rows...)
	return paths, ok
}

// Redo re-applies the most recently undone mutation and returns affected backing paths.
func (s *Store) Redo() ([]string, bool) {
	s.mu.Lock()
	paths, ok := s.history.redo(s)
	if ok {
		if len(paths) == 0 && len(s.refused) > 0 {
			s.history.pos--
		} else {
			paths = append(paths, s.takeOverAgain(&s.history.entries[s.history.pos-1])...)
		}
		s.bumpRevisionLocked()
	}
	s.unlockAndSync()
	return paths, ok
}

func isDateLikePropType(t PropertyType) bool {
	return t == PropDate || t == PropCreatedTime || t == PropEditedTime
}

// pruneFilterProperty removes rules referencing propID from fg recursively,
// returning nil when no rules or non-empty sub-groups remain.
func pruneFilterProperty(fg *FilterGroup, propID string) *FilterGroup {
	if fg == nil {
		return nil
	}
	out := &FilterGroup{Conjunction: fg.Conjunction}
	for _, r := range fg.Rules {
		if r.PropertyID != propID {
			out.Rules = append(out.Rules, r.Clone())
		}
	}
	for i := range fg.Groups {
		if sub := pruneFilterProperty(&fg.Groups[i], propID); sub != nil {
			out.Groups = append(out.Groups, *sub)
		}
	}
	if len(out.Rules) == 0 && len(out.Groups) == 0 {
		return nil
	}
	return out
}

// pruneDeletedPropertyFromView strips all references to a deleted property from
// one ViewConfig so derived views (Gantt, Calendar, Chart, etc.) never retain
// dangling property bindings.
func pruneDeletedPropertyFromView(v *ViewConfig, propID string) {
	v.Properties = slices.DeleteFunc(v.Properties, func(vp ViewProperty) bool {
		return vp.PropertyID == propID
	})
	v.Sorts = slices.DeleteFunc(v.Sorts, func(sr SortRule) bool {
		return sr.PropertyID == propID
	})
	v.Filter = pruneFilterProperty(v.Filter, propID)
	if len(v.Colors) > 0 {
		kept := v.Colors[:0]
		for _, cr := range v.Colors {
			if pruned := pruneFilterProperty(&cr.Filter, propID); pruned != nil {
				cr.Filter = *pruned
				kept = append(kept, cr)
			}
		}
		if len(kept) == 0 {
			v.Colors = nil
		} else {
			v.Colors = kept
		}
	}
	if v.Group != nil && v.Group.PropertyID == propID {
		v.Group = nil
	}
	if v.Board != nil && v.Board.SubGroup != nil && v.Board.SubGroup.PropertyID == propID {
		v.Board.SubGroup = nil
	}
	if v.Table != nil && v.Table.Aggregations != nil {
		delete(v.Table.Aggregations, propID)
	}
	if v.Timeline != nil {
		if v.Timeline.StartPropID == propID {
			v.Timeline.StartPropID = ""
		}
		if v.Timeline.EndPropID == propID {
			v.Timeline.EndPropID = ""
		}
		v.Timeline.TableProps = slices.DeleteFunc(v.Timeline.TableProps, func(id string) bool {
			return id == propID
		})
	}
	if v.Calendar != nil && v.Calendar.DatePropID == propID {
		v.Calendar.DatePropID = ""
	}
	if v.Chart != nil {
		if v.Chart.XPropID == propID {
			v.Chart.XPropID = ""
		}
		if v.Chart.YPropID == propID {
			v.Chart.YPropID = ""
		}
		if v.Chart.StackPropID == propID {
			v.Chart.StackPropID = ""
		}
	}
	if v.Form != nil {
		v.Form.Fields = slices.DeleteFunc(v.Form.Fields, func(f FormFieldConfig) bool {
			return f.PropertyID == propID
		})
	}
}

// sanitizeViewBindingsForPropertyType clears view-specific field bindings that
// become incompatible when a property's PropertyType changes (for example,
// converting a Date column into plain text clears Gantt/Calendar date bindings).
func sanitizeViewBindingsForPropertyType(views []ViewConfig, prop Property) {
	if isDateLikePropType(prop.Type) {
		return
	}
	for i := range views {
		v := &views[i]
		if v.Timeline != nil {
			if v.Timeline.StartPropID == prop.ID {
				v.Timeline.StartPropID = ""
			}
			if v.Timeline.EndPropID == prop.ID {
				v.Timeline.EndPropID = ""
			}
		}
		if v.Calendar != nil && v.Calendar.DatePropID == prop.ID {
			v.Calendar.DatePropID = ""
		}
	}
}
