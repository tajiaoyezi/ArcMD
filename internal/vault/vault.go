// Package vault reads and writes the document files of a space's folder.
// Files on disk are the source of truth: ArcMD keeps no copy of their
// content elsewhere, so any other editor, Git or a sync service can work on
// the same folder.
//
// Paths given to and returned by the package are slash-separated and
// relative to the folder (the root); Resolve refuses those that leave it.
package vault

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
)

// Extensions are the file extensions the vault lists, lowercase.
var Extensions = []string{".md", ".markdown", ".mdx"}

// Compound, raw whiteboard, database, PDF, HTML, EPUB, and MDZip extensions.
const (
	ExtWhiteboard    = ".excalidraw.svg"
	ExtWhiteboardRaw = ".excalidraw"
	ExtDatabase      = ".db.md"
	ExtPDF           = ".pdf"
	ExtHTML          = ".html"
	ExtHTM           = ".htm"
	ExtEPUB          = ".epub"
	ExtMDZ           = ".mdz"
	AssetsSuffix     = ".assets"
)

// IsAssetsDirName reports whether a folder name is a shared "assets" directory
// or a Typora-style per-document "<stem>.assets" directory (excluding ".assets"
// dotfiles, which skipDir already treats as hidden).
func IsAssetsDirName(name string) bool {
	if name == "assets" {
		return true
	}
	return len(name) > len(AssetsSuffix) && !strings.HasPrefix(name, ".") &&
		strings.EqualFold(name[len(name)-len(AssetsSuffix):], AssetsSuffix)
}

// IsAssetsDirNameWith reports whether name is a recognized assets directory,
// including a space's custom beside-document assets folder name.
func IsAssetsDirNameWith(name, customAssetsName string) bool {
	if IsAssetsDirName(name) {
		return true
	}
	return customAssetsName != "" && name == customAssetsName
}

// DocAssetSubdirName returns the safe single-segment subfolder name derived
// from docRel's title stem (for example, "notes/Plan.md" -> "Plan").
func DocAssetSubdirName(docRel string) string {
	stem := strings.TrimSpace(Title(filepath.ToSlash(docRel)))
	if stem == "" || stem == "." || stem == ".." || strings.HasPrefix(stem, ".") || strings.ContainsAny(stem, `/\`+"\x00") {
		return ""
	}
	return stem
}

// DocSubdirAssetsDirName returns the relative two-level attachment path for
// docRel under assetsName (for example, "notes/Plan.md" -> "assets/Plan").
func DocSubdirAssetsDirName(docRel, assetsName string) string {
	aname := strings.TrimSpace(assetsName)
	if aname == "" {
		aname = "assets"
	}
	sub := DocAssetSubdirName(docRel)
	if sub == "" {
		return aname
	}
	return path.Join(aname, sub)
}

// DocSubdirAssetsRel returns the space-relative path of docRel's two-level
// "<assetsName>/<stem>" folder (for example, "notes/Plan.md" -> "notes/assets/Plan").
func DocSubdirAssetsRel(docRel, assetsName string) string {
	clean := path.Clean(filepath.ToSlash(docRel))
	dir := path.Dir(clean)
	if dir == "." {
		dir = ""
	}
	return path.Join(dir, DocSubdirAssetsDirName(clean, assetsName))
}

// ExclusiveDocSubdirAssets returns docRel's sibling "<assetsName>/<stem>"
// directory when docRel is a document, that directory exists as a real folder
// on disk, and no other sibling document in the same folder shares the same
// title stem (case-insensitively).
func ExclusiveDocSubdirAssets(root, docRel, assetsName string, ignoreBase ...string) (assetsRel, assetsFull string, ok bool) {
	clean := path.Clean(filepath.ToSlash(docRel))
	if !IsDocument(clean) {
		return "", "", false
	}
	docFull, err := Resolve(root, clean)
	if err != nil {
		return "", "", false
	}
	if fi, stErr := os.Lstat(docFull); stErr == nil && fi.IsDir() {
		return "", "", false
	}
	sub := DocAssetSubdirName(clean)
	if sub == "" {
		return "", "", false
	}
	assetsRel = DocSubdirAssetsRel(clean, assetsName)
	assetsFull, err = Resolve(root, assetsRel)
	if err != nil {
		return "", "", false
	}
	afi, err := os.Lstat(assetsFull)
	if err != nil || !afi.IsDir() {
		return "", "", false
	}
	entries, err := os.ReadDir(filepath.Dir(docFull))
	if err != nil {
		return "", "", false
	}
	docBase := path.Base(clean)
	stem := Title(clean)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == docBase || slices.Contains(ignoreBase, name) {
			continue
		}
		if !strings.HasPrefix(name, ".") && IsDocument(name) && strings.EqualFold(Title(name), stem) {
			return "", "", false
		}
	}
	return assetsRel, assetsFull, true
}

// DocAssetsDirName returns the per-document ".assets" folder name for docRel
// (for example, "notes/Plan.md" -> "Plan.assets").
func DocAssetsDirName(docRel string) string {
	stem := Title(filepath.ToSlash(docRel))
	if stem == "" || stem == "." || stem == ".." {
		return "assets"
	}
	return stem + AssetsSuffix
}

// DocAssetsRel returns the space-relative path of docRel's per-document
// ".assets" folder (for example, "notes/Plan.md" -> "notes/Plan.assets").
func DocAssetsRel(docRel string) string {
	clean := path.Clean(filepath.ToSlash(docRel))
	dir := path.Dir(clean)
	if dir == "." {
		dir = ""
	}
	return path.Join(dir, DocAssetsDirName(clean))
}

// ExclusiveDocAssets returns docRel's sibling "<stem>.assets" directory (both
// space-relative and absolute disk path) when docRel is a document, that
// directory exists as a real folder on disk, and no other sibling document in
// the same folder shares the same title stem (case-insensitively).
func ExclusiveDocAssets(root, docRel string, ignoreBase ...string) (assetsRel, assetsFull string, ok bool) {
	clean := path.Clean(filepath.ToSlash(docRel))
	if !IsDocument(clean) {
		return "", "", false
	}
	docFull, err := Resolve(root, clean)
	if err != nil {
		return "", "", false
	}
	if fi, stErr := os.Lstat(docFull); stErr == nil && fi.IsDir() {
		return "", "", false
	}
	stem := Title(clean)
	if stem == "" || stem == "." || stem == ".." {
		return "", "", false
	}
	assetsRel = DocAssetsRel(clean)
	assetsFull, err = Resolve(root, assetsRel)
	if err != nil {
		return "", "", false
	}
	afi, err := os.Lstat(assetsFull)
	if err != nil || !afi.IsDir() {
		return "", "", false
	}
	entries, err := os.ReadDir(filepath.Dir(docFull))
	if err != nil {
		return "", "", false
	}
	docBase := path.Base(clean)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if name == docBase || slices.Contains(ignoreBase, name) {
			continue
		}
		if !strings.HasPrefix(name, ".") && IsDocument(name) && strings.EqualFold(Title(name), stem) {
			return "", "", false
		}
	}
	return assetsRel, assetsFull, true
}

// FileExt returns the document extension of name, recognizing compound
// ".excalidraw.svg" and ".db.md" files before falling back to path.Ext.
func FileExt(name string) string {
	base := path.Base(filepath.ToSlash(name))
	if len(base) > len(ExtWhiteboard) && strings.EqualFold(base[len(base)-len(ExtWhiteboard):], ExtWhiteboard) {
		return base[len(base)-len(ExtWhiteboard):]
	}
	if len(base) > len(ExtDatabase) && strings.EqualFold(base[len(base)-len(ExtDatabase):], ExtDatabase) {
		return base[len(base)-len(ExtDatabase):]
	}
	return path.Ext(base)
}

// IsDocument includes native rich documents, Markdown sources, databases, whiteboards, PDFs, HTML, EPUBs, and MDZip archives.
func IsDocument(name string) bool {
	return strings.EqualFold(FileExt(name), ".arcmd") || IsMarkdown(name) || IsDatabase(name) || IsWhiteboard(name) || IsPDF(name) || IsBook(name) || IsMDZ(name)
}

// IsMDZ reports whether name is an MDZip archive (.mdz).
func IsMDZ(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	ext := strings.ToLower(FileExt(base))
	return len(base) > len(ext) && ext == ExtMDZ
}

// IsDatabase reports whether name is an amphibious database document (.db.md).
func IsDatabase(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	return len(base) > len(ExtDatabase) && strings.EqualFold(FileExt(base), ExtDatabase)
}

// RecordsDir is the folder beside the database at rel that has its name and,
// unless the database says otherwise, holds its records. It is "" for any
// other file.
func RecordsDir(rel string) string {
	if !IsDatabase(rel) {
		return ""
	}
	return rel[:len(rel)-len(ExtDatabase)]
}

// recordsWait reports whether a new database at rel would begin with records:
// a deleted one leaves the folder with its records behind, for when it is
// restored.
func recordsWait(root, rel string) bool {
	dir := RecordsDir(rel)
	if dir == "" {
		return false
	}
	full, err := Resolve(root, dir)
	if err != nil {
		return false
	}
	entries, _ := os.ReadDir(full)
	return len(entries) > 0
}

// IsPDF reports whether name is a PDF document.
func IsPDF(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	ext := strings.ToLower(FileExt(base))
	return len(base) > len(ext) && ext == ExtPDF
}

// IsHTML reports whether name is an HTML document (.html or .htm).
func IsHTML(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	ext := strings.ToLower(FileExt(base))
	return len(base) > len(ext) && (ext == ExtHTML || ext == ExtHTM)
}

// IsEPUB reports whether name is an EPUB e-book (.epub).
func IsEPUB(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	ext := strings.ToLower(FileExt(base))
	return len(base) > len(ext) && ext == ExtEPUB
}

// IsBook reports whether name is a read-only HTML or EPUB document.
func IsBook(name string) bool {
	return IsHTML(name) || IsEPUB(name)
}

// IsWhiteboard reports whether name is an Excalidraw whiteboard document
// (either amphibious .excalidraw.svg or raw .excalidraw JSON).
func IsWhiteboard(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	ext := strings.ToLower(FileExt(base))
	return len(base) > len(ext) && (ext == ExtWhiteboard || ext == ExtWhiteboardRaw)
}

// IsWhiteboardSVG reports whether name is an amphibious .excalidraw.svg file.
func IsWhiteboardSVG(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	return len(base) > len(ExtWhiteboard) && strings.EqualFold(FileExt(base), ExtWhiteboard)
}

// IsMarkdown reports whether name has one of Extensions, excluding compound
// database documents (.db.md).
func IsMarkdown(name string) bool {
	base := path.Base(filepath.ToSlash(name))
	if len(base) >= len(ExtDatabase) && strings.EqualFold(base[len(base)-len(ExtDatabase):], ExtDatabase) {
		return false
	}
	return slices.Contains(Extensions, strings.ToLower(path.Ext(base)))
}

// Doc is a Markdown file of the vault.
type Doc struct {
	// Path is relative to the root, slash-separated, as "journal/today.md".
	Path string
}

// Dir returns the folder of the document, "" at the root.
func (d Doc) Dir() string {
	if dir := path.Dir(d.Path); dir != "." {
		return dir
	}
	return ""
}

// Title returns the document's name without its extension.
func (d Doc) Title() string { return Title(d.Path) }

// Title returns the name of the file at rel without its extension.
func Title(rel string) string {
	base := path.Base(rel)
	return strings.TrimSuffix(base, FileExt(base))
}

// ErrOutside reports a path that leaves the root.
var ErrOutside = errors.New("vault: path is outside the space folder")

// Resolve returns the path of rel under root. Existing symbolic links must
// resolve within the root, including when the final file does not exist yet.
func Resolve(root, rel string) (string, error) {
	rel = filepath.ToSlash(rel)
	if rel == "" || path.IsAbs(rel) || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return "", ErrOutside
	}
	for seg := range strings.SplitSeq(rel, "/") {
		if seg == ".." {
			return "", ErrOutside
		}
	}
	clean := path.Clean(rel)
	if clean == "." {
		return "", ErrOutside
	}
	full := filepath.Join(root, filepath.FromSlash(clean))
	base, err := ExistingPath(root)
	if err != nil {
		return "", err
	}
	target, err := ExistingPath(full)
	if err != nil {
		return "", err
	}
	inside, err := filepath.Rel(base, target)
	if (err != nil || !filepath.IsLocal(inside)) && !sameRootAncestor(base, target) {
		return "", ErrOutside
	}
	return full, nil
}

// EvalSymlinks preserves filename casing. On a case-insensitive filesystem,
// an absolute link may spell the root differently while staying inside it.
func sameRootAncestor(root, target string) bool {
	base, err := os.Stat(root)
	if err != nil || !base.IsDir() {
		return false
	}
	for {
		if info, err := os.Stat(target); err == nil && os.SameFile(base, info) {
			return true
		}
		parent := filepath.Dir(target)
		if parent == target {
			return false
		}
		target = parent
	}
}

// ExistingPath resolves the existing prefix of a path without requiring the
// file or its new folders to exist. A dangling link is not a missing suffix:
// failing closed there prevents creating files through an unchecked target.
func ExistingPath(name string) (string, error) {
	name, err := filepath.Abs(name)
	if err != nil {
		return "", err
	}
	var suffix []string
	for {
		if _, err := os.Lstat(name); err == nil {
			base, err := evalSymlinks(name)
			if err != nil {
				return "", err
			}
			if len(suffix) > 0 {
				if info, err := os.Stat(base); err != nil {
					return "", err
				} else if !info.IsDir() {
					return "", fmt.Errorf("vault: %s is not a directory", base)
				}
			}
			for i := len(suffix) - 1; i >= 0; i-- {
				base = filepath.Join(base, suffix[i])
			}
			return base, nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(name)
		if parent == name {
			return "", fs.ErrNotExist
		}
		suffix = append(suffix, filepath.Base(name))
		name = parent
	}
}

// skipDir reports whether the walk leaves out a directory: hidden ones (as
// .git and ArcMD's own .arcmd) and dependency folders.
func skipDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules"
}

// DocStat pairs a listed document with its size and modification time from the
// directory walk so callers such as search indexing do not stat every file a
// second time.
type DocStat struct {
	Doc
	Size     int64
	Modified time.Time
}

// List returns the document files under root, sorted by folder then name,
// case-insensitively, the files of a folder before its subfolders'.
func List(root string) ([]Doc, error) {
	stats, err := listDocs(root, false)
	if len(stats) == 0 {
		return nil, err
	}
	docs := make([]Doc, len(stats))
	for i, s := range stats {
		docs[i] = s.Doc
	}
	return docs, err
}

// ListStat returns the document files under root together with their size and
// modification time, in the same order as List.
func ListStat(root string) ([]DocStat, error) {
	return listDocs(root, true)
}

func listDocs(root string, wantStat bool) ([]DocStat, error) {
	walkRoot := root
	if resolved, err := evalSymlinks(root); err == nil {
		walkRoot = resolved
	}
	var docs []DocStat
	err := filepath.WalkDir(walkRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == walkRoot {
				return err
			}
			return nil // unreadable entries are left out, not fatal
		}
		if d.IsDir() {
			if p != walkRoot && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() && !isLinkMode(d.Type()) {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || !IsDocument(d.Name()) {
			return nil
		}
		rel, err := filepath.Rel(walkRoot, p)
		if err != nil {
			return nil
		}
		var size int64
		var mod time.Time
		if isLinkMode(d.Type()) {
			if _, err := Resolve(root, rel); err != nil {
				return nil
			}
			info, err := os.Stat(p)
			if err != nil || !info.Mode().IsRegular() {
				return nil
			}
			size, mod = info.Size(), info.ModTime()
		} else if wantStat {
			info, err := d.Info()
			if err != nil {
				return nil
			}
			size, mod = info.Size(), info.ModTime()
		}
		docs = append(docs, DocStat{Doc: Doc{Path: filepath.ToSlash(rel)}, Size: size, Modified: mod})
		return nil
	})
	slices.SortFunc(docs, func(a, b DocStat) int {
		if c := strings.Compare(strings.ToLower(a.Dir()), strings.ToLower(b.Dir())); c != 0 {
			return c
		}
		return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path))
	})
	return docs, err
}

// CreateFile atomically chooses an unused document name and writes its content.
// The name of a database is unused when there are no records under it either.
func CreateFile(root, dir, title, extension, text string) (string, error) {
	if extension != ".arcmd" && extension != ".md" && extension != ExtWhiteboardRaw && extension != ExtWhiteboard && extension != ExtDatabase {
		return "", errors.New("vault: unsupported document extension")
	}
	title = sanitize(title)
	if title == "" {
		title = "Untitled"
	}
	for i := 1; i < 1000; i++ {
		name := title
		if i > 1 {
			name = fmt.Sprintf("%s %d", title, i)
		}
		rel := path.Join(dir, name+extension)
		full, err := Resolve(root, rel)
		if err != nil {
			return "", err
		}
		if recordsWait(root, rel) {
			continue
		}
		err = fsutil.CreateFileAtomic(full, []byte(text), 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		return rel, err
	}
	return "", errors.New("vault: too many documents with that name")
}

// Read returns the text of the document at rel.
func Read(root, rel string) (string, error) {
	p, err := Resolve(root, rel)
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(p)
	return string(b), err
}

// Write replaces the document at rel with text, atomically, creating its
// folders.
func Write(root, rel, text string) error {
	p, err := Resolve(root, rel)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(p, []byte(text), 0o644)
}

// Rewrite has change turn what the document at rel holds into something else,
// which it writes unless that is the same. It is its turn all the while (see
// fsutil.Exclusive), so nothing gets lost that ArcMD writes there meanwhile.
func Rewrite(root, rel string, change func(text string) (string, error)) (changed bool, err error) {
	defer fsutil.Exclusive()()
	text, err := Read(root, rel)
	if err != nil {
		return false, err
	}
	next, err := change(text)
	if err != nil || next == text {
		return false, err
	}
	err = Write(root, rel, next)
	return err == nil, err
}

// RewriteAll is Rewrite for many documents, several at a time, which change
// must be able to do. It returns how many it wrote, and the errors of others.
func RewriteAll(root string, docs []string, change func(text string) string) (changed int, failed map[string]error) {
	defer fsutil.Exclusive()()
	wrote, errs := make([]bool, len(docs)), make([]error, len(docs))
	severalAtOnce(len(docs), func(i int) {
		text, err := Read(root, docs[i])
		if err == nil {
			if next := change(text); next != text {
				err = Write(root, docs[i], next)
				wrote[i] = err == nil
			}
		}
		errs[i] = err
	})
	failed = map[string]error{}
	for i, rel := range docs {
		if wrote[i] {
			changed++
		}
		if errs[i] != nil {
			failed[rel] = errs[i]
		}
	}
	return changed, failed
}

// WithText returns the documents that can be read and have a text that is
// wanted. It looks at several at a time, which wanted must be able to do.
func WithText(root string, docs []string, wanted func(text string) bool) []string {
	is := make([]bool, len(docs))
	severalAtOnce(len(docs), func(i int) {
		text, err := Read(root, docs[i])
		is[i] = err == nil && wanted(text)
	})
	var out []string
	for i, rel := range docs {
		if is[i] {
			out = append(out, rel)
		}
	}
	return out
}

// severalAtOnce calls do with every number below n.
func severalAtOnce(n int, do func(i int)) {
	var next atomic.Int64
	var all sync.WaitGroup
	for range min(n, 8) {
		all.Go(func() {
			for i := int(next.Add(1)) - 1; i < n; i = int(next.Add(1)) - 1 {
				do(i)
			}
		})
	}
	all.Wait()
}

// Create makes a new document named after title in the folder dir (""
// for the root), adding " 2", " 3"… when the name is taken, and returns
// its path. The file starts with title as a heading.
func Create(root, dir, title string) (string, error) {
	title = sanitize(title)
	if title == "" {
		title = "Untitled"
	}
	for i := 1; i < 1000; i++ {
		name := title
		if i > 1 {
			name = fmt.Sprintf("%s %d", title, i)
		}
		rel := path.Join(dir, name+".md")
		p, err := Resolve(root, rel)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return "", err
		}
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = fmt.Fprintf(f, "# %s\n\n", name)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return rel, err
	}
	return "", fmt.Errorf("vault: too many documents named %q", title)
}

// SanitizeName makes title a file name that every platform accepts.
func SanitizeName(title string) string {
	title = strings.Map(func(r rune) rune {
		switch {
		case r < 0x20:
			return -1
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return '-'
		}
		return r
	}, title)
	title = strings.TrimFunc(title, func(r rune) bool {
		return unicode.IsSpace(r) || r == '.'
	})
	if title == "" {
		return ""
	}
	stem := title
	if dot := strings.IndexByte(title, '.'); dot >= 0 {
		stem = title[:dot]
	}
	stem = strings.TrimRightFunc(stem, unicode.IsSpace)
	if isWindowsReservedName(stem) {
		return "_" + title
	}
	return title
}

func isWindowsReservedName(stem string) bool {
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL",
		"COM0", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT0", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"COM\u00b9", "COM\u00b2", "COM\u00b3",
		"LPT\u00b9", "LPT\u00b2", "LPT\u00b3":
		return true
	}
	return false
}

// sanitize makes title a file name that every platform accepts.
func sanitize(title string) string {
	return SanitizeName(title)
}
