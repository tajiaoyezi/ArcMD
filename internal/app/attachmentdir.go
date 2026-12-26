package app

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// imageKey is a picture resolution's cache key: the document showing it and
// the URL it is referenced by.
type imageKey struct {
	doc *document
	url string
}

// resolvedImage is where a URL's picture file was found, or why it could
// not be resolved at all.
type resolvedImage struct {
	full string
	err  error
}

// attachmentRelink serializes scans for a space. Moves received during a
// scan are retained together, so a subsequent scan can follow chained moves.
type attachmentRelink struct {
	root    string
	moves   map[string]string
	running bool
	again   bool
}

type attachmentRewrite struct {
	rel, before, after string
}

// attachmentFolder is the folder the space keeps its attachments in, as a
// slash path relative to the space's root. Empty keeps attachments beside each
// document (assets/ or <document>.assets/).
func attachmentFolder(sp *space.Space) string {
	if sp == nil || sp.IsExternal() {
		return ""
	}
	return sp.AttachmentsDir
}

// perDocAssets reports whether sp places new attachments in a per-document
// <document>.assets/ folder beside each document.
func perDocAssets(sp *space.Space) bool {
	return sp != nil && !sp.IsExternal() && sp.AttachmentsDir == "" && sp.PerDocAssets
}

// attachmentAssetsName returns the space's beside-document attachment
// folder name ("assets" when not customized).
func attachmentAssetsName(sp *space.Space) string {
	if sp == nil || sp.IsExternal() {
		return assetsDir
	}
	return sp.AssetsName()
}

// docSubdirAssets reports whether sp organizes attachments into per-document
// subdirectories (either beside-doc <assets>/<doc>/ or <folder>/<docSubdir>/).
func docSubdirAssets(sp *space.Space) bool {
	return sp != nil && !sp.IsExternal() && !perDocAssets(sp) && sp.DocSubdirAssets
}

// besideDocSubdirAssets reports whether sp places attachments into
// <docDir>/<assetsName>/<doc>/ beside each document.
func besideDocSubdirAssets(sp *space.Space) bool {
	return sp != nil && !sp.IsExternal() && sp.AttachmentsDir == "" && !sp.PerDocAssets && sp.DocSubdirAssets
}

type docAssetDest struct {
	writeDir   string
	urlDir     string
	folderMode bool
}

// resolveDocAssetDest returns the space-relative writeDir, urlDir, and whether
// URLs should be computed relative to docDir for docRel in sp.
func resolveDocAssetDest(sp *space.Space, docDir, docRel string, existingURLs ...string) docAssetDest {
	if docDir == "." {
		docDir = ""
	}
	if sp == nil || sp.IsExternal() {
		return docAssetDest{
			writeDir: path.Join(docDir, assetsDir),
			urlDir:   assetsDir,
		}
	}
	if folder := attachmentFolder(sp); folder != "" {
		writeDir := folder
		if sp.DocSubdirAssets && docRel != "" {
			if sub := spaceDocSubdirName(sp.Root, folder, docRel, existingURLs...); sub != "" {
				writeDir = path.Join(folder, sub)
			}
		}
		return docAssetDest{
			writeDir:   writeDir,
			urlDir:     writeDir,
			folderMode: true,
		}
	}
	if perDocAssets(sp) && docRel != "" {
		docAssets := vault.DocAssetsDirName(docRel)
		return docAssetDest{
			writeDir: path.Join(docDir, docAssets),
			urlDir:   docAssets,
		}
	}
	aname := attachmentAssetsName(sp)
	if sp.DocSubdirAssets && docRel != "" {
		subRel := vault.DocSubdirAssetsDirName(docRel, aname)
		return docAssetDest{
			writeDir: path.Join(docDir, subRel),
			urlDir:   subRel,
		}
	}
	return docAssetDest{
		writeDir: path.Join(docDir, aname),
		urlDir:   aname,
	}
}

// spaceDocSubdirName picks the subdirectory name under a space-level attachment
// folder for docRel, reusing any existing subdir referenced by existingURLs and
// disambiguating cross-folder stem collisions with parent folder prefixes.
func spaceDocSubdirName(root, folder, docRel string, existingURLs ...string) string {
	cleanDoc := path.Clean(filepath.ToSlash(docRel))
	stem := vault.DocAssetSubdirName(cleanDoc)
	if stem == "" {
		return ""
	}
	docDir := path.Dir(cleanDoc)
	if docDir == "." {
		docDir = ""
	}
	folderPrefix := ""
	if folder != "." {
		folderPrefix = folder + "/"
	}
	for _, raw := range existingURLs {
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
		var rest string
		if folder == "." {
			rest = candRel
		} else if strings.HasPrefix(candRel, folderPrefix) {
			rest = strings.TrimPrefix(candRel, folderPrefix)
		} else {
			continue
		}
		seg, tail, ok := strings.Cut(rest, "/")
		if !ok || seg == "" || tail == "" {
			continue
		}
		if _, ok := existingFile(root, candRel); ok {
			return seg
		}
	}

	docs, _ := vault.List(root)
	hasConflict := false
	otherDocs := make([]string, 0, len(docs))
	for _, d := range docs {
		p := path.Clean(filepath.ToSlash(d.Path))
		if p == cleanDoc {
			continue
		}
		if folder != "." && strings.HasPrefix(p, folderPrefix) {
			continue
		}
		otherDocs = append(otherDocs, p)
		if strings.EqualFold(vault.DocAssetSubdirName(p), stem) {
			hasConflict = true
		}
	}
	baseCand := stem
	if hasConflict && docDir != "" {
		baseCand = strings.ReplaceAll(docDir, "/", "-") + "-" + stem
	}
	isTaken := func(cand string) bool {
		if cand == "" || cand == "." || cand == ".." {
			return true
		}
		for _, other := range otherDocs {
			oStem := vault.DocAssetSubdirName(other)
			if strings.EqualFold(oStem, cand) {
				oDir := path.Dir(other)
				if oDir == "." {
					oDir = ""
				}
				// Another doc without prefix or same prefix would naturally claim cand.
				if oDir == "" || strings.EqualFold(strings.ReplaceAll(oDir, "/", "-")+"-"+oStem, cand) {
					return true
				}
			} else {
				oDir := path.Dir(other)
				if oDir != "." && oDir != "" && strings.EqualFold(strings.ReplaceAll(oDir, "/", "-")+"-"+oStem, cand) {
					return true
				}
			}
		}
		if full, err := vault.Resolve(root, path.Join(folder, cand)); err == nil {
			if fi, stErr := os.Stat(full); stErr == nil && fi.IsDir() {
				if entries, rErr := os.ReadDir(full); rErr == nil && len(entries) > 0 {
					return true
				}
			}
		}
		return false
	}
	for i := 1; ; i++ {
		cand := baseCand
		if i > 1 {
			cand = fmt.Sprintf("%s-%d", baseCand, i)
		}
		if !isTaken(cand) {
			return cand
		}
	}
}

func attachmentModeLabel(sp *space.Space) string {
	aname := attachmentAssetsName(sp)
	if folder := attachmentFolder(sp); folder != "" {
		if sp != nil && sp.DocSubdirAssets {
			return fmt.Sprintf(i18n.T("%s/文档名"), folder)
		}
		return folder
	}
	if perDocAssets(sp) {
		return i18n.T("文档同名的 .assets")
	}
	if besideDocSubdirAssets(sp) {
		return fmt.Sprintf(i18n.T("%s/文档名"), aname)
	}
	if aname != assetsDir {
		return fmt.Sprintf(i18n.T("文档旁的 %s"), aname)
	}
	return i18n.T("文档旁的 assets")
}

// docRelativeURL is the Markdown URL of a space-relative file as the
// document at docDir writes it: GitHub, VS Code and the HTML export resolve
// image paths against the document, so a document in a subfolder points at
// the folder with ../ segments.
func docRelativeURL(docDir, fileRel string) string {
	rel, ok := slashRel(docDir, fileRel)
	if !ok {
		rel = fileRel
	}
	return escapeImagePath(rel)
}

// slashRel is a clean slash path target seen from the clean slash folder
// base ("" for the root), sharing common directory segments before adding ../
// once per remaining folder level.
func slashRel(base, target string) (string, bool) {
	if target == "" || target == "." || target == ".." || strings.HasPrefix(target, "../") {
		return "", false
	}
	target = path.Clean(target)
	if target == "" || target == "." || target == ".." || strings.HasPrefix(target, "../") {
		return "", false
	}
	if base == "" || base == "." {
		return target, true
	}
	base = path.Clean(base)
	if base == "." {
		return target, true
	}
	if base == ".." || strings.HasPrefix(base, "../") {
		return "", false
	}
	bSegs := strings.Split(base, "/")
	tSegs := strings.Split(target, "/")
	common := 0
	for common < len(bSegs) && common < len(tSegs)-1 && bSegs[common] == tSegs[common] {
		common++
	}
	return strings.Repeat("../", len(bSegs)-common) + strings.Join(tSegs[common:], "/"), true
}

var imagePathEscaper = strings.NewReplacer(
	"%", "%25",
	" ", "%20",
	"#", "%23",
	"?", "%3F",
	"<", "%3C",
	">", "%3E",
)

// escapeImagePath keeps URLs Markdown links can hold: spaces and URL
// metacharacters become percent escapes, which reading unescapes again.
func escapeImagePath(rel string) string {
	return imagePathEscaper.Replace(rel)
}

// folderPath returns the disk path of a slash folder relative to root; "."
// is the root itself, which vault.Resolve does not accept.
func folderPath(root, folder string) (string, bool) {
	if folder == "." {
		return root, true
	}
	full, err := vault.Resolve(root, folder)
	if err != nil {
		return "", false
	}
	return full, true
}

// existingFile returns the disk path of a slash file relative to root when
// it exists as a file.
func existingFile(root, rel string) (string, bool) {
	full, err := vault.Resolve(root, rel)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(full)
	if err != nil || info.IsDir() {
		return "", false
	}
	return full, true
}

// chooseAttachmentsFolder asks where the space keeps its attachments, off
// the main thread as the dialog blocks.
func (a *App) chooseAttachmentsFolder(sp *space.Space) {
	if sp == nil || sp.IsExternal() || a.win == nil {
		return
	}
	start := sp.Root
	if f := attachmentFolder(sp); f != "" && f != "." {
		start = filepath.Join(sp.Root, filepath.FromSlash(f))
	}
	win := a.win
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: win, Title: i18n.T("选择附件目录"), Directory: true,
			DefaultPath: start, CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		win.Update(func() { a.setAttachmentsFolder(sp, paths[0]) })
	}()
}

// setAttachmentsFolder records dir as the space's attachment folder: an
// absolute path is turned into one inside the space (both sides resolved
// through symbolic links, as macOS hands out /var for /private/var), and ""
// goes back to an assets folder beside each document. Documents already
// pointing where the folder moved to are relinked, then spaces.json keeps
// the choice.
func (a *App) finishAttachmentModeChange(sp *space.Space) {
	a.saveState()
	a.invalidateResolvedImages()
	delete(a.attachmentRelinks, sp.ID)
	delete(a.pageTrees, sp.ID)
	if sp == a.state.ActiveSpace() {
		a.refreshTree()
	}
}

func (a *App) setAttachmentsFolder(sp *space.Space, dir string) {
	if sp == nil || sp.IsExternal() {
		return
	}
	root := sp.Root
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if filepath.IsAbs(dir) {
		resolved := dir
		if through, err := filepath.EvalSymlinks(dir); err == nil {
			resolved = through
		}
		rel, err := filepath.Rel(root, resolved)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			a.notify("附件目录必须在空间文件夹内。")
			return
		}
		dir = filepath.ToSlash(rel)
	}
	if !sp.SetAttachmentsDir(dir) {
		a.notify("附件目录必须在空间文件夹内。")
		return
	}
	a.finishAttachmentModeChange(sp)
	a.notify("附件目录已设为「%s」。", attachmentModeLabel(sp))
}

func (a *App) setPerDocAssets(sp *space.Space, on bool) {
	if sp == nil || sp.IsExternal() {
		return
	}
	sp.SetPerDocAssets(on)
	a.finishAttachmentModeChange(sp)
	a.notify("附件目录已设为「%s」。", attachmentModeLabel(sp))
}

func (a *App) setBesideDocSubdirAssets(sp *space.Space) {
	if sp == nil || sp.IsExternal() {
		return
	}
	sp.SetAttachmentsDir("")
	sp.SetPerDocAssets(false)
	sp.SetDocSubdirAssets(true)
	a.finishAttachmentModeChange(sp)
	a.notify("附件目录已设为「%s」。", attachmentModeLabel(sp))
}

func (a *App) setDocSubdirAssets(sp *space.Space, on bool) {
	if sp == nil || sp.IsExternal() {
		return
	}
	sp.SetDocSubdirAssets(on)
	a.finishAttachmentModeChange(sp)
	a.notify("附件目录已设为「%s」。", attachmentModeLabel(sp))
}

func (a *App) setAssetsDirName(sp *space.Space, name string) bool {
	if sp == nil || sp.IsExternal() {
		return false
	}
	if !sp.SetAssetsDirName(name) {
		return false
	}
	a.finishAttachmentModeChange(sp)
	a.notify("默认附件目录名已设为「%s」。", sp.AssetsName())
	return true
}

type assetsDirNameModal struct {
	open    bool
	spaceID string
	name    string
}

func (a *App) openAssetsDirNameModal(sp *space.Space) {
	defer a.modelChanged()
	if sp == nil || sp.IsExternal() {
		return
	}
	a.assetsNameModal = assetsDirNameModal{
		open:    true,
		spaceID: sp.ID,
		name:    sp.AssetsDirName,
	}
}

func (a *App) assetsDirNameView() {
	m := &a.assetsNameModal
	if !m.open {
		return
	}
	sp := a.state.Get(m.spaceID)
	if sp == nil || sp.IsExternal() {
		m.open = false
		return
	}
	a.spaceModal("assets-dir-name", &m.open, func(t *ui.Theme) {
		ui.Column().Key("assets-dir-name-body").Style(s.Width(380), s.Gap(12)).Children(func() {
			ui.Text(i18n.T("自定义默认附件目录名")).Style(s.FontSize(16), s.FontWeight(600))
			ui.Textf(i18n.T("修改「%s」在文档旁使用的默认附件目录名称（留空为 assets）。现有目录中的附件不会自动迁移。"), sp.Name).
				Style(s.FontSize(12), s.TextColor(t.TextMuted))
			in := a.textInput(&m.name).Placeholder(assetsDir)
			in.AutoFocus().Label(i18n.T("默认目录名"))
			valid := func() bool { a.watchModel(); _, ok := space.CleanAssetsDirName(m.name); return ok }
			ui.Show(func() bool { return !valid() }, func() {
				ui.Text(i18n.T("目录名不能为空白符号或包含路径分隔符、特殊字符，也不能使用隐藏名、node_modules 或以 .assets 结尾。")).Style(s.FontSize(12), s.TextColor(t.Warning))
			})
			submit := func() {
				if valid() && a.setAssetsDirName(sp, m.name) {
					m.open = false
				}
			}
			in.OnSubmit(func() {
				submit()
			})
			ui.Row().Style(s.Gap(8), s.Justify(s.End)).Children(func() {
				a.button("assets-dir-name-reset", i18n.T("恢复默认"), sbtnGhost, false).OnClick(func() {
					m.name = ""
					if a.setAssetsDirName(sp, "") {
						m.open = false
					}
				})
				ui.Spacer().Style(s.Grow(1))
				a.button("assets-dir-name-cancel", i18n.T("取消"), sbtnSecondary, false).OnClick(func() {
					m.open = false
				})
				a.button("assets-dir-name-ok", i18n.T("确定"), sbtnPrimary, false).Disabled(func() bool { return !valid() }).OnClick(func() {
					submit()
				})
			})
		})
	})
}

// attachmentMatches lists where url may live under the space's attachment
// folder now, as space-relative paths of existing files, best first: the
// path the URL names under the folder, its bare name, an assets/ prefix
// stripped, and finally any file of that name in the folder, shallowest and
// exact-case first. These candidates are for reading only; rewriting needs
// a recorded move, since a unique basename does not establish ownership.
func attachmentMatches(sp *space.Space, root, docRel, url string) []string {
	folder := attachmentFolder(sp)
	if folder == "" || sp.IsExternal() {
		return nil
	}
	decoded := unescapeImagePath(url)
	decoded = strings.ReplaceAll(decoded, `\`, "/")
	if decoded == "" || path.IsAbs(decoded) || strings.ContainsAny(decoded, `:`+"\x00") {
		return nil
	}
	candidates := attachmentCandidates(sp, docRel, decoded)
	if len(candidates) == 0 {
		return nil
	}
	var matches []string
	add := func(rel string) {
		rel = path.Clean(rel)
		if rel == "." || slices.Contains(matches, rel) {
			return
		}
		if _, ok := existingFile(root, rel); ok {
			matches = append(matches, rel)
		}
	}
	for _, rel := range candidates {
		add(rel)
	}
	if len(matches) > 0 {
		return matches
	}
	// The file sits deeper in the attachment folder: match it by name.
	for _, rel := range findInAttachmentFolder(root, folder, path.Base(path.Clean(decoded))) {
		add(rel)
	}
	return matches
}

// attachmentCandidates lists where in the attachment folder of sp the file may
// be that the document at docRel names decoded.
func attachmentCandidates(sp *space.Space, docRel, decoded string) []string {
	folder := attachmentFolder(sp)
	clean := path.Clean(decoded)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		clean = path.Clean(path.Join(path.Dir(filepath.ToSlash(docRel)), decoded))
	}
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return nil
	}
	candidates := []string{path.Join(folder, clean)}
	if folder != "." && strings.HasPrefix(clean, folder+"/") {
		candidates = append(candidates, path.Join(folder, strings.TrimPrefix(clean, folder+"/")))
	}
	candidates = append(candidates, path.Join(folder, path.Base(clean)))
	if seg, rest, ok := strings.Cut(clean, "/"); ok && vault.IsAssetsDirNameWith(seg, attachmentAssetsName(sp)) {
		candidates = append(candidates, path.Join(folder, rest))
	}
	return candidates
}

// findInAttachmentFolder lists the files named name anywhere under folder,
// exact case matches before the rest, shallower paths before deeper ones.
func findInAttachmentFolder(root, folder, name string) []string {
	if name == "" || name == "." || name == "/" {
		return nil
	}
	base, ok := folderPath(root, folder)
	if !ok {
		return nil
	}
	prefix := ""
	if folder != "." {
		prefix = folder + "/"
	}
	type hit struct {
		rel   string
		exact bool
		depth int
	}
	var hits []hit
	_ = filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != base && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || !strings.EqualFold(d.Name(), name) {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if !strings.HasPrefix(rel, prefix) {
			return nil
		}
		hits = append(hits, hit{rel, d.Name() == name, strings.Count(rel, "/")})
		return nil
	})
	slices.SortFunc(hits, func(a, b hit) int {
		if a.exact != b.exact {
			if a.exact {
				return -1
			}
			return 1
		}
		if a.depth != b.depth {
			return a.depth - b.depth
		}
		return strings.Compare(a.rel, b.rel)
	})
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.rel
	}
	return out
}

// renameMoves collects the real file moves a batch of watch events made, as
// space-relative old → new paths, so relocations follow where files went
// instead of guessing by name. The dot-named temporaries of ArcMD's own
// atomic writes are left out.
func renameMoves(sp *space.Space, events []mygo.FileEvent) map[string]string {
	if sp == nil || sp.IsExternal() {
		return nil
	}
	var moves map[string]string
	for _, e := range events {
		if e.Op != mygo.FileRename || e.OldPath == "" {
			continue
		}
		if strings.HasPrefix(path.Base(e.OldPath), ".") {
			continue
		}
		from, to := path.Clean(filepath.ToSlash(e.OldPath)), path.Clean(filepath.ToSlash(e.Path))
		if from == "." || to == "." || path.IsAbs(from) || path.IsAbs(to) ||
			from == ".." || to == ".." || strings.HasPrefix(from, "../") || strings.HasPrefix(to, "../") {
			continue
		}
		if from == to {
			continue
		}
		if moves == nil {
			moves = map[string]string{}
		}
		if previous, ok := moves[from]; ok && previous != to {
			moves[from] = "" // a reused source path cannot identify one old file
		} else {
			moves[from] = to
		}
	}
	return moves
}

// moveTarget follows a space-relative path through the moves: the path
// itself, or the folder holding it, went from one place to another. The
// most specific move wins.
func moveTarget(moves map[string]string, rel string) (string, bool) {
	seen := map[string]bool{}
	used := map[string]bool{}
	current := rel
	for !seen[current] {
		seen[current] = true
		next, from := singleMoveTarget(moves, current, used)
		if from == "" {
			return current, current != rel
		}
		if next == "" {
			return "", false
		}
		used[from] = true
		current = next
	}
	return "", false // a cyclic batch cannot identify a destination
}

func singleMoveTarget(moves map[string]string, rel string, used map[string]bool) (string, string) {
	if len(moves) == 0 || rel == "" {
		return "", ""
	}
	bestFrom, bestTo := "", ""
	for from, to := range moves {
		if used[from] {
			continue
		}
		var cand string
		switch {
		case rel == from:
			cand = to
		case strings.HasPrefix(rel, from+"/"):
			cand = to + rel[len(from):]
		default:
			continue
		}
		if bestFrom == "" || len(from) > len(bestFrom) {
			bestFrom, bestTo = from, cand
		}
	}
	return bestTo, bestFrom
}

// attachmentRelocations follows recorded moves only. A pre-existing broken
// reference must never be repaired using another document's same-named file.
func attachmentRelocations(sp *space.Space, rel string, urls []string, moves map[string]string) map[string]string {
	if attachmentFolder(sp) == "" || sp.IsExternal() || len(moves) == 0 {
		return nil
	}
	root, docRel, err := fileLocation(sp, rel)
	if err != nil {
		return nil
	}
	if canonical, err := filepath.EvalSymlinks(root); err == nil {
		root = canonical
	}
	docDir := path.Dir(filepath.ToSlash(docRel))
	var moved map[string]string
	set := func(url, to string) {
		if moved == nil {
			moved = map[string]string{}
		}
		moved[url] = to
	}
	for _, url := range urls {
		direct, err := localImageFile(root, docRel, url)
		if err != nil {
			continue
		}
		if info, err := os.Stat(direct); err == nil && !info.IsDir() {
			continue
		}
		// Only the document-relative path identifies the original file.
		// A legacy root-relative or basename fallback is safe for reading,
		// but cannot distinguish a missing local picture from another one.
		old, err := filepath.Rel(root, direct)
		if err != nil {
			continue
		}
		old = filepath.ToSlash(old)
		if old == ".." || strings.HasPrefix(old, "../") {
			continue
		}
		to, ok := moveTarget(moves, old)
		if !ok {
			continue
		}
		if _, ok := existingFile(root, to); !ok {
			continue
		}
		if next := docRelativeURL(docDir, to); next != url {
			set(url, next)
		}
	}
	return moved
}

// relinkAttachments rewrites the image references of the space's documents
// to the space's attachment folder once their files moved there by hand.
// The documents kept open are rebased in place (their autosave writes the
// text). Enumeration, reading and parsing of closed documents run off the
// UI thread; each proposed write is checked again on the UI thread so a
// document opened meanwhile cannot be changed behind its editor.
func (a *App) relinkAttachments(sp *space.Space, moves map[string]string) {
	if sp == nil || sp.IsExternal() || attachmentFolder(sp) == "" || len(moves) == 0 {
		return
	}
	if folder, ok := folderPath(sp.Root, attachmentFolder(sp)); !ok || !isDir(folder) {
		return
	}
	resident := map[string]bool{}
	for _, d := range a.residentDocuments() {
		if d.space != sp {
			continue
		}
		resident[d.rel] = true
		if d.loadErr != nil || d.isWhiteboard() || d.isPDF() || d.isBook() || d.isMDZ() || d.isDatabase() || d.source || d.ed.ReadOnly {
			continue
		}
		urls := d.ed.ImageURLs()
		for _, url := range d.ed.LinkURLs() {
			if a.isAttachmentLink(sp, d.rel, url) {
				urls = append(urls, url)
			}
		}
		if moved := attachmentRelocations(sp, d.rel, urls, moves); len(moved) > 0 {
			d.ed.RelocateImages(moved)
			d.ed.RelocateLinks(moved)
		}
	}
	if a.attachmentRelinks == nil {
		a.attachmentRelinks = map[string]*attachmentRelink{}
	}
	job := a.attachmentRelinks[sp.ID]
	if job == nil || job.root != sp.Root {
		job = &attachmentRelink{root: sp.Root, moves: map[string]string{}}
		a.attachmentRelinks[sp.ID] = job
	}
	for from, to := range moves {
		if previous, ok := job.moves[from]; ok && previous != to {
			job.moves[from] = ""
		} else {
			job.moves[from] = to
		}
	}
	if job.running {
		job.again = true
		return
	}
	job.running = true
	// Workers own immutable inputs and never access live application state.
	snapshot := space.Space{
		ID:              sp.ID,
		Root:            sp.Root,
		AttachmentsDir:  sp.AttachmentsDir,
		PerDocAssets:    sp.PerDocAssets,
		DocSubdirAssets: sp.DocSubdirAssets,
		AssetsDirName:   sp.AssetsDirName,
	}
	moves = maps.Clone(job.moves)
	post := a.runAsync
	if post == nil && a.win != nil {
		post = a.win.Update
	}
	valid := func() bool {
		return a.attachmentRelinks[sp.ID] == job && a.state.Get(sp.ID) == sp &&
			sp.Root == snapshot.Root && sp.AttachmentsDir == snapshot.AttachmentsDir
	}
	deliver := func(change attachmentRewrite) {
		if !valid() {
			return
		}
		a.applyAttachmentRewrite(sp, change)
	}
	done := func() {
		if a.attachmentRelinks[sp.ID] != job {
			return
		}
		delete(a.attachmentRelinks, sp.ID)
		if job.again && a.state.Get(sp.ID) == sp && sp.Root == snapshot.Root {
			a.relinkAttachments(sp, job.moves)
		}
	}
	scan := func() {
		docs, _ := vault.List(snapshot.Root)
		for _, info := range docs {
			if resident[info.Path] || vault.IsWhiteboard(info.Path) || vault.IsPDF(info.Path) || vault.IsBook(info.Path) || vault.IsMDZ(info.Path) || vault.IsDatabase(info.Path) {
				continue
			}
			text, err := readFile(&snapshot, info.Path)
			if err != nil {
				continue
			}
			if change, ok := prepareAttachmentRewrite(&snapshot, info.Path, text, moves); ok {
				if post != nil {
					post(func() { deliver(change) })
				} else {
					deliver(change)
				}
			}
		}
		if post != nil {
			post(done)
		} else {
			done()
		}
	}
	if post != nil {
		go scan()
	} else {
		scan() // headless tests without a main-thread dispatcher
	}
}

// relinkClosedDoc rewrites one closed document on disk. It is cheap to
// decline: documents without picture syntax are skipped before any
// Markdown is parsed, the file is compared again right before writing so a
// change made meanwhile is never clobbered, and the content as it was is
// kept as a version first.
func (a *App) relinkClosedDoc(sp *space.Space, rel, text string, moves map[string]string) {
	if change, ok := prepareAttachmentRewrite(sp, rel, text, moves); ok {
		a.applyAttachmentRewrite(sp, change)
	}
}

func prepareAttachmentRewrite(sp *space.Space, rel, text string, moves map[string]string) (attachmentRewrite, bool) {
	// Pictures are ![alt](url), ![[obsidian]] or, in legacy .arcmd JSON,
	// "image" blocks; attachment links are ordinary [name](url) links.
	if !strings.Contains(text, "![") && !strings.Contains(text, "](") && !strings.Contains(text, `"image"`) &&
		!strings.Contains(text, "cover:") && !strings.Contains(text, `"cover"`) {
		return attachmentRewrite{}, false
	}
	doc, err := imageDocument(rel, text)
	if err != nil {
		return attachmentRewrite{}, false
	}
	var urls []string
	doc.MapImages(func(url string) string {
		if url != "" && !slices.Contains(urls, url) {
			urls = append(urls, url)
		}
		return url
	})
	doc.MapLinks(func(url string) string {
		if url != "" && !slices.Contains(urls, url) {
			urls = append(urls, url)
		}
		return url
	})
	if len(urls) == 0 {
		return attachmentRewrite{}, false
	}
	moved := attachmentRelocations(sp, rel, urls, moves)
	if len(moved) == 0 {
		return attachmentRewrite{}, false
	}
	out, err := relocateText(rel, text, moved)
	if err != nil || out == text {
		return attachmentRewrite{}, false
	}
	return attachmentRewrite{rel: rel, before: text, after: out}, true
}

func (a *App) applyAttachmentRewrite(sp *space.Space, change attachmentRewrite) {
	if sp.IsReadOnly(change.rel) || a.residentDocument(sp.ID, change.rel) != nil {
		return
	}
	if now, err := readFile(sp, change.rel); err != nil || now != change.before {
		return // the reader changed it meanwhile
	}
	root, name, err := fileLocation(sp, change.rel)
	if err != nil {
		return
	}
	if err := history.Record(a.historyRoot(sp), change.rel, change.before, time.Now(), true); err != nil {
		a.notify("更新图片引用失败。%v", err)
		return
	}
	defer fsutil.Exclusive()()
	if now, err := readFile(sp, change.rel); err != nil || now != change.before {
		return
	}
	if err := vault.Write(root, name, change.after); err != nil {
		a.notify("更新图片引用失败。%v", err)
		return
	}
	a.invalidateResolvedImages()
}

func isDir(full string) bool {
	info, err := os.Stat(full)
	return err == nil && info.IsDir()
}

// underAttachmentFolder reports whether a space-relative path names folder
// or a file inside it. "." stands for the space's root, which holds every
// path.
func underAttachmentFolder(clean, folder string) bool {
	if clean == "" || folder == "" {
		return false
	}
	if folder == "." {
		return true
	}
	if clean == folder || strings.HasPrefix(clean, folder+"/") {
		return true
	}
	return strings.Contains(clean, "/"+folder+"/")
}

// markSelfWrite remembers a file ArcMD just wrote, so the watch events of
// its own asset writes do not start attachment relinking.
func (a *App) markSelfWrite(full string) {
	if a.selfWrites == nil {
		a.selfWrites = map[string]time.Time{}
	}
	a.selfWrites[full] = time.Now()
}

// wroteRecently reports whether ArcMD wrote the file a moment ago.
func (a *App) wroteRecently(full string) bool {
	at, ok := a.selfWrites[full]
	return ok && time.Since(at) < 15*time.Second
}

// selfMove is a file or folder of a space that went from one path to another.
type selfMove struct{ space, from, to string }

// markSelfMove remembers a move that ArcMD followed. The links are about the
// new place then, and would go wrong when read as those of the old one.
func (a *App) markSelfMove(sp *space.Space, from, to string) {
	if sp.IsExternal() || from == to {
		return
	}
	for m, at := range a.selfMoves {
		if time.Since(at) > time.Minute {
			delete(a.selfMoves, m)
		}
	}
	if a.selfMoves == nil {
		a.selfMoves = map[selfMove]time.Time{}
	}
	a.selfMoves[selfMove{sp.ID, from, to}] = time.Now()
}

// movedItself reports whether a watch event is about a move that ArcMD followed
// a moment ago, and forgets the move: the next one like it is another.
func (a *App) movedItself(sp *space.Space, from, to string) bool {
	m := selfMove{sp.ID, from, to}
	at, ok := a.selfMoves[m]
	delete(a.selfMoves, m)
	return ok && time.Since(at) < 15*time.Second
}

func (a *App) pruneSelfWrites() {
	for p, at := range a.selfWrites {
		if time.Since(at) > time.Minute {
			delete(a.selfWrites, p)
		}
	}
}

// attachmentsTouched reports whether a batch of watch events may have moved
// attachments into the space's folder, so the documents should be relinked.
// Only real renames establish the old-to-new relationship. Creates, plain
// saves and ArcMD's atomic publishes never initiate a scan.
func (a *App) attachmentsTouched(sp *space.Space, events []mygo.FileEvent) bool {
	folder := attachmentFolder(sp)
	if folder == "" || sp.IsExternal() {
		return false
	}
	under := func(p string) bool {
		if p == "" {
			return false
		}
		p = path.Clean(filepath.ToSlash(p))
		if p == "." {
			return folder == "."
		}
		if p == ".." || strings.HasPrefix(p, "../") || path.IsAbs(p) {
			return false
		}
		if folder == "." {
			return true
		}
		return p == folder || strings.HasPrefix(p, folder+"/")
	}
	a.pruneSelfWrites()
	for _, e := range events {
		switch e.Op {
		case mygo.FileRename:
			if e.OldPath == "" || strings.HasPrefix(path.Base(e.OldPath), ".") {
				continue
			}
			if full, err := vault.Resolve(sp.Root, filepath.ToSlash(e.Path)); err == nil && a.wroteRecently(full) {
				continue
			}
		default:
			continue // creation alone cannot identify the reference's old file
		}
		if under(e.Path) || under(e.OldPath) {
			return true
		}
		if e.Op == mygo.FileRename && vault.IsAssetsDirNameWith(path.Base(e.OldPath), attachmentAssetsName(sp)) {
			return true
		}
	}
	return false
}
