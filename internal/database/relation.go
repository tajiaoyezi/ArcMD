package database

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// SpaceDBViewInfo describes one selectable view inside a space database.
type SpaceDBViewInfo struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	Type ViewType `json:"type"`
}

// SpaceDBInfo describes an amphibious .db.md database discovered in a space.
type SpaceDBInfo struct {
	RelPath    string            `json:"relPath"`
	ID         string            `json:"id"`
	Title      string            `json:"title"`
	Icon       string            `json:"icon,omitempty"`
	Properties []Property        `json:"properties,omitempty"`
	Views      []SpaceDBViewInfo `json:"views,omitempty"`
}

// RelationCandidate represents one pickable record inside a target database.
type RelationCandidate struct {
	Ref   string `json:"ref"`
	Title string `json:"title"`
	Path  string `json:"path,omitempty"`
	Icon  string `json:"icon,omitempty"`
}

// RelationResolver resolves an external target database's schema and records.
// Implementations must avoid re-entering the caller Store's mutex.
type RelationResolver interface {
	ResolveDatabase(spaceRoot, targetDB string) (*Database, []*Record, error)
}

// RelationSyncer propagates symmetric link edits to another open or disk-backed database.
type RelationSyncer interface {
	SyncExternalRelation(spaceRoot, targetDB, syncedPropID string, deltas ...RelationDelta) ([]string, error)
	// FollowRows has the relations of other databases to the rows of the one at
	// dbRel say what leads to these now, where they say what did before: refs has
	// the one by the other, as Moved.Records.
	FollowRows(dbRel string, refs map[string]string)
}

// RelationDelta is what one record, Source, links to or no longer links to.
type RelationDelta struct {
	Source      string
	Add, Remove []string
	// Fill adds links that were there before the other side was. They do not
	// take the place of one in a column that has room for one only, and undoing
	// this does not take them from the side that had them.
	Fill bool
	// Auto is for what nobody entered, such as when a record is deleted or comes
	// back. It is no step to undo in the database that follows it.
	Auto bool
	// From and Prop are the path of the database that Source is in and the ID of
	// its column with the links. Only the other side of that column links back.
	From, Prop string
}

type extDBCacheEntry struct {
	rel     string
	modTime time.Time
	size    int64
	db      *Database
	records []*Record
}

type pendingExternalRelationSync struct {
	targetDB     string
	syncedPropID string
	deltas       []RelationDelta
}

// ListSpaceDatabases discovers all *.db.md database files inside spaceRoot.
func ListSpaceDatabases(spaceRoot string) ([]SpaceDBInfo, error) {
	if strings.TrimSpace(spaceRoot) == "" {
		return nil, nil
	}
	var out []SpaceDBInfo
	err := filepath.WalkDir(spaceRoot, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if p != spaceRoot {
				name := d.Name()
				if strings.HasPrefix(name, ".") || vault.IsAssetsDirName(name) || name == "node_modules" {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !vault.IsDatabase(d.Name()) || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		rel, err := filepath.Rel(spaceRoot, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if d.Type()&fs.ModeSymlink != 0 {
			if _, rerr := vault.Resolve(spaceRoot, rel); rerr != nil {
				return nil
			}
		}
		raw, rerr := vault.Read(spaceRoot, rel)
		if rerr != nil {
			return nil
		}
		db, derr := DecodeDatabaseMarkdown(raw)
		if derr != nil || db == nil {
			return nil
		}
		views := make([]SpaceDBViewInfo, 0, len(db.Views))
		for _, v := range db.Views {
			views = append(views, SpaceDBViewInfo{
				ID:   v.ID,
				Name: v.Name,
				Type: v.Type,
			})
		}
		out = append(out, SpaceDBInfo{
			RelPath:    rel,
			ID:         db.ID,
			Title:      db.Title,
			Icon:       db.Icon,
			Properties: append([]Property(nil), db.Properties...),
			Views:      views,
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	SortSpaceDatabases(out)
	return out, nil
}

// SortSpaceDatabases puts databases in the order of ListSpaceDatabases: by
// title, then by path.
func SortSpaceDatabases(databases []SpaceDBInfo) {
	sort.Slice(databases, func(i, j int) bool {
		if strings.ToLower(databases[i].Title) != strings.ToLower(databases[j].Title) {
			return strings.ToLower(databases[i].Title) < strings.ToLower(databases[j].Title)
		}
		return databases[i].RelPath < databases[j].RelPath
	})
}

// RecordLinkRef returns the canonical stable reference string written into a
// Relation cell / frontmatter entry for rec.
func RecordLinkRef(rec *Record) string {
	if rec == nil {
		return ""
	}
	if rec.Path != "" {
		return strings.TrimSuffix(filepath.ToSlash(rec.Path), ".md")
	}
	if rec.Title != "" {
		return rec.Title
	}
	return rec.ID
}

// LinkRef is what a relation holds to lead to rec, one of records. Of several
// rows with one title only the first goes by it, the others go by their IDs.
func LinkRef(records []*Record, rec *Record) string {
	ref := RecordLinkRef(rec)
	if rec == nil || rec.Path != "" {
		return ref
	}
	for _, r := range records {
		switch {
		case r == nil || r.Path != "":
		case r.ID == rec.ID:
			return ref
		case strings.EqualFold(r.Title, ref):
			return rec.ID
		}
	}
	return ref
}

// MatchRelationRecord resolves ref against records using path, link target,
// ID, filename stem, and page title (exact match before case-insensitive match).
func MatchRelationRecord(records []*Record, ref string) *Record {
	clean := strings.TrimSpace(ref)
	if strings.HasPrefix(clean, "[[") && strings.HasSuffix(clean, "]]") {
		clean = clean[2 : len(clean)-2]
		if target, _, hasAlias := strings.Cut(clean, "|"); hasAlias {
			clean = target
		}
		clean = strings.TrimSpace(clean)
	}
	if clean == "" {
		return nil
	}
	cleanSlash := strings.TrimSuffix(filepath.ToSlash(clean), ".md")
	baseClean := path.Base(cleanSlash)

	// Records in different folders can have one name, so those that are it by
	// their path or ID come before those that are only called so.
	path := func(r *Record) string { return strings.TrimSuffix(r.Path, ".md") }
	named := func(r *Record, is func(a, b string) bool) bool {
		return is(r.Title, clean) || r.Path != "" && is(vault.Title(r.Path), baseClean)
	}
	same := func(a, b string) bool { return a == b }
	for _, match := range []func(r *Record) bool{
		func(r *Record) bool { return path(r) == cleanSlash || r.ID == clean },
		func(r *Record) bool { return strings.EqualFold(path(r), cleanSlash) || strings.EqualFold(r.ID, clean) },
		func(r *Record) bool { return named(r, same) },
		func(r *Record) bool { return named(r, strings.EqualFold) },
	} {
		if i := slices.IndexFunc(records, func(r *Record) bool { return r != nil && match(r) }); i >= 0 {
			return records[i]
		}
	}
	return nil
}

// SetRelationResolver attaches a host resolver for cross-database reads.
func (s *Store) SetRelationResolver(r RelationResolver) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.relationResolver = r
	clear(s.extCache)
	s.computedRev = 0
}

// HasRelationResolver reports whether a host relation resolver is attached.
func (s *Store) HasRelationResolver() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.relationResolver != nil
}

// SetRelationSyncer attaches a host syncer for cross-database two-way relations.
func (s *Store) SetRelationSyncer(syncer RelationSyncer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.relationSyncer = syncer
}

func (s *Store) isSelfTargetLocked(targetDB string) bool {
	targetDB = strings.TrimSpace(targetDB)
	if targetDB == "" {
		return true
	}
	if filepath.ToSlash(targetDB) == s.dbRel && s.dbRel != "" {
		return true
	}
	return s.db != nil && targetDB == s.db.ID
}

// ResolveTargetDatabase loads the target database schema and its records.
// Empty targetDB, matching s.dbRel, or matching s.db.ID resolves to s itself.
func (s *Store) ResolveTargetDatabase(targetDB string) (*Database, []*Record, error) {
	s.mu.RLock()
	self := s.isSelfTargetLocked(targetDB)
	if self {
		db := s.db
		recs := s.records
		s.mu.RUnlock()
		return db, recs, nil
	}
	spaceRoot := s.spaceRoot
	resolver := s.relationResolver
	cached, hasCached := s.extCache[targetDB]
	s.mu.RUnlock()

	if resolver != nil {
		return resolver.ResolveDatabase(spaceRoot, targetDB)
	}
	if spaceRoot == "" {
		return nil, nil, fmt.Errorf("database: empty space root resolving %q", targetDB)
	}

	targetRel := filepath.ToSlash(strings.TrimSpace(targetDB))
	if !vault.IsDatabase(targetRel) {
		if infos, err := ListSpaceDatabases(spaceRoot); err == nil {
			for _, info := range infos {
				if info.ID == targetDB || info.Title == targetDB || strings.TrimSuffix(info.RelPath, vault.ExtDatabase) == targetRel {
					targetRel = info.RelPath
					break
				}
			}
		}
	}
	if targetRel == "" {
		return nil, nil, fmt.Errorf("database: relation target %q not found", targetDB)
	}

	full, err := vault.Resolve(spaceRoot, targetRel)
	if err != nil {
		return nil, nil, err
	}
	fi, err := os.Stat(full)
	if err != nil {
		return nil, nil, err
	}
	if hasCached && cached.modTime.Equal(fi.ModTime()) && cached.size == fi.Size() && cached.db != nil {
		return cached.db, cached.records, nil
	}

	extStore, err := Open(spaceRoot, targetRel, nil)
	if err != nil {
		return nil, nil, err
	}
	tdb := extStore.db
	trecs := extStore.records

	s.mu.Lock()
	if s.extCache == nil {
		s.extCache = make(map[string]extDBCacheEntry)
	}
	if len(s.extCache) >= 32 {
		clear(s.extCache)
	}
	s.extCache[targetDB] = extDBCacheEntry{
		rel:     targetRel,
		modTime: fi.ModTime(),
		size:    fi.Size(),
		db:      tdb,
		records: trecs,
	}
	s.mu.Unlock()
	return tdb, trecs, nil
}

// RelationCandidates lists pickable records for a PropRelation property.
func (s *Store) RelationCandidates(prop Property) []RelationCandidate {
	target := ""
	if prop.Relation != nil {
		target = prop.Relation.TargetDB
	}
	_, recs, err := s.ResolveTargetDatabase(target)
	if err != nil || len(recs) == 0 {
		return nil
	}
	out := make([]RelationCandidate, 0, len(recs))
	refs := linkRefs(recs)
	for _, r := range recs {
		if r == nil {
			continue
		}
		ref := refs[r.ID]
		if ref == "" {
			continue
		}
		title := r.Title
		if title == "" {
			title = ref
		}
		out = append(out, RelationCandidate{
			Ref:   ref,
			Title: title,
			Path:  r.Path,
			Icon:  r.Icon,
		})
	}
	return out
}

// SetupTwoWayRelation configures propID to point at targetDBRel and ensures a
// paired reciprocal PropRelation property exists on the target database. The
// links that propID has already are for FillSyncedRelation to add there.
func (s *Store) SetupTwoWayRelation(propID, targetDBRel, backPropName string) (string, error) {
	s.mu.Lock()
	if s.db == nil {
		s.mu.Unlock()
		return "", fmt.Errorf("database: nil schema")
	}
	srcPropPtr, pIdx := s.db.PropertyByID(propID)
	if pIdx < 0 {
		s.mu.Unlock()
		return "", fmt.Errorf("database: property %q not found", propID)
	}
	if srcPropPtr.Type != PropRelation {
		s.mu.Unlock()
		return "", fmt.Errorf("database: property %q is not a relation", propID)
	}
	srcDBRel := s.dbRel
	if srcDBRel == "" {
		srcDBRel = s.db.ID
	}
	targetClean := filepath.ToSlash(strings.TrimSpace(targetDBRel))
	isSelf := targetClean == "" || s.isSelfTargetLocked(targetClean)
	if isSelf {
		targetClean = srcDBRel
	}
	backName := strings.TrimSpace(backPropName)
	if backName == "" {
		backName = "关联的" + s.db.Title
	}

	if isSelf {
		// Check existing synced self-relation column first.
		existingID := ""
		if i := slices.IndexFunc(s.db.Properties, func(p Property) bool { return isOtherSide(s.spaceRoot, s.dbRel, p, s.dbRel, propID) }); i >= 0 {
			existingID = s.db.Properties[i].ID
		}
		if existingID == "" {
			backProp := Property{
				ID:   "prop_" + NewID()[:8],
				Key:  UniquePropertyKey(s.db, backName),
				Name: backName,
				Type: PropRelation,
				Relation: &RelationConfig{
					TargetDB:     targetClean,
					SyncedPropID: propID,
				},
				Width: 140,
			}
			s.mu.Unlock()
			if err := s.AddProperty(backProp); err != nil {
				return "", err
			}
			existingID = backProp.ID
			s.mu.Lock()
		}
		updated := srcPropPtr.Clone()
		if updated.Relation == nil {
			updated.Relation = &RelationConfig{}
		}
		updated.Relation.TargetDB = targetClean
		updated.Relation.SyncedPropID = existingID
		s.mu.Unlock()
		if _, err := s.UpdateProperty(updated); err != nil {
			return "", err
		}
		return existingID, nil
	}

	spaceRoot, guard := s.spaceRoot, s.guard
	s.mu.Unlock()

	if guard != nil && guard.RecordReadOnly(targetClean) {
		return "", fmt.Errorf(i18n.T("「%s」已锁定，解锁后才能修改。"), vault.Title(targetClean))
	}

	if spaceRoot == "" {
		return "", fmt.Errorf("database: empty space root for cross-database relation")
	}
	var targetDB *Database
	syncedID := ""
	_, err := vault.Rewrite(spaceRoot, targetClean, func(text string) (string, error) {
		db, err := DecodeDatabaseMarkdown(text)
		if err != nil {
			return "", err
		}
		targetDB = db
		// The column may be there from an earlier time.
		if i := slices.IndexFunc(targetDB.Properties, func(p Property) bool { return isOtherSide(spaceRoot, targetClean, p, srcDBRel, propID) }); i >= 0 {
			syncedID = targetDB.Properties[i].ID
			targetDB.Properties[i].Relation.TargetDB = srcDBRel
		}
		if syncedID == "" {
			backProp := Property{
				ID:   "prop_" + NewID()[:8],
				Key:  UniquePropertyKey(targetDB, backName),
				Name: backName,
				Type: PropRelation,
				Relation: &RelationConfig{
					TargetDB:     srcDBRel,
					SyncedPropID: propID,
				},
				Width: 140,
			}
			targetDB.Properties = append(targetDB.Properties, backProp)
			for vi := range targetDB.Views {
				targetDB.Views[vi].Properties = append(targetDB.Views[vi].Properties, ViewProperty{
					PropertyID: backProp.ID,
					Visible:    true,
					Width:      backProp.Width,
				})
			}
			syncedID = backProp.ID
		}
		target := NewStoreOf(text, spaceRoot, targetClean, targetDB)
		if _, err := target.Refresh(nil); err != nil {
			return "", err
		}
		return target.EncodeMarkdown(time.Now())
	})
	if err != nil {
		return "", err
	}

	// Clear cached external target so subsequent resolution picks up the new schema.
	s.mu.Lock()
	delete(s.extCache, targetClean)
	delete(s.extCache, targetDB.ID)
	curProp, curIdx := s.db.PropertyByID(propID)
	if curIdx < 0 {
		s.mu.Unlock()
		return "", fmt.Errorf("database: property %q disappeared", propID)
	}
	updated := curProp.Clone()
	if updated.Relation == nil {
		updated.Relation = &RelationConfig{}
	}
	updated.Relation.TargetDB = targetClean
	updated.Relation.SyncedPropID = syncedID
	s.mu.Unlock()

	if _, err := s.UpdateProperty(updated); err != nil {
		return "", err
	}
	return syncedID, nil
}

// FillSyncedRelation has the other side of the two-way relation propID link back
// to every record that links there. It returns the changed records of s, which a
// relation of a database with itself has.
func (s *Store) FillSyncedRelation(propID string) ([]string, error) {
	s.mu.Lock()
	prop := s.propMap[propID]
	if prop.Type != PropRelation || prop.Relation == nil || prop.Relation.SyncedPropID == "" {
		s.mu.Unlock()
		return nil, nil
	}
	rel := *prop.Relation
	var deltas []RelationDelta
	for _, rec := range s.records {
		if rec == nil {
			continue
		}
		if links := rec.Props[propID].List; len(links) > 0 {
			deltas = append(deltas, RelationDelta{Source: LinkRef(s.records, rec), Add: slices.Clone(links), Fill: true, From: s.dbRel, Prop: propID})
		}
	}
	self := s.isSelfTargetLocked(rel.TargetDB)
	s.mu.Unlock()

	if len(deltas) == 0 {
		return nil, nil
	}
	if self {
		return s.ApplySymmetricRelationDelta(rel.SyncedPropID, deltas...)
	}
	return nil, s.runExternalRelationSync([]pendingExternalRelationSync{{rel.TargetDB, rel.SyncedPropID, deltas}})
}

// isOtherSide reports whether back, a column of the database at own in the space
// at root, is the other side of the two-way relation propID of the database at
// rel. It no longer is when one of the two was given another target, and never
// is for a copy of a database, whose relations are those of the original.
func isOtherSide(root, own string, back Property, rel, propID string) bool {
	if back.Type != PropRelation || back.Relation == nil || back.Relation.SyncedPropID != propID {
		return false
	}
	target := filepath.ToSlash(strings.TrimSpace(back.Relation.TargetDB))
	if target == "" {
		target = own
	} else if !vault.IsDatabase(target) {
		return true // a title or an ID, which the copy has as well
	}
	if strings.EqualFold(target, filepath.ToSlash(rel)) {
		return true
	}
	// A locked database still has the name that the other one had before.
	full, err := vault.Resolve(root, target)
	if err != nil {
		return false
	}
	_, err = os.Stat(full)
	return errors.Is(err, fs.ErrNotExist)
}

// GoesBothWays reports whether the relation prop of s has its other side.
// Databases are those of the space.
func (s *Store) GoesBothWays(prop Property, databases []SpaceDBInfo) bool {
	if prop.Relation == nil || prop.Relation.SyncedPropID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	target, own, columns := prop.Relation.TargetDB, s.dbRel, []Property(nil)
	if s.isSelfTargetLocked(target) {
		columns = s.db.Properties
	} else if i := slices.IndexFunc(databases, func(d SpaceDBInfo) bool { return d.RelPath == target || d.ID == target || d.Title == target }); i >= 0 {
		own, columns = databases[i].RelPath, databases[i].Properties
	} else {
		return true // nothing is known of it
	}
	return slices.ContainsFunc(columns, func(back Property) bool {
		return back.ID == prop.Relation.SyncedPropID && isOtherSide(s.spaceRoot, own, back, s.dbRel, prop.ID)
	})
}

// UniquePropertyKey is the key for a new column with this name, which no column
// of db has. It keeps the letters of every language: two devices that each add
// a column could not merge them if both got the same key.
func UniquePropertyKey(db *Database, name string) string {
	cand := strings.Trim(strings.Map(func(r rune) rune {
		switch {
		case r == '_' || unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r):
			return r
		case r == ' ' || r == '-':
			return '_'
		}
		return -1
	}, strings.ToLower(strings.TrimSpace(name))), "_")
	if cand == "" {
		cand = "field_" + NewID()[:6]
	}
	used := map[string]bool{}
	if db != nil {
		for _, p := range db.Properties {
			used[strings.ToLower(p.Key)] = true
		}
	}
	if !used[cand] {
		return cand
	}
	for i := 2; ; i++ {
		next := fmt.Sprintf("%s_%d", cand, i)
		if !used[next] {
			return next
		}
	}
}

func diffStringSets(before, after []string) (added, removed []string) {
	inBefore := make(map[string]bool, len(before))
	for _, x := range before {
		if s := strings.TrimSpace(x); s != "" {
			inBefore[s] = true
		}
	}
	inAfter := make(map[string]bool, len(after))
	for _, x := range after {
		if s := strings.TrimSpace(x); s != "" {
			if !inBefore[s] && !slices.Contains(added, s) {
				added = append(added, s)
			}
			inAfter[s] = true
		}
	}
	for _, x := range before {
		if s := strings.TrimSpace(x); s != "" && !inAfter[s] && !slices.Contains(removed, s) {
			removed = append(removed, s)
		}
	}
	return added, removed
}

// ApplySymmetricRelationDelta updates syncedPropID links on matching target records
// to add or remove the source of each delta without triggering reciprocal
// relation sync back.
func (s *Store) ApplySymmetricRelationDelta(syncedPropID string, deltas ...RelationDelta) ([]string, error) {
	s.mu.Lock()
	if s.db == nil {
		s.mu.Unlock()
		return nil, nil
	}
	prop, ok := s.propMap[syncedPropID]
	if !ok || prop.Type != PropRelation {
		s.mu.Unlock()
		return nil, fmt.Errorf("database: synced relation property %q not found", syncedPropID)
	}
	limitOne := prop.Relation != nil && prop.Relation.LimitOne
	links := map[string][]string{} // of the records that change, by ID
	var changed []string
	fill, auto := false, false
	for _, d := range deltas {
		if strings.TrimSpace(d.Source) == "" || d.Prop != "" && !isOtherSide(s.spaceRoot, s.dbRel, prop, d.From, d.Prop) {
			continue
		}
		fill, auto = fill || d.Fill, auto || d.Auto
		seen := map[string]bool{}
		plan := func(ref string, add bool) {
			tr := MatchRelationRecord(s.records, ref)
			if tr == nil || seen[tr.ID] {
				return
			}
			cur, known := links[tr.ID]
			if !known {
				cur = slices.Clone(tr.ValueFor(prop).List)
			}
			at := slices.IndexFunc(cur, func(x string) bool { return strings.EqualFold(x, d.Source) })
			switch {
			case add == (at >= 0), add && d.Fill && limitOne && len(cur) > 0:
				return
			case !add:
				cur = slices.Delete(cur, at, at+1)
			case limitOne:
				cur = []string{d.Source}
			default:
				cur = append(cur, d.Source)
			}
			seen[tr.ID] = true
			if links[tr.ID] = cur; !known {
				changed = append(changed, tr.ID)
			}
		}
		for _, t := range d.Add {
			plan(t, true)
		}
		for _, t := range d.Remove {
			plan(t, false)
		}
	}
	s.mu.Unlock()

	var edits []CellEdit
	for _, id := range changed {
		edits = append(edits, CellEdit{RecordID: id, PropID: syncedPropID, Value: ListValue(links[id]...)})
	}
	return s.setCellsBatchInternal(edits, false, fill, !auto)
}

// LinkBack makes both sides of the two-way relations of records alike that were
// deleted and came back: those they link to link back, and they link to those
// that do. Where a side has room for one link, one that both sides have stays,
// and the other record loses its link. Links to what moved meanwhile get its
// name of now. None of that is a step to undo: nobody entered it. The changed
// records of s are among the Unwritten.
func (s *Store) LinkBack(recordIDs ...string) {
	if len(recordIDs) == 0 {
		return
	}
	s.mu.Lock()
	var renamed []CellEdit
	for _, id := range recordIDs {
		rec, since := s.byID[id], s.history.goneSince(id)
		if rec == nil || since == len(s.history.moved) {
			continue
		}
		for _, prop := range s.db.Properties {
			if prop.goesBothWays() {
				renamed = append(renamed, CellEdit{RecordID: id, PropID: prop.ID, Value: ListValue(s.history.linksNow(prop.ID, rec.Props[prop.ID].List, since)...)})
			}
		}
	}
	s.history.cameBack(func(id string) bool { return s.byID[id] != nil })
	s.mu.Unlock()
	_, _ = s.setCellsBatchInternal(renamed, false, false, false)
	for _, prop := range s.SchemaSnapshot().Properties {
		if back, others := s.otherSide(prop); back != nil {
			s.linkBackTo(prop, *back, others, recordIDs)
		}
	}
}

// linkBackTo is LinkBack for the relation prop, whose other side is the column
// back of others.
func (s *Store) linkBackTo(prop, back Property, others []*Record, recordIDs []string) {
	records := s.Records()
	links := map[*Record][]string{} // of others, as they are going to be
	from := map[*Record][]*Record{} // those among others that link to a record
	for _, other := range others {
		if other == nil {
			continue
		}
		links[other] = other.Props[back.ID].List
		for _, link := range links[other] {
			if rec := MatchRelationRecord(records, link); rec != nil && !slices.Contains(from[rec], other) {
				from[rec] = append(from[rec], other)
			}
		}
	}
	leads := func(links []string, among []*Record, to *Record) bool {
		return slices.ContainsFunc(links, func(link string) bool { return MatchRelationRecord(among, link) == to })
	}
	var edits []CellEdit
	var deltas []RelationDelta
	for _, id := range recordIDs {
		rec := s.Record(id)
		if rec == nil {
			continue
		}
		readOnly := s.RecordReadOnly(id)
		own := RelationDelta{Source: LinkRef(records, rec), From: s.dbRel, Prop: prop.ID, Auto: true}
		var kept []string
		linked := map[*Record]bool{}
		for _, link := range rec.Props[prop.ID].List {
			other := MatchRelationRecord(others, link)
			switch {
			case other == nil || linked[other] || slices.Contains(from[rec], other):
			case !back.Relation.LimitOne || !slices.ContainsFunc(links[other], func(link string) bool { return MatchRelationRecord(records, link) != nil }):
				if back.Relation.LimitOne {
					links[other] = nil // it led nowhere
				}
				links[other] = append(slices.Clone(links[other]), own.Source)
				own.Add = append(own.Add, LinkRef(others, other))
			case !readOnly && slices.ContainsFunc(links[other], func(link string) bool {
				holder := MatchRelationRecord(records, link)
				return holder != nil && leads(holder.Props[prop.ID].List, others, other)
			}):
				continue // another record has it by now
			}
			kept = append(kept, link)
			linked[other] = true
		}
		delete(linked, nil)
		for _, other := range from[rec] {
			switch {
			case linked[other] || readOnly:
			case prop.Relation.LimitOne && len(linked) > 0: // there is no room for other
				links[other] = slices.DeleteFunc(slices.Clone(links[other]), func(link string) bool {
					if MatchRelationRecord(records, link) != rec {
						return false
					}
					former := own
					former.Source, former.Add, former.Remove = link, nil, []string{LinkRef(others, other)}
					deltas = append(deltas, former)
					return true
				})
			default:
				if linked[other] = true; prop.Relation.LimitOne {
					kept = nil // it led nowhere
				}
				kept = append(kept, LinkRef(others, other))
			}
		}
		if !slices.Equal(kept, rec.Props[prop.ID].List) {
			edits = append(edits, CellEdit{RecordID: id, PropID: prop.ID, Value: ListValue(kept...)})
		}
		if len(own.Add) > 0 {
			deltas = append(deltas, own)
		}
	}
	_, _ = s.setCellsBatchInternal(edits, false, false, false)
	s.tellOtherSide(prop, deltas)
}

// tellOtherSide has the other side of the two-way relation prop follow deltas.
func (s *Store) tellOtherSide(prop Property, deltas []RelationDelta) {
	if len(deltas) == 0 {
		return
	}
	s.mu.RLock()
	self := s.isSelfTargetLocked(prop.Relation.TargetDB)
	s.mu.RUnlock()
	if self {
		_, _ = s.ApplySymmetricRelationDelta(prop.Relation.SyncedPropID, deltas...)
	} else {
		_ = s.runExternalRelationSync([]pendingExternalRelationSync{{prop.Relation.TargetDB, prop.Relation.SyncedPropID, deltas}})
	}
}

// otherSide is the column on the other side of the relation prop, with the
// records there, or nil if there is none. This may open the other database, so
// s must not be locked.
func (s *Store) otherSide(prop Property) (*Property, []*Record) {
	if !prop.goesBothWays() {
		return nil, nil
	}
	db, records, err := s.ResolveTargetDatabase(prop.Relation.TargetDB)
	if err != nil {
		return nil, nil
	}
	target := prop.Relation.TargetDB
	if target == "" {
		target = s.dbRel
	}
	back, _ := db.PropertyByID(prop.Relation.SyncedPropID)
	if back == nil || !isOtherSide(s.spaceRoot, target, *back, s.dbRel, prop.ID) {
		return nil, nil
	}
	return back, records
}

// DropFormerLinks has the other sides of the two-way relations of a new record
// forget the links by its name that it does not have. They are of a record that
// was deleted where nobody could tell them, such as in another program.
// The changed records of s are among the Unwritten.
func (s *Store) DropFormerLinks(recordID string) {
	rec := s.Record(recordID)
	ref := RecordLinkRef(rec)
	if ref == "" || slices.ContainsFunc(s.Records(), func(r *Record) bool {
		return r != nil && r != rec && (strings.EqualFold(RecordLinkRef(r), ref) || r.ID == ref)
	}) {
		return // or they are of another record, the name of which may differ in case only
	}
	for _, prop := range s.SchemaSnapshot().Properties {
		back, records := s.otherSide(prop)
		if back == nil {
			continue
		}
		former := RelationDelta{Source: ref, From: s.dbRel, Prop: prop.ID, Auto: true}
		for _, other := range records {
			if other != nil && slices.ContainsFunc(other.Props[back.ID].List, func(link string) bool { return strings.EqualFold(link, ref) }) &&
				!slices.ContainsFunc(rec.Props[prop.ID].List, func(link string) bool { return MatchRelationRecord(records, link) == other }) &&
				!s.RecordReadOnly(other.ID) {
				former.Remove = append(former.Remove, LinkRef(records, other))
			}
		}
		if len(former.Remove) > 0 {
			s.tellOtherSide(prop, []RelationDelta{former})
		}
	}
}

func (p Property) goesBothWays() bool {
	return p.Type == PropRelation && p.Relation != nil && p.Relation.SyncedPropID != ""
}

// takeLinksLocked takes the links in two-way relations out of rec, which is new
// and in the database, for linkBackLocked to enter them.
func (s *Store) takeLinksLocked(rec *Record) []CellEdit {
	var links []CellEdit
	for _, prop := range s.db.Properties {
		if val, ok := rec.Props[prop.ID]; ok && prop.goesBothWays() {
			links = append(links, CellEdit{RecordID: rec.ID, PropID: prop.ID, Value: val})
			delete(rec.Props, prop.ID)
		}
	}
	return links
}

// linkBackLocked enters the links of a new record, whose document has them, so
// that the other sides link back. It returns what changed.
func (s *Store) linkBackLocked(links []CellEdit, takers map[string][]*Record) []cellDelta {
	if len(links) == 0 {
		return nil
	}
	s.settled = s.byID[links[0].RecordID]
	defer func() { s.settled = nil }()
	deltas, err := s.planCellsLocked(s.takeOverLocked(links, nil, takers), true, false)
	if err != nil {
		return nil // which takes a record or a property that is not there
	}
	s.applyCellDeltasLocked(deltas, true)
	return deltas
}

// unlinkLocked takes the links in two-way relations out of rec, which is about
// to go, so that the other sides no longer link to it. It returns what changed.
func (s *Store) unlinkLocked(rec *Record) []cellDelta {
	if rec == nil {
		return nil
	}
	// That is by the names of now, also as part of a step from before a move.
	defer func(since int) { s.history.since = since }(s.history.since)
	s.history.since = len(s.history.moved)
	var links []CellEdit
	for _, prop := range s.db.Properties {
		if prop.goesBothWays() && len(rec.Props[prop.ID].List) > 0 {
			links = append(links, CellEdit{RecordID: rec.ID, PropID: prop.ID})
		}
	}
	at := len(s.relinked)
	deltas := s.linkBackLocked(links, nil)
	for i := range deltas {
		deltas[i].auto = true
	}
	for i := range s.relinked[at:] {
		s.relinked[at+i].auto = true
	}
	return deltas
}

// unlockAndSync ends an operation that may have changed the titles of rows and
// two-way relations, and tells the databases that link to the rows and those on
// the other side.
func (s *Store) unlockAndSync() {
	if s.held != nil {
		s.unlock()
		return
	}
	syncs := s.takeRelationSyncsLocked()
	refs, syncer, own := joinRefs(s.renamed), s.relationSyncer, s.dbRel
	s.renamed = nil
	s.unlock()
	if syncer != nil && len(refs) > 0 {
		syncer.FollowRows(own, refs)
	}
	s.runExternalRelationSync(syncs)
}

// holdRelationSyncs has other databases hear of the rows and two-way relations
// that change from now on only when release is called, all at once.
func (s *Store) holdRelationSyncs() (release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held = map[string][]*Record{}
	return func() {
		s.mu.Lock()
		s.held = nil
		s.unlockAndSync()
	}
}

// cellEdits are edits of a record that is yet to come.
func cellEdits(values map[string]Value) []CellEdit {
	edits := make([]CellEdit, 0, len(values))
	for id, val := range values {
		edits = append(edits, CellEdit{PropID: id, Value: val})
	}
	return edits
}

// takers are the records that edits may link to in two-way relations and that
// have room for one link back, by the ID of the relation. This may open other
// databases, so s must not be locked.
func (s *Store) takers(edits []CellEdit) map[string][]*Record {
	s.mu.RLock()
	out := s.held
	s.mu.RUnlock()
	if out == nil {
		out = map[string][]*Record{}
	}
	for _, ed := range edits {
		s.mu.RLock()
		prop := s.propMap[ed.PropID]
		s.mu.RUnlock()
		if _, known := out[ed.PropID]; known || ed.Value.IsEmpty() || !prop.goesBothWays() {
			continue
		}
		out[ed.PropID] = nil
		if back, records := s.otherSide(prop); back != nil && back.Relation.LimitOne {
			out[ed.PropID] = records
		}
	}
	return out
}

// takeOverAgain is takeOverLocked for the links that step, which was just undone
// or done again, brought back. The other side may have got room for one link
// only since then, or a link to a record that came back. In a database related
// to itself it also has records link back that were not there when the step was
// made. It returns the documents that change.
func (s *Store) takeOverAgain(step *historyStep) []string {
	step.took = nil
	edits, was := s.linksBackLocked()
	shared := s.sharedLocked(edits)
	for _, c := range s.relinked {
		links := c.rec.Props[c.propID].List
		added, _ := diffStringSets(c.was, links)
		if len(added) == 0 || s.byID[c.rec.ID] != c.rec || !shared(c.rec, c.propID, added) ||
			slices.ContainsFunc(edits, func(ed CellEdit) bool { return ed.RecordID == c.rec.ID && ed.PropID == c.propID }) {
			continue
		}
		edits = append(edits, CellEdit{RecordID: c.rec.ID, PropID: c.propID, Value: ListValue(links...)})
		was = append(was, c.was)
	}
	if len(edits) == 0 {
		return nil
	}
	s.mu.Unlock()
	takers := s.takers(edits)
	s.mu.Lock()
	deltas, err := s.planCellsLocked(s.takeOverLocked(edits, was, takers), false, false)
	if err != nil {
		return nil
	}
	step.took, step.tookMoved = deltas, len(s.history.moved)
	return s.applyCellDeltasLocked(deltas, true)
}

// matcherLocked is MatchRelationRecord for the records of s, to match many links.
func (s *Store) matcherLocked() func(link string) *Record {
	known := map[string]*Record{}
	return func(link string) *Record {
		rec, ok := known[link]
		if !ok {
			rec = MatchRelationRecord(s.records, link)
			known[link] = rec
		}
		return rec
	}
}

// sharedLocked tells whether takeOverLocked has to look at links that a record
// got in the relation prop: always if they lead to another database, and else if
// a further record has one of them, which does not link back to it once the
// edits are made. One that does was there before: the relation may have had room
// for more than one link then.
func (s *Store) sharedLocked(edits []CellEdit) func(rec *Record, prop string, links []string) bool {
	match := s.matcherLocked()
	type cell struct {
		id, prop string
	}
	edited := map[cell][]string{}
	for _, ed := range edits {
		edited[cell{ed.RecordID, ed.PropID}] = ed.Value.List
	}
	// oneSided are the records with a link in prop that is not returned, by the
	// record it leads to.
	oneSided := func(prop, back string) map[*Record][]*Record {
		returned := map[*Record]map[*Record]bool{}
		from := map[*Record][]*Record{}
		for _, rec := range s.records {
			if rec == nil {
				continue
			}
			for _, link := range rec.Props[prop].List {
				to := match(link)
				if to == nil {
					continue
				}
				if returned[to] == nil {
					returned[to] = map[*Record]bool{}
					links, ok := edited[cell{to.ID, back}]
					if !ok {
						links = to.Props[back].List
					}
					for _, link := range links {
						returned[to][match(link)] = true
					}
				}
				if !returned[to][rec] {
					from[to] = append(from[to], rec)
				}
			}
		}
		return from
	}
	known := map[string]map[*Record][]*Record{}
	return func(rec *Record, prop string, links []string) bool {
		rel := s.propMap[prop].Relation
		if !s.isSelfTargetLocked(rel.TargetDB) {
			return true
		}
		if known[prop] == nil {
			known[prop] = oneSided(prop, rel.SyncedPropID)
		}
		return slices.ContainsFunc(links, func(link string) bool {
			return slices.ContainsFunc(known[prop][match(link)], func(r *Record) bool { return r != rec })
		})
	}
}

// linksBackLocked are the edits, with the links before them, that make the other
// sides in s of the relinked cells follow those.
func (s *Store) linksBackLocked() (edits []CellEdit, was [][]string) {
	match := s.matcherLocked()
	for _, c := range s.relinked {
		prop := s.propMap[c.propID]
		back := s.propMap[prop.Relation.SyncedPropID]
		if s.byID[c.rec.ID] != c.rec || !s.isSelfTargetLocked(prop.Relation.TargetDB) || !isOtherSide(s.spaceRoot, s.dbRel, back, s.dbRel, prop.ID) {
			continue
		}
		links := c.rec.Props[c.propID].List
		added, removed := diffStringSets(c.was, links)
		for i, link := range slices.Concat(added, removed) {
			other := match(link)
			if other == nil {
				continue
			}
			at := slices.IndexFunc(edits, func(ed CellEdit) bool { return ed.RecordID == other.ID && ed.PropID == back.ID })
			before := other.Props[back.ID].List
			if at >= 0 {
				before = edits[at].Value.List
			}
			has := slices.ContainsFunc(links, func(link string) bool { return match(link) == other })
			after := slices.DeleteFunc(slices.Clone(before), func(link string) bool { return match(link) == c.rec })
			if add := i < len(added); add != has || has == (len(after) < len(before)) {
				continue
			}
			if has {
				if back.Relation.LimitOne {
					after = nil
				}
				after = append(after, LinkRef(s.records, c.rec))
			}
			if at >= 0 {
				edits[at].Value = ListValue(after...)
				continue
			}
			edits = append(edits, CellEdit{RecordID: other.ID, PropID: back.ID, Value: ListValue(after...)})
			was = append(was, before)
		}
	}
	return edits, was
}

// takeOverLocked adds to edits what they take from other records of s: a record
// among takers links back to one record only, so the others lose their link.
// Was has the links before each of the edits if those are in s already.
func (s *Store) takeOverLocked(edits []CellEdit, was [][]string, takers map[string][]*Record) []CellEdit {
	out := slices.Clone(edits)
	for i := range edits {
		rec, prop, records := s.byID[out[i].RecordID], s.propMap[out[i].PropID], takers[out[i].PropID]
		if rec == nil || len(records) == 0 || s.readOnlyLocked(rec) {
			continue
		}
		before := rec.Props[prop.ID].List
		if was != nil {
			before = was[i]
		}
		added, _ := diffStringSets(before, CoerceValue(prop, out[i].Value).List)
		for _, ref := range added {
			taker := MatchRelationRecord(records, ref)
			if taker == nil || s.readOnlyLocked(taker) {
				continue
			}
			for _, other := range s.records {
				if other == nil || other == rec {
					continue
				}
				links := other.Props[prop.ID].List
				at := slices.IndexFunc(out, func(ed CellEdit) bool { return ed.RecordID == other.ID && ed.PropID == prop.ID })
				if at >= 0 {
					links = CoerceValue(prop, out[at].Value).List
				}
				left := slices.DeleteFunc(slices.Clone(links), func(link string) bool {
					return mayName(link, taker) && MatchRelationRecord(records, link) == taker
				})
				switch {
				case len(left) == len(links):
				case at >= 0:
					out[at].Value = ListValue(left...)
				default:
					out = append(out, CellEdit{RecordID: other.ID, PropID: prop.ID, Value: ListValue(left...)})
				}
			}
		}
	}
	return out
}

// mayName is a quick look whether link can lead to rec at all.
func mayName(link string, rec *Record) bool {
	link = strings.ToLower(link)
	return slices.ContainsFunc([]string{rec.ID, rec.Title, vault.Title(rec.Path)}, func(name string) bool {
		return name != "" && strings.Contains(link, strings.ToLower(name))
	})
}

// relinkedCell is a value of a two-way relation that changed, and the links it
// had before.
type relinkedCell struct {
	rec    *Record
	propID string
	was    []string
	ref    string // what links to rec say, which may be gone later
	auto   bool   // see RelationDelta.Auto
}

// takeRelationSyncsLocked is what the running operation has to tell other
// databases about the two-way relations it changed. An edit, its undoing and
// doing it again all change both sides, and each is one step there too, but the
// links that go with a record are none.
func (s *Store) takeRelationSyncsLocked() []pendingExternalRelationSync {
	var syncs []pendingExternalRelationSync
	for _, c := range s.relinked {
		rel := s.propMap[c.propID].Relation
		add, remove := diffStringSets(c.was, c.rec.Props[c.propID].List)
		if c.ref == "" || len(add)+len(remove) == 0 || s.isSelfTargetLocked(rel.TargetDB) {
			continue
		}
		at := slices.IndexFunc(syncs, func(p pendingExternalRelationSync) bool {
			return p.targetDB == rel.TargetDB && p.syncedPropID == rel.SyncedPropID
		})
		if at < 0 {
			at = len(syncs)
			syncs = append(syncs, pendingExternalRelationSync{targetDB: rel.TargetDB, syncedPropID: rel.SyncedPropID})
		}
		syncs[at].deltas = append(syncs[at].deltas, RelationDelta{Source: c.ref, Add: add, Remove: remove, Auto: c.auto, From: s.dbRel, Prop: c.propID})
	}
	s.relinked = nil
	return syncs
}

func (s *Store) runExternalRelationSync(syncs []pendingExternalRelationSync) (failed error) {
	if len(syncs) == 0 {
		return nil
	}
	s.mu.RLock()
	spaceRoot := s.spaceRoot
	syncer, guard := s.relationSyncer, s.guard
	s.mu.RUnlock()

	for _, ps := range syncs {
		if ps.targetDB == "" || ps.syncedPropID == "" {
			continue
		}
		if syncer != nil {
			_, err := syncer.SyncExternalRelation(spaceRoot, ps.targetDB, ps.syncedPropID, ps.deltas...)
			failed = errors.Join(failed, err)
			s.mu.Lock()
			delete(s.extCache, ps.targetDB)
			s.computedRev = 0
			s.mu.Unlock()
			continue
		}
		if spaceRoot == "" {
			continue
		}
		targetRel := filepath.ToSlash(ps.targetDB)
		if !vault.IsDatabase(targetRel) {
			if infos, err := ListSpaceDatabases(spaceRoot); err == nil {
				for _, info := range infos {
					if info.ID == ps.targetDB {
						targetRel = info.RelPath
						break
					}
				}
			}
		}
		extStore, err := Open(spaceRoot, targetRel, nil)
		if err != nil {
			failed = errors.Join(failed, err)
			continue
		}
		extStore.guard = guard
		affected, err := extStore.ApplySymmetricRelationDelta(ps.syncedPropID, ps.deltas...)
		failed = errors.Join(failed, err)
		if err == nil {
			for _, p := range affected {
				if rec := extStore.RecordByPath(p); rec != nil {
					_ = extStore.FlushRecord(rec.ID)
				}
			}
		}
		s.mu.Lock()
		delete(s.extCache, ps.targetDB)
		delete(s.extCache, targetRel)
		s.computedRev = 0
		s.mu.Unlock()
	}
	return failed
}
