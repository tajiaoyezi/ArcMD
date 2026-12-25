package app

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	neturl "net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/mdz"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

const (
	// mdzAutosaveDelay waits for a typing pause before rewriting the full ZIP archive.
	mdzAutosaveDelay = 3 * time.Second
	// mdzInMemSnapshotLimit bounds in-memory base archive snapshots; larger archives
	// spill to a temporary file that is removed when locked or closed.
	mdzInMemSnapshotLimit = 32 << 20
)

type mdzSavedPageState struct {
	importSource string
	baseline     [32]byte
	pageVersion  uint64
	pageRev      uint64
}

type mdzSaveSnapshot struct {
	baseArchive     *mdz.Archive
	fullPath        string
	expectedModNano int64
	expectedSize    int64
	expectedHash    [32]byte
	hashKnown       bool
	pages           map[string]mdzPageSaveInput
	assets          map[string][]byte
	ver             uint64
	rev             uint64
	hasTurn         bool // see document.inOneTurn
}

type mdzPageSaveInput struct {
	doc         *model.Document
	pageVersion uint64
	pageRev     uint64
}

func (m *mdzState) releaseSnapshotFile() {
	if m == nil || m.snapshotPath == "" {
		return
	}
	_ = os.Remove(m.snapshotPath)
	m.snapshotPath = ""
}

// docForExport returns doc with any synthetic cover injected from manifest.json
// removed, so saving an entry page never writes a duplicate frontmatter cover
// that was not authored in the Markdown file itself.
func (m *mdzState) docForExport(pagePath string, doc *model.Document) *model.Document {
	if doc == nil || m == nil {
		return doc
	}
	if inj := m.injectedCover[pagePath]; inj != "" && doc.Cover == inj {
		cp := *doc
		cp.Cover = ""
		return &cp
	}
	return doc
}

func (m *mdzState) initPageBaseline(pagePath string, ed *editor.Editor) {
	if m == nil || ed == nil || pagePath == "" {
		return
	}
	if m.pageBaselines == nil {
		m.pageBaselines = make(map[string][32]byte)
	}
	if m.pageCheckedRev == nil {
		m.pageCheckedRev = make(map[string]uint64)
	}
	if m.pageCheckedVer == nil {
		m.pageCheckedVer = make(map[string]uint64)
	}
	if m.pageDirty == nil {
		m.pageDirty = make(map[string]bool)
	}
	digest, _ := m.docForExport(pagePath, ed.Committed()).Digest()
	m.pageBaselines[pagePath] = digest
	m.pageCheckedRev[pagePath] = ed.Revision()
	m.pageCheckedVer[pagePath] = ed.Version()
	m.pageDirty[pagePath] = false
}

func (m *mdzState) pageIsDirty(pagePath string) bool {
	if m == nil || pagePath == "" || m.pageUnreadable[pagePath] {
		return false
	}
	ed := m.editors[pagePath]
	if ed == nil {
		return false
	}
	rev := ed.Revision()
	if m.pageCheckedRev != nil {
		if checked, ok := m.pageCheckedRev[pagePath]; ok && checked == rev {
			return m.pageDirty[pagePath]
		}
		if ed.Composing() && m.pageCheckedVer != nil {
			if ver, ok := m.pageCheckedVer[pagePath]; ok && ver == ed.Version() {
				m.pageCheckedRev[pagePath] = rev
				return m.pageDirty[pagePath]
			}
		}
	}
	digest, err := m.docForExport(pagePath, ed.Committed()).Digest()
	base, hasBase := m.pageBaselines[pagePath]
	dirty := !hasBase || err != nil || digest != base
	if m.pageCheckedRev == nil {
		m.pageCheckedRev = make(map[string]uint64)
	}
	if m.pageCheckedVer == nil {
		m.pageCheckedVer = make(map[string]uint64)
	}
	if m.pageDirty == nil {
		m.pageDirty = make(map[string]bool)
	}
	m.pageCheckedRev[pagePath] = rev
	m.pageCheckedVer[pagePath] = ed.Version()
	m.pageDirty[pagePath] = dirty
	return dirty
}

func (m *mdzState) dirty() bool {
	if m == nil || m.archive == nil {
		return false
	}
	for pagePath := range m.editors {
		if m.pageIsDirty(pagePath) {
			return true
		}
	}
	return false
}

func (m *mdzState) version() uint64 {
	if m == nil {
		return 0
	}
	total := m.assetRev
	for _, ed := range m.editors {
		if ed != nil {
			total += ed.Version()
		}
	}
	return total
}

func (m *mdzState) revision() uint64 {
	if m == nil {
		return 0
	}
	total := m.assetRev
	for _, ed := range m.editors {
		if ed != nil {
			total += ed.Revision()
		}
	}
	return total
}

func (m *mdzState) composing() bool {
	if m == nil {
		return false
	}
	for _, ed := range m.editors {
		if ed != nil && ed.Composing() {
			return true
		}
	}
	return false
}

func (m *mdzState) unmarkAll() {
	if m == nil {
		return
	}
	for _, ed := range m.editors {
		if ed != nil {
			ed.UnmarkText()
		}
	}
}

func (m *mdzState) flushAllNoteSections() {
	if m == nil {
		return
	}
	for _, ed := range m.editors {
		if ed != nil {
			ed.FlushNoteSection()
		}
	}
}

func (m *mdzState) syncEditorsReadOnly() {
	if m == nil {
		return
	}
	for pagePath, ed := range m.editors {
		if ed == nil {
			continue
		}
		ro := !m.writable || m.pageUnreadable[pagePath]
		ed.SetReadOnly(ro)
	}
}

func (d *document) mdzDirty() bool {
	if !d.isMDZ() || d.loadErr != nil {
		return false
	}
	return d.mdz.dirty()
}

func (d *document) mdzComposing() bool {
	if !d.isMDZ() {
		return false
	}
	return d.mdz.composing()
}

func (d *document) mdzVersion() uint64 {
	if !d.isMDZ() {
		return 0
	}
	return d.mdz.version()
}

func (d *document) mdzRevision() uint64 {
	if !d.isMDZ() {
		return 0
	}
	return d.mdz.revision()
}

func (d *document) mdzPlainText() string {
	if !d.isMDZ() || d.mdz.archive == nil {
		return ""
	}
	m := d.mdz
	if !m.dirty() {
		return m.archive.PlainText(2 << 20)
	}
	var b strings.Builder
	for i, pagePath := range m.pages {
		if i > 0 {
			b.WriteByte('\n')
		}
		if ed := m.editors[pagePath]; ed != nil && m.pageIsDirty(pagePath) {
			b.WriteString(ed.Committed().PlainText())
			continue
		}
		if md, err := m.archive.ReadMarkdown(pagePath); err == nil {
			plain, _ := editor.ExtractMarkdownText(md)
			b.WriteString(plain)
		}
	}
	return b.String()
}

func sha256File(filePath string) ([32]byte, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return [32]byte{}, err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return [32]byte{}, err
	}
	var sum [32]byte
	h.Sum(sum[:0])
	return sum, nil
}

func openMDZSnapshot(full string) (arc *mdz.Archive, snapPath string, hash [32]byte, modNano, size int64, err error) {
	info, stErr := os.Stat(full)
	if stErr != nil {
		return nil, "", [32]byte{}, 0, 0, stErr
	}
	if info.IsDir() {
		return nil, "", [32]byte{}, 0, 0, &os.PathError{Op: "open", Path: full, Err: os.ErrNotExist}
	}
	modNano, size = info.ModTime().UnixNano(), info.Size()
	if size <= mdzInMemSnapshotLimit {
		raw, rErr := os.ReadFile(full)
		if rErr != nil {
			return nil, "", [32]byte{}, 0, 0, rErr
		}
		hash = sha256.Sum256(raw)
		arc, openErr := mdz.OpenBytes(raw)
		if openErr != nil && !errors.Is(openErr, mdz.ErrEntryPointUnresolved) {
			return nil, "", [32]byte{}, 0, 0, openErr
		}
		return arc, "", hash, modNano, size, nil
	}
	src, oErr := os.Open(full)
	if oErr != nil {
		return nil, "", [32]byte{}, 0, 0, oErr
	}
	defer func() { _ = src.Close() }()
	tmp, tErr := os.CreateTemp("", "arcmd-mdz-snap-*.mdz")
	if tErr != nil {
		return nil, "", [32]byte{}, 0, 0, tErr
	}
	tmpPath := tmp.Name()
	h := sha256.New()
	if _, cErr := io.Copy(io.MultiWriter(tmp, h), src); cErr != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, "", [32]byte{}, 0, 0, cErr
	}
	if clErr := tmp.Close(); clErr != nil {
		_ = os.Remove(tmpPath)
		return nil, "", [32]byte{}, 0, 0, clErr
	}
	h.Sum(hash[:0])
	arc, openErr := mdz.Open(tmpPath)
	if openErr != nil && !errors.Is(openErr, mdz.ErrEntryPointUnresolved) {
		_ = os.Remove(tmpPath)
		return nil, "", [32]byte{}, 0, 0, openErr
	}
	return arc, tmpPath, hash, modNano, size, nil
}

func openMDZSnapshotFromBytes(outBytes []byte) (*mdz.Archive, string, error) {
	if len(outBytes) <= mdzInMemSnapshotLimit {
		arc, openErr := mdz.OpenBytes(outBytes)
		if openErr != nil && !errors.Is(openErr, mdz.ErrEntryPointUnresolved) {
			return nil, "", openErr
		}
		return arc, "", nil
	}
	tmp, err := os.CreateTemp("", "arcmd-mdz-snap-*.mdz")
	if err != nil {
		return nil, "", err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(outBytes); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return nil, "", err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return nil, "", err
	}
	arc, openErr := mdz.Open(tmpPath)
	if openErr != nil && !errors.Is(openErr, mdz.ErrEntryPointUnresolved) {
		_ = os.Remove(tmpPath)
		return nil, "", openErr
	}
	return arc, tmpPath, nil
}

// ensureMDZEditSnapshot pins an immutable base copy of the archive before
// editing begins so external modifications or deletions on disk never corrupt
// ZIP entry offsets or prevent "Keep my changes" from rebuilding the archive.
func (d *document) ensureMDZEditSnapshot() error {
	if !d.isMDZ() || d.mdz.archive == nil {
		return errors.New("mdz archive is not open")
	}
	if d.mdz.hasSnapshot {
		return nil
	}
	full, err := resolveFile(d.space, d.rel)
	if err != nil {
		return err
	}
	arc, snapPath, hash, modNano, size, err := openMDZSnapshot(full)
	if err != nil {
		return err
	}
	oldArc := d.mdz.archive
	d.mdz.releaseSnapshotFile()
	d.mdz.archive = arc
	d.mdz.snapshotPath = snapPath
	d.mdz.hasSnapshot = true
	d.mdzModNano = modNano
	d.mdzSize = size
	d.mdzHash = hash
	d.mdzHashKnown = true
	d.diskText = fmt.Sprintf("mdz:%d:%d", modNano, size)
	if oldArc != nil {
		_ = oldArc.Close()
	}
	return nil
}

func (d *document) releaseMDZSnapshotToDisk() {
	if !d.isMDZ() || !d.mdz.hasSnapshot || d.saving || d.conflict || d.missing || d.mdz.dirty() {
		return
	}
	full, err := resolveFile(d.space, d.rel)
	if err != nil {
		return
	}
	arc, openErr := mdz.Open(full)
	if openErr != nil && !errors.Is(openErr, mdz.ErrEntryPointUnresolved) {
		return
	}
	oldArc := d.mdz.archive
	d.mdz.archive = arc
	d.mdz.hasSnapshot = false
	d.mdz.releaseSnapshotFile()
	if oldArc != nil {
		_ = oldArc.Close()
	}
}

// setMDZReadOnly toggles in-place editing on an open .mdz archive without
// persisting the unlocked state to space preferences, so archives always open
// read-only by default.
func (a *App) setMDZReadOnly(d *document, on bool) {
	if d == nil || !d.isMDZ() || d.mdz == nil || d.mdz.archive == nil {
		return
	}
	if !on {
		if !d.hasUnsavedChanges() {
			sp, rel := d.space, d.rel
			a.withDocument(d, func() { a.checkDisk() })
			if res := a.residentDocument(sp.ID, rel); res != nil {
				d = res
			}
			if d == nil || !d.isMDZ() || d.mdz == nil || d.mdz.archive == nil {
				return
			}
		}
		if err := d.ensureMDZEditSnapshot(); err != nil {
			a.notify("无法进入归档编辑模式。%v", err)
			return
		}
		d.mdz.writable = true
		d.mdz.syncEditorsReadOnly()
		d.mdz.focusPage()
		a.modelChanged()
		return
	}
	if d.hasUnsavedChanges() && a.autosaveEnabled() {
		a.withDocument(d, func() { a.flushCurrent() })
	}
	d.mdz.writable = false
	d.mdz.syncEditorsReadOnly()
	d.releaseMDZSnapshotToDisk()
	a.modelChanged()
}

// resolvePendingAsset resolves rawURL relative to basePage against newly
// staged (unsaved) archive assets.
func (m *mdzState) resolvePendingAsset(basePage, rawURL string) (string, []byte, bool) {
	if m == nil || len(m.pendingAssets) == 0 {
		return "", nil, false
	}
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "://") {
		return "", nil, false
	}
	dest, _, _ := strings.Cut(trimmed, "#")
	dest, _, _ = strings.Cut(dest, "?")
	if dest == "" {
		return "", nil, false
	}
	if unesc, err := neturl.PathUnescape(dest); err == nil {
		dest = unesc
	}
	if strings.ContainsRune(dest, '\\') || strings.HasPrefix(dest, "/") {
		return "", nil, false
	}
	baseDir := path.Dir(basePage)
	var joined string
	if baseDir == "." || baseDir == "" {
		joined = path.Clean(dest)
	} else {
		joined = path.Clean(baseDir + "/" + dest)
	}
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") || strings.HasPrefix(joined, "/") {
		return "", nil, false
	}
	nfc := norm.NFC.String(joined)
	data, ok := m.pendingAssets[nfc]
	if !ok {
		return "", nil, false
	}
	return nfc, data, true
}

// stageAsset allocates a conflict-free path inside an assets/ directory beside
// pagePath (preserving filename capitalization per Spec §14.1), stores data in
// m.pendingAssets, and returns (archivePath, pageRelativeURL).
func (m *mdzState) stageAsset(pagePath, fileName string, data []byte) (string, string) {
	usedNFC := make(map[string]bool)
	usedFold := make(map[string]bool)
	usedDirs := make(map[string]bool)
	fold := cases.Fold()

	recordPath := func(p string) {
		nfc := norm.NFC.String(strings.TrimSuffix(p, "/"))
		if nfc == "" {
			return
		}
		usedNFC[nfc] = true
		usedFold[fold.String(nfc)] = true
		for idx := strings.IndexByte(nfc, '/'); idx >= 0; {
			usedDirs[nfc[:idx]] = true
			next := strings.IndexByte(nfc[idx+1:], '/')
			if next < 0 {
				break
			}
			idx += 1 + next
		}
	}

	recordPath(mdz.ManifestPath)
	if m.archive != nil {
		for _, f := range m.archive.Files() {
			recordPath(f)
		}
		for _, s := range m.archive.SkippedEntries() {
			recordPath(s)
		}
	}
	for p := range m.pendingAssets {
		recordPath(p)
	}

	pageDir := path.Dir(pagePath)
	if pageDir == "." {
		pageDir = ""
	}
	dirName := assetsDir
	for i := 1; ; i++ {
		candDir := dirName
		if i > 1 {
			candDir = fmt.Sprintf("%s-%d", assetsDir, i)
		}
		fullDir := candDir
		if pageDir != "" {
			fullDir = path.Join(pageDir, candDir)
		}
		nfcDir := norm.NFC.String(fullDir)
		if !usedNFC[nfcDir] && !usedFold[fold.String(nfcDir)] {
			dirName = fullDir
			break
		}
	}

	base := norm.NFC.String(assetName(fileName))
	ext := vault.FileExt(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d%s", stem, i, ext)
		}
		candidate := norm.NFC.String(path.Join(dirName, name))
		if usedNFC[candidate] || usedFold[fold.String(candidate)] || usedDirs[candidate] {
			continue
		}
		if m.pendingAssets == nil {
			m.pendingAssets = make(map[string][]byte)
		}
		m.pendingAssets[candidate] = slices.Clone(data)
		delete(m.images, candidate)
		m.assetRev++
		return candidate, relativeArchiveURL(pagePath, candidate)
	}
}

func (a *App) mdzPickImages(d *document) {
	if d == nil || !d.isMDZ() || !d.mdz.writable || !d.mdz.hasActivePage() {
		return
	}
	done := func(paths []string) {
		if a.residentDocument(d.space.ID, d.rel) == d && d.isMDZ() && d.mdz.writable {
			a.mdzInsertImages(d, paths, -1)
		}
	}
	if a.pickFiles != nil {
		a.pickFiles(done)
		return
	}
	win := a.win
	opts := mygo.OpenDialogOptions{
		Parent:   win,
		Title:    i18n.T("插入图片"),
		Multiple: true,
		Filters:  []mygo.FileFilter{{Name: i18n.T("图片"), Extensions: imageExtensions}},
	}
	go func() {
		paths, err := mygo.Dialog.Open(opts)
		if err == nil && len(paths) > 0 {
			win.Update(func() { done(paths) })
		}
	}()
}

func (a *App) mdzInsertImages(d *document, paths []string, at int) {
	if d == nil || !d.isMDZ() || !d.mdz.writable || !d.mdz.hasActivePage() {
		return
	}
	ed := d.mdz.activeEditor()
	if ed == nil || ed.ReadOnly {
		return
	}
	var blocks []*model.Block
	var skipped []string
	for _, src := range paths {
		info, err := os.Stat(src)
		if err != nil || !info.Mode().IsRegular() || !isImage(src) {
			skipped = append(skipped, filepath.Base(src))
			continue
		}
		data, err := os.ReadFile(src)
		if err != nil {
			a.notify("插入 %s 失败。%v", filepath.Base(src), err)
			continue
		}
		_, relURL := d.mdz.stageAsset(d.mdz.currentPage, filepath.Base(src), data)
		blocks = append(blocks, imageBlock("", relURL))
	}
	if len(skipped) > 0 {
		a.notify("MDZip 原地编辑当前仅支持插入图片（已跳过：%s）。", strings.Join(skipped, "、"))
	}
	placeMDZImages(ed, blocks, at)
	a.modelChanged()
}

func (a *App) mdzPasteImage(d *document, data []byte) {
	if d == nil || !d.isMDZ() || !d.mdz.writable || !d.mdz.hasActivePage() {
		return
	}
	ed := d.mdz.activeEditor()
	if ed == nil || ed.ReadOnly {
		return
	}
	now := time.Now()
	if a.pasteNow != nil {
		now = a.pasteNow()
	}
	stamp := now.Format("20060102-150405")
	fileName := stamp + ".png"
	if bytes.HasPrefix(data, []byte("GIF8")) {
		fileName = stamp + ".gif"
	}
	_, relURL := d.mdz.stageAsset(d.mdz.currentPage, fileName, data)
	placeMDZImages(ed, []*model.Block{imageBlock("", relURL)}, -1)
	a.modelChanged()
}

func (a *App) mdzReplaceImage(d *document, id, expected string) {
	if d == nil || !d.isMDZ() || !d.mdz.writable || !d.mdz.hasActivePage() {
		return
	}
	pagePath := d.mdz.currentPage
	apply := func(paths []string) {
		if len(paths) == 0 || a.residentDocument(d.space.ID, d.rel) != d || !d.isMDZ() || !d.mdz.writable {
			return
		}
		src := paths[0]
		if !isImage(src) {
			a.notify("MDZip 原地编辑当前仅支持替换为图片。")
			return
		}
		data, err := os.ReadFile(src)
		if err != nil {
			a.notify("替换图片失败。%v", err)
			return
		}
		ed := d.mdz.editors[pagePath]
		if ed == nil || ed.ReadOnly {
			return
		}
		_, relURL := d.mdz.stageAsset(pagePath, filepath.Base(src), data)
		ed.ReplaceImage(id, expected, relURL)
		a.modelChanged()
	}
	if a.pickFiles != nil {
		a.pickFiles(apply)
		return
	}
	win := a.win
	opts := mygo.OpenDialogOptions{
		Parent:  win,
		Title:   i18n.T("替换图片"),
		Filters: []mygo.FileFilter{{Name: i18n.T("图片"), Extensions: imageExtensions}},
	}
	go func() {
		paths, err := mygo.Dialog.Open(opts)
		if err == nil && len(paths) > 0 {
			win.Update(func() { apply(paths) })
		}
	}()
}

func placeMDZImages(ed *editor.Editor, blocks []*model.Block, at int) {
	if ed == nil || ed.ReadOnly || len(blocks) == 0 {
		return
	}
	if at >= 0 {
		ed.Engine.InsertAt(at, blocks...)
	} else {
		ed.Engine.Edit(func() {
			for _, block := range blocks {
				ed.Engine.Insert(block)
			}
		})
	}
	if len(blocks) > 1 {
		ids := make([]string, 0, len(blocks))
		for _, b := range blocks {
			ids = append(ids, b.ID)
		}
		ed.FocusInsertedImages(ids)
		return
	}
	ed.FocusInsertedImage(blocks[0].ID)
}

func (d *document) captureMDZSaveSnapshot() (mdzSaveSnapshot, bool, error) {
	m := d.mdz
	if m == nil || m.archive == nil {
		return mdzSaveSnapshot{}, false, errors.New("mdz archive is not open")
	}
	m.flushAllNoteSections()

	pages := make(map[string]mdzPageSaveInput)
	assets := make(map[string][]byte)
	for pagePath, ed := range m.editors {
		if ed == nil || !m.pageIsDirty(pagePath) {
			continue
		}
		committed := m.docForExport(pagePath, ed.Committed())
		if err := committed.Validate(); err != nil {
			return mdzSaveSnapshot{}, false, err
		}
		cloned := committed.Clone()
		pages[pagePath] = mdzPageSaveInput{
			doc:         cloned,
			pageVersion: ed.Version(),
			pageRev:     ed.Revision(),
		}
		// Only write staged assets that are actually referenced by a dirty page,
		// so undoing a paste/drop before saving does not leave orphan files.
		if len(m.pendingAssets) != 0 {
			cloned.MapImages(func(u string) string {
				if archPath, data, ok := m.resolvePendingAsset(pagePath, u); ok {
					if _, seen := assets[archPath]; !seen {
						assets[archPath] = slices.Clone(data)
					}
				}
				return u
			})
		}
	}
	if len(pages) == 0 {
		return mdzSaveSnapshot{}, false, nil
	}
	full, err := resolveFile(d.space, d.rel)
	if err != nil {
		return mdzSaveSnapshot{}, false, err
	}
	return mdzSaveSnapshot{
		baseArchive:     m.archive,
		fullPath:        full,
		expectedModNano: d.mdzModNano,
		expectedSize:    d.mdzSize,
		expectedHash:    d.mdzHash,
		hashKnown:       d.mdzHashKnown,
		pages:           pages,
		assets:          assets,
		ver:             d.mdzVersion(),
		rev:             d.mdzRevision(),
	}, true, nil
}

func checkMDZDiskState(full string, expectedModNano, expectedSize int64, expectedHash [32]byte, hashKnown bool) (stamp string, missing, conflict bool, err error) {
	info, stErr := os.Stat(full)
	if stErr != nil {
		if errors.Is(stErr, os.ErrNotExist) {
			return "", true, false, nil
		}
		return "", false, false, stErr
	}
	if info.IsDir() {
		return "", true, false, nil
	}
	modNano, size := info.ModTime().UnixNano(), info.Size()
	stamp = fmt.Sprintf("mdz:%d:%d", modNano, size)
	if modNano != expectedModNano || size != expectedSize {
		return stamp, false, true, nil
	}
	if hashKnown {
		diskHash, hErr := sha256File(full)
		if hErr != nil {
			if errors.Is(hErr, os.ErrNotExist) {
				return "", true, false, nil
			}
			return "", false, false, hErr
		}
		if diskHash != expectedHash {
			return stamp, false, true, nil
		}
	}
	return stamp, false, false, nil
}

// build is the archive as snap saves it, with its pages and new assets.
func (snap mdzSaveSnapshot) build() (out []byte, savedPages map[string]mdzSavedPageState, savedAssets map[string][]byte, err error) {
	writeFiles := make([]mdz.File, 0, len(snap.pages)+len(snap.assets))
	savedPages = make(map[string]mdzSavedPageState, len(snap.pages))
	for pagePath, in := range snap.pages {
		outMD := editor.ExportMarkdownWithLineEnding(in.doc, editor.LineEndingLF)
		in.doc.ImportSource = outMD
		newBase, _ := in.doc.Digest()
		savedPages[pagePath] = mdzSavedPageState{
			importSource: outMD,
			baseline:     newBase,
			pageVersion:  in.pageVersion,
			pageRev:      in.pageRev,
		}
		writeFiles = append(writeFiles, mdz.File{
			Path: pagePath,
			Data: []byte(outMD),
		})
	}
	savedAssets = make(map[string][]byte, len(snap.assets))
	for archPath, data := range snap.assets {
		writeFiles = append(writeFiles, mdz.File{
			Path: archPath,
			Data: data,
		})
		savedAssets[archPath] = data
	}

	out, err = snap.baseArchive.BuildModified(mdz.ModifyOptions{
		WriteFiles: writeFiles,
		ModTime:    time.Now().UTC(),
	})
	return out, savedPages, savedAssets, err
}

func executeMDZSave(snap mdzSaveSnapshot, force bool) asyncSaveResult {
	res := asyncSaveResult{
		mdz:      true,
		version:  snap.ver,
		revision: snap.rev,
	}
	outBytes, savedPages, savedAssets, err := snap.build()
	if err != nil {
		res.err = err
		return res
	}
	// Validate the rebuilt archive with the same limits as a fresh open.
	// A rejected archive or a failed snapshot must leave the original intact.
	newArc, newSnapPath, err := openMDZSnapshotFromBytes(outBytes)
	if err != nil {
		res.err = err
		return res
	}

	defer func() {
		if res.mdzArchive == nil {
			_ = newArc.Close()
			if newSnapPath != "" {
				_ = os.Remove(newSnapPath)
			}
		}
	}()

	// Repacking can take time. Check for external edits just before publishing.
	if !snap.hasTurn {
		defer fsutil.Exclusive()()
	}
	if !force {
		stamp, missing, conflict, err := checkMDZDiskState(snap.fullPath, snap.expectedModNano, snap.expectedSize, snap.expectedHash, snap.hashKnown)
		switch {
		case missing:
			res.missing = true
			return res
		case err != nil:
			res.err = err
			return res
		case conflict:
			res.conflict = true
			res.diskNow = stamp
			return res
		}
	}
	if err := fsutil.WriteFileAtomic(snap.fullPath, outBytes, 0o644); err != nil {
		res.missing, res.err = !force && fsutil.IsMissingFile(snap.fullPath, err), err
		return res
	}
	info, err := os.Stat(snap.fullPath)
	if err != nil {
		res.err = err
		return res
	}
	res.mdzArchive = newArc
	res.mdzSnapPath = newSnapPath
	res.mdzModNano = info.ModTime().UnixNano()
	res.mdzSize = info.Size()
	res.mdzHash = sha256.Sum256(outBytes)
	res.text = fmt.Sprintf("mdz:%d:%d", res.mdzModNano, res.mdzSize)
	res.mdzSavedPages = savedPages
	res.mdzSavedAssets = savedAssets
	res.mdzSkipped = len(newArc.SkippedEntries())
	return res
}

func (d *document) writeMDZ(force bool) error {
	if !d.isMDZ() || d.mdz.archive == nil {
		return nil
	}
	if err := d.ensureMDZEditSnapshot(); err != nil && !force {
		if errors.Is(err, os.ErrNotExist) {
			d.missing = true
			return errMissing
		}
		d.saveErr = err
		return err
	}
	snap, hasChanges, err := d.captureMDZSaveSnapshot()
	if err != nil {
		d.saveErr = err
		return err
	}
	if !hasChanges && !force {
		d.saveErr = nil
		return nil
	}
	if !hasChanges && force {
		// Forced write with no page edits (e.g., after external conflict/delete):
		// still rewrite from the base snapshot to restore our version on disk.
		full, fErr := resolveFile(d.space, d.rel)
		if fErr != nil {
			d.saveErr = fErr
			return fErr
		}
		snap = mdzSaveSnapshot{
			baseArchive:     d.mdz.archive,
			fullPath:        full,
			expectedModNano: d.mdzModNano,
			expectedSize:    d.mdzSize,
			expectedHash:    d.mdzHash,
			hashKnown:       d.mdzHashKnown,
			ver:             d.mdzVersion(),
			rev:             d.mdzRevision(),
		}
	}
	snap.hasTurn = d.hasTurn
	res := executeMDZSave(snap, force)
	d.applyMDZSave(res)
	switch {
	case res.missing:
		return errMissing
	case res.conflict:
		return errConflict
	default:
		return res.err
	}
}

func (d *document) startAsyncMDZAutosave(post func(func())) {
	if err := d.ensureMDZEditSnapshot(); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			d.missing = true
			d.failedVersion = d.version
		} else {
			d.saveErr = err
			d.failedVersion = d.version
		}
		return
	}
	snap, hasChanges, err := d.captureMDZSaveSnapshot()
	if err != nil {
		d.saveErr = err
		d.failedVersion = d.version
		return
	}
	if !hasChanges {
		d.saveErr = nil
		return
	}
	ch := make(chan asyncSaveResult, 1)
	d.saving = true
	d.saveDone = ch
	go func() {
		res := executeMDZSave(snap, false)
		ch <- res
		post(func() { d.pollAsyncSave() })
	}()
}

func (d *document) applyMDZSave(res asyncSaveResult) {
	switch {
	case res.unchanged:
		d.saveErr = nil
		return
	case res.missing:
		d.missing = true
		d.failedVersion = res.version
		return
	case res.conflict:
		d.conflict, d.diskNow = true, res.diskNow
		d.failedVersion = res.version
		return
	case res.err != nil:
		d.saveErr = res.err
		d.failedVersion = res.version
		return
	}
	if !d.isMDZ() {
		if res.mdzArchive != nil {
			_ = res.mdzArchive.Close()
		}
		if res.mdzSnapPath != "" {
			_ = os.Remove(res.mdzSnapPath)
		}
		return
	}
	m := d.mdz
	oldArc := m.archive
	m.releaseSnapshotFile()
	m.archive = res.mdzArchive
	m.snapshotPath = res.mdzSnapPath
	m.hasSnapshot = true
	if oldArc != nil && oldArc != res.mdzArchive {
		_ = oldArc.Close()
	}

	d.mdzModNano = res.mdzModNano
	d.mdzSize = res.mdzSize
	d.mdzHash = res.mdzHash
	d.mdzHashKnown = true
	d.diskText = res.text
	d.saveErr = nil
	d.conflict, d.missing, d.diskNow = false, false, ""
	d.savedWrites++
	d.plainKnown = false

	for pagePath, st := range res.mdzSavedPages {
		if m.pageBaselines == nil {
			m.pageBaselines = make(map[string][32]byte)
		}
		m.pageBaselines[pagePath] = st.baseline
		if ed := m.editors[pagePath]; ed != nil {
			if ed.Doc != nil {
				ed.Doc.ImportSource = st.importSource
			}
			if cur := ed.Committed(); cur != nil && cur != ed.Doc {
				cur.ImportSource = st.importSource
			}
			if ed.Version() == st.pageVersion && ed.Revision() == st.pageRev {
				if m.pageCheckedRev == nil {
					m.pageCheckedRev = make(map[string]uint64)
				}
				if m.pageCheckedVer == nil {
					m.pageCheckedVer = make(map[string]uint64)
				}
				if m.pageDirty == nil {
					m.pageDirty = make(map[string]bool)
				}
				m.pageCheckedRev[pagePath] = st.pageRev
				m.pageCheckedVer[pagePath] = st.pageVersion
				m.pageDirty[pagePath] = false
			} else {
				delete(m.pageCheckedRev, pagePath)
			}
		}
	}

	for archPath, savedBytes := range res.mdzSavedAssets {
		if cur, ok := m.pendingAssets[archPath]; ok && bytes.Equal(cur, savedBytes) {
			delete(m.pendingAssets, archPath)
		}
	}
	if res.mdzSkipped > 0 && !m.skippedNotified {
		m.skippedNotified = true
		m.pendingNotice = fmt.Sprintf(i18n.T("已保存归档；原归档包含 %d 个不支持的符号链接或特殊条目，已按规范原样保留。"), res.mdzSkipped)
	}
	d.justSaved = true
}

func (a *App) flushMDZNotice(d *document) {
	if d == nil || !d.isMDZ() || d.mdz.pendingNotice == "" {
		return
	}
	msg := d.mdz.pendingNotice
	d.mdz.pendingNotice = ""
	a.notify("%s", msg)
}
