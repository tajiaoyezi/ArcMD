package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/i18n"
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
	ID   string `json:"id,omitempty"` // empty when the system does not tell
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

// folderID is fsutil.FolderID, or the disks of a test.
var folderID = fsutil.FolderID

// syncsFolder notes that the space is synced in the folder root.
func syncsFolder(stateDir, spaceID, root string) {
	now := syncedFolder{root, folderID(root)}
	if now == readSyncedFolder(stateDir, spaceID) || os.MkdirAll(stateDir, 0o700) != nil {
		return
	}
	if b, err := json.Marshal(now); err == nil {
		_ = fsutil.WriteFileAtomic(syncedFolderFile(stateDir, spaceID), b, 0o600)
	}
}

// folderReplaced reports whether root is not the folder in which the space was
// last synced. That one may have moved to root.
func folderReplaced(stateDir, spaceID, root string) bool {
	last := readSyncedFolder(stateDir, spaceID)
	if same, known := fsutil.SameFolder(last.ID, folderID(root)); known {
		return !same
	}
	return last.Root != "" && last.Root != root
}

// filesLastSynced returns the files the space had when it was last synced, or
// none when it has another folder since: what is missing there was not deleted.
// It fails when none of them is there, though nobody chose another folder.
func filesLastSynced(stateDir, spaceID, root string) (map[string]bool, error) {
	last, ok := readCloudBaseline(stateDir, spaceID)
	if !ok {
		return nil, nil
	}
	was, is := readSyncedFolder(stateDir, spaceID), folderID(root)
	replaced := folderReplaced(stateDir, spaceID, root)
	if replaced && was.Root != root { // the user chose it
		return nil, nil
	}
	files := make(map[string]bool, len(last.Files))
	for rel := range last.Files {
		files[rel] = true
	}
	if same, _ := fsutil.SameFolder(was.ID, is); same || len(files) == 0 {
		return files, nil
	}
	entries, err := os.ReadDir(root)
	if err != nil {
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
	if was.ID == "" || is == "" { // it may be the same: the user may have renamed or deleted them all
		for _, e := range entries {
			if !strings.HasPrefix(e.Name(), ".") {
				return files, nil
			}
		}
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
// is missing and asks about what differs.
func settleSyncedFolder(stateDir, spaceID, root string) {
	if stateDir == "" || !isDir(root) {
		return
	}
	if _, err := filesLastSynced(stateDir, spaceID, root); err != nil {
		return
	}
	if folderReplaced(stateDir, spaceID, root) {
		forgetLastSync(stateDir, spaceID)
	}
	syncsFolder(stateDir, spaceID, root)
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
