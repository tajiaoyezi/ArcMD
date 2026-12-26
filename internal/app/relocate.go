package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Ciao1019/ArcMD/internal/comments"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/trashbin"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/wiki"
)

type movingDocument struct {
	rel, original string
	disk, to      string // its path below the folder it leaves, and in the space it comes to
	urls          map[string]string
	links         map[string]string // the documents that its links are of
	looked        map[string]bool   // the links that collectLink had
	covers        []string
	versions      []string // the texts in its history
	live          *document
}

// relocated is what a move took along: the file or folder, and with a
// database the folder of its records. Named are the paths in the lists of the
// two spaces, disk those below the folder that it left. They are the same
// except for external files, which are in their list one by one.
type relocated struct {
	named, disk vault.Moves
	copied      bool
}

// moveWithResources moves the file or folder at rel of src into the folder dir
// of dst with all that belongs to it, as relocate does.
func (a *App) moveWithResources(src *space.Space, rel string, dst *space.Space, dir string) (to string, copied bool, err error) {
	went, err := a.relocateInto(src, rel, dst, dir)
	if len(went.disk) > 0 {
		to = went.disk[0].To
	}
	return to, went.copied, err
}

func (a *App) relocateInto(src *space.Space, rel string, dst *space.Space, dir string) (relocated, error) {
	if records := vault.RecordsDir(rel); src == dst && records != "" && within(dir, records) {
		return relocated{}, errors.New(i18n.T("数据库不能移到存放自己记录的文件夹里。"))
	}
	return a.relocate(src, rel, dst, func(root, rel string) (string, bool, error) {
		if src.ID == dst.ID {
			to, err := vault.Move(root, rel, dir)
			return to, false, err
		}
		return vault.MoveTo(root, rel, dst.Root, dir)
	})
}

// relocate keeps pictures, covers, undo states and snapshots with their
// documents as move takes the file or folder at rel of src into dst. Shared
// source images are copied, never removed. File moves are rolled back if a
// resource cannot be published; originals on another disk remain untouched
// until the caller trashes them after this function succeeds.
func (a *App) relocate(src *space.Space, rel string, dst *space.Space, move func(root, rel string) (to string, copied bool, err error)) (went relocated, err error) {
	if dst.IsExternal() {
		return went, errors.New(i18n.T("外部空间只记录文件，不能作为移动目标。"))
	}
	if !a.flushIn(src, append(recordNames(src, rel), rel)...) {
		return went, errors.New(i18n.T("请先保存文档并解决文件冲突"))
	}
	sourceRoot, sourcePath, err := fileLocation(src, rel)
	if err != nil {
		return went, err
	}
	along := vault.MovesIn(sourceRoot, sourcePath, sourcePath)
	docs, listed, err := a.movingDocuments(src, sourceRoot, along)
	if err != nil {
		return went, err
	}
	names := []string{rel}
	for _, m := range along[1:] {
		names = append(names, m.From)
	}
	if src.IsExternal() {
		names = names[:1]
		for _, d := range docs {
			if d.rel != rel {
				names = append(names, d.rel)
			}
		}
	}
	sectionTargets := map[*movingDocument]map[string]place{}
	for _, doc := range docs {
		for raw := range doc.urls {
			if sp, target, _, err := a.resolveNoteSection(&document{space: listed, rel: doc.rel}, raw); err == nil {
				if sectionTargets[doc] == nil {
					sectionTargets[doc] = map[string]place{}
				}
				sectionTargets[doc][raw] = place{sp.ID, target}
			}
		}
	}
	oldExclusiveAssets, oldExclusiveAssetsFull, hasExclusiveAssets := vault.ExclusiveDocAssets(sourceRoot, sourcePath)
	// Other documents cannot follow attachments to another space.
	shared := hasExclusiveAssets && src.ID != dst.ID && a.hasOtherDocRefsUnderDir(src, sourcePath, oldExclusiveAssetsFull)
	hasExclusiveAssets = hasExclusiveAssets && !shared
	var oldExclusiveSubdirFull string
	hasExclusiveSubdir := false
	if !hasExclusiveAssets && !shared && vault.IsDocument(sourcePath) {
		if _, af, ok := vault.ExclusiveDocSubdirAssets(sourceRoot, sourcePath, attachmentAssetsName(src)); ok && !a.hasOtherDocRefsUnderDir(src, sourcePath, af) {
			hasExclusiveSubdir = true
			oldExclusiveSubdirFull = af
		}
	}
	exclusive := func(file string) bool {
		return hasExclusiveAssets && strings.HasPrefix(file, oldExclusiveAssetsFull+string(filepath.Separator)) ||
			hasExclusiveSubdir && strings.HasPrefix(file, oldExclusiveSubdirFull+string(filepath.Separator))
	}
	for _, name := range names {
		a.releasePDFHandles(listed, name)
	}
	reopen := func() {
		for _, name := range names {
			a.reopenResidentPDFs(listed, name)
		}
	}
	to, copied, err := move(sourceRoot, sourcePath)
	if err != nil {
		reopen()
		return went, err
	}
	went = relocated{disk: vault.MovesOf(sourcePath, to)[:len(along)], copied: copied}
	for _, d := range docs {
		d.to, _ = went.disk.Path(d.disk)
	}
	if went.named = went.disk; src.IsExternal() {
		went.named = vault.Moves{{From: rel, To: to}}
		for _, d := range docs {
			if d.rel != rel {
				went.named = append(went.named, vault.Moved{From: d.rel, To: d.to})
			}
		}
	}
	if to == rel && src.Root == dst.Root {
		reopen()
		return went, nil
	}
	var created []string
	var rewritten []*movingDocument
	defer func() {
		if err == nil {
			return
		}
		// Restore only files written by this operation before moving back.
		for _, d := range rewritten {
			if restoreErr := vault.Write(dst.Root, d.to, d.original); restoreErr != nil {
				err = errors.Join(err, fmt.Errorf(i18n.T("恢复原文：%w"), restoreErr))
			}
		}
		for _, p := range created {
			_ = os.Remove(p)
		}
		for _, m := range went.disk {
			old, _ := vault.Resolve(sourceRoot, m.From)
			moved, _ := vault.Resolve(dst.Root, m.To)
			if copied {
				// This is an unpublished copy; the user's original still exists.
				_ = os.RemoveAll(moved)
			} else if _, statErr := os.Lstat(old); !errors.Is(statErr, fs.ErrNotExist) {
				err = errors.Join(err, errors.New(i18n.T("原位置已被占用，文档仍保留在目标位置")))
			} else if rollbackErr := os.Rename(moved, old); rollbackErr != nil {
				err = errors.Join(err, fmt.Errorf(i18n.T("移回原位置：%w"), rollbackErr))
			}
		}
		reopen()
	}()
	var migratedFromExclusive []string
	var attached vault.Moves // attachments that went along with their document
	moved := newMovedFiles(src, sourceRoot, dst, dst.Root, went.disk)
	for _, d := range docs {
		target := d.to
		copies := map[string]string{} // of files that stay in the other space
		targetDir := path.Dir(target)
		for old := range d.urls {
			if _, _, section := wiki.ParseSectionRef(old); section {
				if source, ok := sectionTargets[d][old]; ok {
					sp, targetRel := a.state.Get(source.space), source.rel
					if now, ok := went.named.Path(targetRel); ok && sp == src {
						sp, targetRel = dst, now
					}
					d.urls[old] = noteSectionURL(old, sp, targetRel, dst)
				}
				continue
			}
			oldBase, oldFrag, hasFrag := strings.Cut(old, "#")
			was, way, found := moved.find(d.disk, old, true)
			_, along := moved.went(was)
			follows := along && way != fromDocument // it has no need of a copy
			if vault.IsWhiteboard(oldBase) || vault.IsPDF(oldBase) || vault.IsBook(oldBase) {
				clean := strings.TrimPrefix(path.Clean(unescapeImagePath(oldBase)), "/")
				follows = follows || !underAssetsOrAttachmentFolder(clean, attachmentFolder(src), attachmentAssetsName(src)) && !exclusive(filepath.Join(sourceRoot, filepath.FromSlash(was)))
			}
			if follows {
				if next, ok := moved.image(d.disk, target, old); ok {
					d.urls[old] = next
					continue
				}
			}
			file, resolveErr := resolveSpaceImage(listed, d.rel, oldBase)
			if found {
				// The files are at their new places now, and another one can
				// have the same name.
				file, resolveErr = filepath.Join(sourceRoot, filepath.FromSlash(was)), nil
			}
			if resolveErr != nil {
				continue
			}
			asset, relErr := filepath.Rel(sourceRoot, file)
			if relErr != nil {
				return went, relErr
			}
			asset = filepath.ToSlash(asset)
			// Whether the picture belongs to the space's attachment folder,
			// and where it ends up: pictures inside a moved folder already
			// live at its new path, the others stay put.
			inFolder := underAttachmentFolder(asset, attachmentFolder(src))
			destRel := asset
			if now, ok := went.disk.Path(asset); ok && !copied {
				destRel = now
				file, resolveErr = vault.Resolve(dst.Root, destRel)
				if resolveErr != nil {
					return went, resolveErr
				}
			}
			data, readErr := os.ReadFile(file)
			if errors.Is(readErr, fs.ErrNotExist) {
				continue
			} // an already missing picture stays missing
			if readErr != nil {
				return went, readErr
			}
			var newURL string
			switch {
			case src.ID == dst.ID && inFolder:
				// An attachment of a space with an attachment folder stays
				// in it; only the URL follows the document's new directory,
				// so nothing is copied twice.
				newURL = docRelativeURL(targetDir, destRel)
			default:
				fileRel, made, copiedURL, _, copyErr := copyDocAssetForRelocate(src, dst, d.rel, targetDir, target, oldBase, asset, data)
				if copyErr != nil {
					return went, copyErr
				}
				if made != "" {
					created = append(created, made)
				}
				if exclusive(file) {
					migratedFromExclusive = append(migratedFromExclusive, file)
					attached = append(attached, vault.Moved{From: asset, To: fileRel})
				}
				if src.ID != dst.ID {
					copies[asset] = fileRel
				}
				newURL = copiedURL
			}
			if hasFrag {
				newURL += "#" + oldFrag
			}
			d.urls[old] = newURL
		}
		d.followLinks(target, src.ID == dst.ID, func(file string) (string, bool) {
			if now, ok := went.disk.Path(file); ok {
				return now, true
			}
			now, ok := copies[file]
			return now, ok
		})
		if len(d.urls) == 0 {
			continue
		}
		for _, cover := range d.covers {
			validCover(target, cover, d.urls)
		}
		// The sync or Git may have written the document since it was read.
		changed, rewriteErr := vault.Rewrite(dst.Root, target, func(text string) (string, error) {
			d.original = text
			return relocateText(d.rel, text, d.urls)
		})
		if rewriteErr != nil {
			return went, rewriteErr
		}
		if changed {
			rewritten = append(rewritten, d)
		}
	}
	// Publish discussions before the move becomes visible to the app. Only
	// unwind files that this operation created, even on a partial folder move.
	if !src.IsExternal() && src.ID != dst.ID {
		var transferred []*movingDocument
		defer func() {
			if err == nil {
				return
			}
			for _, d := range transferred {
				if copied {
					err = errors.Join(err, comments.DeleteDoc(dst.Root, d.to))
				} else {
					err = errors.Join(err, comments.RenameDoc(dst.Root, d.to, src.Root, d.rel))
				}
			}
		}()
		for _, d := range docs {
			created, transferErr := comments.TransferDoc(src.Root, d.rel, dst.Root, d.to, copied)
			if transferErr != nil {
				return went, transferErr
			}
			if created {
				transferred = append(transferred, d)
			}
		}
	}
	versions := map[string]map[string]string{}
	for _, d := range docs {
		if versions[d.rel], err = d.relocatedVersions(); err != nil {
			return went, err
		}
	}
	for _, m := range went.named {
		err = history.CopyTo(a.historyRoot(src), m.From, a.historyRoot(dst), m.To, func(name, text string) (string, error) {
			if now, ok := versions[name][text]; ok {
				return now, nil
			}
			for _, d := range docs {
				if d.rel == name {
					return relocateText(name, text, d.urls)
				}
			}
			return text, nil
		})
		if err != nil {
			return went, err
		}
	}
	for _, d := range docs {
		if d.live == nil {
			continue
		}
		if d.live.isWhiteboard() || d.live.isPDF() || d.live.isBook() || d.live.isMDZ() || d.live.isDatabase() {
			continue
		}
		d.live.ed.RelocateImages(d.urls)
		d.live.ed.RelocateLinks(d.urls)
		// Else another program changed the file since the document was read, and
		// the next look at the disk is to find that.
		if d.live.diskText == d.original {
			d.live.diskText, _ = relocateText(d.rel, d.original, d.urls)
		}
		d.live.baseline, _ = d.live.ed.Committed().Digest()
		d.live.rememberBaseline(d.live.ed.Committed())
		if d.live.source {
			d.live.refreshSourceFromModel()
		}
	}
	for _, m := range went.named {
		if cleanupErr := history.Forget(a.historyRoot(src), m.From); cleanupErr != nil {
			a.notify("文档和历史已移动；原位置的历史副本未能清理。%v", cleanupErr)
		}
	}
	if !copied && hasExclusiveAssets {
		for _, name := range finishMovedExclusiveDocAssets(oldExclusiveAssetsFull, dst.Root, to, attachmentFolder(dst) == "" && !besideDocSubdirAssets(dst), migratedFromExclusive) {
			attached = append(attached, vault.Moved{From: path.Join(oldExclusiveAssets, name), To: path.Join(vault.DocAssetsRel(to), name)})
		}
	}
	if !copied && hasExclusiveSubdir {
		finishMovedExclusiveDocSubdirAssets(oldExclusiveSubdirFull, migratedFromExclusive)
	}
	a.invalidateResolvedImages()
	if !copied && src.ID == dst.ID {
		a.relinkAttached(src, attached, went.named)
	}
	for _, m := range went.named {
		a.relinkNoteSectionFiles(noteSectionMove{src, dst, m.From, m.To}, true)
	}
	return went, nil
}

// movingDocuments reads the documents in what is to move from below root, and
// returns the space that lists them all: sp itself, or for an external
// database a copy of it, as the records may not be in the list of sp.
func (a *App) movingDocuments(sp *space.Space, root string, moves vault.Moves) ([]*movingDocument, *space.Space, error) {
	name := func(disk string) string { return disk }
	if sp.IsExternal() {
		listed := *sp
		listed.ExternalFiles, listed.TemporaryExternal = maps.Clone(sp.ExternalFiles), maps.Clone(sp.TemporaryExternal)
		sp = &listed
		name = func(disk string) string {
			return sp.AddExternalTemporary(filepath.Join(root, filepath.FromSlash(disk)))
		}
	}
	var docs []*movingDocument
	for _, m := range moves {
		file, err := vault.Resolve(root, m.From)
		if err != nil {
			return nil, nil, err
		}
		info, err := os.Stat(file)
		if err != nil {
			return nil, nil, err
		}
		paths := []vault.Doc{{Path: m.From}}
		if info.IsDir() {
			if paths, err = vault.List(file); err != nil {
				return nil, nil, err
			}
			for i := range paths {
				paths[i].Path = path.Join(m.From, paths[i].Path)
			}
		}
		for _, p := range paths {
			if !vault.IsDocument(p.Path) {
				continue
			}
			d, err := a.movingDocument(sp, name(p.Path))
			if err != nil {
				return nil, nil, err
			}
			d.disk = p.Path
			docs = append(docs, d)
		}
	}
	return docs, sp, nil
}

func (a *App) movingDocument(sp *space.Space, rel string) (*movingDocument, error) {
	d := &movingDocument{rel: rel, urls: map[string]string{}, live: a.residentDocument(sp.ID, rel)}
	if d.live != nil {
		d.live.waitAsyncSave()
		if d.live.sourceHasPendingEdits() {
			d.live.syncSourceToModel()
		}
	}
	if vault.IsPDF(rel) || vault.IsBook(rel) || vault.IsMDZ(rel) {
		return d, nil
	}
	text, err := readFile(sp, rel)
	if err != nil {
		return nil, err
	}
	d.original = text
	if vault.IsWhiteboard(rel) || vault.IsDatabase(rel) {
		return d, nil
	}
	doc, err := imageDocument(rel, text)
	if err != nil {
		return nil, err
	}
	d.collect(a, sp, addressesIn(doc))
	if d.live != nil {
		for _, url := range d.live.ed.ImageURLs() {
			d.urls[url] = url
		}
		for _, url := range d.live.ed.LinkURLs() {
			d.collectLink(a, sp, url)
		}
		d.covers = append(d.covers, d.live.ed.Doc.Cover)
	}
	histRoot := a.historyRoot(sp)
	versions, err := history.List(histRoot, rel)
	if err != nil {
		return nil, err
	}
	for _, v := range versions {
		text, err := history.Read(histRoot, rel, v)
		if err != nil {
			return nil, err
		}
		d.versions = append(d.versions, text)
	}
	found, errs := make([]addresses, len(versions)), make([]error, len(versions))
	inParallel(len(versions), func(i int) {
		doc, err := imageDocument(rel, d.versions[i])
		if errs[i] = err; err == nil {
			found[i] = addressesIn(doc)
		}
	})
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	for _, in := range found {
		d.collect(a, sp, in)
	}
	return d, nil
}

// addresses are those in a document, each once. A long document takes fifty
// times the memory of its text, so not all versions of one can be kept.
type addresses struct {
	images, links []string
	cover         string
}

func addressesIn(doc *model.Document) addresses {
	once := func(all *[]string) func(string) string {
		seen := map[string]bool{}
		return func(url string) string {
			if !seen[url] {
				seen[url] = true
				*all = append(*all, strings.Clone(url))
			}
			return url
		}
	}
	in := addresses{cover: strings.Clone(doc.Cover)}
	doc.MapImages(once(&in.images))
	doc.MapLinks(once(&in.links))
	return in
}

func (d *movingDocument) collect(a *App, sp *space.Space, in addresses) {
	for _, url := range in.images {
		d.urls[url] = url
	}
	for _, url := range in.links {
		d.collectLink(a, sp, url)
	}
	d.covers = append(d.covers, in.cover)
}

// inParallel calls do for each number below n, up to eight at a time: a
// document can have a hundred long versions, and the window waits for them.
func inParallel(n int, do func(i int)) {
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(n, runtime.GOMAXPROCS(0), 8) {
		wg.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				do(i)
			}
		})
	}
	wg.Wait()
}

// relocatedVersions gives the texts in the history of d with the addresses that
// they have after the move.
func (d *movingDocument) relocatedVersions() (map[string]string, error) {
	texts, errs := make([]string, len(d.versions)), make([]error, len(d.versions))
	inParallel(len(texts), func(i int) { texts[i], errs[i] = relocateText(d.rel, d.versions[i], d.urls) })
	are := map[string]string{}
	for i, text := range texts {
		are[d.versions[i]] = text
	}
	return are, errors.Join(errs...)
}

func imageDocument(rel, text string) (*model.Document, error) {
	if vault.IsWhiteboard(rel) || vault.IsPDF(rel) || vault.IsBook(rel) || vault.IsMDZ(rel) {
		return model.New(), nil
	}
	if vault.IsMarkdown(rel) {
		if strings.HasPrefix(strings.TrimSpace(text), "{") {
			if doc, err := model.Decode(text); err == nil {
				return doc, nil
			}
		}
		return editor.ImportMarkdown(text), nil
	}
	return model.Decode(text)
}

func relocateText(rel, text string, urls map[string]string) (string, error) {
	if vault.IsWhiteboard(rel) || vault.IsPDF(rel) || vault.IsBook(rel) || vault.IsMDZ(rel) || vault.IsDatabase(rel) {
		return text, nil
	}
	changed := false
	for old, newURL := range urls {
		changed = changed || old != newURL
	}
	if !changed {
		return text, nil
	}
	mapURLs := func(doc *model.Document) {
		doc.MapImages(func(url string) string {
			if to, ok := urls[url]; ok {
				return to
			}
			return url
		})
		doc.MapLinks(func(url string) string {
			if to, ok := urls[url]; ok {
				return to
			}
			return url
		})
		doc.ImportSource = editor.RelocateSource(doc.ImportSource, urls, urls)
	}
	if vault.IsMarkdown(rel) {
		if strings.HasPrefix(strings.TrimSpace(text), "{") {
			if doc, err := model.Decode(text); err == nil {
				mapURLs(doc)
				return doc.EncodeFile()
			}
		}
		doc := editor.ImportMarkdown(text)
		mapURLs(doc)
		if err := doc.Validate(); err != nil {
			return "", err
		}
		return editor.ExportMarkdown(doc), nil
	}
	doc, err := model.Decode(text)
	if err != nil {
		return "", err
	}
	mapURLs(doc)
	return doc.EncodeFile()
}

// publishCopy copies data into the folder destDir of root at the document
// relative path the address original names, or, when that is taken by other
// content or escapes the space, under a numbered name — inside destDir
// itself when it is an attachment folder, in its assets folder otherwise.
// It returns the space-relative file location, the file it created (empty
// when the file was already there with the same content) and whether the
// first candidate was used.
func publishCopy(root, destDir, original string, data []byte, folderMode bool) (fileRel, made string, firstUsed bool, err error) {
	return publishCopyIn(root, destDir, original, assetsDir, data, folderMode)
}

func publishCopyIn(root, destDir, original, assetsFolderName string, data []byte, folderMode bool) (fileRel, made string, firstUsed bool, err error) {
	if assetsFolderName == "" {
		assetsFolderName = assetsDir
	}
	decoded := unescapeImagePath(original)
	// Inside an attachment folder the copy keeps the name the URL points
	// at, minus parent segments: ../top.png names the space's root of the
	// old arrangement, and the copy belongs at the folder's top, never
	// outside it.
	cleaned := path.Clean(decoded)
	if folderMode {
		for strings.HasPrefix(cleaned, "../") {
			cleaned = cleaned[len("../"):]
		}
		if cleaned == ".." {
			cleaned = "."
		}
	}
	ext := vault.FileExt(decoded)
	stem := strings.TrimSuffix(assetName(path.Base(decoded)), ext)
	numbered := func(i int) string {
		name := fmt.Sprintf("%s-%d%s", stem, i, ext)
		if folderMode {
			return path.Join(destDir, name)
		}
		return path.Join(destDir, assetsFolderName, name)
	}
	for i := 0; ; i++ {
		rel := numbered(i)
		if i == 0 && cleaned != "." && cleaned != "" {
			rel = path.Join(destDir, cleaned)
		}
		full, resErr := vault.Resolve(root, rel)
		if resErr != nil {
			if i == 0 {
				// Parent references may have been readable outside the
				// source Space. Copy them into the destination, never
				// outside it.
				continue
			}
			return "", "", false, resErr
		}
		old, readErr := os.ReadFile(full)
		if readErr == nil {
			if bytes.Equal(old, data) {
				return rel, "", i == 0, nil
			}
			continue
		}
		if !errors.Is(readErr, fs.ErrNotExist) {
			return "", "", false, readErr
		}
		if err := fsutil.CreateFileAtomic(full, data, 0o644); errors.Is(err, fs.ErrExist) {
			continue
		} else if err != nil {
			return "", "", false, err
		}
		return rel, full, i == 0, nil
	}
}

func underAssetsOrAttachmentFolder(clean, folder string, assetsName ...string) bool {
	if underAttachmentFolder(clean, folder) {
		return true
	}
	clean = path.Clean(strings.ReplaceAll(clean, `\`, "/"))
	seg, _, _ := strings.Cut(clean, "/")
	custom := ""
	if len(assetsName) > 0 {
		custom = assetsName[0]
	}
	return vault.IsAssetsDirNameWith(seg, custom)
}

func stripLeadingAssetsSegment(clean string) (string, bool) {
	return stripLeadingAssetsSegmentWith(clean, "")
}

func stripLeadingAssetsSegmentWith(clean, assetsName string) (string, bool) {
	if seg, rest, ok := strings.Cut(clean, "/"); ok && vault.IsAssetsDirNameWith(seg, assetsName) && rest != "" && rest != "." {
		return rest, true
	}
	return clean, false
}

func hasSubdirAssetsPrefix(clean, assetsName, docRel string) bool {
	sub := vault.DocAssetSubdirName(docRel)
	if sub == "" {
		return false
	}
	seg1, rest1, ok := strings.Cut(clean, "/")
	if !ok || !vault.IsAssetsDirNameWith(seg1, assetsName) {
		return false
	}
	seg2, rest2, ok2 := strings.Cut(rest1, "/")
	return ok2 && rest2 != "" && rest2 != "." && strings.EqualFold(seg2, sub)
}

func stripLeadingDocAssetsPrefix(clean, assetsName, docRel string) (string, bool) {
	if sub := vault.DocAssetSubdirName(docRel); sub != "" {
		if seg1, rest1, ok := strings.Cut(clean, "/"); ok && vault.IsAssetsDirNameWith(seg1, assetsName) {
			if seg2, rest2, ok2 := strings.Cut(rest1, "/"); ok2 && rest2 != "" && rest2 != "." && strings.EqualFold(seg2, sub) {
				return rest2, true
			}
		}
	}
	return stripLeadingAssetsSegmentWith(clean, assetsName)
}

func copyDocAssetForRelocate(src, dst *space.Space, srcDocRel, targetDir, targetRel, oldBase, asset string, data []byte) (fileRel, made, newURL, coverURL string, err error) {
	srcAssetsName := attachmentAssetsName(src)
	dstAssetsName := attachmentAssetsName(dst)
	cleanRel := path.Clean(strings.ReplaceAll(unescapeImagePath(oldBase), `\`, "/"))
	fromDocAssets := firstPathSegEqualFold(cleanRel, vault.DocAssetsDirName(srcDocRel))
	fromSubdirAssets := hasSubdirAssetsPrefix(cleanRel, srcAssetsName, srcDocRel)

	if folder := attachmentFolder(dst); folder != "" {
		dest := resolveDocAssetDest(dst, targetDir, targetRel)
		clean := cleanRel
		for strings.HasPrefix(clean, "../") {
			clean = strings.TrimPrefix(clean, "../")
		}
		orig := clean
		switch {
		case dst.DocSubdirAssets:
			if rest, stripped := stripLeadingDocAssetsPrefix(clean, srcAssetsName, srcDocRel); stripped {
				orig = rest
			} else if attachmentFolder(src) != "" && attachmentFolder(src) != "." && strings.HasPrefix(asset, attachmentFolder(src)+"/") {
				rem := strings.TrimPrefix(asset, attachmentFolder(src)+"/")
				if src.DocSubdirAssets {
					if _, after, ok := strings.Cut(rem, "/"); ok && after != "" {
						rem = after
					}
				}
				orig = rem
			} else {
				orig = path.Base(clean)
			}
		case attachmentFolder(src) != "" && attachmentFolder(src) != "." && strings.HasPrefix(asset, attachmentFolder(src)+"/"):
			orig = strings.TrimPrefix(asset, attachmentFolder(src)+"/")
		default:
			if rest, stripped := stripLeadingAssetsSegmentWith(clean, srcAssetsName); stripped {
				orig = rest
			}
		}
		fileRel, made, _, copyErr := publishCopyIn(dst.Root, dest.writeDir, escapeImagePath(orig), assetsDir, data, true)
		if copyErr != nil {
			return "", "", "", "", copyErr
		}
		return fileRel, made, docRelativeURL(targetDir, fileRel), escapeImagePath(fileRel), nil
	}

	destAssetsName := dstAssetsName
	orig := oldBase
	rebasedOrig := dstAssetsName != "assets" || srcAssetsName != dstAssetsName || fromSubdirAssets
	switch {
	case perDocAssets(dst) || fromDocAssets:
		destAssetsName = vault.DocAssetsDirName(targetRel)
		rest := path.Base(cleanRel)
		if r, stripped := stripLeadingDocAssetsPrefix(cleanRel, srcAssetsName, srcDocRel); stripped {
			rest = r
		}
		orig = escapeImagePath(path.Join(destAssetsName, rest))
	case besideDocSubdirAssets(dst):
		destAssetsName = vault.DocSubdirAssetsDirName(targetRel, dstAssetsName)
		rest := path.Base(cleanRel)
		if r, stripped := stripLeadingDocAssetsPrefix(cleanRel, srcAssetsName, srcDocRel); stripped {
			rest = r
		}
		orig = escapeImagePath(path.Join(destAssetsName, rest))
	default:
		if rebasedOrig || !strings.HasPrefix(cleanRel, dstAssetsName+"/") {
			if r, stripped := stripLeadingDocAssetsPrefix(cleanRel, srcAssetsName, srcDocRel); stripped {
				orig = escapeImagePath(path.Join(destAssetsName, r))
			} else if dstAssetsName != "assets" {
				orig = escapeImagePath(path.Join(destAssetsName, path.Base(cleanRel)))
			}
		}
	}
	fileRel, made, firstUsed, copyErr := publishCopyIn(dst.Root, targetDir, orig, destAssetsName, data, false)
	if copyErr != nil {
		return "", "", "", "", copyErr
	}
	if firstUsed {
		newURL = orig
	} else {
		newURL = escapeImagePath(path.Join(destAssetsName, path.Base(fileRel)))
	}
	return fileRel, made, newURL, newURL, nil
}

func firstPathSegEqualFold(clean, want string) bool {
	if clean == "" || want == "" {
		return false
	}
	seg, rest, ok := strings.Cut(clean, "/")
	return ok && rest != "" && strings.EqualFold(seg, want)
}

func finishMovedExclusiveDocSubdirAssets(oldSubdirFull string, migrated []string) {
	for _, f := range migrated {
		_ = os.Remove(f)
	}
	if entries, err := os.ReadDir(oldSubdirFull); err == nil && len(entries) == 0 {
		if os.Remove(oldSubdirFull) == nil {
			parent := filepath.Dir(oldSubdirFull)
			if pEntries, pErr := os.ReadDir(parent); pErr == nil && len(pEntries) == 0 {
				_ = os.Remove(parent)
			}
		}
	}
}

// finishMovedExclusiveDocAssets clears the folder of a document that moved, and
// returns the names of files that it moved to the new one. The document does not
// name these.
func finishMovedExclusiveDocAssets(oldAssetsFull, dstRoot, dstDocRel string, keepBesideDoc bool, migrated []string) (names []string) {
	for _, f := range migrated {
		_ = os.Remove(f)
	}
	if keepBesideDoc && vault.IsDocument(dstDocRel) {
		if dstAssetsFull, err := vault.Resolve(dstRoot, vault.DocAssetsRel(dstDocRel)); err == nil && dstAssetsFull != oldAssetsFull {
			if entries, rErr := os.ReadDir(oldAssetsFull); rErr == nil {
				for _, e := range entries {
					if e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
						continue
					}
					srcFile := filepath.Join(oldAssetsFull, e.Name())
					dstFile := filepath.Join(dstAssetsFull, e.Name())
					if _, stErr := os.Lstat(dstFile); errors.Is(stErr, fs.ErrNotExist) {
						if mkErr := os.MkdirAll(dstAssetsFull, 0o755); mkErr == nil && os.Rename(srcFile, dstFile) == nil {
							names = append(names, e.Name())
						}
					}
				}
			}
		}
	}
	if entries, err := os.ReadDir(oldAssetsFull); err == nil && len(entries) == 0 {
		_ = os.Remove(oldAssetsFull)
	}
	return names
}

// inNewFolder returns the path below its new folder of the attachment name of
// a document: the same when the whole folder went (files is nil), else where
// files has it, and "" for one that did not go along.
func inNewFolder(files map[string]string, name string) string {
	if files == nil {
		return name
	}
	if to, ok := files[name]; ok {
		return to
	}
	for file, to := range files {
		if strings.EqualFold(file, name) {
			return to
		}
	}
	return ""
}

// removeEmptyFolders removes the folder dir and those in it, as far as there
// is nothing left in them.
func removeEmptyFolders(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() {
			removeEmptyFolders(filepath.Join(dir, e.Name()))
		}
	}
	_ = os.Remove(dir)
}

// renameWithResources renames rel to name in sp and, when rel is a document
// with an exclusive sibling "<oldStem>.assets", "<assets>/<oldStem>", or
// space-level "<folder>/<oldSub>" directory, renames/merges that directory and
// rebases image, cover, history, and live editor references accordingly. Other
// documents that name files in that directory follow.
func (a *App) renameWithResources(sp *space.Space, rel, name string) (to string, err error) {
	if records := recordNames(sp, rel); len(records) > 0 {
		for _, name := range records {
			a.releasePDFHandles(sp, name)
		}
		defer func() {
			if err == nil && to != rel && !sp.IsExternal() {
				return // moved follows the folder
			}
			for _, d := range a.residentDocuments() {
				if d.space == sp && slices.ContainsFunc(records, func(name string) bool { return within(d.rel, name) }) {
					d.syncMovedPath()
				}
			}
		}()
	}
	if sp == nil || sp.IsExternal() || !vault.IsDocument(rel) {
		return renameFile(sp, rel, name)
	}
	aname := attachmentAssetsName(sp)
	oldAssetsRel, oldAssetsFull, hasExclusiveDot := vault.ExclusiveDocAssets(sp.Root, rel)
	var oldSubdirRel, oldSubdirFull string
	hasExclusiveSubdir := false
	if !hasExclusiveDot {
		if ar, af, ok := vault.ExclusiveDocSubdirAssets(sp.Root, rel, aname); ok && !a.hasOtherDocRefsUnderDir(sp, rel, af) {
			hasExclusiveSubdir = true
			oldSubdirRel, oldSubdirFull = ar, af
		}
	}
	var oldSpaceSub, oldSpaceSubFull string
	hasSpaceFolderSub := false
	folder := attachmentFolder(sp)
	if !hasExclusiveDot && !hasExclusiveSubdir && folder != "" && sp.DocSubdirAssets {
		var urls []string
		if live := a.residentDocument(sp.ID, rel); live != nil && !live.isWhiteboard() && !live.isPDF() && !live.isBook() && !live.isMDZ() && !live.isDatabase() {
			urls = append(urls, live.ed.ImageURLs()...)
		}
		if txt, rErr := vault.Read(sp.Root, rel); rErr == nil {
			if doc, dErr := imageDocument(rel, txt); dErr == nil {
				doc.MapImages(func(u string) string {
					urls = append(urls, u)
					return u
				})
			}
		}
		if candSub := a.findExclusiveSpaceSubdir(sp, rel, folder, urls); candSub != "" {
			if af, rErr := vault.Resolve(sp.Root, path.Join(folder, candSub)); rErr == nil {
				if afi, stErr := os.Lstat(af); stErr == nil && afi.IsDir() && !a.hasOtherDocRefsUnderDir(sp, rel, af) {
					hasSpaceFolderSub = true
					oldSpaceSub = candSub
					oldSpaceSubFull = af
				}
			}
		}
	}

	to, err = renameFile(sp, rel, name)
	if err != nil || to == rel || vault.Title(rel) == vault.Title(to) {
		return to, err
	}
	if !hasExclusiveDot && !hasExclusiveSubdir && !hasSpaceFolderSub {
		return to, nil
	}

	var oldRel, oldFull, newRel, newDirForPublish string
	var publishFolderMode bool
	var mapOne func(raw string, entryMap map[string]string) string

	switch {
	case hasExclusiveDot:
		oldRel, oldFull = oldAssetsRel, oldAssetsFull
		oldAssetsDir := vault.DocAssetsDirName(rel)
		newAssetsDir := vault.DocAssetsDirName(to)
		newRel = vault.DocAssetsRel(to)
		newDirForPublish = newAssetsDir
		mapOne = func(raw string, entryMap map[string]string) string {
			if _, _, section := wiki.ParseSectionRef(raw); section {
				return raw
			}
			base, frag, hasFrag := strings.Cut(raw, "#")
			clean := path.Clean(strings.ReplaceAll(unescapeImagePath(base), `\`, "/"))
			if !firstPathSegEqualFold(clean, oldAssetsDir) {
				return raw
			}
			_, rest, _ := strings.Cut(clean, "/")
			if rest = inNewFolder(entryMap, rest); rest == "" {
				return raw
			}
			next := escapeImagePath(path.Join(newAssetsDir, rest))
			if hasFrag {
				next += "#" + frag
			}
			return next
		}
	case hasExclusiveSubdir:
		oldRel, oldFull = oldSubdirRel, oldSubdirFull
		oldPrefix := vault.DocSubdirAssetsDirName(rel, aname)
		newPrefix := vault.DocSubdirAssetsDirName(to, aname)
		newRel = vault.DocSubdirAssetsRel(to, aname)
		newDirForPublish = newPrefix
		mapOne = func(raw string, entryMap map[string]string) string {
			if _, _, section := wiki.ParseSectionRef(raw); section {
				return raw
			}
			base, frag, hasFrag := strings.Cut(raw, "#")
			clean := path.Clean(strings.ReplaceAll(unescapeImagePath(base), `\`, "/"))
			if !strings.HasPrefix(strings.ToLower(clean), strings.ToLower(oldPrefix+"/")) {
				return raw
			}
			rest := clean[len(oldPrefix)+1:]
			if rest == "" || rest == "." {
				return raw
			}
			if rest = inNewFolder(entryMap, rest); rest == "" {
				return raw
			}
			next := escapeImagePath(path.Join(newPrefix, rest))
			if hasFrag {
				next += "#" + frag
			}
			return next
		}
	case hasSpaceFolderSub:
		newSub := spaceDocSubdirName(sp.Root, folder, to)
		if newSub == "" || newSub == oldSpaceSub {
			return to, nil
		}
		oldFull = oldSpaceSubFull
		oldSpaceRel := path.Join(folder, oldSpaceSub)
		oldRel = oldSpaceRel
		newRel = path.Join(folder, newSub)
		newDirForPublish = newRel
		publishFolderMode = true
		oldDocDir := parentDir(rel)
		newDocDir := parentDir(to)
		mapOne = func(raw string, entryMap map[string]string) string {
			if _, _, section := wiki.ParseSectionRef(raw); section {
				return raw
			}
			base, frag, hasFrag := strings.Cut(raw, "#")
			clean := path.Clean(strings.ReplaceAll(unescapeImagePath(base), `\`, "/"))
			candRel := path.Clean(path.Join(oldDocDir, clean))
			if !strings.HasPrefix(strings.ToLower(candRel), strings.ToLower(oldSpaceRel+"/")) {
				return raw
			}
			rest := candRel[len(oldSpaceRel)+1:]
			if rest == "" || rest == "." {
				return raw
			}
			if rest = inNewFolder(entryMap, rest); rest == "" {
				return raw
			}
			next := docRelativeURL(newDocDir, path.Join(newRel, rest))
			if hasFrag {
				next += "#" + frag
			}
			return next
		}
	}

	newAssetsFull, rErr := vault.Resolve(sp.Root, newRel)
	if rErr != nil {
		return to, nil
	}

	var entryMap map[string]string // where files went that go into a folder that is there
	renamedAssets := false
	var sources, copies []string // of the files that go into a folder that is there
	putBack := func() error {
		for _, f := range copies {
			_ = os.Remove(f)
		}
		return nil
	}
	ofi, _ := os.Lstat(oldFull)
	nfi, stErr := os.Lstat(newAssetsFull)
	// Where case does not matter, a name in another case is the same folder.
	if errors.Is(stErr, fs.ErrNotExist) || stErr == nil && os.SameFile(ofi, nfi) {
		if mvErr := os.Rename(oldFull, newAssetsFull); mvErr == nil {
			a.markSelfWrite(newAssetsFull)
			renamedAssets = true
			putBack = func() error {
				a.markSelfWrite(oldFull)
				return os.Rename(newAssetsFull, oldFull)
			}
		}
	} else if stErr == nil && nfi.IsDir() {
		renamedAssets = true
		entryMap = map[string]string{}
		_ = filepath.WalkDir(oldFull, func(srcFile string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return nil
			}
			name, err := filepath.Rel(oldFull, srcFile)
			if err != nil {
				return nil
			}
			name = filepath.ToSlash(name)
			data, err := os.ReadFile(srcFile)
			if err != nil {
				return nil
			}
			destBaseDir := parentDir(to)
			origRel := path.Join(newDirForPublish, name)
			if publishFolderMode {
				destBaseDir = newDirForPublish
				origRel = name
			}
			fileRel, made, _, err := publishCopyIn(sp.Root, destBaseDir, escapeImagePath(origRel), newDirForPublish, data, publishFolderMode)
			if err != nil {
				return nil
			}
			if made != "" {
				a.markSelfWrite(made)
				copies = append(copies, made)
			}
			entryMap[name] = strings.TrimPrefix(fileRel, newRel+"/")
			sources = append(sources, srcFile)
			return nil
		})
	}
	if !renamedAssets {
		return to, nil
	}

	live := a.residentDocument(sp.ID, rel)
	if live != nil {
		live.waitAsyncSave()
		live.syncSourceToModel()
	}

	attached := vault.Moves{{From: oldRel, To: newRel}}
	if entryMap != nil {
		attached = nil
		for name, to := range entryMap {
			attached = append(attached, vault.Moved{From: path.Join(oldRel, name), To: path.Join(newRel, to)})
		}
	}
	moved := newMovedFiles(sp, sp.Root, sp, sp.Root, attached)
	urls := map[string]string{}
	collect := func(links, images []string) {
		// An address can also be from the root of the space.
		maps.Copy(urls, moved.links(rel, to, links))
		maps.Copy(urls, moved.images(rel, to, images))
		for _, u := range append(links, images...) {
			if next := mapOne(u, entryMap); next != u {
				urls[u] = next
			}
		}
	}
	collectFromText := func(text string) {
		if doc, dErr := imageDocument(to, text); dErr == nil {
			var links, images []string
			doc.MapLinks(func(u string) string { links = append(links, u); return u })
			doc.MapImages(func(u string) string { images = append(images, u); return u })
			collect(links, images)
		}
	}

	diskText, err := vault.Read(sp.Root, to)
	known := live != nil && err == nil && live.diskText == diskText // else another program changed it
	if err == nil {
		collectFromText(diskText)
	}
	if live != nil && !live.isWhiteboard() && !live.isPDF() && !live.isBook() && !live.isMDZ() && !live.isDatabase() {
		collect(live.ed.LinkURLs(), live.ed.ImageURLs())
	}
	histRoot := a.historyRoot(sp)
	if versions, hErr := history.List(histRoot, rel); hErr == nil {
		for _, v := range versions {
			if hText, rErr := history.Read(histRoot, rel, v); rErr == nil {
				collectFromText(hText)
			}
		}
	}

	if err == nil && len(urls) > 0 {
		var next string
		var changed bool
		changed, err = vault.Rewrite(sp.Root, to, func(text string) (string, error) {
			known = live != nil && live.diskText == text
			var err error
			diskText = text
			next, err = relocateText(to, text, urls)
			return next, err
		})
		if changed {
			diskText = next
		}
	}
	if err != nil && putBack() == nil {
		return to, nil // with the pictures where its text has them
	}
	for _, f := range sources {
		_ = os.Remove(f)
	}
	removeEmptyFolders(oldFull)

	if len(urls) > 0 {
		_ = history.CopyTo(histRoot, rel, histRoot, to, func(hName, hText string) (string, error) {
			return relocateText(hName, hText, urls)
		})
		_ = history.Forget(histRoot, rel)

		if live != nil && !live.isWhiteboard() && !live.isPDF() && !live.isBook() && !live.isMDZ() && !live.isDatabase() {
			wasClean := err == nil && !live.changed()
			live.ed.RelocateImages(urls)
			live.ed.RelocateLinks(urls)
			if known {
				live.diskText = diskText
			}
			if wasClean {
				live.baseline, _ = live.ed.Committed().Digest()
				live.rememberBaseline(live.ed.Committed())
			}
			live.refreshSourceFromModel()
		}
	}
	a.invalidateResolvedImages()
	a.relinkAttached(sp, attached, vault.Moves{{From: rel, To: to}})
	return to, nil
}

func (a *App) findExclusiveSpaceSubdir(sp *space.Space, docRel, folder string, urls []string) string {
	docDir := parentDir(docRel)
	folderPrefix := ""
	if folder != "." {
		folderPrefix = folder + "/"
	}
	for _, raw := range urls {
		base, _, _ := strings.Cut(raw, "#")
		decoded := strings.ReplaceAll(unescapeImagePath(base), `\`, "/")
		if decoded == "" || isRemoteImageURL(decoded) || strings.HasPrefix(strings.ToLower(decoded), "data:") ||
			path.IsAbs(decoded) || strings.ContainsAny(decoded, `:`+"\x00") {
			continue
		}
		candRel := path.Clean(path.Join(docDir, decoded))
		if candRel == "." || candRel == ".." || strings.HasPrefix(candRel, "../") {
			continue
		}
		rest := candRel
		if folder != "." {
			if !strings.HasPrefix(candRel, folderPrefix) {
				continue
			}
			rest = strings.TrimPrefix(candRel, folderPrefix)
		}
		if seg, tail, ok := strings.Cut(rest, "/"); ok && seg != "" && tail != "" {
			if _, ok := existingFile(sp.Root, candRel); ok {
				return seg
			}
		}
	}
	stem := vault.DocAssetSubdirName(docRel)
	if stem == "" {
		return ""
	}
	if full, err := vault.Resolve(sp.Root, path.Join(folder, stem)); err == nil {
		if fi, stErr := os.Lstat(full); stErr == nil && fi.IsDir() {
			return stem
		}
	}
	return ""
}

func rewriteRestoredDocAssets(root, oldRel, newRel, assetsName, oldAssetsRel string) {
	newAssetsRel := trashbin.RestoredAssetsRel(trashbin.Item{
		Path:      oldRel,
		Assets:    true,
		AssetsRel: oldAssetsRel,
	}, newRel)
	if oldAssetsRel == "" {
		oldAssetsRel = vault.DocAssetsRel(oldRel)
	}
	oldDocDir := parentDir(oldRel)
	newDocDir := parentDir(newRel)
	defer fsutil.Exclusive()()
	text, err := vault.Read(root, newRel)
	if err != nil {
		return
	}
	doc, err := imageDocument(newRel, text)
	if err != nil {
		return
	}
	urls := map[string]string{}
	oldDir := vault.DocAssetsDirName(oldRel)
	newDir := vault.DocAssetsDirName(newRel)
	doc.MapImages(func(raw string) string {
		if _, _, section := wiki.ParseSectionRef(raw); section {
			return raw
		}
		base, frag, hasFrag := strings.Cut(raw, "#")
		clean := path.Clean(strings.ReplaceAll(unescapeImagePath(base), `\`, "/"))
		candRel := path.Clean(path.Join(oldDocDir, clean))
		var next string
		switch {
		case strings.HasPrefix(strings.ToLower(candRel), strings.ToLower(oldAssetsRel+"/")):
			rest := candRel[len(oldAssetsRel)+1:]
			next = docRelativeURL(newDocDir, path.Join(newAssetsRel, rest))
		case oldDir != newDir && firstPathSegEqualFold(clean, oldDir):
			_, rest, _ := strings.Cut(clean, "/")
			next = escapeImagePath(path.Join(newDir, rest))
		case assetsName != "":
			oldSub := vault.DocSubdirAssetsDirName(oldRel, assetsName)
			newSub := vault.DocSubdirAssetsDirName(newRel, assetsName)
			if oldSub != newSub && strings.HasPrefix(strings.ToLower(clean), strings.ToLower(oldSub+"/")) {
				rest := clean[len(oldSub)+1:]
				next = escapeImagePath(path.Join(newSub, rest))
			} else {
				return raw
			}
		default:
			return raw
		}
		if hasFrag {
			next += "#" + frag
		}
		if next != raw {
			urls[raw] = next
		}
		return raw
	})
	if len(urls) == 0 {
		return
	}
	if rewritten, err := relocateText(newRel, text, urls); err == nil && rewritten != text {
		_ = vault.Write(root, newRel, rewritten)
	}
}
