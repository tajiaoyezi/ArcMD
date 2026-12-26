package app

import (
	"fmt"
	"image"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/bookdoc"
	"github.com/Ciao1019/ArcMD/internal/cards"
	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fuzzy"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	"github.com/egoist/mygo"
)

type cachedNoteSource struct {
	modified      time.Time
	size          int64
	revision      uint64
	doc           *model.Document
	owner         *document
	version       uint64
	sourceVersion uint64
	sections      map[string]*model.Document
	resource      *document
	lastUsed      uint64
}

type noteResolveKey struct {
	spaceID string
	docDir  string
	target  string
}

type resolvedNoteTarget struct {
	spaceID string
	rel     string
}

func (a *App) invalidateNoteTargets() {
	a.noteResolved = nil
}

func noteTargetCandidates(candidate string) []string {
	if vault.IsMarkdown(candidate) {
		return []string{candidate}
	}
	return []string{candidate, candidate + ".md", candidate + ".markdown"}
}

func noteLookupName(target string) string {
	if vault.IsMarkdown(target) {
		return vault.Title(target)
	}
	return target
}

func isNoteSectionDocument(rel string) bool {
	return vault.IsDocument(rel) && !vault.IsDatabase(rel) && !vault.IsPDF(rel) && !vault.IsBook(rel) && !vault.IsWhiteboard(rel) && !vault.IsMDZ(rel)
}

func (a *App) resolveNoteSection(source *document, ref string) (*space.Space, string, string, error) {
	target, heading, ok := wiki.ParseSectionRef(ref)
	if !ok {
		return nil, "", "", fmt.Errorf("%s", i18n.T("找不到引用文档"))
	}
	if heading == "" {
		target = "/" + strings.TrimPrefix(target, "/")
	}
	sp, rel, err := a.resolveNoteTarget(source, target)
	if err != nil {
		return nil, "", "", err
	}
	return sp, rel, heading, nil
}

// resolveNoteTarget finds the document a section reference names, before its
// "#heading".
func (a *App) resolveNoteTarget(source *document, target string) (*space.Space, string, error) {
	if source == nil || source.space == nil || target == "" {
		return nil, "", fmt.Errorf("%s", i18n.T("找不到引用文档"))
	}
	docDir := path.Dir(source.rel)
	if docDir == "." {
		docDir = ""
	}
	cacheKey := noteResolveKey{spaceID: source.space.ID, docDir: docDir, target: target}
	if cached, ok := a.noteResolved[cacheKey]; ok {
		if sp := a.state.Get(cached.spaceID); sp != nil {
			if live := a.residentDocument(sp.ID, cached.rel); live != nil && live.loadErr == nil {
				return sp, cached.rel, nil
			}
			if full, err := resolveFile(sp, cached.rel); err == nil {
				if info, stErr := os.Stat(full); stErr == nil && !info.IsDir() {
					return sp, cached.rel, nil
				}
			}
		}
		delete(a.noteResolved, cacheKey)
	}
	remember := func(sp *space.Space, rel string) (*space.Space, string, error) {
		if a.noteResolved == nil {
			a.noteResolved = map[noteResolveKey]resolvedNoteTarget{}
		}
		a.noteResolved[cacheKey] = resolvedNoteTarget{spaceID: sp.ID, rel: rel}
		return sp, rel, nil
	}
	if !source.space.IsExternal() {
		var candidates []string
		rootRel := strings.TrimPrefix(target, "/")
		if !strings.HasPrefix(target, "/") && docDir != "" {
			candidates = append(candidates, path.Join(docDir, target))
		}
		if len(candidates) == 0 || candidates[0] != rootRel {
			candidates = append(candidates, rootRel)
		}
		for _, candidate := range candidates {
			for _, rel := range noteTargetCandidates(candidate) {
				if !isNoteSectionDocument(rel) {
					continue
				}
				full, err := resolveFile(source.space, rel)
				if err != nil {
					continue
				}
				if info, err := os.Stat(full); err == nil && !info.IsDir() {
					return remember(source.space, rel)
				}
			}
		}
	}
	if strings.HasPrefix(target, "//") {
		if sp, rel, found := a.findWiki(source.space.ID, source.rel, target); found && isNoteSectionDocument(rel) {
			return remember(sp, rel)
		}
	}
	if !strings.Contains(target, "/") {
		name := noteLookupName(target)
		if sp, rel, found := a.findNamedFrom(source.space.ID, name); found && isNoteSectionDocument(rel) {
			return remember(sp, rel)
		}
	}
	return nil, "", fmt.Errorf("%s: %s", i18n.T("找不到引用文档"), target)
}

// wikiHeadingsFor lists the top-level headings of the note an embed names,
// for completing the part after its "#".
func (a *App) wikiHeadingsFor(source *document, target, typed string) []editor.WikiItem {
	sp, rel, err := a.resolveNoteTarget(source, target)
	if err != nil {
		return nil
	}
	var doc *model.Document
	if live := a.residentDocument(sp.ID, rel); live != nil && live.loadErr == nil {
		live.noteSourceText()
		doc = live.committedForRead()
	} else {
		text, err := readFile(sp, rel)
		if err != nil {
			return nil
		}
		doc, err = imageDocument(rel, text)
		if err != nil {
			return nil
		}
	}
	type scored struct {
		item  editor.WikiItem
		score int
	}
	var out []scored
	seen := map[string]bool{}
	for _, block := range doc.Blocks {
		if block.Kind != "heading" {
			continue
		}
		name := model.HeadingName(block.Text())
		if name == "" || seen[name] {
			continue
		}
		score := 0
		if typed != "" {
			var ok bool
			if score, ok = fuzzy.Score(typed, name); !ok {
				continue
			}
		}
		seen[name] = true
		level := max(1, min(6, block.Level))
		out = append(out, scored{editor.WikiItem{Name: name, Hint: fmt.Sprintf(i18n.T("%d 级标题"), level)}, score})
	}
	slices.SortStableFunc(out, func(x, y scored) int { return y.score - x.score })
	items := make([]editor.WikiItem, 0, len(out))
	for _, entry := range out {
		items = append(items, entry.item)
	}
	return items
}

func (a *App) loadNoteSectionFor(source *document, ref string) (editor.NoteSection, error) {
	return a.loadNoteSectionWithMode(source, ref, false)
}

func (a *App) loadNoteSectionForPDF(source *document, ref string) (editor.NoteSection, error) {
	return a.loadNoteSectionWithMode(source, ref, true)
}

func (a *App) loadNoteSectionWithMode(source *document, ref string, forPDF bool) (editor.NoteSection, error) {
	sp, rel, heading, err := a.resolveNoteSection(source, ref)
	if err != nil {
		return editor.NoteSection{}, err
	}
	key := sp.ID + "/" + rel
	cached, found := a.noteCache[key]
	a.noteCacheClock++
	cached.lastUsed = a.noteCacheClock
	previousResource := cached.resource
	changed := false
	if live := a.residentDocument(sp.ID, rel); live != nil && live.loadErr == nil {
		live.noteSourceText()
		if !found || cached.owner != live || cached.version != live.ed.Revision() || cached.sourceVersion != live.sourceVersion {
			cached = cachedNoteSource{doc: live.committedForRead(), owner: live, version: live.ed.Revision(), sourceVersion: live.sourceVersion}
			changed = true
		}
	} else {
		full, err := resolveFile(sp, rel)
		if err != nil {
			return editor.NoteSection{}, err
		}
		info, err := os.Stat(full)
		if err != nil {
			return editor.NoteSection{}, err
		}
		if !found || cached.owner != nil || cached.modified != info.ModTime() || cached.size != info.Size() {
			text, err := readFile(sp, rel)
			if err != nil {
				return editor.NoteSection{}, err
			}
			doc, err := imageDocument(rel, text)
			if err != nil {
				return editor.NoteSection{}, err
			}
			cached = cachedNoteSource{modified: info.ModTime(), size: info.Size(), doc: doc}
			changed = true
		}
	}
	if changed {
		// A crop or fit edit changes the card file but not the image
		// owner. Keep its decoded bitmaps and any in-flight loads alive.
		if cards.IsCardPath(rel) && previousResource != nil && previousResource.space == sp &&
			previousResource.rel == rel && !previousResource.closed.Load() {
			cached.resource = previousResource
		} else {
			a.releaseNoteResource(previousResource)
			cached.resource = &document{space: sp, rel: rel}
		}
		a.noteRevision++
		cached.revision = a.noteRevision
		cached.sections = map[string]*model.Document{}
		if a.noteCache == nil {
			a.noteCache = map[string]cachedNoteSource{}
		}
		if len(a.noteCache) >= 128 && !found {
			oldestKey := ""
			oldest := ^uint64(0)
			for candidate, entry := range a.noteCache {
				if candidate != key && entry.lastUsed < oldest {
					oldestKey, oldest = candidate, entry.lastUsed
				}
			}
			if oldestKey != "" {
				a.releaseNoteResource(a.noteCache[oldestKey].resource)
				delete(a.noteCache, oldestKey)
			}
		}
		cached.lastUsed = a.noteCacheClock
		a.noteCache[key] = cached
	} else {
		cached.lastUsed = a.noteCacheClock
		a.noteCache[key] = cached
	}
	var section *model.Document
	var result editor.NoteSection
	if heading == "" && cards.IsCardPath(rel) {
		section = cached.doc
		result = editor.NoteSection{Document: section, Revision: cached.revision, Key: key}
		idx := a.ensureCardIndex()
		if card, ok := idx.FindByRel(sp.ID, rel); ok {
			result.Card = &editor.CardEmbedMeta{
				ID:          card.ID,
				Title:       card.Title,
				Kind:        card.Kind,
				Tags:        card.Tags,
				SourceLabel: card.Source.DisplayLabel(),
				SourceKind:  card.Source.Kind,
				HasSource:   !card.Source.Empty(),
				ParseError:  card.ParseError,
				CoverImage:  card.CoverImage,
				CoverFit:    card.CoverFit,
				CoverX:      card.CoverX,
				CoverY:      card.CoverY,
			}
		} else {
			result.Card = &editor.CardEmbedMeta{
				Title: vault.Title(rel),
				Kind:  cards.KindText,
			}
		}
	} else {
		name := model.HeadingName(heading)
		var known bool
		section, known = cached.sections[name]
		if !known {
			section, _ = cached.doc.NamedSection(heading)
			cached.sections[name] = section
		}
		result = editor.NoteSection{Document: section, Revision: cached.revision, Key: key + "#" + name}
		if section == nil {
			return result, fmt.Errorf("%s: %s", i18n.T("找不到引用标题"), heading)
		}
	}
	resource := cached.resource
	loadImage := func(url string) editor.ImageResource { return a.imageResourceFor(resource, url) }
	probeImage := func(url string) editor.ImageResource { return a.probeImageResourceFor(resource, url) }
	loadRawImage := resource.rawImage
	loadNested := func(ref string) (editor.NoteSection, error) { return a.loadNoteSectionFor(resource, ref) }
	if forPDF {
		loadImage = func(url string) editor.ImageResource { return a.pdfImageResource(resource, url) }
		probeImage = nil
		loadRawImage = func(url string) image.Image { return a.pdfRawImage(resource, url) }
		loadNested = func(ref string) (editor.NoteSection, error) { return a.loadNoteSectionForPDF(resource, ref) }
	}
	result.Options = editor.Options{
		LoadImage:       loadImage,
		ProbeImage:      probeImage,
		LoadRawImage:    loadRawImage,
		LoadNoteSection: loadNested,
		LoadWhiteboard:  func(url string) (*whiteboard.Scene, uint64, error) { return a.loadWhiteboardFor(resource, url) },
		LoadPDF:         func(url string) (*pdfdoc.Document, uint64, error) { return a.loadPDFFor(resource, url) },
		LoadBook:        func(url string) (*bookdoc.Document, uint64, error) { return a.loadBookFor(resource, url) },
		LoadBookExternalImg: func(bookURL, imgSrc string) editor.ImageResource {
			return a.loadBookExternalImageFor(resource, bookURL, imgSrc)
		},
		LoadDatabase: func(target string) (*database.Store, dbview.Options, uint64, error) {
			return a.loadDatabaseFor(resource, target)
		},
		DatabaseSnapshot: func(target, viewID string) string { return a.databaseSnapshotFor(resource, target, viewID) },
	}
	return result, nil
}

func (a *App) releaseNoteResource(resource *document) {
	if resource == nil {
		return
	}
	resource.close()
	for key := range a.imgResolved {
		if key.doc == resource {
			delete(a.imgResolved, key)
		}
	}
}

func (a *App) openNoteSectionFrom(source *document, ref string) {
	sp, rel, heading, err := a.resolveNoteSection(source, ref)
	if err != nil {
		a.notify("%s", err)
		return
	}
	a.navigateInPane(source, func() {
		if !a.openAnywhere(sp.ID, rel) || a.doc.loadErr != nil {
			return
		}
		if a.doc.source {
			a.doc.toggleMode()
		}
		doc := a.doc.committedForRead()
		if _, index := doc.NamedSection(heading); index >= 0 {
			a.doc.ed.ScrollToBlock(doc.Blocks[index].ID)
		}
	})
}

func (a *App) revealNoteSectionFrom(source *document, ref string) {
	sp, rel, _, err := a.resolveNoteSection(source, ref)
	if err != nil {
		a.notify("%s", err)
		return
	}
	full, err := resolveFile(sp, rel)
	if err != nil {
		a.notify("%s", err)
		return
	}
	if a.revealFile != nil {
		a.revealFile(full)
	} else {
		mygo.Shell.ShowItemInFolder(full)
	}
}
