package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/dbview"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	uiglass "github.com/egoist/mygo/plugins/glass"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var conflictCopyPattern = regexp.MustCompile(`^(.+) \(冲突副本 \d{4}-\d\d-\d\d \d{4}\)(-\d+)?$`)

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

// whole reports whether the user takes one side whole: the file is no text that
// could be put together, so the sync made a copy of the other side.
func (c persistedConflict) whole() bool { return !isDiffableDocPath(c.Path) }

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

// parseConflictCopyPath checks whether rel has the name FolderSpaces gives to
// a conflict copy, and returns the file it is a copy of if so.
func parseConflictCopyPath(rel string) (origRel string, ok bool) {
	base := path.Base(rel)
	ext := vault.FileExt(base)
	m := conflictCopyPattern.FindStringSubmatch(strings.TrimSuffix(base, ext))
	if m == nil {
		return "", false
	}
	return path.Join(path.Dir(rel), m[1]+ext), true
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
	a.cloud.checked = false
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

func writeCloudBaseSnapshot(stateDir, spaceID, rel, content string) {
	if stateDir == "" {
		return
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return
	}
	_ = fsutil.WriteFileAtomic(cloudBaseTextFile(stateDir, spaceID, rel), []byte(content), 0o600)
}

// lastSynced is the text of the file rel when it was last synced. The one that
// is kept can be another: a sync that broke off leaves a newer one, and an
// older version of the plugin those of files it no longer keeps any of. While
// a merged text still has to be uploaded, was may not tell.
func lastSynced(stateDir, spaceID, rel string, was persistedBaselineRow) (string, bool) {
	text, ok := readCloudBaseSnapshot(stateDir, spaceID, rel)
	if !ok || len(was.LocalSHA256) == 2*sha256.Size && was.LocalSHA256 != textSum(text) {
		return "", false
	}
	return text, true
}

func textSum(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// beforeCopy is the name under which the text is kept that both sides had before
// a sync made the conflict copy copied. No file has such a name.
func beforeCopy(copied string) string { return copied + "\x00before" }

// copiedTexts are the files a sync makes conflict copies of, as they were when
// they were last synced. The sync has replaced that by its end.
type copiedTexts struct {
	mu    sync.Mutex
	files []copiedText
}

type copiedText struct{ space, copied, target, text string }

// of returns what takes in the copies in a space. The sync calls it right when
// it made one, while its records still have the file as it was.
func (c *copiedTexts) of(stateDir, spaceID string) func(rel, copied string) {
	return func(rel, copied string) {
		last, _ := readCloudBaseline(stateDir, spaceID)
		text, _ := readCloudBaseSnapshot(stateDir, spaceID, rel)
		if textSum(text) != last.Files[rel].LocalSHA256 {
			text = ""
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.files = append(c.files, copiedText{spaceID, copied, last.Target, text})
	}
}

// keep keeps the texts for when the copies are merged. A space that is synced
// with another place in the cloud by now had nothing in common with that, and a
// sync that broke off does not tell.
func (c *copiedTexts) keep(stateDir string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range c.files {
		_ = os.Remove(cloudBaseTextFile(stateDir, f.space, beforeCopy(f.copied)))
		last, _ := readCloudBaseline(stateDir, f.space)
		if _, synced := last.Files[f.copied]; synced && last.Target == f.target && f.text != "" {
			writeCloudBaseSnapshot(stateDir, f.space, beforeCopy(f.copied), f.text)
		}
	}
}

// keepSyncedTexts keeps what the databases and the .arcmd files were when they
// were last synced, for the plugin does so only for other texts.
func (a *App) keepSyncedTexts() {
	dir := a.cloudSyncStateDir()
	var spaces []space.Space
	for _, sp := range a.state.Spaces {
		if a.cloudSyncs(sp.ID) {
			spaces = append(spaces, *sp)
		}
	}
	a.inBackground(func() func() {
		for _, sp := range spaces {
			last, _ := readCloudBaseline(dir, sp.ID)
			for rel, was := range last.Files {
				if !vault.IsDatabase(rel) && !isArcmdFile(rel) || was.LocalSize > maxReviewedText {
					continue
				}
				if _, ok := lastSynced(dir, sp.ID, rel, was); ok {
					continue
				}
				if text, err := vault.Read(sp.Root, rel); err == nil && textSum(text) == was.LocalSHA256 {
					writeCloudBaseSnapshot(dir, sp.ID, rel, text)
				}
			}
		}
		return func() {}
	})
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
// and uploads the freshly merged local document cleanly. text is what the cloud
// had, if that is known: the merged document has all of it that the user did not
// decide against, so both sides go on from there. A sync that finds a newer
// version in the cloud compares both with it. That needs a record that names
// its cloud, as every sync writes: in another cloud the document would be
// missing, and with nothing changed here it would be deleted here too. The file
// keeps its time, for that is when the space was last synced.
func markBaselineResolvedAgainstRemote(stateDir, spaceID, rel, text string, rSize int64, rETag string, rModUnix int64) {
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
	if text != "" && pb.Target != "" {
		writeCloudBaseSnapshot(stateDir, spaceID, rel, text)
		row.LocalSHA256 = textSum(text)
	}
	row.RemoteSize = rSize
	row.RemoteETag = rETag
	row.RemoteModUnix = rModUnix
	pb.Files[rel] = row
	synced := lastCloudSync(stateDir, spaceID)
	if out, err := json.Marshal(pb); err == nil && fsutil.WriteFileAtomic(file, out, 0o600) == nil && !synced.IsZero() {
		_ = os.Chtimes(file, synced, synced)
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

// currentDocumentText is the text of the document rel: that in its editor,
// which open tells, or else its file. What is only read has no other than that
// of the file.
func (a *App) currentDocumentText(sp *space.Space, rel string) (text string, open, ok bool) {
	for _, d := range a.residentDocuments() {
		if d.space != nil && d.space.ID == sp.ID && d.rel == rel && d.loadErr == nil && !d.isWhiteboard() && !d.isPDF() && !d.isBook() && !d.isMDZ() {
			return d.text(), true, true
		}
	}
	full, err := vault.Resolve(sp.Root, rel)
	if err != nil {
		return "", false, false
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return "", false, false
	}
	return string(b), false, true
}

// saveMerged gives the open document the merged text and saves it. It writes
// the file first, so that when that fails the editor still has what the user
// left in it. What another program wrote there since is a new conflict. What
// the merge replaces stays in the versions.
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
	if err == nil {
		err = d.replaceKnown(text)
	}
	if err != nil {
		return err
	}
	d.recordVersion("") // what was there is kept already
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
// of their own. A block is the one with the same contents, or else the one that
// says the same, or, where only the words are others, the one that was between
// the same two neighbours. No two blocks get the same ID, with which the
// document could not be saved.
func keepIDs(blocks, was []*model.Block) {
	now, old := slices.Collect(editor.BookmarkBlocks(blocks)), slices.Collect(editor.BookmarkBlocks(was))
	at, taken := make([]int, len(now)), make([]bool, len(old))
	for i := range at {
		at[i] = -1
	}
	keep := func(i, j int) {
		taken[j] = true
		now[i].ID = old[j].ID
		keepIDs(now[i].Children, old[j].Children)
	}
	for _, key := range []func(*model.Block) string{blockContents, editor.BlockExcerpt} {
		same := map[string][]int{}
		for j, b := range old {
			if !taken[j] {
				k := key(b)
				same[k] = append(same[k], j)
			}
		}
		for i, b := range now {
			if at[i] >= 0 {
				continue
			}
			k := key(b)
			if js := same[k]; len(js) > 0 {
				// Of several, the one that follows what comes before.
				next := 0
				if i > 0 {
					next = max(0, slices.Index(js, at[i-1]+1))
				}
				at[i] = js[next]
				same[k] = slices.Delete(js, next, next+1)
				keep(i, at[i])
			}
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
				// Blocks that moved may be there as well, and then two of these
				// places have a neighbour in common.
				if !taken[from+k] && now[i+k].Kind == old[from+k].Kind {
					keep(i+k, from+k)
				}
			}
		}
		i = end
	}
}

// blockContents is all that a block has, besides its ID.
func blockContents(b *model.Block) string {
	b = b.Clone()
	var clear func(*model.Block)
	clear = func(b *model.Block) {
		b.ID = ""
		for _, c := range b.Children {
			clear(c)
		}
	}
	clear(b)
	text, _ := json.Marshal(b)
	return string(text)
}

// replaceKnown writes text over the file, as long as it still holds what the
// document knows of it. The versions keep what goes with that: the text that
// was saved last, what another program wrote over it, and what is not saved.
// The last two are nowhere else, so nothing is written if they can't be kept.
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
	_ = d.keepVersion(d.diskText)
	if d.conflict {
		if err := d.keepVersion(disk); err != nil {
			return err
		}
	}
	if d.dirty() {
		mine, err := d.fileText()
		if err == nil {
			err = d.keepVersion(mine)
		}
		if err != nil {
			return err
		}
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
