package app

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/cards"
	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/templates"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/wiki"
)

type imageRefOccurrence struct {
	rel      string
	blockID  string
	inlineAt int
	isCover  bool
	line     int
	colIndex int
	colTotal int
	ord      int
}

type imageRefCurrentTarget struct {
	rel      string
	blockID  string
	inlineAt int
	isCover  bool
	cardOrd  int
}

// Cache only parsed URLs and locations, never an overwrite decision. A
// complete pass replaces the index, dropping deleted documents. Resolve URLs
// anew because an attachment may have moved without changing the Markdown.
type indexedImageRef struct {
	raw string
	loc imageRefOccurrence
}
type parsedImageRefs struct {
	digest [sha256.Size]byte
	refs   []indexedImageRef
}
type imageRefIndex map[string]parsedImageRefs

type attachmentRefs struct {
	counts    map[string]int
	locations map[string][]imageRefOccurrence
	index     imageRefIndex
	err       error
}

type liveImageRefs struct {
	rel, text, disk string
	source          bool
	doc             *model.Document
	extra           []string
}

type imageRefRevision struct {
	editor, source uint64
	rel            string
}

func (a *App) imageRevisions(sp *space.Space) map[*document]imageRefRevision {
	out := map[*document]imageRefRevision{}
	for _, d := range a.residentDocuments() {
		if d.space != sp || d.loadErr != nil {
			continue
		}
		rev := imageRefRevision{rel: d.rel, source: d.sourceVersion}
		if d.ed != nil {
			rev.editor = d.ed.Revision()
		}
		out[d] = rev
	}
	return out
}

// Capture live state on the window thread before passing it to the scanner.
func (a *App) liveImageRefs(sp *space.Space, undo bool, exclude string) []liveImageRefs {
	var live []liveImageRefs
	for _, d := range a.residentDocuments() {
		if d.space != sp || d.loadErr != nil || (exclude != "" && d.rel == exclude) {
			continue
		}
		input := liveImageRefs{rel: d.rel, disk: d.diskText}
		if d.source && d.sourceHasPendingEdits() {
			input.source = true
			input.text = d.sourceEffectiveText()
		} else if d.ed != nil {
			input.doc = d.ed.Doc.Clone()
			if undo {
				current := map[string]bool{}
				input.doc.MapImages(func(u string) string { current[u] = true; return u })
				for _, u := range d.ed.ImageURLs() {
					if !current[u] {
						input.extra = append(input.extra, u)
					}
				}
			}
		}
		if d.isDatabase() {
			if db := d.dbView.Store.Database(); db != nil {
				input.extra = append(input.extra, db.Cover)
			}
			for _, rec := range d.dbView.Store.Records() {
				input.extra = append(input.extra, rec.Cover)
				for _, val := range rec.Props {
					input.extra = append(input.extra, val.List...)
					input.extra = append(input.extra, val.Text)
				}
			}
		}
		live = append(live, input)
	}
	return live
}

// Only the explicit overwrite action needs an up-to-date list. Opening and
// paging through images do not enumerate the space.
func (a *App) checkImageRefs(sp *space.Space, full string, cur imageRefCurrentTarget, info editor.ImageRefInfo, done func(editor.ImageRefInfo, error)) {
	if !info.CanOverwriteAll || sp == nil || sp.IsExternal() {
		done(info, nil)
		return
	}
	snapshot := *sp
	live := a.liveImageRefs(sp, false, "")
	gen, versions, prior := a.imgRefGen, a.imageRevisions(sp), a.imgRefCache
	target := canonicalPath(full)
	finish := func(refs attachmentRefs) {
		if refs.err != nil || gen != a.imgRefGen || sp.Root != snapshot.Root || a.state.Get(sp.ID) != sp || !maps.Equal(versions, a.imageRevisions(sp)) || canonicalPath(full) != target {
			a.notify("图片引用可能已变化，请重试")
			done(editor.ImageRefInfo{}, errConflict)
			return
		}
		a.imgRefCache = refs.index
		info.RefCount, info.Refs = a.imageRefDetails(sp, refs, target, cur)
		if info.RefCount == 0 {
			info.CanOverwriteAll = false
		}
		done(info, nil)
	}
	scan := func() attachmentRefs { return scanAttachmentRefs(&snapshot, live, "", true, prior, nil) }
	if post := a.asyncPost(); post != nil {
		go func() { refs := scan(); post(func() { finish(refs) }) }()
	} else {
		finish(scan())
	}
}

func (a *App) freshImageRefs(sp *space.Space) attachmentRefs {
	refs := scanAttachmentRefs(sp, a.liveImageRefs(sp, false, ""), "", true, a.imgRefCache, nil)
	if refs.err == nil {
		a.imgRefCache = refs.index
	}
	return refs
}

func formatRefSideLabel(pos, total int) string {
	switch {
	case total <= 2:
		if pos <= 0 {
			return i18n.T("左")
		}
		return i18n.T("右")
	case total == 3:
		switch pos {
		case 0:
			return i18n.T("左")
		case 1:
			return i18n.T("中间")
		default:
			return i18n.T("右")
		}
	default:
		return fmt.Sprintf(i18n.T("第 %d 列"), pos+1)
	}
}

func (a *App) imageRefDetails(sp *space.Space, refs attachmentRefs, targetEval string, cur imageRefCurrentTarget) (int, []editor.ImageRefSource) {
	count, occs := refs.counts[targetEval], refs.locations[targetEval]
	if len(occs) == 0 {
		return count, nil
	}

	// Count occurrences per doc/card and per (rel, line) to decide when to show
	// line numbers and Left/Right side-by-side labels.
	countInRel := map[string]int{}
	sameLineLists := map[string][]int{} // rel+"\x00"+line -> indices in occs
	for idx, occ := range occs {
		if occ.rel == "" {
			continue
		}
		countInRel[occ.rel]++
		if !occ.isCover && occ.line > 0 {
			lk := fmt.Sprintf("%s\x00%d", occ.rel, occ.line)
			sameLineLists[lk] = append(sameLineLists[lk], idx)
		}
	}
	// Determine which exact occurrence index should carry the "当前" badge.
	currentIdx := -1
	if cur.rel != "" {
		isCardCur := cards.IsCardPath(cur.rel)
		for idx, occ := range occs {
			if occ.rel != cur.rel {
				continue
			}
			switch {
			case isCardCur:
				if cur.cardOrd >= 0 && occ.ord == cur.cardOrd {
					currentIdx = idx
				} else if cur.cardOrd < 0 && cur.isCover && occ.ord == 0 {
					currentIdx = idx
				}
			case cur.isCover:
				if occ.isCover {
					currentIdx = idx
				}
			case cur.inlineAt >= 0:
				if occ.inlineAt == cur.inlineAt {
					currentIdx = idx
				}
			case cur.blockID != "":
				if occ.blockID == cur.blockID {
					currentIdx = idx
				}
			}
			if currentIdx >= 0 {
				break
			}
		}
		if currentIdx < 0 {
			for idx, occ := range occs {
				if occ.rel == cur.rel {
					currentIdx = idx
					break
				}
			}
		}
	}

	// Precompute side-by-side rank for occurrences sharing the same (rel, line).
	sideLabelByIdx := map[int]string{}
	for _, idxs := range sameLineLists {
		if len(idxs) < 2 {
			continue
		}
		sorted := idxs
		sort.Slice(sorted, func(i, j int) bool {
			aOcc, bOcc := occs[sorted[i]], occs[sorted[j]]
			if aOcc.colIndex != bOcc.colIndex {
				return aOcc.colIndex < bOcc.colIndex
			}
			return aOcc.ord < bOcc.ord
		})
		maxTotal := len(sorted)
		for _, idx := range sorted {
			if ct := occs[idx].colTotal; ct > maxTotal {
				maxTotal = ct
			}
		}
		for pos, idx := range sorted {
			slot := pos
			if occs[idx].colTotal >= 2 && occs[idx].colTotal == maxTotal {
				slot = occs[idx].colIndex
			}
			sideLabelByIdx[idx] = formatRefSideLabel(slot, maxTotal)
		}
	}

	type rankedSource struct {
		occ imageRefOccurrence
		src editor.ImageRefSource
	}
	items := make([]rankedSource, 0, len(occs))
	for idx, occ := range occs {
		if occ.rel == "" {
			continue
		}
		var src editor.ImageRefSource
		src.Count = 1
		src.IsCurrent = idx == currentIdx
		baseTag := ""
		switch {
		case cards.IsCardPath(occ.rel):
			src.IsCard = true
			baseTag = i18n.T("卡片")
			if a.cardIndex != nil {
				if c, ok := a.cardIndex.FindByRel(sp.ID, occ.rel); ok && strings.TrimSpace(c.Title) != "" {
					src.Title = strings.TrimSpace(c.Title)
				}
			}
			if src.Title == "" {
				src.Title = strings.TrimSuffix(path.Base(occ.rel), vault.FileExt(occ.rel))
			}
		case strings.HasPrefix(occ.rel, ".arcmd/templates/"):
			src.Title = strings.TrimSuffix(path.Base(occ.rel), vault.FileExt(occ.rel))
			baseTag = i18n.T("模板")
		default:
			src.Title = strings.TrimSuffix(path.Base(occ.rel), vault.FileExt(occ.rel))
			if dir := path.Dir(occ.rel); dir != "." && dir != "" {
				baseTag = dir
			} else {
				baseTag = i18n.T("文档")
			}
		}
		if countInRel[occ.rel] > 1 {
			parts := []string{baseTag}
			if occ.isCover {
				parts = append(parts, i18n.T("封面"))
			} else if occ.line > 0 {
				parts = append(parts, fmt.Sprintf(i18n.T("第 %d 行"), occ.line))
				if side := sideLabelByIdx[idx]; side != "" {
					parts = append(parts, side)
				}
			}
			src.Subtext = strings.Join(parts, " · ")
		} else {
			src.Subtext = baseTag
		}
		items = append(items, rankedSource{occ: occ, src: src})
	}

	sort.Slice(items, func(i, j int) bool {
		ci := cur.rel != "" && items[i].occ.rel == cur.rel
		cj := cur.rel != "" && items[j].occ.rel == cur.rel
		if ci != cj {
			return ci
		}
		if items[i].occ.rel == items[j].occ.rel {
			if items[i].occ.isCover != items[j].occ.isCover {
				return items[i].occ.isCover
			}
			if items[i].occ.line != items[j].occ.line {
				return items[i].occ.line < items[j].occ.line
			}
			if items[i].occ.colIndex != items[j].occ.colIndex {
				return items[i].occ.colIndex < items[j].occ.colIndex
			}
			return items[i].occ.ord < items[j].occ.ord
		}
		if items[i].src.IsCard != items[j].src.IsCard {
			return !items[i].src.IsCard
		}
		if items[i].src.Title != items[j].src.Title {
			return items[i].src.Title < items[j].src.Title
		}
		return items[i].occ.rel < items[j].occ.rel
	})
	out := make([]editor.ImageRefSource, len(items))
	for i, it := range items {
		out[i] = it.src
	}
	return count, out
}

// collectSpaceAttachmentRefs counts local space-relative asset references across
// every resident document (plus optional undo/redo stacks), every markdown/arcmd
// /database file on disk, and space templates. Keys are canonicalPath(full).
func (a *App) collectSpaceAttachmentRefs(sp *space.Space, includeUndo bool) map[string]int {
	return a.collectSpaceAttachmentRefsExcept(sp, includeUndo, "")
}

func (a *App) collectSpaceAttachmentRefsExcept(sp *space.Space, includeUndo bool, excludeRel string) map[string]int {
	return scanAttachmentRefs(sp, a.liveImageRefs(sp, includeUndo, excludeRel), excludeRel, false, nil, nil).counts
}

// scanAttachmentRefs reads the files whose text may have what is looked for; all
// of them when may is nil.
func scanAttachmentRefs(sp *space.Space, live []liveImageRefs, excludeRel string, details bool, prior imageRefIndex, may func(text string) bool) attachmentRefs {
	counts := map[string]int{}
	occsByKey := map[string][]imageRefOccurrence{}
	ordByKeyRel := map[string]int{}
	result := attachmentRefs{counts: counts, locations: occsByKey, index: imageRefIndex{}}
	if sp == nil || sp.IsExternal() {
		return result
	}
	// Match the viewer's absolute and relative paths without admitting
	// attachments outside the space into the reference index.
	root := canonicalPath(sp.Root)
	refKey := func(rel, src string) string {
		src = strings.TrimSpace(src)
		full, err := resolveDisplayImage(sp, rel, src)
		// An address can open a file at a page or a chapter. A name can have a
		// "#" as well, so the whole address comes first.
		if base, _, ok := strings.Cut(src, "#"); ok && base != "" {
			if _, statErr := os.Stat(full); err != nil || statErr != nil {
				full, err = resolveDisplayImage(sp, rel, base)
			}
		}
		if err != nil {
			return ""
		}
		key := canonicalPath(full)
		if !dirWithin(root, key) {
			return ""
		}
		return key
	}
	var recording *parsedImageRefs
	addRefLoc := func(docRel, raw string, loc imageRefOccurrence) {
		u := strings.TrimSpace(raw)
		if u == "" || isRemoteImageURL(u) || strings.HasPrefix(strings.ToLower(u), "data:") {
			return
		}
		if target, _, isSection := wiki.ParseSectionRef(u); isSection {
			u = target
			if u == "" {
				return
			}
		}
		if recording != nil {
			recording.refs = append(recording.refs, indexedImageRef{strings.Clone(raw), loc})
		}
		if key := refKey(docRel, u); key != "" {
			counts[key]++
			if details && docRel != "" {
				rk := key + "\x00" + docRel
				loc.rel = docRel
				loc.ord = ordByKeyRel[rk]
				ordByKeyRel[rk]++
				occsByKey[key] = append(occsByKey[key], loc)
			}
		}
	}
	addRef := func(docRel, raw string) {
		addRefLoc(docRel, raw, imageRefOccurrence{inlineAt: -1})
	}

	checkModelDoc := func(rel string, doc *model.Document) {
		if doc == nil {
			return
		}
		isCard := cards.IsCardPath(rel)
		coverTarget := ""
		if isCard && strings.TrimSpace(doc.Cover) != "" {
			coverTarget = refKey(rel, doc.Cover)
		}
		leafStarts := map[string]int{}
		if details {
			for _, leaf := range doc.Leaves() {
				if leaf.Block != nil && leaf.Block.ID != "" {
					leafStarts[leaf.Block.ID] = leaf.Start
				}
			}
		}
		coverSeenInBody := false
		line := 0
		var walk func(blocks []*model.Block, inRow bool, rowLine, colIdx, colTot int)
		walk = func(blocks []*model.Block, inRow bool, rowLine, colIdx, colTot int) {
			for bi, b := range blocks {
				if b == nil {
					continue
				}
				switch b.Kind {
				case "columns":
					line++
					baseLine := line
					nCols := len(b.Children)
					maxEnd := baseLine
					for ci, col := range b.Children {
						if col == nil {
							continue
						}
						colStart := baseLine
						walk(col.Children, true, colStart, ci, nCols)
						if end := colStart + max(0, len(col.Children)-1); end > maxEnd {
							maxEnd = end
						}
					}
					if maxEnd > line {
						line = maxEnd
					}
					continue
				case "table":
					for _, row := range b.Children {
						if row == nil {
							continue
						}
						line++
						rLine := line
						nCols := len(row.Children)
						for ci, cell := range row.Children {
							if cell == nil {
								continue
							}
							walk([]*model.Block{cell}, true, rLine, ci, nCols)
						}
					}
					continue
				}

				curLine := rowLine
				if !inRow {
					line++
					curLine = line
				} else if bi > 0 {
					curLine = rowLine + bi
				}

				if b.Kind == "image" {
					addRefLoc(rel, b.URL, imageRefOccurrence{
						blockID:  b.ID,
						inlineAt: -1,
						line:     curLine,
						colIndex: colIdx,
						colTotal: colTot,
					})
					if coverTarget != "" && !coverSeenInBody {
						if refKey(rel, b.URL) == coverTarget {
							coverSeenInBody = true
						}
					}
				}

				imgRuns := 0
				for _, r := range b.Runs {
					if r.Image.URL != "" {
						imgRuns++
					}
				}
				startOff, hasStart := leafStarts[b.ID]
				off := 0
				imgSlot := 0
				for _, r := range b.Runs {
					if r.Image.URL != "" {
						inlinePos := -1
						if hasStart {
							inlinePos = startOff + off
						}
						ci, ct := colIdx, colTot
						if ct < 2 && imgRuns >= 2 {
							ci, ct = imgSlot, imgRuns
						}
						addRefLoc(rel, r.Image.URL, imageRefOccurrence{
							blockID:  b.ID,
							inlineAt: inlinePos,
							line:     curLine,
							colIndex: ci,
							colTotal: ct,
						})
						imgSlot++
						if coverTarget != "" && !coverSeenInBody {
							if refKey(rel, r.Image.URL) == coverTarget {
								coverSeenInBody = true
							}
						}
					}
					if r.Style.Link != "" {
						addRefLoc(rel, r.Style.Link, imageRefOccurrence{
							blockID:  b.ID,
							inlineAt: -1,
							line:     curLine,
							colIndex: colIdx,
							colTotal: colTot,
						})
					}
					off += model.Len(r.Text)
				}
				if len(b.Children) > 0 {
					walk(b.Children, false, 0, 0, 0)
				}
			}
		}
		walk(doc.Blocks, false, 0, 0, 0)
		// For knowledge cards, frontmatter cover is a selector pointing to one
		// of the card's own body images, not a second independent asset slot.
		if !isCard || !coverSeenInBody {
			addRefLoc(rel, doc.Cover, imageRefOccurrence{inlineAt: -1, isCover: true, line: 0})
		}
	}

	checkFrontmatter := func(rel string, text string, skipCover bool) {
		fm, _, hasFM, _ := database.SplitFrontmatter(text)
		if !hasFM || fm == nil {
			return
		}
		seen := map[string]bool{}
		addFMRef := func(raw string) {
			u := strings.TrimSpace(raw)
			if u == "" || seen[u] {
				return
			}
			seen[u] = true
			addRef(rel, u)
		}
		for _, k := range []string{"cover", "Cover", "image", "files", "attachments"} {
			if skipCover && (k == "cover" || k == "Cover") {
				continue
			}
			if fv, ok := fm.Get(k); ok {
				if fv.Kind == database.FMList {
					for _, item := range fv.List {
						addFMRef(item)
					}
				} else if fv.Scalar != "" {
					addFMRef(fv.Scalar)
				}
			}
		}
		// Scan raw YAML lines for any relative image/asset paths in custom keys.
		for _, line := range strings.Split(fm.Format(), "\n") {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") {
				continue
			}
			if strings.HasPrefix(trimmed, "- ") {
				val := strings.TrimSpace(strings.TrimPrefix(trimmed, "- "))
				val = strings.Trim(val, `"'`)
				if isImage(val) || strings.Contains(val, "/") {
					addFMRef(val)
				}
				continue
			}
			if key, after, ok := strings.Cut(trimmed, ":"); ok {
				if skipCover && strings.EqualFold(strings.TrimSpace(key), "cover") {
					continue
				}
				val := strings.TrimSpace(after)
				val = strings.Trim(val, `"'`)
				if val != "" && (isImage(val) || strings.Contains(val, "/")) {
					addFMRef(val)
				}
			}
		}
	}

	checkMarkdownText := func(rel, text string) {
		if doc, err := imageDocument(rel, text); err == nil {
			checkFrontmatter(rel, text, true)
			checkModelDoc(rel, doc)
		} else {
			result.err = err
			checkFrontmatter(rel, text, false)
		}
	}

	resident := map[string]string{}
	for _, input := range live {
		resident[input.rel] = input.disk
		if input.source {
			checkMarkdownText(input.rel, input.text)
			continue
		}
		if input.disk != "" && vault.IsMarkdown(input.rel) {
			checkFrontmatter(input.rel, input.disk, input.doc != nil)
		}
		checkModelDoc(input.rel, input.doc)
		for _, raw := range input.extra {
			addRef(input.rel, raw)
		}
	}
	read := func(rel string) {
		if excludeRel != "" && rel == excludeRel || vault.IsWhiteboard(rel) || vault.IsPDF(rel) || vault.IsBook(rel) || vault.IsMDZ(rel) {
			return
		}
		disk, open := resident[rel]
		if open && !details {
			return
		}
		text, err := vault.Read(sp.Root, rel)
		if err != nil {
			result.err = err
			return
		}
		if open {
			if disk != text {
				result.err = errConflict
			}
			return
		}
		if vault.IsDatabase(rel) {
			db, err := database.DecodeDatabaseMarkdown(text)
			if err != nil {
				result.err = err
				return
			}
			if db != nil {
				addRef(rel, db.Cover)
			}
			return
		}
		// Card cover selectors depend on the current asset resolution.
		if !details || cards.IsCardPath(rel) {
			checkMarkdownText(rel, text)
			return
		}
		item := parsedImageRefs{digest: sha256.Sum256([]byte(text))}
		if old, ok := prior[rel]; ok && old.digest == item.digest {
			for _, ref := range old.refs {
				addRefLoc(rel, ref.raw, ref.loc)
			}
			result.index[rel] = old
			return
		}
		recording = &item
		checkMarkdownText(rel, text)
		recording = nil
		result.index[rel] = item
	}
	docs, err := vault.List(sp.Root)
	if err != nil {
		result.err = err
	}
	var paths []string
	for _, entry := range docs {
		paths = append(paths, entry.Path)
	}
	tpls, err := templates.List(sp.Root)
	if err != nil {
		result.err = err
	}
	for _, tpl := range tpls {
		paths = append(paths, tpl.Path)
	}
	without := make([]bool, len(paths))
	if may != nil {
		inParallel(len(paths), func(i int) {
			text, err := os.ReadFile(filepath.Join(sp.Root, filepath.FromSlash(paths[i])))
			without[i] = err == nil && !may(string(text))
		})
	}
	for i, rel := range paths {
		if !without[i] {
			read(rel)
		}
	}
	return result
}

func (a *App) canSafelyMutateSpaceImage(d *document, src string) (string, string, bool) {
	if d == nil || d.space == nil || d.space.IsExternal() {
		return "", "", false
	}
	if _, _, section := wiki.ParseSectionRef(src); section {
		return "", "", false
	}
	full, err := resolveSpaceImage(d.space, d.rel, src)
	if err != nil {
		return "", "", false
	}
	rel, ok := a.resolveSpaceImageInSpace(d.space, full)
	if !ok {
		return "", "", false
	}
	refs := a.freshImageRefs(d.space)
	return full, rel, refs.err == nil && refs.counts[canonicalPath(full)] <= 1
}
