package app

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/space"
)

// A sync takes a file for deleted when it was there the last time and is not
// any more, and deletes it from the cloud. That holds only for the folder that
// was synced: the user may give the space another one, a disk may be away and
// leave an empty folder in its place, and a folder that was lost is made again
// for the next document.

// syncedFolder is the folder a space was last synced in.
type syncedFolder struct {
	Root string `json:"root"`
	ID   string `json:"id,omitempty"` // as folderID tells it
	// Device is the name of this computer in the marks of the folder, and Turn
	// what its own mark there says since the last sync.
	Device string `json:"device,omitempty"`
	Turn   string `json:"turn,omitempty"`
}

func syncedFolderFile(stateDir, spaceID string) string {
	return filepath.Join(stateDir, "folder_"+cloudStateName(spaceID)+".json")
}

func readSyncedFolder(stateDir, spaceID string) (f syncedFolder) {
	if b, err := os.ReadFile(syncedFolderFile(stateDir, spaceID)); err == nil {
		_ = json.Unmarshal(b, &f)
	}
	return f
}

// folderMark is a file that tells a folder from others where its disk does not:
// a FAT disk, or one of another computer. It is made where one is synced, before
// the sync: should the folder be lost meanwhile, the one that the rest of the
// files make has none.
//
// A backup of the folder has the mark too. So every computer that syncs the
// folder has one of its own next to it, folder-id-<device>, with a text that is
// another one after each sync: a backup has an older one.
const folderMark = ".arcmd/folder-id"

// diskFolderID is fsutil.FolderID, or the disks of a test.
var diskFolderID = fsutil.FolderID

// folderID returns the identity of the folder root, which is empty when neither
// its disk nor a mark in it tells one. That of a mark begins with a ~.
func folderID(root string) string {
	if id := diskFolderID(root); id != "" {
		return id
	}
	if mark := readMark(root, folderMark); mark != "" {
		return "~" + mark
	}
	return ""
}

func readMark(root, mark string) string {
	b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(mark)))
	return strings.TrimSpace(string(b))
}

// marked reports whether only a mark tells the folder from others.
func (f syncedFolder) marked() bool { return strings.HasPrefix(f.ID, "~") }

func (f syncedFolder) turnMark() string { return folderMark + "-" + f.Device }

// at reports whether root is the folder f, which may have moved to root. A mark
// does not tell that: a copy of the folder has it too.
func (f syncedFolder) at(root string) bool {
	return folderID(root) == f.ID && (f.Root == root || f.ID != "" && !f.marked()) &&
		(f.Turn == "" || readMark(root, f.turnMark()) == f.Turn)
}

// foldersMu keeps the mark in a folder and what is known of it from being read
// while only one of them is written.
var foldersMu sync.Mutex

// syncsFolder notes that the space is synced in the folder root. With turn, a
// backup of the folder that was made before is another folder from now on.
func syncsFolder(stateDir, spaceID, root string, turn bool) {
	foldersMu.Lock()
	defer foldersMu.Unlock()
	last := readSyncedFolder(stateDir, spaceID)
	now := syncedFolder{Root: root, ID: folderID(root), Device: last.Device}
	if now.marked() {
		if now.Device == "" {
			now.Device = rand.Text()
		}
		if turn {
			_ = fsutil.WriteFileAtomic(filepath.Join(root, filepath.FromSlash(now.turnMark())), []byte(rand.Text()+"\n"), 0o644)
		}
		now.Turn = readMark(root, now.turnMark())
	}
	if now == last || os.MkdirAll(stateDir, 0o700) != nil {
		return
	}
	if b, err := json.Marshal(now); err == nil {
		_ = fsutil.WriteFileAtomic(syncedFolderFile(stateDir, spaceID), b, 0o600)
	}
}

// markFolder makes a mark in the folder root when nothing tells it from others.
func markFolder(root string) {
	if folderID(root) != "" {
		return
	}
	file := filepath.Join(root, filepath.FromSlash(folderMark))
	_ = os.Mkdir(filepath.Dir(file), 0o755)
	_ = fsutil.CreateFileAtomic(file, []byte(rand.Text()+"\n"), 0o644)
}

// unmarkFolder takes the marks out of a folder that is to be removed when it is
// empty.
func unmarkFolder(root string) {
	dir, name := filepath.Split(filepath.Join(root, filepath.FromSlash(folderMark)))
	files, _ := os.ReadDir(dir)
	for _, f := range files {
		if strings.HasPrefix(f.Name(), name) && os.Remove(filepath.Join(dir, f.Name())) == nil {
			_ = os.Remove(dir) // when nothing else is in it
		}
	}
}

// folderReplaced reports whether root is not the folder in which the space was
// last synced.
func folderReplaced(stateDir, spaceID, root string) bool {
	foldersMu.Lock()
	defer foldersMu.Unlock()
	last := readSyncedFolder(stateDir, spaceID)
	return last.Root != "" && !last.at(root)
}

// filesLastSynced returns the files the space had when it was last synced, or
// none when it has another folder since: what is missing there was not deleted.
// It fails when none of them is there, though nobody chose another folder and
// nothing tells that it is the same one.
func filesLastSynced(stateDir, spaceID, root string) (map[string]bool, error) {
	last, ok := readCloudBaseline(stateDir, spaceID)
	if !ok {
		return nil, nil
	}
	was, replaced := readSyncedFolder(stateDir, spaceID), folderReplaced(stateDir, spaceID, root)
	if replaced && was.Root != root { // the user chose it
		return nil, nil
	}
	files := make(map[string]bool, len(last.Files))
	for rel := range last.Files {
		files[rel] = true
	}
	if len(files) == 0 || was.ID != "" && !replaced {
		return files, nil
	}
	if _, err := os.ReadDir(root); err != nil {
		return files, nil // the reader of the folder tells
	}
	for rel := range files {
		if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(rel))); err != nil {
			continue
		}
		if replaced { // from a backup, or made again for a document that was open
			return nil, nil
		}
		return files, nil
	}
	return nil, errOtherFolder{}
}

// changedSince returns what tells the text a file had when the space was last
// synced, if it changed since.
func changedSince(stateDir, spaceID string) func(plugin.SpaceFileEntry) (string, bool) {
	last := sync.OnceValue(func() persistedBaseline {
		last, _ := readCloudBaseline(stateDir, spaceID)
		return last
	})
	return func(file plugin.SpaceFileEntry) (string, bool) {
		was, ok := last().Files[file.Path]
		if !ok || was.LocalSize == file.Size && was.LocalModNano == file.ModTimeUnixNano {
			return "", false
		}
		return lastSynced(stateDir, spaceID, file.Path, was)
	}
}

// errOtherFolder is why a space is not synced whose folder is not the one that
// was, and has none of its files.
type errOtherFolder struct{}

func (errOtherFolder) Error() string {
	return i18n.T("上次同步的文件都不在空间文件夹里，它可能被移走或重建过。云端的文件没有动。要从云端拿回来，请在空间菜单点「更换文件夹…」，再选一次这个文件夹。")
}

// settleSyncedFolder forgets the last sync of a space that has another folder
// since. The next one compares the files there with the cloud: it brings what
// is missing and asks about what differs. The folder gets a mark, should it need
// one, when the sync takes the space: others are to stay as they are.
func settleSyncedFolder(stateDir, spaceID, root string, taken bool) {
	if stateDir == "" || !isDir(root) {
		return
	}
	if _, err := filesLastSynced(stateDir, spaceID, root); err != nil {
		return
	}
	if folderReplaced(stateDir, spaceID, root) {
		forgetLastSync(stateDir, spaceID)
	}
	if taken {
		markFolder(root)
	}
	syncsFolder(stateDir, spaceID, root, taken)
}

// folderSynced is when the sync of a space in the folder root is over. The user
// may have changed files since it began, and a backup from meanwhile does not
// have all that it brought.
func folderSynced(stateDir, spaceID, root string) {
	if isDir(root) && readSyncedFolder(stateDir, spaceID).marked() && !folderReplaced(stateDir, spaceID, root) {
		syncsFolder(stateDir, spaceID, root, true)
	}
}

// errFolderMoved is why a sync stops whose folder went away meanwhile, or has
// another one in its place.
type errFolderMoved struct{ space string }

func (e errFolderMoved) Error() string {
	return fmt.Sprintf(i18n.T("「%s」的文件夹在同步时被移走或换掉了，所以停了下来。没有写完的文件还在云端，下次同步时再取回来。"), e.space)
}

func forgetLastSync(stateDir, spaceID string) {
	last, _ := readCloudBaseline(stateDir, spaceID)
	for rel := range last.Files {
		_ = os.Remove(cloudBaseTextFile(stateDir, spaceID, rel))
		_ = os.Remove(cloudBaseTextFile(stateDir, spaceID, beforeCopy(rel)))
	}
	_ = os.Remove(cloudBaselineFile(stateDir, spaceID))
}

// beforeFolderChange keeps which folder sp was synced in, should that not be
// known yet, before the user gives it another.
func (a *App) beforeFolderChange(sp *space.Space) {
	dir := a.cloudSyncStateDir()
	if _, synced := readCloudBaseline(dir, sp.ID); synced && readSyncedFolder(dir, sp.ID).Root == "" {
		syncsFolder(dir, sp.ID, sp.Root, false)
	}
}

// folderChosenAgain is when the user picks the folder sp has. That is how to
// get its files back from the cloud.
func (a *App) folderChosenAgain(sp *space.Space) {
	dir := a.cloudSyncStateDir()
	if _, err := filesLastSynced(dir, sp.ID, sp.Root); err != nil {
		forgetLastSync(dir, sp.ID)
		syncsFolder(dir, sp.ID, sp.Root, false)
	}
}
