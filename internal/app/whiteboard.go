package app

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"weak"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/pdf"
	"github.com/Ciao1019/ArcMD/internal/search"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	untitledBoard        = "未命名白板"
	maxCachedWhiteboards = 16
)

type cachedWhiteboard struct {
	modNano int64
	size    int64
	rev     uint64
	scene   *whiteboard.Scene
	err     error
}

func (a *App) putCachedWhiteboard(key string, entry cachedWhiteboard) {
	if a.wbCache == nil {
		a.wbCache = make(map[string]cachedWhiteboard, maxCachedWhiteboards)
	}
	a.wbCache[key] = entry
	if idx := slices.Index(a.wbOrder, key); idx >= 0 {
		a.wbOrder = slices.Delete(a.wbOrder, idx, idx+1)
	}
	a.wbOrder = append(a.wbOrder, key)
	evicted := false
	for len(a.wbCache) > maxCachedWhiteboards && len(a.wbOrder) > 0 {
		oldest := a.wbOrder[0]
		a.wbOrder = a.wbOrder[1:]
		if _, ok := a.wbCache[oldest]; ok {
			delete(a.wbCache, oldest)
			evicted = true
		}
	}
	if evicted {
		compact := make(map[string]cachedWhiteboard, len(a.wbCache))
		for k, v := range a.wbCache {
			compact[k] = v
		}
		a.wbCache = compact
	}
}

func (d *document) isWhiteboard() bool {
	return d != nil && d.board != nil
}

func encodeWhiteboardFile(rel string, scene *whiteboard.Scene) (string, error) {
	if vault.IsWhiteboardSVG(rel) {
		return whiteboard.ExportEmbeddedSVG(scene, whiteboardSVGPalette(pageStyle(false).Whiteboard))
	}
	return scene.Encode()
}

func (a *App) newWhiteboard(dir string) {
	a.newWhiteboardNamed(dir, untitledBoard)
}

func (a *App) boardOptionsFor(d *document) editor.BoardOptions {
	c := ui.Current()
	services := c
	return editor.BoardOptions{
		Theme:             c.Theme(),
		Page:              a.pageStyle(a.paperDarkForDoc(d)),
		Phone:             a.cfg.Phone,
		ReadOnly:          d.boardReadOnly,
		WikiSuggest:       func(q string) []string { return a.boardWikiNames(d, q) },
		OpenWiki:          func(name string, split bool) { a.openWikiFromBoard(d, name, split) },
		LinkedMentions:    func() ([]string, bool) { return a.linkedMentionsFor(d, services) },
		UserLibrary:       a.userWhiteboardLibrary,
		SaveUserLibrary:   a.saveWhiteboardLibrary,
		ImportLibraryFile: a.importWhiteboardLibrary,
		ExportSVG:         func() { a.exportWhiteboardSVG(d) },
	}
}

func (a *App) boardWikiNames(d *document, q string) []string {
	items := a.wikiSuggestFor(d, q)
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.LinkTarget())
	}
	return out
}

func (a *App) openWikiFromBoard(d *document, name string, split bool) {
	if d == nil {
		return
	}
	if sp, rel, ok := a.findWiki(d.space.ID, d.rel, name); ok {
		if split {
			a.openSplit(sp, rel, false, false)
		} else {
			a.navigateInPane(d, func() { a.openAnywhere(sp.ID, rel) })
		}
		return
	}
	if strings.ContainsAny(name, `/\`) {
		a.notify("找不到文档「%s」。", name)
		return
	}
	// Create missing note beside the whiteboard and optionally open in split.
	if d.space.IsExternal() {
		a.notify("外部空间中找不到「%s」。", name)
		return
	}
	dir := path.Dir(d.rel)
	if dir == "." {
		dir = ""
	}
	doc := model.New()
	title := model.NewBlock("heading", strings.TrimSpace(name))
	title.Level = 1
	doc.Blocks = []*model.Block{title, model.NewBlock("paragraph", "")}
	rel, err := vault.CreateFile(d.space.Root, dir, strings.TrimSpace(name), ".md", a.exportNewMarkdown(doc))
	if err != nil {
		a.notify("新建「%s」失败。%v", name, err)
		return
	}
	a.refreshTree()
	if split {
		a.openSplit(d.space, rel, false, false)
	} else {
		a.navigateInPane(d, func() { a.openIn(d.space, rel) })
	}
}

type boardMentionCache struct {
	location place
	index    weak.Pointer[search.Index]
	names    []string
	loading  bool
}

// linkedMentionsFor is called only while the links popover is visible. Query
// each live index once and let its immutable snapshot go when the scan ends.
func (a *App) linkedMentionsFor(d *document, services *ui.Context) ([]string, bool) {
	a.watchModel()
	cache := &d.boardMentions
	if cache.loading {
		return nil, true
	}
	ix := a.liveIndex()
	location := place{d.space.ID, d.rel}
	key := weak.Make(ix)
	if cache.location == location && cache.index == key {
		return cache.names, false
	}
	// The scan can outlive a space change. Copy just the data needed to
	// enumerate its documents and resolve external file registrations.
	sources := make([]space.Space, 0, len(a.state.Spaces))
	for _, sp := range a.state.Spaces {
		order := maps.Clone(sp.Order)
		for dir, names := range order {
			order[dir] = slices.Clone(names)
		}
		sources = append(sources, space.Space{
			ID: sp.ID, Root: sp.Root, AttachmentsDir: sp.AttachmentsDir,
			PerDocAssets: sp.PerDocAssets, DocSubdirAssets: sp.DocSubdirAssets, AssetsDirName: sp.AssetsDirName,
			ExternalFiles: maps.Clone(sp.ExternalFiles), Sort: maps.Clone(sp.Sort), Order: order,
		})
	}
	*cache = boardMentionCache{location: location, index: key, loading: true}
	scan := func() []string { return scanBoardMentions(ix, location, sources) }
	if post := a.asyncPost(); post != nil {
		go func() {
			names := scan()
			post(func() {
				cache.names, cache.loading = names, false
				a.modelChanged()
			})
		}()
		return nil, true
	}
	cache.names, cache.loading = scan(), false
	return cache.names, false
}

func scanBoardMentions(ix *search.Index, board place, sources []space.Space) []string {
	// Preserve source identity until the final conversion to the whiteboard's
	// string-based link menu. Two sources with one title need distinct targets.
	pages := wiki.Catalog{}
	type sourceDoc struct {
		sp  *space.Space
		rel string
	}
	var docs []sourceDoc
	for i := range sources {
		sp := &sources[i]
		nodes, _ := readTree(sp)
		visitDocNodes(nodes, func(n *vault.Node) bool {
			pages.Add(wiki.Page{Space: sp.ID, Path: n.Path, Title: n.Title()})
			if vault.IsMarkdown(n.Path) || strings.EqualFold(path.Ext(n.Path), ".arcmd") {
				docs = append(docs, sourceDoc{sp, n.Path})
			}
			return true
		})
	}
	var out []string
	seen := map[place]bool{}
	add := func(src place) {
		if seen[src] || src == board {
			return
		}
		seen[src] = true
		p := wiki.Page{Space: src.space, Path: src.rel, Title: vault.Title(src.rel)}
		target := p.Title
		if group := pages.Candidates(p.Title); len(group) > 1 {
			target = p.Reference(group, board.space, board.rel)
		}
		out = append(out, target)
	}
	// The tree may already contain a namesake that the current index
	// has not loaded yet. Include its identity in the title tie-break.
	title := vault.Title(board.rel)
	var missing []search.Live
	for _, p := range pages.Candidates(title) {
		if !ix.Has(p.Space, p.Path) {
			missing = append(missing, search.Live{Space: p.Space, Path: p.Path})
		}
	}
	for _, h := range ix.WithLive(missing).Backlinks(title, search.Live{Space: board.space, Path: board.rel}, nil) {
		add(place{h.Space, h.Path})
	}
	// Cold indexes still need to resolve links. A substring match would
	// mistake [[Mapping]] or inline code for a link to [[Map]].
	for _, d := range docs {
		src := place{d.sp.ID, d.rel}
		if seen[src] {
			continue
		}
		text, indexed := ix.TextOf(src.space, src.rel)
		if !indexed {
			raw, err := readFile(d.sp, src.rel)
			if err != nil {
				continue
			}
			text = raw
			for _, l := range wiki.MarkdownLinks(text) {
				if dest, ok := pages.Resolve(src.space, src.rel, l.Target); ok && dest.Space == board.space && dest.Path == board.rel {
					add(src)
					break
				}
			}
		}
		if seen[src] || src.space != board.space || !strings.Contains(text, path.Base(board.rel)) {
			continue
		}
		// Preserve the separate Markdown image-embed lookup.
		var doc *model.Document
		if strings.EqualFold(path.Ext(src.rel), ".arcmd") && !indexed {
			doc, _ = model.Decode(text)
		} else if strings.Contains(text, "![") {
			doc = editor.ImportMarkdown(text)
		}
		if doc != nil {
			doc.MapImages(func(url string) string {
				if dest, ok := pages.Resolve(src.space, src.rel, unescapeImagePath(url)); ok && dest.Space == board.space && dest.Path == board.rel {
					add(src)
				}
				return url
			})
		}
	}
	return out
}

func (a *App) documentCorner(d *document) {
	c := ui.Current()

	w := c.Size().Get().Width
	a.documentCornerWidth(d, w)
}

func (a *App) documentCornerWidth(d *document, cardWidth float32) {
	if d == nil {
		return
	}
	type controls struct {
		revision uint64
		source   bool
		cover    pageCover
	}
	ui.DynamicOn(func() controls { a.watchModel(); return controls{a.optionsRevision, d.source, a.coverFor(d)} }, func(controls) { a.documentCornerContents(d, cardWidth) })
}
func (a *App) documentCornerContents(d *document, cardWidth float32) {
	if a.coverFor(d) != nil {
		a.coveredCorner(d, cardWidth)
		return
	}
	if d == nil || d.loadErr != nil {
		return
	}
	if d.isPDF() {
		a.pdfCorner(d)
		return
	}
	if d.isBook() {
		a.bookCorner(d)
		return
	}
	if d.isMDZ() {
		a.mdzCorner(d)
		return
	}
	if d.isDatabase() {
		a.databaseCorner(d)
		return
	}
	setReadOnly := func(on bool) { a.setDocumentReadOnly(d, on) }
	if d.isWhiteboard() {
		modelView(a, func() bool { return d.boardReadOnly }, func() {
			d.board.Corner(a.boardOptionsFor(d), setReadOnly)
		})
		return
	}
	row := ui.Row().Key("doc-corner").Style(style.Gap(2), style.Align(style.Center))
	a.contextMenu(row, a.customToolbarContextMenu)
	row.Children(func() {
		if d.source {
			a.customToolbarCorner(d, cardWidth)
			return
		}
		if a.showPageZoomButton(d) {
			a.pageZoomButton(d)
		}
		if a.inWindow(d) {
			a.pageWidthButton(d)
		}
		a.customToolbarCorner(d, cardWidth)
		modelView(a, func() bool { return d.ed.ReadOnly }, func() { d.ed.Corner(setReadOnly) })
	})
}

// errNoBoardYet is the error for a board without a file, which drawing on it
// creates.
type errNoBoardYet struct{}

func (errNoBoardYet) Error() string        { return i18n.T("这个路径下没有文件。") }
func (errNoBoardYet) Is(target error) bool { return target == fs.ErrNotExist }

func (a *App) loadWhiteboardFor(d *document, url string) (*whiteboard.Scene, uint64, error) {
	if d == nil || d.space == nil || url == "" {
		return nil, 0, errors.New("invalid whiteboard reference")
	}
	sp, rel, ok := a.resolveWhiteboardRef(d, url)
	if !ok {
		if newBoardPath(d, url) != "" {
			return nil, 0, errNoBoardYet{}
		}
		return nil, 0, errors.New(i18n.T("这个路径下没有文件。"))
	}
	// Prefer live resident whiteboard so split edits show up immediately.
	if res := a.residentDocument(sp.ID, rel); res != nil && res.loadErr == nil && res.isWhiteboard() {
		return res.board.Scene, res.board.Revision(), nil
	}
	full, err := resolveFile(sp, rel)
	if err != nil {
		return nil, 0, err
	}
	info, err := os.Stat(full)
	if err != nil {
		return nil, 0, err
	}
	key := sp.ID + "/" + rel
	modNano, size := info.ModTime().UnixNano(), info.Size()
	if c, exists := a.wbCache[key]; exists && c.modNano == modNano && c.size == size {
		if idx := slices.Index(a.wbOrder, key); idx >= 0 {
			a.wbOrder = slices.Delete(a.wbOrder, idx, idx+1)
			a.wbOrder = append(a.wbOrder, key)
		}
		return c.scene, c.rev, c.err
	}
	text, err := readFile(sp, rel)
	if err != nil {
		return nil, 0, err // it may be readable again in a moment
	}
	scene, err := whiteboard.Decode(text)
	rev := boardFileRevision(info)
	a.putCachedWhiteboard(key, cachedWhiteboard{modNano: modNano, size: size, rev: rev, scene: scene, err: err})
	return scene, rev, err
}

func (a *App) resolveWhiteboardRef(d *document, url string) (*space.Space, string, bool) {
	if d == nil || d.space == nil {
		return nil, "", false
	}
	sp := d.space
	clean := unescapeImagePath(strings.TrimSpace(url))
	if clean == "" {
		return nil, "", false
	}
	if !sp.IsExternal() {
		// Relative to doc directory, then vault root, then space filename match.
		var candidates []string
		if dir := path.Dir(d.rel); dir != "." && !strings.HasPrefix(clean, "/") {
			candidates = append(candidates, path.Clean(path.Join(dir, clean)))
		}
		candidates = append(candidates, strings.TrimPrefix(path.Clean(clean), "/"))
		for _, cand := range candidates {
			if full, err := vault.Resolve(sp.Root, cand); err == nil {
				if info, stErr := os.Stat(full); stErr == nil && !info.IsDir() {
					return sp, cand, true
				}
			}
		}
		var foundRel string
		a.eachDoc(func(s *space.Space, n *vault.Node) bool {
			if s == sp && vault.IsWhiteboard(n.Path) && (strings.EqualFold(path.Base(n.Path), path.Base(clean)) || wiki.Same(n.Title(), vault.Title(clean))) {
				foundRel = n.Path
				return false
			}
			return true
		})
		if foundRel != "" {
			return sp, foundRel, true
		}
	}
	return nil, "", false
}

func (a *App) openWhiteboardFrom(d *document, url string, split bool) {
	sp, rel, ok := a.resolveWhiteboardRef(d, url)
	if !ok {
		a.notify("找不到白板「%s」。", url)
		return
	}
	if split {
		a.openSplit(sp, rel, false, false)
	} else {
		a.navigateInPane(d, func() { a.openIn(sp, rel) })
	}
}

func (a *App) saveBlockAsWhiteboard(d *document, blockID string, scene *whiteboard.Scene) {
	if d == nil || d.space == nil || d.space.IsExternal() || scene == nil {
		return
	}
	encoded, err := whiteboard.ExportEmbeddedSVG(scene, whiteboardSVGPalette(pageStyle(false).Whiteboard))
	if err != nil {
		a.notify("保存白板失败。%v", err)
		return
	}
	dir := path.Dir(d.rel)
	if dir == "." {
		dir = ""
	}
	baseTitle := d.title() + "-白板"
	rel, err := vault.CreateFile(d.space.Root, dir, baseTitle, vault.ExtWhiteboard, encoded)
	if err != nil {
		a.notify("保存白板失败。%v", err)
		return
	}
	// Replace inline block with standard image syntax referencing .excalidraw.svg
	// so external viewers (Typora, GitHub) render the SVG natively.
	ref := path.Base(rel)
	if ed := d.activeRichEditor(); ed != nil && !ed.ReadOnly {
		ed.Engine.Edit(func() {
			for i, blk := range ed.Doc.Blocks {
				if blk.ID == blockID {
					img := model.NewBlock("image", vault.Title(rel))
					img.URL = ref
					ed.Doc.Blocks[i] = img
					ed.Engine.FocusBlock(img.ID)
					break
				}
			}
		})
		ed.Focus()
	}
	a.refreshTree()
	a.refreshSearch()
	a.notify("已存为 %s", rel)
}

func (a *App) createWhiteboardAssetFor(d *document, scene *whiteboard.Scene) (string, error) {
	if d == nil || d.space == nil || scene == nil {
		return "", errors.New("no open document")
	}
	dir := path.Dir(d.rel)
	if dir == "." {
		dir = ""
	}
	encoded, err := whiteboard.ExportEmbeddedSVG(scene, whiteboardSVGPalette(pageStyle(false).Whiteboard))
	if err != nil {
		return "", err
	}
	name := sanitizeName(d.title()+"-白板") + vault.ExtWhiteboard
	rel, err := a.writeAssetFor(d, dir, name, []byte(encoded))
	if err == nil {
		a.refreshSearch()
	}
	return rel, err
}

// newBoardPath is where the board that d shows at url goes when it has no file
// yet, or "" if no board can be there.
func newBoardPath(d *document, url string) string {
	clean := unescapeImagePath(strings.TrimSpace(url))
	if d.space.IsExternal() || !vault.IsWhiteboard(clean) || strings.Contains(clean, "://") {
		return ""
	}
	rel := path.Join(path.Dir(d.rel), clean)
	if strings.HasPrefix(clean, "/") {
		rel = path.Clean(clean)[1:]
	}
	if _, err := vault.Resolve(d.space.Root, rel); err != nil {
		return ""
	}
	return rel
}

// whiteboardLockedFor reports whether the board that d shows at url is locked,
// which the user is told.
func (a *App) whiteboardLockedFor(d *document, url string) bool {
	if d == nil || d.space == nil {
		return false
	}
	sp, rel, exists := a.resolveWhiteboardRef(d, url)
	if !exists || !sp.IsReadOnly(rel) {
		return false
	}
	a.notify("「%s」已锁定，解锁后才能修改。", vault.Title(rel))
	return true
}

// saveWhiteboardFor writes scene to the board that d shows at url and returns
// its new revision. The user drew scene on the board as it was at the revision
// base. The result is 0 if it could not be saved, which the user is told.
func (a *App) saveWhiteboardFor(d *document, url string, scene *whiteboard.Scene, base uint64) uint64 {
	if d == nil || d.space == nil || url == "" || scene == nil {
		return 0
	}
	sp, rel, exists := a.resolveWhiteboardRef(d, url)
	if !exists {
		if len(scene.Elements) == 0 {
			return 0 // nothing is drawn yet
		}
		if sp, rel = d.space, newBoardPath(d, url); rel == "" {
			a.notify("保存白板失败。%v", i18n.T("这个路径下没有文件。"))
			return 0
		}
	}
	if sp.IsReadOnly(rel) {
		a.notify("保存白板失败。%v", i18n.T("只读"))
		return 0
	}
	rev, tell, err := a.writeEmbeddedBoard(d, url, sp, rel, scene, base)
	if err != nil {
		a.notify("保存白板失败。%v", errText(err))
		return 0
	}
	if !exists {
		a.refreshTree()
	}
	a.refreshSearch()
	tell()
	return rev
}

// writeEmbeddedBoard writes scene for saveWhiteboardFor to the board rel of sp.
// If the board changed since base, a copy of what it has now is kept, and tell
// says so.
func (a *App) writeEmbeddedBoard(d *document, url string, sp *space.Space, rel string, scene *whiteboard.Scene, base uint64) (rev uint64, tell func(), err error) {
	res := a.residentDocument(sp.ID, rel)
	if res != nil && (res.loadErr != nil || !res.isWhiteboard()) {
		res = nil
	}
	if res == nil {
		defer fsutil.Exclusive()()
	} else if err := res.write(false); err != nil {
		// What the open board has and its file does not stays there. In a
		// conflict the user has to choose first.
		return 0, nil, err
	}
	tell = func() {}
	_, now, err := a.loadWhiteboardFor(d, url)
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil && !missing {
		return 0, nil, err
	}
	if !missing && now != base {
		at, ok := &document{space: sp, rel: rel}, false
		if tell, ok = a.keepSide(at, false); !ok {
			return 0, nil, errors.New(at.unkept)
		}
	}
	if res != nil {
		res.board.ReplaceScene(scene, true)
		if err := res.write(false); err != nil {
			a.notify("保存白板失败。%v", errText(err)) // the open board has it and tries again
		}
		return res.board.Revision(), tell, nil
	}
	encoded, err := encodeWhiteboardFile(rel, scene)
	if err != nil {
		return 0, nil, err
	}
	full, err := resolveFile(sp, rel)
	if err != nil {
		return 0, nil, err
	}
	if missing {
		if err = os.MkdirAll(filepath.Dir(full), 0o755); err == nil {
			err = fsutil.CreateFileAtomic(full, []byte(encoded), 0o644)
		}
	} else {
		var before string
		if before, err = readFile(sp, rel); err == nil {
			if now != d.drawn[full] { // else d goes on with what it drew there itself
				_ = history.Retain(a.historyRoot(sp), rel, before, time.Now().Add(-time.Second))
			}
			err = writeFile(sp, rel, encoded)
		}
	}
	if err != nil {
		return 0, nil, err
	}
	_ = history.Record(a.historyRoot(sp), rel, encoded, time.Now(), false)
	info, err := os.Stat(full)
	if err != nil {
		return 0, nil, err
	}
	rev = boardFileRevision(info)
	if rev == now {
		rev++ // written twice within one tick of the clock of the disk
	}
	a.putCachedWhiteboard(sp.ID+"/"+rel, cachedWhiteboard{modNano: info.ModTime().UnixNano(), size: info.Size(), rev: rev, scene: scene.Clone()})
	if d.drawn == nil {
		d.drawn = map[string]uint64{}
	}
	d.drawn[full] = rev
	return rev, tell, nil
}

func boardFileRevision(info fs.FileInfo) uint64 {
	return uint64(info.ModTime().UnixNano()) ^ uint64(info.Size()<<12)
}

func (a *App) exportWhiteboardSVG(d *document) {
	if d == nil || !d.isWhiteboard() || d.loadErr != nil {
		return
	}
	pal := whiteboardSVGPalette(pageStyle(false).Whiteboard)
	svg := whiteboard.ExportSVG(d.board.SceneSnapshot(), pal)
	root, nameOnDisk, err := fileLocation(d.space, d.rel)
	if err != nil {
		a.notify("导出失败。%v", err)
		return
	}
	dir := path.Dir(nameOnDisk)
	if dir == "." {
		dir = ""
	}
	for i := 1; i < 1000; i++ {
		name := sanitizeName(d.title())
		if i > 1 {
			name = fmt.Sprintf("%s %d", name, i)
		}
		rel := path.Join(dir, name+".svg")
		full, err := vault.Resolve(root, rel)
		if err != nil {
			a.notify("导出失败。%v", err)
			return
		}
		err = fsutil.CreateFileAtomic(full, []byte(svg), 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			a.notify("导出失败。%v", err)
			return
		}
		a.notify("已导出 %s", rel)
		a.refreshTree()
		if a.win != nil {
			mygo.Shell.ShowItemInFolder(full)
		}
		return
	}
}

func (a *App) boardDropDocCard(paneDoc *document, localX, localY float32, srcSpaceID, srcRel string) {
	if paneDoc == nil || !paneDoc.isWhiteboard() || paneDoc.boardReadOnly {
		return
	}
	title := vault.Title(srcRel)
	excerpt := ""
	if src := a.residentDocument(srcSpaceID, srcRel); src != nil && src.loadErr == nil {
		excerpt = strings.TrimSpace(src.plainText())
	} else if sp := a.state.Get(srcSpaceID); sp != nil {
		if raw, err := readFile(sp, srcRel); err == nil {
			if ex, err := extractText(srcRel, raw); err == nil {
				excerpt = strings.TrimSpace(ex.Text)
			}
		}
	}
	// Strip leading title line and condense excerpt to 2 short lines.
	lines := strings.Split(excerpt, "\n")
	var body []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || l == title {
			continue
		}
		body = append(body, l)
		if len(body) >= 2 {
			break
		}
	}
	short := strings.Join(body, "\n")
	if r := []rune(short); len(r) > 68 {
		short = string(r[:68]) + "…"
	}
	// Account for 36 DIP pane bar when dropping into a split pane card.
	ly := localY
	if a.split != nil {
		ly -= 36
	}
	target := title
	if group := a.wikiCandidates(title); len(group) > 1 {
		p := wiki.Page{Space: srcSpaceID, Path: srcRel, Title: title}
		target = p.Reference(group, paneDoc.space.ID, paneDoc.rel)
	}
	paneDoc.board.InsertDocCardAt(localX, max(20, ly), target, short)
}

func (a *App) exportWhiteboardPDF(d *document, printing bool) {
	if d == nil || !d.isWhiteboard() || d.loadErr != nil {
		return
	}
	dir := filepath.Dir(d.fullPath())
	if printing {
		dir = filepath.Join(os.TempDir(), i18n.T("ArcMD 打印"))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			a.notify("准备打印失败。%v", err)
			return
		}
	}
	file, err := os.CreateTemp(dir, ".arcmd-board-*.pdf")
	if err != nil {
		a.notify("导出 PDF 失败。%v", err)
		return
	}
	w := pdf.NewWriter(file, d.title())
	w.ReservePages(1)
	vp := w.NewVectorPage(pdf.A4Width, pdf.A4Height)
	margin := float64(36)
	theme := documentTheme(false)
	pg := pageStyle(false)
	vp.FillRect(0, 0, vp.Width, vp.Height, 0, [4]uint8{255, 255, 255, 255})
	editor.ExportWhiteboardPDF(vp, d.board.SceneSnapshot(), pg, theme, margin, margin, vp.Width-2*margin, vp.Height-2*margin, 1)
	err = w.FinishVectorPage(vp)
	if err == nil {
		err = w.Close()
	}
	if err == nil {
		err = file.Sync()
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(file.Name())
		a.notify("导出 PDF 失败。%v", err)
		return
	}
	if printing {
		if a.win != nil {
			mygo.Shell.OpenExternal(file.Name())
		}
		return
	}
	outDir := path.Dir(d.rel)
	if outDir == "." {
		outDir = ""
	}
	root, _, locErr := fileLocation(d.space, d.rel)
	if locErr != nil {
		_ = os.Remove(file.Name())
		a.notify("导出 PDF 失败。%v", locErr)
		return
	}
	pdfData, readErr := os.ReadFile(file.Name())
	_ = os.Remove(file.Name())
	if readErr != nil {
		a.notify("导出 PDF 失败。%v", readErr)
		return
	}
	stem := sanitizeName(d.title())
	for i := 1; i < 1000; i++ {
		name := stem
		if i > 1 {
			name = fmt.Sprintf("%s %d", stem, i)
		}
		rel := path.Join(outDir, name+".pdf")
		full, rErr := vault.Resolve(root, rel)
		if rErr != nil {
			a.notify("导出 PDF 失败。%v", rErr)
			return
		}
		if _, stErr := os.Lstat(full); stErr == nil {
			continue
		}
		if wErr := fsutil.WriteFileAtomic(full, pdfData, 0o644); wErr != nil {
			a.notify("导出 PDF 失败。%v", wErr)
			return
		}
		a.notify("已导出 %s", rel)
		a.refreshTree()
		if a.win != nil {
			mygo.Shell.ShowItemInFolder(full)
		}
		return
	}
}

type whiteboardLibState struct {
	loaded bool
	items  []whiteboard.LibraryItem
}

func (a *App) userWhiteboardLibraryPath() string {
	if a.cfg.ConfigDir == "" {
		return ""
	}
	return filepath.Join(a.cfg.ConfigDir, "whiteboard-library.excalidrawlib")
}

func (a *App) userWhiteboardLibrary() []whiteboard.LibraryItem {
	if !a.wbLib.loaded {
		a.wbLib.loaded = true
		if libPath := a.userWhiteboardLibraryPath(); libPath != "" {
			if data, err := os.ReadFile(libPath); err == nil {
				if items, decErr := whiteboard.DecodeLibrary(string(data)); decErr == nil {
					a.wbLib.items = items
				}
			}
		}
	}
	return a.wbLib.items
}

func (a *App) saveWhiteboardLibrary(items []whiteboard.LibraryItem) {
	a.wbLib.loaded = true
	a.wbLib.items = items
	libPath := a.userWhiteboardLibraryPath()
	if libPath == "" {
		return
	}
	encoded, err := whiteboard.EncodeLibrary(items)
	if err != nil {
		a.notify("保存素材库失败。%v", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(libPath), 0o700); err != nil {
		a.notify("保存素材库失败。%v", err)
		return
	}
	if err := fsutil.WriteFileAtomic(libPath, []byte(encoded), 0o644); err != nil {
		a.notify("保存素材库失败。%v", err)
	}
}

func (a *App) importWhiteboardLibrary(done func([]whiteboard.LibraryItem)) {
	loadPaths := func(paths []string) {
		var collected []whiteboard.LibraryItem
		for _, p := range paths {
			data, err := os.ReadFile(p)
			if err != nil {
				a.notify("导入素材库失败。%v", err)
				continue
			}
			items, err := whiteboard.DecodeLibrary(string(data))
			if err != nil {
				a.notify("导入素材库失败。%v", err)
				continue
			}
			collected = append(collected, items...)
		}
		if len(collected) > 0 {
			if done != nil {
				done(collected)
			}
			a.notify("已导入 %d 个白板组件", len(collected))
		}
	}
	if a.pickFiles != nil {
		a.pickFiles(loadPaths)
		return
	}
	if a.win == nil {
		return
	}
	win := a.win
	go func() {
		files, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   win,
			Title:    i18n.T("导入 .excalidrawlib 素材包"),
			Multiple: true,
			Filters:  []mygo.FileFilter{{Name: "Excalidraw Library", Extensions: []string{"excalidrawlib", "json"}}},
		})
		if err != nil || len(files) == 0 {
			return
		}
		win.Update(func() {
			loadPaths(files)
		})
	}()
}
