package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/vault"
)

// SpaceSnapshot captures one syncable Space's identity and root folder for an invocation.
type SpaceSnapshot struct {
	ID              string
	Name            string
	Root            string
	Icon            string
	Symbol          string
	Color           string
	Theme           *SpaceThemeInfo
	AttachmentsDir  string
	PerDocAssets    bool
	DocSubdirAssets bool
	AssetsDirName   string

	// LastSynced, if set, returns the files the space had when it was last
	// synced, which a sync takes for deleted when they are not listed any
	// more. An error stops the sync.
	LastSynced func() (map[string]bool, error)
	// SyncedText, if set, returns what the document file held when the space
	// was last synced. ok is false when it did not change since, or that is not
	// known.
	SyncedText func(file SpaceFileEntry) (text string, ok bool)
	// Same, if set, returns why Root is not the folder it was when the command
	// began: it was moved, or another one has taken its place.
	Same func() error
	// Copied, if set, is told of the conflict copy that was made of a file.
	Copied func(rel, copied string)
}

// TrashFunc moves a file at rel inside space root to ArcMD's trashbin and system trash.
type TrashFunc func(spaceID, spaceName, root, rel string) error

// SpaceError tags a SpaceService failure with a HostReply error code.
type SpaceError struct {
	Code string
	Err  error
}

func (e *SpaceError) Error() string { return e.Err.Error() }
func (e *SpaceError) Unwrap() error { return e.Err }

// IsSyncPath reports whether rel is a clean, relative, non-hidden path eligible
// for cloud sync (documents, subfolders, assets/*, and .arcmd/templates/*),
// excluding .arcmd/history/*, .git/*, node_modules/*, and hidden dotfiles.
func IsSyncPath(rel string) bool {
	return IsSyncPathIn(rel, "")
}

// IsSyncPathIn reports whether rel is eligible for cloud sync, additionally
// permitting files inside attachmentsDir (a clean slash-separated relative folder)
// just like "assets".
func IsSyncPathIn(rel, attachmentsDir string) bool {
	return IsSyncPathInWith(rel, attachmentsDir, "")
}

// IsSyncPathInWith behaves like IsSyncPathIn, additionally permitting files
// under custom beside-document assets folders named assetsDirName.
func IsSyncPathInWith(rel, attachmentsDir, assetsDirName string) bool {
	if rel == "" || strings.Contains(rel, `\`) || path.IsAbs(rel) || filepath.IsAbs(rel) || filepath.VolumeName(rel) != "" {
		return false
	}
	if path.Clean(rel) != rel {
		return false
	}
	parts := strings.Split(rel, "/")
	if len(parts) == 0 {
		return false
	}
	for _, seg := range parts {
		if seg == "" || seg == "." || seg == ".." || seg == "node_modules" {
			return false
		}
	}
	base := parts[len(parts)-1]
	if strings.HasPrefix(base, ".") {
		return false
	}
	attParts := cleanAttachmentsParts(attachmentsDir)
	if parts[0] == ".arcmd" {
		if len(parts) < 3 || parts[1] != "templates" {
			return false
		}
		for _, seg := range parts[2:] {
			if strings.HasPrefix(seg, ".") {
				return false
			}
		}
		dirParts := parts[2 : len(parts)-1]
		if slices.ContainsFunc(dirParts, func(seg string) bool { return vault.IsAssetsDirNameWith(seg, assetsDirName) }) || containsDirSeq(dirParts, attParts) {
			return true
		}
		return vault.IsDocument(base) || isSyncAttachment(base)
	}
	for _, seg := range parts {
		if strings.HasPrefix(seg, ".") {
			return false
		}
	}
	dirParts := parts[:len(parts)-1]
	if slices.ContainsFunc(dirParts, func(seg string) bool { return vault.IsAssetsDirNameWith(seg, assetsDirName) }) || containsDirSeq(dirParts, attParts) {
		return true
	}
	return vault.IsDocument(base) || isSyncAttachment(base)
}

func cleanAttachmentsParts(dir string) []string {
	dir = strings.TrimSpace(strings.ReplaceAll(dir, `\`, "/"))
	dir = strings.Trim(dir, "/")
	if dir == "" || dir == "." {
		return nil
	}
	clean := path.Clean(dir)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) || filepath.IsAbs(clean) || filepath.VolumeName(clean) != "" {
		return nil
	}
	segs := strings.Split(clean, "/")
	for _, seg := range segs {
		if seg == "" || seg == "." || seg == ".." || seg == "node_modules" || strings.HasPrefix(seg, ".") {
			return nil
		}
	}
	return segs
}

// isPlainPath reports whether rel leads to a file in the space that is not
// hidden.
func isPlainPath(rel string) bool {
	if rel == "" || strings.Contains(rel, `\`) || !filepath.IsLocal(filepath.FromSlash(rel)) || path.Clean(rel) != rel {
		return false
	}
	return !slices.ContainsFunc(strings.Split(rel, "/"), func(seg string) bool { return strings.HasPrefix(seg, ".") || seg == "node_modules" })
}

func containsDirSeq(dirParts, attParts []string) bool {
	if len(attParts) == 0 || len(dirParts) < len(attParts) {
		return false
	}
	for i := 0; i <= len(dirParts)-len(attParts); i++ {
		if slices.Equal(dirParts[i:i+len(attParts)], attParts) {
			return true
		}
	}
	return false
}

func isSyncAttachment(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".svg":
		return true
	}
	return false
}

// FolderSpaces implements SpaceService directly against a snapshotted set of
// Space folders with optimistic concurrency and trash-safe deletes.
type FolderSpaces struct {
	AttachmentsDir string
	mu             sync.Mutex
	spaces         map[string]SpaceSnapshot
	order          []SpaceInfo
	dirty          map[SpaceFileKey]bool
	trash          TrashFunc
	now            func() time.Time
	touched        map[SpaceFileKey]bool
	synced         map[SpaceFileKey]bool   // when the space was last synced
	syncedTexts    map[SpaceFileKey]string // of documents that changed since
	held           map[SpaceFileKey]bool   // see Hold
	moved          error                   // see Moved
}

// NewFolderSpaces constructs a SpaceService over spaces, dirty open-document paths,
// and trashFn. External spaces or spaces without a root should be omitted by the caller.
func NewFolderSpaces(spaces []SpaceSnapshot, dirty map[SpaceFileKey]bool, trashFn TrashFunc) *FolderSpaces {
	byID := make(map[string]SpaceSnapshot, len(spaces))
	order := make([]SpaceInfo, 0, len(spaces))
	for _, sp := range spaces {
		if sp.ID == "" || sp.Root == "" {
			continue
		}
		if _, dup := byID[sp.ID]; dup {
			continue
		}
		byID[sp.ID] = sp
		order = append(order, SpaceInfo{
			ID:              sp.ID,
			Name:            sp.Name,
			Icon:            sp.Icon,
			Symbol:          sp.Symbol,
			Color:           sp.Color,
			Theme:           sp.Theme,
			AttachmentsDir:  sp.AttachmentsDir,
			PerDocAssets:    sp.PerDocAssets,
			DocSubdirAssets: sp.DocSubdirAssets,
			AssetsDirName:   sp.AssetsDirName,
		})
	}
	dirtyCopy := make(map[SpaceFileKey]bool, len(dirty))
	for k, v := range dirty {
		if v {
			dirtyCopy[k] = true
		}
	}
	return &FolderSpaces{
		spaces:  byID,
		order:   order,
		dirty:   dirtyCopy,
		trash:   trashFn,
		now:     time.Now,
		touched: map[SpaceFileKey]bool{},
		synced:  map[SpaceFileKey]bool{},

		syncedTexts: map[SpaceFileKey]string{},
	}
}

func (f *FolderSpaces) space(id string) (SpaceSnapshot, error) {
	sp, ok := f.spaces[id]
	if !ok {
		return SpaceSnapshot{}, &SpaceError{Code: CodeNotFound, Err: fmt.Errorf("unknown space %q", id)}
	}
	return sp, nil
}

func (f *FolderSpaces) allowed(sp SpaceSnapshot, rel string) bool {
	att := sp.AttachmentsDir
	if att == "" {
		att = f.AttachmentsDir
	}
	if IsSyncPathInWith(rel, att, sp.AssetsDirName) {
		return true
	}
	// What was synced stays so when the space keeps its attachments elsewhere now.
	return f.WasSynced(sp.ID, rel)
}

// Hold keeps the plugin from writing to rel: the user decided what is in it
// after the plugin read what it knows of the file. Held with false ends that.
func (f *FolderSpaces) Hold(spaceID, rel string, held bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held == nil {
		f.held = map[SpaceFileKey]bool{}
	}
	f.held[SpaceFileKey{SpaceID: spaceID, Path: rel}] = held
}

// here returns an error unless the folder of sp is still there. A file would
// make it again, and the ones that were in it would count as deleted.
func (f *FolderSpaces) here(sp SpaceSnapshot) error {
	if sp.Same != nil {
		if err := sp.Same(); err != nil {
			f.mu.Lock()
			f.moved = err
			f.mu.Unlock()
			return err
		}
	}
	info, err := os.Stat(sp.Root)
	if err == nil && !info.IsDir() {
		err = &fs.PathError{Op: "open", Path: sp.Root, Err: fs.ErrNotExist}
	}
	return err
}

// Moved returns why files of a space were not read or written, if its folder
// went away meanwhile.
func (f *FolderSpaces) Moved() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.moved
}

func (f *FolderSpaces) markTouched(spaceID, rel string) {
	f.mu.Lock()
	f.touched[SpaceFileKey{SpaceID: spaceID, Path: rel}] = true
	f.mu.Unlock()
}

// WasSynced reports whether the cloud had rel when the space was last synced
// before this.
func (f *FolderSpaces) WasSynced(spaceID, rel string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.synced[SpaceFileKey{SpaceID: spaceID, Path: rel}]
}

// SyncedText returns what the document rel held when the space was last synced
// before this. ok is false when it had not changed since.
func (f *FolderSpaces) SyncedText(spaceID, rel string) (text string, ok bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	text, ok = f.syncedTexts[SpaceFileKey{SpaceID: spaceID, Path: rel}]
	return text, ok
}

// Touched returns all space files created, modified, or trashed through this SpaceService.
func (f *FolderSpaces) Touched() []SpaceFileKey {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]SpaceFileKey, 0, len(f.touched))
	for k := range f.touched {
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b SpaceFileKey) int {
		if c := strings.Compare(a.SpaceID, b.SpaceID); c != 0 {
			return c
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out
}

// ListSpaces lists all snapshotted spaces in order.
func (f *FolderSpaces) ListSpaces() []SpaceInfo {
	out := slices.Clone(f.order)
	if f.AttachmentsDir != "" {
		for i := range out {
			if out[i].AttachmentsDir == "" {
				out[i].AttachmentsDir = f.AttachmentsDir
			}
		}
	}
	return out
}

// ListFiles lists sync-eligible files inside spaceID.
func (f *FolderSpaces) ListFiles(spaceID string) ([]SpaceFileEntry, error) {
	sp, err := f.space(spaceID)
	if err != nil {
		return nil, err
	}
	var known map[string]bool
	if sp.LastSynced != nil {
		if known, err = sp.LastSynced(); err != nil {
			return nil, err
		}
		f.mu.Lock()
		for rel := range known {
			if isPlainPath(rel) {
				f.synced[SpaceFileKey{SpaceID: spaceID, Path: rel}] = true
			}
		}
		f.mu.Unlock()
	}
	// Files that are there and cannot be listed are not deleted.
	unread := func(rel string, err error) error {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		for was := range known {
			if was == rel || strings.HasPrefix(was, rel+"/") {
				return err
			}
		}
		return nil
	}
	var out []SpaceFileEntry
	err = fs.WalkDir(folderFS(sp.Root), ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if rel == "." {
				return walkErr
			}
			return unread(rel, walkErr)
		}
		if rel == "." {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return unread(rel, errLink{rel})
		}
		if d.IsDir() {
			if rel == ".arcmd" || rel == ".arcmd/templates" {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if !f.allowed(sp, rel) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return unread(rel, err)
		}
		if !info.Mode().IsRegular() {
			return unread(rel, errLink{rel})
		}
		out = append(out, SpaceFileEntry{
			Path:            rel,
			Size:            info.Size(),
			ModTimeUnixNano: info.ModTime().UnixNano(),
			Dirty:           f.dirty[SpaceFileKey{SpaceID: spaceID, Path: rel}],
		})
		return nil
	})
	// Half of the files are missing when the folder was moved meanwhile.
	if moved := f.here(sp); moved != nil {
		err = moved
	}
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b SpaceFileEntry) int {
		return strings.Compare(a.Path, b.Path)
	})
	if sp.SyncedText != nil {
		for _, e := range out {
			if !known[e.Path] || !vault.IsMarkdown(e.Path) || vault.IsDatabase(e.Path) {
				continue
			}
			if text, ok := sp.SyncedText(e); ok {
				f.mu.Lock()
				f.syncedTexts[SpaceFileKey{SpaceID: spaceID, Path: e.Path}] = text
				f.mu.Unlock()
			}
		}
	}
	return out, nil
}

// folderFS is the folder of a space, which may be a link. os.DirFS follows it as
// well, but on Windows refuses folders with names like aux.
type folderFS string

func (f folderFS) at(name string) string { return filepath.Join(string(f), filepath.FromSlash(name)) }

func (f folderFS) Open(name string) (fs.File, error)          { return os.Open(f.at(name)) }
func (f folderFS) Stat(name string) (fs.FileInfo, error)      { return os.Stat(f.at(name)) }
func (f folderFS) ReadDir(name string) ([]fs.DirEntry, error) { return os.ReadDir(f.at(name)) }

// errLink is why a space is not synced where a link, which a sync does not
// follow, is in the place of what was synced.
type errLink struct{ rel string }

func (e errLink) Error() string {
	return fmt.Sprintf(i18n.T("「%s」换成了链接，同步读不到它指向的文件，所以停了下来，云端的文件没有动。请把原来的文件或文件夹放回来，再同步一次。"), e.rel)
}

// errHeld is why a file could not be read or written on Windows: another
// program has it open.
type errHeld struct {
	rel string
	err error
}

func (e errHeld) Error() string {
	return fmt.Sprintf(i18n.T("不能读写「%s」，它可能正被别的程序使用。请关掉那个程序，再试一次。"), e.rel)
}

func (e errHeld) Unwrap() error { return e.err }

// tellHeld has err name the file at rel in plain words when another program
// has it open. What the system says is in English, with the whole path in it.
func tellHeld(err *error, rel string) {
	const sharing, locked = syscall.Errno(32), syscall.Errno(33)
	var code syscall.Errno
	if runtime.GOOS == "windows" && errors.As(*err, &code) && (code == sharing || code == locked || errors.Is(code, fs.ErrPermission)) {
		*err = errHeld{rel, *err}
	}
}

// ReadFile reads one sync-eligible file inside spaceID and returns its bytes and metadata.
func (f *FolderSpaces) ReadFile(spaceID, rel string) (_ []byte, _ SpaceFileMeta, err error) {
	defer tellHeld(&err, rel)
	sp, err := f.space(spaceID)
	if err != nil {
		return nil, SpaceFileMeta{}, err
	}
	if !f.allowed(sp, rel) {
		return nil, SpaceFileMeta{}, &SpaceError{Code: CodeInvalidArgument, Err: fmt.Errorf("path %q cannot be synced", rel)}
	}
	full, err := vault.Resolve(sp.Root, rel)
	if err != nil {
		return nil, SpaceFileMeta{}, &SpaceError{Code: CodeInvalidArgument, Err: err}
	}
	if err := f.here(sp); err != nil {
		return nil, SpaceFileMeta{}, err
	}
	info, err := os.Lstat(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, SpaceFileMeta{}, &SpaceError{Code: CodeNotFound, Err: err}
		}
		return nil, SpaceFileMeta{}, err
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, SpaceFileMeta{}, &SpaceError{Code: CodeInvalidArgument, Err: fmt.Errorf("path %q is not a regular file", rel)}
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return nil, SpaceFileMeta{}, err
	}
	return b, SpaceFileMeta{
		Path:            rel,
		Size:            info.Size(),
		ModTimeUnixNano: info.ModTime().UnixNano(),
		SHA256:          sha256Hex(b),
		Dirty:           f.dirty[SpaceFileKey{SpaceID: spaceID, Path: rel}],
	}, nil
}

// WriteFile writes data to rel atomically if it matches expectedSHA256 (empty means new file)
// and has no unsaved editor edits.
func (f *FolderSpaces) WriteFile(spaceID, rel string, data []byte, expectedSHA256 string, modTimeUnixNano int64) (_ SpaceFileMeta, err error) {
	defer tellHeld(&err, rel)
	sp, err := f.space(spaceID)
	if err != nil {
		return SpaceFileMeta{}, err
	}
	if !f.allowed(sp, rel) {
		return SpaceFileMeta{}, &SpaceError{Code: CodeInvalidArgument, Err: fmt.Errorf("path %q cannot be synced", rel)}
	}
	f.mu.Lock()
	held := f.held[SpaceFileKey{SpaceID: spaceID, Path: rel}]
	f.mu.Unlock()
	if held || f.dirty[SpaceFileKey{SpaceID: spaceID, Path: rel}] {
		return SpaceFileMeta{}, &SpaceError{Code: CodeDirty, Err: fmt.Errorf("file %q has unsaved local edits", rel)}
	}
	full, err := vault.Resolve(sp.Root, rel)
	if err != nil {
		return SpaceFileMeta{}, &SpaceError{Code: CodeInvalidArgument, Err: err}
	}
	defer fsutil.Exclusive()()
	if err := f.here(sp); err != nil {
		return SpaceFileMeta{}, err
	}
	if info, err := os.Lstat(full); err == nil {
		if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return SpaceFileMeta{}, &SpaceError{Code: CodeInvalidArgument, Err: fmt.Errorf("path %q is not a regular file", rel)}
		}
		cur, rerr := os.ReadFile(full)
		if rerr != nil {
			return SpaceFileMeta{}, rerr
		}
		curSum := sha256Hex(cur)
		if expectedSHA256 == "" || !strings.EqualFold(curSum, expectedSHA256) {
			return SpaceFileMeta{}, &SpaceError{Code: CodeConflict, Err: fmt.Errorf("file %q changed locally", rel)}
		}
	} else if !fsutil.IsMissingFile(full, err) {
		return SpaceFileMeta{}, err
	} else if expectedSHA256 != "" {
		return SpaceFileMeta{}, &SpaceError{Code: CodeConflict, Err: fmt.Errorf("file %q was removed or moved locally", rel)}
	}

	err = fsutil.WriteFileAtomic(full, data, 0o644)
	if moved := f.here(sp); moved != nil { // just now
		err = moved
	}
	if err != nil {
		return SpaceFileMeta{}, err
	}
	if modTimeUnixNano > 0 {
		mt := time.Unix(0, modTimeUnixNano)
		_ = os.Chtimes(full, mt, mt)
	}
	info, err := os.Stat(full)
	if err != nil {
		return SpaceFileMeta{}, err
	}
	f.markTouched(spaceID, rel)
	return SpaceFileMeta{
		Path:            rel,
		Size:            info.Size(),
		ModTimeUnixNano: info.ModTime().UnixNano(),
		SHA256:          sha256Hex(data),
	}, nil
}

// WriteConflict writes data into an exclusive conflict copy next to rel without overwriting existing files.
func (f *FolderSpaces) WriteConflict(spaceID, rel string, data []byte) (SpaceFileMeta, error) {
	sp, err := f.space(spaceID)
	if err != nil {
		return SpaceFileMeta{}, err
	}
	if !f.allowed(sp, rel) {
		return SpaceFileMeta{}, &SpaceError{Code: CodeInvalidArgument, Err: fmt.Errorf("path %q cannot be synced", rel)}
	}
	dir := path.Dir(rel)
	if dir == "." {
		dir = ""
	}
	base := path.Base(rel)
	ext := vault.FileExt(base)
	stem := strings.TrimSuffix(base, ext)
	if stem == "" {
		stem = base
		ext = ""
	}
	if err := f.here(sp); err != nil {
		return SpaceFileMeta{}, err
	}
	stamp := f.now().Format("2006-01-02 1504")
	for i := 1; i < 1000; i++ {
		name := fmt.Sprintf("%s (冲突副本 %s)%s", stem, stamp, ext)
		if i > 1 {
			name = fmt.Sprintf("%s (冲突副本 %s)-%d%s", stem, stamp, i, ext)
		}
		candRel := path.Join(dir, name)
		full, err := vault.Resolve(sp.Root, candRel)
		if err != nil {
			return SpaceFileMeta{}, &SpaceError{Code: CodeInvalidArgument, Err: err}
		}
		err = fsutil.CreateFileAtomic(full, data, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return SpaceFileMeta{}, err
		}
		info, err := os.Stat(full)
		if err != nil {
			return SpaceFileMeta{}, err
		}
		f.markTouched(spaceID, candRel)
		if sp.Copied != nil {
			sp.Copied(rel, candRel)
		}
		return SpaceFileMeta{
			Path:            candRel,
			Size:            info.Size(),
			ModTimeUnixNano: info.ModTime().UnixNano(),
			SHA256:          sha256Hex(data),
		}, nil
	}
	return SpaceFileMeta{}, errors.New("plugin: too many conflict copies")
}

// DeleteFile verifies expectedSHA256 and moves rel to ArcMD's trash via TrashFunc.
func (f *FolderSpaces) DeleteFile(spaceID, rel, expectedSHA256 string) (err error) {
	defer tellHeld(&err, rel)
	sp, err := f.space(spaceID)
	if err != nil {
		return err
	}
	if !f.allowed(sp, rel) {
		return &SpaceError{Code: CodeInvalidArgument, Err: fmt.Errorf("path %q cannot be synced", rel)}
	}
	if f.dirty[SpaceFileKey{SpaceID: spaceID, Path: rel}] {
		return &SpaceError{Code: CodeDirty, Err: fmt.Errorf("file %q has unsaved local edits", rel)}
	}
	full, err := vault.Resolve(sp.Root, rel)
	if err != nil {
		return &SpaceError{Code: CodeInvalidArgument, Err: err}
	}
	if f.trash == nil {
		return errors.New("plugin: trash handler is not configured")
	}
	if err := f.here(sp); err != nil {
		return err
	}
	gone, err := leave(full, rel, expectedSHA256)
	if err != nil {
		return err
	}
	defer gone()
	if err := f.trash(sp.ID, sp.Name, sp.Root, rel); err != nil {
		return err
	}
	f.markTouched(spaceID, rel)
	return nil
}

// leave has the file at full go to the trash as the plugin knows it: nothing
// is written to it until gone is called.
func leave(full, rel, expectedSHA256 string) (gone func(), err error) {
	defer fsutil.Exclusive()()
	info, err := os.Lstat(full)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &SpaceError{Code: CodeNotFound, Err: err}
		}
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, &SpaceError{Code: CodeInvalidArgument, Err: fmt.Errorf("path %q is not a regular file", rel)}
	}
	cur, err := os.ReadFile(full)
	if err != nil {
		return nil, err
	}
	if expectedSHA256 != "" && !strings.EqualFold(sha256Hex(cur), expectedSHA256) {
		return nil, &SpaceError{Code: CodeConflict, Err: fmt.Errorf("file %q changed locally before delete", rel)}
	}
	return fsutil.Leave(full), nil
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
