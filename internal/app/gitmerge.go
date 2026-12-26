package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/dbview"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/uiscroll"
	"github.com/Ciao1019/ArcMD/internal/uistate"
	"github.com/Ciao1019/ArcMD/internal/vault"
	uiglass "github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var conflictCopyPattern = regexp.MustCompile(`^(.*) \(冲突副本 [^)]+\)(\.[^./]+)$`)

// persistedConflict matches plugins/cloud-sync's conflicts.json schema.
type persistedConflict struct {
	SpaceID          string `json:"spaceId"`
	SpaceName        string `json:"spaceName"`
	Path             string `json:"path"`
	ConflictCopyPath string `json:"conflictCopyPath,omitempty"`
	BaseText         string `json:"baseText"`
	LocalText        string `json:"localText"`
	RemoteText       string `json:"remoteText"`
	RemoteSize       int64  `json:"remoteSize,omitempty"`
	RemoteETag       string `json:"remoteEtag,omitempty"`
	RemoteModUnix    int64  `json:"remoteModUnix,omitempty"`
	CreatedUnix      int64  `json:"createdUnix"`

	known [2]string // Path and ConflictCopyPath by the names the sync knows
}

// on returns c with the names its files have in the folder of sp now. Where the
// disk ignores case, the names the sync knows still lead to those that were
// renamed only in case since.
func (c persistedConflict) on(sp *space.Space) persistedConflict {
	c.known = c.names()
	c.Path, c.ConflictCopyPath = vault.Spelling(sp.Root, c.Path), vault.Spelling(sp.Root, c.ConflictCopyPath)
	return c
}

// names are how the sync calls the file and the conflict copy.
func (c persistedConflict) names() [2]string {
	if c.known == [2]string{} {
		return [2]string{c.Path, c.ConflictCopyPath}
	}
	return c.known
}

// remoteKnown reports whether the sync told which version the cloud has.
func (c persistedConflict) remoteKnown() bool {
	return c.RemoteETag != "" || c.RemoteSize > 0 || c.RemoteModUnix > 0
}

// sameAs reports whether both are about the same versions of a file.
func (c persistedConflict) sameAs(o persistedConflict) bool {
	return c.SpaceID == o.SpaceID && c.names() == o.names() &&
		c.RemoteETag == o.RemoteETag && c.RemoteModUnix == o.RemoteModUnix && c.RemoteText == o.RemoteText
}

type persistedBaseline struct {
	Version int                             `json:"version"`
	Target  string                          `json:"target,omitempty"`
	Files   map[string]persistedBaselineRow `json:"files"`
}

type persistedBaselineRow struct {
	LocalSize     int64  `json:"localSize"`
	LocalModNano  int64  `json:"localModNano"`
	LocalSHA256   string `json:"localSha256"`
	RemoteSize    int64  `json:"remoteSize"`
	RemoteETag    string `json:"remoteEtag,omitempty"`
	RemoteModUnix int64  `json:"remoteModUnix,omitempty"`
}

// gitChangeEntry is one changed or conflicted file shown in the Git Changes modal.
type gitChangeEntry struct {
	Key              string
	SpaceID          string
	SpaceName        string
	Path             string
	ConflictCopyPath string
	RemoteSize       int64
	RemoteETag       string
	RemoteModUnix    int64
	Status           merge.FileStatus
	BaseText         string
	OldText          string
	NewText          string
	RemoteText       string
	Diff             merge.FileDiff
	Collapsed        bool
	ExpandedSkips    map[int]bool
}

type gitChangesState struct {
	revision    uint64
	open        bool
	items       []gitChangeEntry
	copiedKey   string
	copiedUntil time.Time
	scroll      uistate.ScrollPosition
}

// parseConflictCopyPath checks whether rel is a "(冲突副本 ...)" file and
// returns the original target document path if so.
func parseConflictCopyPath(rel string) (origRel string, ok bool) {
	dir := path.Dir(rel)
	base := path.Base(rel)
	// Handle compound extensions like .excalidraw.svg first.
	if strings.HasSuffix(strings.ToLower(base), ".excalidraw.svg") {
		stem := base[:len(base)-len(".excalidraw.svg")]
		if idx := strings.LastIndex(stem, " (冲突副本 "); idx > 0 && strings.HasSuffix(stem, ")") {
			orig := stem[:idx] + ".excalidraw.svg"
			if dir != "." {
				return dir + "/" + orig, true
			}
			return orig, true
		}
	}
	m := conflictCopyPattern.FindStringSubmatch(base)
	if len(m) != 3 {
		return "", false
	}
	orig := m[1] + m[2]
	if dir != "." {
		return dir + "/" + orig, true
	}
	return orig, true
}

func (a *App) cloudSyncStateDir() string {
	if a.pluginsUI.cfg == nil {
		return ""
	}
	p, err := a.pluginsUI.cfg.StatePath(cloudSyncPluginID, "conflicts.json")
	if err != nil {
		return ""
	}
	return filepath.Dir(p)
}

type docConflictSyncCache struct {
	doc     *document
	spaceID string
	rel     string
	gen     uint64
	docRev  uint64
	cf      persistedConflict
	ok      bool
	valid   bool
}

func (a *App) invalidateConflictsCache() {
	a.conflictsValid = false
	a.conflictsCache = nil
	a.docConflictGen++
	a.docConflict = docConflictSyncCache{}
}

func (a *App) loadPersistedConflicts() []persistedConflict {
	if a.conflictsValid {
		return a.conflictsCache
	}
	// Filter out entries whose file or conflict copy is gone: nothing is left
	// to put together.
	var valid []persistedConflict
	for _, it := range a.recordedConflicts() {
		sp := a.state.Get(it.SpaceID)
		if sp == nil || sp.Root == "" {
			continue
		}
		if it = it.on(sp); !inSpace(sp, it.Path) || it.ConflictCopyPath != "" && !inSpace(sp, it.ConflictCopyPath) {
			continue
		}
		if slices.ContainsFunc(a.settledUntold, it.sameAs) {
			continue
		}
		valid = append(valid, it)
	}
	a.conflictsCache = valid
	a.conflictsValid = true
	return valid
}

// recordedConflicts are those the sync wrote down, whatever became of their
// files.
func (a *App) recordedConflicts() []persistedConflict {
	dir := a.cloudSyncStateDir()
	if dir == "" {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(dir, "conflicts.json"))
	var items []persistedConflict
	if err != nil || json.Unmarshal(raw, &items) != nil {
		return nil
	}
	return items
}

func (a *App) savePersistedConflicts(items []persistedConflict) {
	a.invalidateConflictsCache()
	dir := a.cloudSyncStateDir()
	if dir == "" {
		return
	}
	file := filepath.Join(dir, "conflicts.json")
	if len(items) == 0 {
		_ = os.Remove(file)
		return
	}
	if out, err := json.Marshal(items); err == nil {
		_ = fsutil.WriteFileAtomic(file, out, 0o600)
	}
}

// cloudBaseTextFile keeps the text of rel when the space was last synced.
func cloudBaseTextFile(stateDir, spaceID, rel string) string {
	sum := sha256.Sum256([]byte(spaceID + "\x00" + rel))
	return filepath.Join(stateDir, "base_"+hex.EncodeToString(sum[:])[:32]+".txt")
}

func readCloudBaseSnapshot(stateDir, spaceID, rel string) (string, bool) {
	if stateDir == "" {
		return "", false
	}
	b, err := os.ReadFile(cloudBaseTextFile(stateDir, spaceID, rel))
	if err != nil {
		return "", false
	}
	return string(b), true
}

// cloudStateName is the name the space spaceID has in the files of the plugin.
func cloudStateName(spaceID string) string {
	return strings.Map(func(r rune) rune {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, spaceID)
}

// cloudBaselineFile keeps how the files of the space were when it was last
// synced.
func cloudBaselineFile(stateDir, spaceID string) string {
	return filepath.Join(stateDir, "baseline_"+cloudStateName(spaceID)+".json")
}

func readCloudBaseline(stateDir, spaceID string) (persistedBaseline, bool) {
	if stateDir == "" {
		return persistedBaseline{}, false
	}
	b, err := os.ReadFile(cloudBaselineFile(stateDir, spaceID))
	if err != nil || len(b) == 0 {
		return persistedBaseline{}, false
	}
	var pb persistedBaseline
	if json.Unmarshal(b, &pb) != nil || pb.Files == nil {
		return persistedBaseline{}, false
	}
	return pb, true
}

// markBaselineResolvedAgainstRemote updates baseline_<spaceID>.json so that the
// immediate post-merge sync sees Remote as unchanged (unless a newer ETag arrived)
// and uploads the freshly merged local document cleanly.
func markBaselineResolvedAgainstRemote(stateDir, spaceID, rel string, rSize int64, rETag string, rModUnix int64) {
	if stateDir == "" {
		return
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return
	}
	file := cloudBaselineFile(stateDir, spaceID)
	pb, ok := readCloudBaseline(stateDir, spaceID)
	if !ok || pb.Files == nil {
		pb = persistedBaseline{Version: 1, Files: map[string]persistedBaselineRow{}}
	}
	row := pb.Files[rel]
	row.LocalSize = -1
	row.LocalModNano = 0
	row.LocalSHA256 = "resolved-pending-upload"
	row.RemoteSize = rSize
	row.RemoteETag = rETag
	row.RemoteModUnix = rModUnix
	pb.Files[rel] = row
	if out, err := json.Marshal(pb); err == nil {
		_ = fsutil.WriteFileAtomic(file, out, 0o600)
	}
}

func isDiffableDocPath(rel string) bool {
	ext := strings.ToLower(path.Ext(rel))
	switch ext {
	case ".md", ".markdown", ".mdx", ".arcmd", ".txt":
		return true
	}
	return false
}

// currentDocumentText is the text of a file, as it is being edited where it is
// open. What is only read has no other than that of the file.
func (a *App) currentDocumentText(sp *space.Space, rel string) (string, bool) {
	for _, d := range a.residentDocuments() {
		if d.space != nil && d.space.ID == sp.ID && d.rel == rel && d.loadErr == nil && !d.isWhiteboard() && !d.isPDF() && !d.isBook() && !d.isMDZ() {
			return d.text(), true
		}
	}
	full, err := vault.Resolve(sp.Root, rel)
	if err != nil {
		return "", false
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", false
	}
	return string(b), true
}

// openGitChanges scans synced / active Spaces and opens the Git-style Changes & Diff modal.
func (a *App) openGitChanges() {
	a.refreshGitChanges()
	a.gitChanges.open = true
}

func (a *App) refreshGitChanges() {
	defer func() { a.gitChanges.revision++; a.modelChanged() }()
	a.invalidateConflictsCache()
	prevCollapsed := map[string]bool{}
	prevSkips := map[string]map[int]bool{}
	for _, old := range a.gitChanges.items {
		prevCollapsed[old.Key] = old.Collapsed
		prevSkips[old.Key] = old.ExpandedSkips
	}

	stateDir := a.cloudSyncStateDir()
	var entries []gitChangeEntry
	seenConflict := map[string]bool{}

	addEntry := func(e gitChangeEntry) {
		if c, ok := prevCollapsed[e.Key]; ok {
			e.Collapsed = c
		}
		if sk, ok := prevSkips[e.Key]; ok && sk != nil {
			e.ExpandedSkips = sk
		} else {
			e.ExpandedSkips = map[int]bool{}
		}
		entries = append(entries, e)
	}

	// 1. Open editor external-disk conflicts (watch.go d.conflict).
	for _, d := range a.residentDocuments() {
		if d.space == nil || !d.conflict || !d.supportsThreeWayMerge() {
			continue
		}
		key := "disk-conflict:" + d.space.ID + ":" + d.rel
		seenConflict[d.space.ID+":"+d.rel] = true
		mine := d.text()
		fd := merge.UnifiedDiff(d.diskNow, mine, 3)
		addEntry(gitChangeEntry{
			Key:        key,
			SpaceID:    d.space.ID,
			SpaceName:  d.space.Name,
			Path:       d.rel,
			Status:     merge.StatusConflict,
			BaseText:   d.diskText,
			OldText:    d.diskNow,
			NewText:    mine,
			RemoteText: d.diskNow,
			Diff:       fd,
		})
	}

	// 2. Cloud Sync persisted conflicts.
	for _, cf := range a.loadPersistedConflicts() {
		sp := a.state.Get(cf.SpaceID)
		if sp == nil {
			continue
		}
		localText := cf.LocalText
		if cur, ok := a.currentDocumentText(sp, cf.Path); ok {
			localText = cur
		}
		remoteText := cf.RemoteText
		if cf.ConflictCopyPath != "" {
			if curRem, ok := a.currentDocumentText(sp, cf.ConflictCopyPath); ok {
				remoteText = curRem
			}
		}
		for _, name := range []string{cf.Path, cf.ConflictCopyPath, cf.known[0], cf.known[1]} {
			seenConflict[cf.SpaceID+":"+name] = true
		}
		key := "sync-conflict:" + cf.SpaceID + ":" + cf.Path
		addEntry(gitChangeEntry{
			Key:              key,
			SpaceID:          cf.SpaceID,
			SpaceName:        sp.Name,
			Path:             cf.Path,
			ConflictCopyPath: cf.ConflictCopyPath,
			RemoteSize:       cf.RemoteSize,
			RemoteETag:       cf.RemoteETag,
			RemoteModUnix:    cf.RemoteModUnix,
			Status:           merge.StatusConflict,
			BaseText:         cf.BaseText,
			OldText:          remoteText,
			NewText:          localText,
			RemoteText:       remoteText,
			Diff:             merge.UnifiedDiff(remoteText, localText, 3),
		})
	}

	// 3. Per-space Git working-tree changes against Cloud Sync baseline (or session history fallback).
	for _, sp := range a.state.Spaces {
		if sp.IsExternal() || sp.Root == "" {
			continue
		}
		baseManifest, hasCloudBase := readCloudBaseline(stateDir, sp.ID)

		// Walk current syncable text documents in the Space.
		var curPaths []string
		_ = filepath.WalkDir(sp.Root, func(full string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			relOS, rerr := filepath.Rel(sp.Root, full)
			if rerr != nil || relOS == "." {
				return nil
			}
			rel := filepath.ToSlash(relOS)
			if d.IsDir() {
				if rel == ".git" || rel == "node_modules" || rel == ".arcmd/history" ||
					(strings.HasPrefix(path.Base(rel), ".") && rel != ".arcmd") {
					return filepath.SkipDir
				}
				return nil
			}
			if plugin.IsSyncPath(rel) && isDiffableDocPath(rel) {
				curPaths = append(curPaths, rel)
			}
			return nil
		})
		sort.Strings(curPaths)
		curSet := make(map[string]bool, len(curPaths))
		for _, rel := range curPaths {
			curSet[rel] = true
		}

		// Detect standalone "(冲突副本 ...)" files not in conflicts.json.
		for _, rel := range curPaths {
			origRel, isCopy := parseConflictCopyPath(rel)
			if !isCopy || seenConflict[sp.ID+":"+origRel] || seenConflict[sp.ID+":"+rel] {
				continue
			}
			origText, hasOrig := a.currentDocumentText(sp, origRel)
			copyText, hasCopy := a.currentDocumentText(sp, rel)
			if !hasOrig || !hasCopy {
				continue
			}
			seenConflict[sp.ID+":"+origRel] = true
			seenConflict[sp.ID+":"+rel] = true
			baseText, _ := readCloudBaseSnapshot(stateDir, sp.ID, origRel)
			addEntry(gitChangeEntry{
				Key:              "copy-conflict:" + sp.ID + ":" + origRel,
				SpaceID:          sp.ID,
				SpaceName:        sp.Name,
				Path:             origRel,
				ConflictCopyPath: rel,
				Status:           merge.StatusConflict,
				BaseText:         baseText,
				OldText:          copyText,
				NewText:          origText,
				RemoteText:       copyText,
				Diff:             merge.UnifiedDiff(copyText, origText, 3),
			})
		}

		if hasCloudBase {
			for _, rel := range curPaths {
				if seenConflict[sp.ID+":"+rel] {
					continue
				}
				curText, ok := a.currentDocumentText(sp, rel)
				if !ok {
					continue
				}
				bRow, tracked := baseManifest.Files[rel]
				if !tracked {
					addEntry(gitChangeEntry{
						Key:       "added:" + sp.ID + ":" + rel,
						SpaceID:   sp.ID,
						SpaceName: sp.Name,
						Path:      rel,
						Status:    merge.StatusAdded,
						OldText:   "",
						NewText:   curText,
						Diff:      merge.UnifiedDiff("", curText, 3),
					})
					continue
				}
				sum := sha256.Sum256([]byte(curText))
				if hex.EncodeToString(sum[:]) == bRow.LocalSHA256 {
					continue
				}
				oldText, _ := readCloudBaseSnapshot(stateDir, sp.ID, rel)
				addEntry(gitChangeEntry{
					Key:       "mod:" + sp.ID + ":" + rel,
					SpaceID:   sp.ID,
					SpaceName: sp.Name,
					Path:      rel,
					Status:    merge.StatusModified,
					BaseText:  oldText,
					OldText:   oldText,
					NewText:   curText,
					Diff:      merge.UnifiedDiff(oldText, curText, 3),
				})
			}

			// Deleted locally since last Cloud Sync.
			var basePaths []string
			for rel := range baseManifest.Files {
				if isDiffableDocPath(rel) && !curSet[rel] && !seenConflict[sp.ID+":"+rel] {
					basePaths = append(basePaths, rel)
				}
			}
			sort.Strings(basePaths)
			for _, rel := range basePaths {
				oldText, _ := readCloudBaseSnapshot(stateDir, sp.ID, rel)
				addEntry(gitChangeEntry{
					Key:       "del:" + sp.ID + ":" + rel,
					SpaceID:   sp.ID,
					SpaceName: sp.Name,
					Path:      rel,
					Status:    merge.StatusDeleted,
					BaseText:  oldText,
					OldText:   oldText,
					NewText:   "",
					Diff:      merge.UnifiedDiff(oldText, "", 3),
					Collapsed: true,
				})
			}
			continue
		}

		// Local-only Space fallback: compare active/edited documents against their
		// session-opening snapshot in .arcmd/history so Git Diff works even before
		// setting up Cloud Sync.
		if a.state.ActiveSpace() == nil || a.state.ActiveSpace().ID != sp.ID {
			continue
		}
		for _, rel := range curPaths {
			if seenConflict[sp.ID+":"+rel] {
				continue
			}
			curText, ok := a.currentDocumentText(sp, rel)
			if !ok {
				continue
			}
			histRoot := a.historyRoot(sp)
			vers, err := history.List(histRoot, rel)
			if err != nil || len(vers) == 0 {
				continue
			}
			// Compare against the oldest kept session-start version or latest milestone.
			pickVer := vers[0]
			for _, v := range vers {
				if v.Kept {
					pickVer = v
					break
				}
			}
			oldText, rerr := history.Read(histRoot, rel, pickVer)
			if rerr != nil || oldText == curText {
				continue
			}
			addEntry(gitChangeEntry{
				Key:       "hist:" + sp.ID + ":" + rel,
				SpaceID:   sp.ID,
				SpaceName: sp.Name,
				Path:      rel,
				Status:    merge.StatusModified,
				BaseText:  oldText,
				OldText:   oldText,
				NewText:   curText,
				Diff:      merge.UnifiedDiff(oldText, curText, 3),
			})
		}
	}

	a.gitChanges.items = entries
}

// saveMerged gives the open document the merged text and saves it. It writes
// the file first, so that when that fails the editor still has what the user
// left in it. What another program wrote there since is a new conflict.
//
// With that the merge is saved. The rest is a save like any other, which finds
// what is written meanwhile, and which can fail and be tried again.
func (d *document) saveMerged(text string) error {
	var (
		view *dbview.State
		doc  *model.Document
		err  error
	)
	if d.isDatabase() {
		merged := openDatabaseDocument(d.space, d.rel, text)
		if merged.loadErr != nil {
			return merged.loadErr
		}
		view = merged.dbView
		text, err = view.Store.EncodeMarkdown(time.Now())
	} else {
		doc = editor.ImportMarkdown(text)
		keepIDs(doc.Blocks, d.ed.Engine.Doc.Blocks)
		if d.isArcmd() {
			text, err = doc.EncodeFile()
		} else {
			text = editor.NormalizeLineEndings(text, d.targetLineEnding())
		}
	}
	before := d.diskText
	if err == nil {
		err = d.replaceKnown(text)
	}
	if err != nil {
		return err
	}
	d.recordVersion(before)
	if view != nil {
		d.dbView, d.dbDirtySnapshot = view, true
	} else {
		d.ed.Engine.ReplaceDocument(doc)
		d.refreshSourceFromModel()
	}
	_ = d.write(false)
	return nil
}

// keepIDs gives the blocks that are in was too the IDs they have there, by
// which bookmarks find them. blocks come from Markdown, where they have none
// of their own. A block is the one that says the same, or, where only the
// words are others, the one that was between the same two neighbours.
func keepIDs(blocks, was []*model.Block) {
	now, old := slices.Collect(editor.BookmarkBlocks(blocks)), slices.Collect(editor.BookmarkBlocks(was))
	said := map[string][]int{}
	for i, b := range old {
		says := editor.BlockExcerpt(b)
		said[says] = append(said[says], i)
	}
	at, taken := make([]int, len(now)), make([]bool, len(old))
	for i, b := range now {
		at[i] = -1
		if says := editor.BlockExcerpt(b); len(said[says]) > 0 {
			at[i], said[says] = said[says][0], said[says][1:]
			taken[at[i]] = true
			b.ID = old[at[i]].ID
		}
	}
	for i := 0; i < len(now); i++ {
		end, from, to := i, 0, len(old)
		for end < len(now) && at[end] < 0 {
			end++
		}
		if i > 0 {
			from = at[i-1] + 1
		}
		if end < len(now) {
			to = at[end]
		}
		if to-from == end-i {
			for k := range end - i {
				if !taken[from+k] && now[i+k].Kind == old[from+k].Kind {
					now[i+k].ID = old[from+k].ID
				}
			}
		}
		i = end
	}
}

// replaceKnown writes text over the file, as long as it still holds what the
// document knows of it.
func (d *document) replaceKnown(text string) error {
	d.waitAsyncSave()
	defer fsutil.Exclusive()()
	known := d.diskText
	if d.conflict {
		known = d.diskNow
	}
	disk, err := readFile(d.space, d.rel)
	switch {
	case isMissingDocFile(d.space, d.rel, err):
	case err != nil:
		return err
	case disk != known:
		d.conflict, d.diskNow = true, disk
		return errConflict
	}
	if err := writeFile(d.space, d.rel, text); err != nil {
		return err
	}
	d.diskText, d.diskNow, d.conflict, d.missing = text, "", false, false
	d.savedWrites++
	d.justSaved = true
	return nil
}

// spaceModal is every dialog: a Space-themed frosted glass panel instead of a
// generic pure-white / pure-black surface, keeping buttons, inputs, and
// scrollbars tinted to the active Space's palette, over the dimmed window
// (styleModalBackdrop). Clicking outside it or pressing Escape sets
// *open to false.
func (a *App) spaceModal(key string, open *bool, fn func(mt *ui.Theme), customize ...func(ui.Element)) {
	a.spaceModalWithDismiss(key, open, func() { *open = false }, fn, customize...)
}

func (a *App) spaceModalWithDismiss(key string, open *bool, dismiss func(), fn func(*ui.Theme), customize ...func(ui.Element)) {
	c := ui.Current()
	if !*open {
		return
	}
	look := a.look
	base := c.Theme()
	mt := spaceModalTheme(base, look)
	shadow := settingsColors(base, look).shadow

	size := c.Size()
	const radius float32 = 16
	a.dialog(key, open, dismiss, func(backdrop, panel ui.Element) {
		styleModalBackdrop(backdrop, base, look)
		panel.Style(s.Padding(20)).Style(s.Gap(12)).Style(s.Radius(radius)).
			Style(s.MaxWidth(func() float32 { return size.Get().Width - 40 }), s.MaxHeight(func() float32 { return size.Get().Height - 40 })).
			Style(s.Background(s.Transparent)).
			Material(uiglass.Blur{Radius: 22}).
			Style(s.BorderWidth(1)).
			Style(ui.BorderGradient(pluginCardRimGradient(mt))).
			Style(s.Shadow(s.BoxShadow{X: 0, Y: 24, Blur: 64, Spread: -12, Color: shadow})).
			Draw(func(pt *ui.Painter, r ui.Rect) {
				paintSpaceModal(pt, r, radius, mt, look)
			}).
			Style(modalTransition)
		for _, stylePanel := range customize {
			stylePanel(panel)
		}
		ui.Themed(mt).Style(s.Background(s.Transparent)).Children(func() {
			fn(mt)
		})
	})
}

type cloudStatus struct {
	enabled, busy          bool
	busyLabel, status, err string
	lastSyncAt             time.Time
}

func (a *App) cloudStatus() cloudStatus {
	p := a.findInstalledPlugin(cloudSyncPluginID)
	if p == nil || !p.Enabled {
		return cloudStatus{}
	}
	st := a.pluginRunState(cloudSyncPluginID)
	return cloudStatus{enabled: true, busy: st.busy, busyLabel: st.busyLabel, status: st.status, err: st.err, lastSyncAt: st.lastSyncAt}
}

func (st cloudStatus) message() string {
	switch {
	case st.busy && st.busyLabel != "":
		return st.busyLabel
	case st.busy:
		return i18n.T("正在同步云端空间…")
	case st.err != "":
		return st.err
	case st.status != "" && !st.lastSyncAt.IsZero():
		return st.status + " · " + st.lastSyncAt.Format("15:04")
	default:
		return st.status
	}
}

// gitToolbarButton renders a quiet Git Changes & Merge button in the top toolbar
// with a conflict indicator dot when unresolved sync conflicts exist.
func (a *App) gitToolbarButton() {
	c := ui.Current()
	st := a.cloudStatus()
	conflicts := a.loadPersistedConflicts()
	hasDocConflict := a.doc != nil && a.doc.conflict
	if !st.enabled && len(conflicts) == 0 && !hasDocConflict {
		return
	}
	t := c.Theme()
	tip := i18n.T("同步变更与冲突")
	switch {
	case len(conflicts) > 0:
		tip = fmt.Sprintf(i18n.T("变更与冲突 · %d 处待合并冲突"), len(conflicts))
	case st.err != "" && !st.busy:
		tip = fmt.Sprintf(i18n.T("变更与冲突 · 同步异常：%s"), st.err)
	case st.message() != "":
		tip = i18n.T("变更与冲突") + " · " + st.message()
	}
	btn := iconButton("git-changes", iconGitCompare, i18n.T("变更与冲突"), tip, false)
	if a.gitChanges.open {
		btn.Style(s.Background(glass(t)))
	}
	switch {
	case len(conflicts) > 0 || hasDocConflict:
		danger := t.Danger
		btn.DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.FillPath((&ui.Path{}).Circle(r.X+r.W-7, r.Y+7, 3.2), danger)
		})
	case st.err != "":
		warn := t.Warning
		btn.DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.FillPath((&ui.Path{}).Circle(r.X+r.W-7, r.Y+7, 3.2), warn)
		})
	case st.busy:
		acc := t.Accent
		btn.DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.FillPath((&ui.Path{}).Circle(r.X+r.W-7, r.Y+7, 3.2), acc)
		})
	}
	btn.OnClick(func() {
		a.openGitChanges()
	})
}

// gitChangesView renders the Git-style Changes & Diff Viewer modal inspired by
// fredrikalindh/ui (CollapsibleCard + DiffViewer + SkipBlockRow + ScrollEdge).
func (a *App) gitChangesView() {
	c := ui.Current()
	gc := &a.gitChanges
	if !gc.open {
		if len(gc.items) > 0 {
			gc.items = nil
		}
		return
	}

	a.spaceModal("git-changes-modal", &gc.open, func(t *ui.Theme) {
		ui.DynamicOn(func() uint64 { a.watchModel(); return gc.revision }, func(uint64) {
			winW, winH := c.Size().Peek().Width, c.Size().Peek().Height

			conflictCount, changeCount, totalAdd, totalDel := 0, 0, 0, 0
			for _, it := range gc.items {
				if it.Status == merge.StatusConflict {
					conflictCount++
				} else {
					changeCount++
				}
				totalAdd += it.Diff.Added
				totalDel += it.Diff.Removed
			}

			dl := gitDiffColors(t, a.look)
			ui.Column().Key("git-changes-body").
				Style(s.Width(min(920, winW-t.Space(16))), s.Height(min(640, winH-t.Space(16)))).Style(s.Gap(12)).Children(func() {
				// Header
				ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Box().Style(s.Width(32), s.Height(32)).Style(s.NoShrink(true), s.Radius(8), s.Align(s.Center), s.Justify(s.Center), s.Background(t.Accent.Alpha(0.14))).Children(func() {
						ui.Icon(iconGitCompare).Style(s.FontSize(16), s.TextColor(t.Accent))
					})
					ui.Text(i18n.T("变更与冲突")).Style(s.FontSize(17), s.FontWeight(600), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					if conflictCount > 0 {
						ui.Row().Style(s.Padding(2, 8), s.Radius(6), s.Gap(4), s.Align(s.Center), s.Background(dl.conflictBadgeBg), s.NoShrink(true)).Children(func() {
							ui.Textf(i18n.T("%d 处冲突"), conflictCount).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(dl.conflictInk))
						})
					}
					if changeCount > 0 {
						ui.Row().Style(s.Padding(2, 8), s.Radius(6), s.Gap(4), s.Align(s.Center), s.Background(dl.modBadgeBg), s.NoShrink(true)).Children(func() {
							ui.Textf(i18n.T("%d 个文件变更"), changeCount).Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(dl.modBadgeInk))
						})
					}
					if totalAdd > 0 || totalDel > 0 {
						ui.Textf("+%d", totalAdd).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(600), s.TextColor(dl.addInk), s.NoShrink(true))
						ui.Textf("−%d", totalDel).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(600), s.TextColor(dl.delInk), s.NoShrink(true))
					}
					ui.Spacer()
					iconButton("refresh-git", iconRefresh, i18n.T("刷新变更"), i18n.T("刷新变更列表"), false).Style(s.Width(28), s.Height(28)).OnClick(func() {
						a.refreshGitChanges()
					})
					modelView(a, a.cloudStatus, func() {
						st := a.cloudStatus()
						if !st.enabled {
							return
						}
						label := i18n.T("立即同步")
						if st.busy {
							label = i18n.T("同步中…")
						}
						a.button("git-sync-now", label, sbtnPrimary, st.busy).OnClick(func() {
							a.runPluginCommand(a.findInstalledPlugin(cloudSyncPluginID), "sync-now", nil, false)
						})
					})
					iconButton("close-git", iconX, i18n.T("关闭"), i18n.T("关闭"), false).Style(s.Width(28), s.Height(28)).OnClick(func() {
						gc.open = false
					})
				})

				modelView(a, a.cloudStatus, func() {
					st := a.cloudStatus()
					msg := st.message()
					if msg == "" {
						return
					}
					color := t.TextMuted
					if st.busy {
						color = t.Accent
					} else if st.err != "" {
						color = t.Danger
					}
					ui.Text(msg).Style(s.FontSize(12), s.TextColor(color)).Selectable()
				})
				ui.Box().Style(s.Height(1), s.Background(dl.cardBorder))

				if len(gc.items) == 0 {
					ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(10)).Children(func() {
						ui.Icon(iconCheck).Style(s.FontSize(28), s.TextColor(dl.addInk))
						ui.Text(i18n.T("工作区干净，暂无未同步的变更或冲突")).Style(s.FontSize(14), s.FontWeight(500))
						ui.Text(i18n.T("修改文档或同步遇到双端冲突时，这里会以 Git 差异卡片展示每处新增与删除。")).
							Style(s.FontSize(12), s.TextColor(t.TextMuted))
					})
					return
				}

				scrollWrap := ui.Box().Key("git-cards-wrap").Style(s.Grow(1), s.MinHeight(0))
				scrollWrap.Children(func() {
					sv := ui.ScrollView().Key("git-cards-scroll").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(2, uiscroll.Gutter+2, 14, 2), s.Gap(12))
					uiscroll.Attach(sv, uiscroll.Options{Vertical: true, Track: gc.scroll.Track()})
					sv.Children(func() {
						for idx := range gc.items {
							a.gitCollapsibleDiffCard(idx, dl)
						}
					})
					if gc.scroll.Y() > 2 {
						ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(18)).PassThrough(true).
							Material(uiglass.ScrollEdge{Background: t.Background})
					}
				})
			})
		})
	})
}

func (a *App) gitCollapsibleDiffCard(idx int, dl gitDiffLook) {
	c := ui.Current()
	t := c.Theme()
	gc := &a.gitChanges
	item := &gc.items[idx]

	badgeText, badgeBg, badgeInk := i18n.T("修改"), dl.modBadgeBg, dl.modBadgeInk
	switch item.Status {
	case merge.StatusConflict:
		badgeText, badgeBg, badgeInk = i18n.T("冲突"), dl.conflictBadgeBg, dl.conflictInk
	case merge.StatusAdded:
		badgeText, badgeBg, badgeInk = i18n.T("新增"), dl.addRow, dl.addInk
	case merge.StatusDeleted:
		badgeText, badgeBg, badgeInk = i18n.T("删除"), dl.delRow, dl.delInk
	}

	borderCol := dl.cardBorder
	if item.Status == merge.StatusConflict {
		borderCol = dl.conflictInk.Alpha(0.35)
	}

	ui.Column().Key("diff-card-"+item.Key).Style(s.Radius(12), s.Background(dl.cardBg), s.BorderWidth(1), s.BorderColor(borderCol), s.Overflow(s.Clip)).Children(func() {
		// CollapsibleCardHeader
		hdr := ui.Row().Key("hdr").Style(s.Height(44), s.Padding(0, 12, 0, 12), s.Gap(8), s.Align(s.Center))
		hoveredHdr := hoverState(hdr)
		hdr.Style(s.Hover(s.Background(dl.headerHover)))
		hdr.Children(func() {
			chev := iconChevronDown
			if item.Collapsed {
				chev = iconChevronRight
			}
			toggleBtn := ui.Box().Key("collapse").Style(s.Width(26), s.Height(26)).Style(s.NoShrink(true), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Focusable().Role(ui.RoleButton).
				Label(i18n.T("折叠或展开 ") + item.Path)
			toggleBtn.Style(s.Hover(s.Background(hoverFill(t))))
			toggleBtn.Children(func() {
				ui.Icon(chev).Style(s.FontSize(14), s.TextColor(s.Palette.TextMuted))
			})
			toggleBtn.OnClick(func() {
				item.Collapsed = !item.Collapsed
				gc.revision++
				a.modelChanged()
			})

			ui.Box().Style(s.Padding(2, 6), s.Radius(5), s.Background(badgeBg)).Children(func() {
				ui.Text(badgeText).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(badgeInk), s.NoWrap(true))
			})

			ui.Text(item.SpaceName+" /").Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted), s.NoWrap(true))
			ui.Text(item.Path).Style(s.Font("monospace"), s.FontSize(12.5), s.FontWeight(500), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))

			// CopyButton (matches fredrikalindh/ui CopyButton)
			copied := gc.copiedKey == item.Key && c.Now().Before(gc.copiedUntil)
			if copied {
				a.wakeModelAfter(gc.copiedUntil.Sub(c.Now()))
			}
			copyBtn := ui.Box().Key("copy-path").Style(s.Width(24), s.Height(24)).Style(s.NoShrink(true), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Focusable().Role(ui.RoleButton).
				Label(i18n.T("复制路径 ") + item.Path).Tooltip(i18n.T("复制文件路径"))
			copyBtn.Style(s.Hover(s.Background(hoverFill(t))))
			focused := ui.NewSignal(false)
			copyBtn.OnFocus(focused.Set)
			copyBtn.Style(s.Opacity(func() float32 { return b2f(hoveredHdr.Get() || copied || focused.Get()) }))
			copyBtn.Children(func() {
				if copied {
					ui.Icon(iconCheck).Style(s.FontSize(13), s.TextColor(dl.addInk))
				} else {
					ui.Icon(iconCopy).Style(s.FontSize(12.5), s.TextColor(s.Palette.TextMuted))
				}
			})
			copyBtn.OnClick(func() {
				c.WriteClipboard(item.Path)
				gc.copiedKey = item.Key
				gc.copiedUntil = c.Now().Add(1500 * time.Millisecond)
			})

			ui.Spacer()

			if item.Diff.Added > 0 {
				ui.Textf("+%d", item.Diff.Added).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(600), s.TextColor(dl.addInk), s.NoWrap(true))
			}
			if item.Diff.Removed > 0 {
				ui.Textf("−%d", item.Diff.Removed).Style(s.Font("monospace"), s.FontSize(12), s.FontWeight(600), s.TextColor(dl.delInk), s.NoWrap(true))
			}

			if item.Status == merge.StatusConflict {
				a.button("merge-btn", i18n.T("解决"), sbtnPrimary, false).OnClick(func() {
					sp := a.state.Get(item.SpaceID)
					if sp == nil {
						return
					}
					c := conflict{source: mergeCloud, space: sp, rel: item.Path, cloud: persistedConflict{
						SpaceID: sp.ID, SpaceName: sp.Name, Path: item.Path, ConflictCopyPath: item.ConflictCopyPath, BaseText: item.BaseText,
						RemoteText: item.RemoteText, RemoteSize: item.RemoteSize, RemoteETag: item.RemoteETag, RemoteModUnix: item.RemoteModUnix,
					}}
					if d := a.residentDocument(sp.ID, item.Path); d != nil && d.conflict {
						c = conflict{source: mergeDisk, space: sp, rel: item.Path}
					}
					gc.open = false
					a.openConflict(c)
				})
			} else if item.Status != merge.StatusDeleted {
				a.button("open-doc", i18n.T("打开"), sbtnSecondary, false).OnClick(func() {
					if sp := a.state.Get(item.SpaceID); sp != nil {
						gc.open = false
						a.openIn(sp, item.Path)
					}
				})
			}
		})

		if item.Collapsed {
			return
		}
		ui.Box().Style(s.Height(1), s.Background(dl.cardBorder))

		// Diff Table Body (fredrikalindh/ui style)
		ui.Column().Key("diff-table").Style(s.Padding(4, 0)).Children(func() {
			for bIdx, blk := range item.Diff.Blocks {
				if blk.IsSkip && !item.ExpandedSkips[bIdx] {
					blockIndex := bIdx
					skipRow := ui.Row().Key("skip-"+strconv.Itoa(bIdx)).Style(s.Height(30), s.Align(s.Center), s.Background(dl.skipBg), s.Cursor(s.CursorPointer)).Focusable().Role(ui.RoleButton).
						Label(fmt.Sprintf(i18n.T("展开隐藏的 %d 行"), blk.HiddenCount))
					skipRow.Style(s.Hover(s.Background(dl.skipHover)))
					skipRow.Children(func() {
						ui.Box().Style(s.Width(3), s.NoShrink(true))
						ui.Box().Style(s.Width(44), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Icon(iconChevronsUpDown).Style(s.FontSize(13), s.TextColor(dl.skipText))
						})
						ui.Textf(i18n.T("展开隐藏的 %d 行未改动内容"), blk.HiddenCount).
							Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(dl.skipText))
					})
					skipRow.OnClick(func() {
						item.ExpandedSkips[blockIndex] = true
						gc.revision++
						a.modelChanged()
					})
					continue
				}

				for lIdx, line := range blk.Lines {
					a.gitDiffLineRow(strconv.Itoa(bIdx)+"-"+strconv.Itoa(lIdx), line, item.Status, dl)
				}
			}
		})
	})
}

func (a *App) gitDiffLineRow(key string, line merge.DiffLine, fileStatus merge.FileStatus, dl gitDiffLook) {
	rowBg := s.Transparent
	barCol := s.Transparent
	sign := " "
	signCol := dl.lineNum
	numStr := strconv.Itoa(line.NewNum)

	switch line.Kind {
	case merge.LineInsert:
		barCol = dl.addBar
		if fileStatus != merge.StatusAdded {
			rowBg = dl.addRow
		}
		sign = "+"
		signCol = dl.addInk
	case merge.LineDelete:
		barCol = dl.delBar
		if fileStatus != merge.StatusDeleted {
			rowBg = dl.delRow
		}
		sign = "−"
		signCol = dl.delInk
		numStr = "–"
	}

	ui.Row().Key("dl-"+key).Style(s.MinHeight(22), s.Align(s.Stretch), s.Background(rowBg)).Children(func() {
		// 3px left accent border bar (fredrikalindh/ui td:first-child border-l-3)
		ui.Box().Style(s.Width(3), s.NoShrink(true), s.Background(barCol))
		// Tabular line number gutter
		ui.Box().Style(s.Width(44), s.NoShrink(true), s.Padding(2, 6), s.Align(s.End), s.Justify(s.Center)).Children(func() {
			ui.Text(numStr).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(dl.lineNum), s.NoWrap(true))
		})
		// +/- indicator
		ui.Box().Style(s.Width(16), s.NoShrink(true), s.Padding(2, 0), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(sign).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(signCol), s.NoWrap(true))
		})
		// Code / Markdown line with intra-line grapheme highlights (no strikethrough)
		ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Padding(2, 14, 2, 2), s.Align(s.Center)).Children(func() {
			if len(line.Spans) > 0 {
				wordBg := dl.addWord
				if line.Kind == merge.LineDelete {
					wordBg = dl.delWord
				}
				spans := make([]ui.Span, 0, len(line.Spans))
				for _, sp := range line.Spans {
					us := ui.Span{
						Text: sp.Text,
						Style: s.Of(s.Font("monospace"),
							s.TextColor(dl.codeText)),
					}
					if sp.Changed {
						us.Style = s.Of(us.Style, s.Background(wordBg))
						us.Style = s.Of(us.Style, s.Radius(3))
					}
					spans = append(spans, us)
				}
				ui.Spans(spans).Key("rt").Style(s.FontSize(12.5), s.Grow(1), s.MinWidth(0))
			} else {
				txt := line.Text
				if txt == "" {
					txt = " "
				}
				ui.Text(txt).Style(s.Font("monospace"), s.FontSize(12.5), s.TextColor(dl.codeText), s.Grow(1), s.MinWidth(0))
			}
		})
	})
}
