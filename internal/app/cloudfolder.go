package app

import (
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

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
// a FAT disk, or one of another computer. It is made where one is synced.
const folderMark = ".arcmd/folder-id"

// diskFolderID is fsutil.FolderID, or the disks of a test.
var diskFolderID = fsutil.FolderID

// folderID returns the identity of the folder root, which is empty when neither
// its disk nor a mark in it tells one. That of a mark begins with a ~.
func folderID(root string) string {
	if id := diskFolderID(root); id != "" {
		return id
	}
	b, _ := os.ReadFile(filepath.Join(root, filepath.FromSlash(folderMark)))
	if mark := strings.TrimSpace(string(b)); mark != "" {
		return "~" + mark
	}
	return ""
}

// syncsFolder notes that the space is synced in the folder root.
func syncsFolder(stateDir, spaceID, root string) {
	noteSyncedFolder(stateDir, spaceID, syncedFolder{root, folderID(root)})
}

func noteSyncedFolder(stateDir, spaceID string, now syncedFolder) {
	if now == readSyncedFolder(stateDir, spaceID) || os.MkdirAll(stateDir, 0o700) != nil {
		return
	}
	if b, err := json.Marshal(now); err == nil {
		_ = fsutil.WriteFileAtomic(syncedFolderFile(stateDir, spaceID), b, 0o600)
	}
}

// markSyncedFolder makes a mark in the folder root, in which the space was just
// synced, when nothing tells it from others.
func markSyncedFolder(stateDir, spaceID, root string) {
	if readSyncedFolder(stateDir, spaceID) != (syncedFolder{Root: root}) || !isDir(root) || diskFolderID(root) != "" {
		return
	}
	file := filepath.Join(root, filepath.FromSlash(folderMark))
	_ = os.Mkdir(filepath.Dir(file), 0o755)
	_ = fsutil.CreateFileAtomic(file, []byte(rand.Text()+"\n"), 0o644)
	if id := folderID(root); strings.HasPrefix(id, "~") {
		noteSyncedFolder(stateDir, spaceID, syncedFolder{root, id})
	}
}

// folderReplaced reports whether root is not the folder in which the space was
// last synced. That one may have moved to root. A mark does not tell that: a
// copy of the folder has it too.
func folderReplaced(stateDir, spaceID, root string) bool {
	last := readSyncedFolder(stateDir, spaceID)
	if last.Root == "" {
		return false
	}
	id := folderID(root)
	return id != last.ID || last.Root != root && (id == "" || strings.HasPrefix(id, "~"))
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

// errOtherFolder is why a space is not synced whose folder is not the one that
// was, and has none of its files.
type errOtherFolder struct{}

func (errOtherFolder) Error() string {
	return i18n.T("上次同步的文件都不在空间文件夹里，它可能被移走或重建过。云端的文件没有动。要从云端拿回来，请在空间菜单点「更换文件夹…」，再选一次这个文件夹。")
}

// settleSyncedFolder forgets the last sync of a space that has another folder
// since. The next one compares the files there with the cloud: it brings what
// is missing and asks about what differs. It reports whether the space can be
// synced in root.
func settleSyncedFolder(stateDir, spaceID, root string) bool {
	if stateDir == "" || !isDir(root) {
		return false
	}
	if _, err := filesLastSynced(stateDir, spaceID, root); err != nil {
		return false
	}
	if folderReplaced(stateDir, spaceID, root) {
		forgetLastSync(stateDir, spaceID)
	}
	syncsFolder(stateDir, spaceID, root)
	return true
}

// settleSyncedFolders settles the spaces a sync may take. What it returns is
// for after the sync, and marks the folders of those it took: other folders of
// the user, and one that is removed when a first sync fails, stay as they are.
func settleSyncedFolders(stateDir string, spaces []plugin.SpaceSnapshot) (after func()) {
	last := map[string]time.Time{}
	for _, sp := range spaces {
		if settleSyncedFolder(stateDir, sp.ID, sp.Root) {
			last[sp.ID] = lastCloudSync(stateDir, sp.ID)
		}
	}
	return func() {
		for _, sp := range spaces {
			if at, ok := last[sp.ID]; ok && !lastCloudSync(stateDir, sp.ID).Equal(at) {
				markSyncedFolder(stateDir, sp.ID, sp.Root)
			}
		}
	}
}

func forgetLastSync(stateDir, spaceID string) {
	last, _ := readCloudBaseline(stateDir, spaceID)
	for rel := range last.Files {
		_ = os.Remove(cloudBaseTextFile(stateDir, spaceID, rel))
	}
	_ = os.Remove(cloudBaselineFile(stateDir, spaceID))
}

// beforeFolderChange keeps which folder sp was synced in, should that not be
// known yet, before the user gives it another.
func (a *App) beforeFolderChange(sp *space.Space) {
	dir := a.cloudSyncStateDir()
	if _, synced := readCloudBaseline(dir, sp.ID); synced && readSyncedFolder(dir, sp.ID).Root == "" {
		syncsFolder(dir, sp.ID, sp.Root)
	}
}

// folderChosenAgain is when the user picks the folder sp has. That is how to
// get its files back from the cloud.
func (a *App) folderChosenAgain(sp *space.Space) {
	dir := a.cloudSyncStateDir()
	if _, err := filesLastSynced(dir, sp.ID, sp.Root); err != nil {
		forgetLastSync(dir, sp.ID)
		syncsFolder(dir, sp.ID, sp.Root)
	}
}
