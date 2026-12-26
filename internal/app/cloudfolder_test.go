package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/egoist/mygo/ui"
)

// mirrorDemo is an app with a stand-in for the sync plugin. It keeps the files
// of the active space in cloud, and takes one that was there the last time and
// is missing on one side for deleted.
type mirrorDemo struct {
	t      *testing.T
	a      *App
	tt     *ui.Tester
	p      *plugin.Installed
	cloud  map[string]string
	asked  []string // what differs on both sides
	failed error
	writes func() // before a file is written, when set
	cut    error  // what ends the plugin once the files are here, when set
	goesOn bool   // when a file cannot be written
}

func newMirrorDemo(t *testing.T) *mirrorDemo {
	a, tt := newTestApp(t)
	a.pluginsUI.sync = true
	d := &mirrorDemo{t: t, a: a, tt: tt, cloud: map[string]string{}}
	d.p = registerTestPlugin(a, &plugin.Manifest{ID: cloudSyncPluginID, Name: "Cloud", Version: "1.0.0", Runtime: plugin.RuntimeWASM}, func(ctx context.Context, _ plugin.Request) (*plugin.Response, error) {
		d.asked = nil
		if d.failed = d.mirror(plugin.SpaceServiceFromContext(ctx)); d.cut != nil {
			return nil, d.cut
		} else if d.failed != nil {
			return &plugin.Response{Status: "同步失败：" + d.failed.Error()}, nil
		}
		return &plugin.Response{Status: "ok"}, nil
	})
	d.must(a.pluginsUI.cfg.Save(d.p.Manifest, map[string]any{"spaces": []string{a.state.ActiveSpace().ID}}))
	return d
}

func (d *mirrorDemo) mirror(files plugin.SpaceService) error {
	id, before := d.a.state.ActiveSpace().ID, maps.Clone(d.cloud)
	listed, err := files.ListFiles(id)
	if err != nil {
		return err
	}
	state := d.a.cloudSyncStateDir()
	last, _ := readCloudBaseline(state, id)
	next := persistedBaseline{Version: 1, Files: map[string]persistedBaselineRow{}}
	keep := func(rel, text string) {
		next.Files[rel] = persistedBaselineRow{LocalSHA256: sha256OfBytes([]byte(text))}
		writeCloudBaseSnapshot(state, id, rel, text)
	}
	here := map[string]string{}
	for _, f := range listed {
		b, _, err := files.ReadFile(id, f.Path)
		if err != nil {
			return err
		}
		here[f.Path] = string(b)
	}
	for rel, text := range here {
		was, known := last.Files[rel]
		there, has := d.cloud[rel]
		switch {
		case !has && known:
			if err := files.DeleteFile(id, rel, ""); err != nil {
				return err
			}
			continue
		case has && there != text && known && was.LocalSHA256 == sha256OfBytes([]byte(text)):
			if _, err := files.WriteFile(id, rel, []byte(there), was.LocalSHA256, 0); err != nil {
				return err
			}
			text = there
		case has && there != text && was.LocalSHA256 != sha256OfBytes([]byte(there)):
			d.asked = append(d.asked, rel)
			continue
		}
		d.cloud[rel] = text
		keep(rel, text)
	}
	for rel, text := range maps.Clone(d.cloud) {
		if _, has := here[rel]; has {
			continue
		}
		if _, known := last.Files[rel]; known {
			delete(d.cloud, rel)
			continue
		}
		if d.writes != nil {
			d.writes()
		}
		if _, err := files.WriteFile(id, rel, []byte(text), "", 0); err != nil {
			if d.goesOn {
				continue
			}
			return err
		}
		keep(rel, text)
	}
	if d.cut != nil { // it uploads last, and then keeps what it knows
		d.cloud = before
		return nil
	}
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(cloudBaselineFile(state, id), b, 0o600)
}

func (d *mirrorDemo) must(err error) {
	d.t.Helper()
	if err != nil {
		d.t.Fatal(err)
	}
}

func (d *mirrorDemo) sync() {
	d.a.runPluginCommand(d.p, "sync-now", nil, true)
	d.tt.Frame()
}

// synced has a space whose files the cloud has.
func (d *mirrorDemo) synced() (root string, files []string) {
	d.t.Helper()
	root = d.a.state.ActiveSpace().Root
	writeTestFile(d.t, filepath.Join(root, "计划.md"), "# 计划\n\n第一版。\n")
	writeTestFile(d.t, filepath.Join(root, "Notes", "记录.md"), "# 记录\n")
	d.sync()
	if d.failed != nil || len(d.cloud) < 2 {
		d.t.Fatalf("setup: %v, the cloud has %q", d.failed, d.cloud)
	}
	return root, slices.Sorted(maps.Keys(d.cloud))
}

func (d *mirrorDemo) has(files []string) {
	d.t.Helper()
	if now := slices.Sorted(maps.Keys(d.cloud)); !slices.Equal(now, files) {
		d.t.Errorf("the cloud has %q, before %q", now, files)
	}
}

func filesUnder(t *testing.T, root string) (files []string) {
	t.Helper()
	listed, err := plugin.NewFolderSpaces([]plugin.SpaceSnapshot{{ID: "x", Root: root}}, nil, nil).ListFiles("x")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range listed {
		files = append(files, f.Path)
	}
	return files
}

func TestSyncOfASpaceWithAnotherFolder(t *testing.T) {
	d := newMirrorDemo(t)
	_, files := d.synced()
	id := d.a.state.ActiveSpace().ID
	to := t.TempDir()
	if !d.a.applySpaceFolderRelocation(id, to) {
		t.Fatalf("setup: %q", d.a.notices)
	}
	d.sync()
	d.has(files)
	if got := filesUnder(t, to); !slices.Equal(got, files) {
		t.Errorf("the new folder has %q, want %q", got, files)
	}

	// An older copy of the folder does not take the place of newer files.
	backup := filepath.Join(t.TempDir(), "backup")
	d.must(os.CopyFS(backup, os.DirFS(to)))
	writeTestFile(t, filepath.Join(to, "计划.md"), "# 计划\n\n第二版。\n")
	writeTestFile(t, filepath.Join(to, "新的.md"), "# 新的\n")
	d.sync()
	if !strings.Contains(d.cloud["计划.md"], "第二版") {
		t.Fatalf("setup: the cloud has %q", d.cloud)
	}
	files = slices.Sorted(maps.Keys(d.cloud))
	if !d.a.applySpaceFolderRelocation(id, backup) {
		t.Fatalf("setup: %q", d.a.notices)
	}
	d.sync()
	d.has(files)
	if !strings.Contains(d.cloud["计划.md"], "第二版") || !slices.Equal(d.asked, []string{"计划.md"}) {
		t.Errorf("the cloud has %q, asked about %q", d.cloud["计划.md"], d.asked)
	}
}

// A folder that moved is the same one: what was deleted since is deleted.
func TestSyncOfAMovedFolder(t *testing.T) {
	d := newMirrorDemo(t)
	root, files := d.synced()
	to := filepath.Join(t.TempDir(), "moved")
	d.must(os.Rename(root, to))
	d.must(os.Remove(filepath.Join(to, "计划.md")))
	if !d.a.applySpaceFolderRelocation(d.a.state.ActiveSpace().ID, to) {
		t.Fatalf("setup: %q", d.a.notices)
	}
	d.sync()
	d.has(slices.DeleteFunc(slices.Clone(files), func(rel string) bool { return rel == "计划.md" }))
}

func TestSyncOfALostFolder(t *testing.T) {
	d := newMirrorDemo(t)
	root, files := d.synced()
	away := filepath.Join(t.TempDir(), "away")
	d.must(os.Rename(root, away))
	d.sync() // nothing there
	d.has(files)
	for _, made := range []string{"", "未命名.md"} { // where a disk comes, and one made for a new document
		d.must(os.MkdirAll(root, 0o755))
		if made != "" {
			writeTestFile(t, filepath.Join(root, made), "# 新文档\n")
		}
		d.sync()
		d.has(files)
		if d.failed == nil {
			t.Errorf("with %q it does not tell that the files are missing", made)
		}
		d.must(os.RemoveAll(root))
	}

	// The disk is back.
	d.must(os.Rename(away, root))
	d.must(os.Remove(filepath.Join(root, "计划.md")))
	d.sync()
	files = slices.DeleteFunc(files, func(rel string) bool { return rel == "计划.md" })
	d.has(files)

	// To have the files back, the user picks the empty folder again.
	d.must(os.RemoveAll(root))
	d.must(os.MkdirAll(root, 0o755))
	d.sync()
	if !d.a.applySpaceFolderRelocation(d.a.state.ActiveSpace().ID, root) {
		t.Fatalf("setup: %q", d.a.notices)
	}
	d.sync()
	d.has(files)
	if got := filesUnder(t, root); d.failed != nil || !slices.Equal(got, files) {
		t.Errorf("%v, the folder has %q, want %q", d.failed, got, files)
	}
}

// The folder is lost and made again with some of the files it had. The others
// were not deleted, and come back from the cloud.
func TestSyncOfAFolderMadeAgain(t *testing.T) {
	t.Run("for the open document", func(t *testing.T) {
		d := newMirrorDemo(t)
		root, files := d.synced()
		d.a.refreshTree()
		d.a.open("计划.md")
		d.tt.Frame()
		caretAtEnd(d.a, d.tt)
		d.tt.Type("还没有保存的话")
		d.must(os.Rename(root, filepath.Join(t.TempDir(), "away")))
		d.a.checkDisk()
		settle(d.tt)
		d.must(d.tt.Click("重新保存到原位置"))
		settle(d.tt)
		d.sync()
		d.has(files)
		if got := filesUnder(t, root); !slices.Equal(got, files) {
			t.Errorf("the folder has %q, want %q", got, files)
		}
		if text, err := os.ReadFile(filepath.Join(root, "计划.md")); err != nil || !strings.Contains(string(text), "还没有保存的话") {
			t.Errorf("the open document is saved as %q, %v", text, err)
		}
	})
	t.Run("from a backup", func(t *testing.T) {
		d := newMirrorDemo(t)
		root, _ := d.synced()
		backup := filepath.Join(t.TempDir(), "backup")
		d.must(os.CopyFS(backup, os.DirFS(root)))
		writeTestFile(t, filepath.Join(root, "计划.md"), "# 计划\n\n第二版。\n")
		writeTestFile(t, filepath.Join(root, "新的.md"), "# 新的\n")
		d.sync()
		files := slices.Sorted(maps.Keys(d.cloud))
		d.must(os.RemoveAll(root))
		d.must(os.CopyFS(root, os.DirFS(backup)))
		d.sync()
		d.has(files)
		if !strings.Contains(d.cloud["计划.md"], "第二版") || !slices.Equal(d.asked, []string{"计划.md"}) {
			t.Errorf("the cloud has %q, asked about %q", d.cloud["计划.md"], d.asked)
		}
	})
}

// FAT disks and those of other computers do not tell their folders apart. One
// that is away leaves a folder of this computer in its place.
func TestSyncOfAFolderOnAnotherDisk(t *testing.T) {
	const other, computer = "", "5" // what the disks tell
	demo := func(t *testing.T) (d *mirrorDemo, root string, files []string, disk func(id string)) {
		id := other
		diskFolderID = func(string) string { return id }
		t.Cleanup(func() { diskFolderID = fsutil.FolderID })
		d = newMirrorDemo(t)
		root, files = d.synced()
		return d, root, files, func(next string) { id = next }
	}
	t.Run("the next day", func(t *testing.T) {
		d, root, files, _ := demo(t)
		d.must(os.Remove(filepath.Join(root, "计划.md")))
		writeTestFile(t, filepath.Join(root, "Notes", "记录.md"), "# 记录\n\n第二版。\n")
		d.sync()
		d.has(slices.DeleteFunc(files, func(rel string) bool { return rel == "计划.md" }))
		if len(d.asked) > 0 || !strings.Contains(d.cloud["Notes/记录.md"], "第二版") {
			t.Errorf("asked about %q, the cloud has %q", d.asked, d.cloud["Notes/记录.md"])
		}
	})
	t.Run("every file has another name", func(t *testing.T) {
		d, root, files, _ := demo(t)
		var names []string
		for _, rel := range files {
			names = append(names, strings.TrimSuffix(rel, ".md")+" 2.md")
			d.must(os.Rename(filepath.Join(root, filepath.FromSlash(rel)), filepath.Join(root, filepath.FromSlash(names[len(names)-1]))))
		}
		d.sync()
		slices.Sort(names)
		d.has(names)
	})
	for name, then := range map[string]string{"away": computer, "deleted on another computer": other} {
		t.Run(name+", and a new document", func(t *testing.T) {
			d, root, files, disk := demo(t)
			d.must(os.Rename(root, filepath.Join(t.TempDir(), "disk")))
			writeTestFile(t, filepath.Join(root, "未命名.md"), "# 新文档\n")
			disk(then)
			d.sync()
			d.has(files)
			if d.failed == nil {
				t.Error("it does not tell that the files are missing")
			}
		})
		t.Run(name+", and the open document is saved", func(t *testing.T) {
			d, root, files, disk := demo(t)
			d.must(os.Rename(root, filepath.Join(t.TempDir(), "disk")))
			writeTestFile(t, filepath.Join(root, "计划.md"), "# 计划\n\n第二版。\n")
			disk(then)
			d.sync()
			d.has(files)
			if got := filesUnder(t, root); !slices.Equal(got, files) {
				t.Errorf("the folder has %q, want %q", got, files)
			}
		})
	}
	t.Run("away, and it could not be marked", func(t *testing.T) {
		diskFolderID = func(string) string { return other }
		t.Cleanup(func() { diskFolderID = fsutil.FolderID })
		d := newMirrorDemo(t)
		writeTestFile(t, filepath.Join(d.a.state.ActiveSpace().Root, ".arcmd"), "")
		root, files := d.synced()
		d.must(os.Rename(root, filepath.Join(t.TempDir(), "disk")))
		writeTestFile(t, filepath.Join(root, "未命名.md"), "# 新文档\n")
		diskFolderID = func(string) string { return computer }
		d.sync()
		d.has(files)
	})
	t.Run("away, and no version before noted the folder", func(t *testing.T) {
		d, root, files, disk := demo(t)
		d.must(os.Remove(syncedFolderFile(d.a.cloudSyncStateDir(), d.a.state.ActiveSpace().ID)))
		d.must(os.Rename(root, filepath.Join(t.TempDir(), "disk")))
		writeTestFile(t, filepath.Join(root, "未命名.md"), "# 新文档\n")
		disk(computer)
		d.sync()
		d.has(files)
	})
	t.Run("the space gets an older copy", func(t *testing.T) {
		d, root, _, _ := demo(t)
		backup := filepath.Join(t.TempDir(), "backup")
		d.must(os.CopyFS(backup, os.DirFS(root)))
		writeTestFile(t, filepath.Join(root, "计划.md"), "# 计划\n\n第二版。\n")
		writeTestFile(t, filepath.Join(root, "新的.md"), "# 新的\n")
		d.sync()
		files := slices.Sorted(maps.Keys(d.cloud))
		if !d.a.applySpaceFolderRelocation(d.a.state.ActiveSpace().ID, backup) {
			t.Fatalf("setup: %q", d.a.notices)
		}
		d.sync()
		d.has(files)
		if !strings.Contains(d.cloud["计划.md"], "第二版") || !slices.Equal(d.asked, []string{"计划.md"}) {
			t.Errorf("the cloud has %q, asked about %q", d.cloud["计划.md"], d.asked)
		}
	})
	t.Run("no mark in a space that is not synced", func(t *testing.T) {
		d, root, _, _ := demo(t)
		shared := t.TempDir()
		d.a.state.Add("Shared", shared)
		d.a.runPluginCommand(d.p, "test-connection", nil, true)
		d.tt.Frame()
		d.sync()
		if entries, err := os.ReadDir(shared); err != nil || len(entries) > 0 {
			t.Errorf("the other folder has %v, %v", entries, err)
		}
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(folderMark))); err != nil {
			t.Error(err)
		}
	})
	t.Run("deleted while the first sync brings the files", func(t *testing.T) {
		diskFolderID = func(string) string { return other }
		t.Cleanup(func() { diskFolderID = fsutil.FolderID })
		d := newMirrorDemo(t)
		root := d.a.state.ActiveSpace().Root
		for _, rel := range filesUnder(t, root) {
			d.must(os.Remove(filepath.Join(root, filepath.FromSlash(rel))))
		}
		files := []string{"1.md", "2.md", "3.md", "4.md"}
		for _, rel := range files {
			d.cloud[rel] = "# " + rel + "\n"
		}
		n := 0
		d.writes = func() {
			if n++; n == 3 {
				d.must(os.RemoveAll(root))
			}
		}
		d.sync()
		if d.failed == nil || isDir(root) {
			t.Fatalf("the sync makes the folder again: %v", d.failed)
		}
		d.must(os.Mkdir(root, 0o755))
		d.sync()
		d.has(files)
		if got := filesUnder(t, root); !slices.Equal(got, files) {
			t.Errorf("the folder has %q, want %q", got, files)
		}
	})
	t.Run("made again from a backup", func(t *testing.T) {
		d, root, _, _ := demo(t)
		backup := filepath.Join(t.TempDir(), "backup")
		d.must(os.CopyFS(backup, os.DirFS(root)))
		writeTestFile(t, filepath.Join(root, "计划.md"), "# 计划\n\n第二版。\n")
		writeTestFile(t, filepath.Join(root, "新的.md"), "# 新的\n")
		d.cut = errors.New("module closed") // what it did until then counts
		d.sync()
		d.cut = nil
		d.sync()
		files := slices.Sorted(maps.Keys(d.cloud))
		d.must(os.RemoveAll(root))
		d.must(os.CopyFS(root, os.DirFS(backup)))
		d.sync()
		d.has(files)
		if !strings.Contains(d.cloud["计划.md"], "第二版") || !slices.Equal(d.asked, []string{"计划.md"}) {
			t.Errorf("the cloud has %q, asked about %q", d.cloud["计划.md"], d.asked)
		}

		// From there on it is the folder of the space.
		d.must(os.Remove(filepath.Join(root, "新的.md")))
		d.sync()
		d.has(slices.DeleteFunc(files, func(rel string) bool { return rel == "新的.md" }))
	})
	t.Run("the backup is from while a sync ran", func(t *testing.T) {
		d, root, _, _ := demo(t)
		d.cloud["1.md"], d.cloud["2.md"] = "# 1\n", "# 2\n"
		backup := filepath.Join(t.TempDir(), "backup")
		d.writes = func() {
			if !isDir(backup) {
				d.must(os.CopyFS(backup, os.DirFS(root)))
			}
		}
		d.sync()
		files := slices.Sorted(maps.Keys(d.cloud))
		d.must(os.RemoveAll(root))
		d.must(os.CopyFS(root, os.DirFS(backup)))
		d.sync()
		d.has(files)
	})
	t.Run("two computers sync the same folder", func(t *testing.T) {
		d, root, files, _ := demo(t)
		other := newMirrorDemo(t)
		other.cloud = d.cloud
		if !other.a.applySpaceFolderRelocation(other.a.state.ActiveSpace().ID, root) {
			t.Fatalf("setup: %q", other.a.notices)
		}
		for i, by := range []*mirrorDemo{other, d, other, d} {
			by.sync()
			// What one deletes stays deleted: it does not begin anew after the
			// other one has synced.
			gone := files[i%len(files)]
			if i < 2 {
				continue
			}
			d.must(os.Remove(filepath.Join(root, filepath.FromSlash(gone))))
			by.sync()
			if _, ok := d.cloud[gone]; ok || by.failed != nil || len(by.asked) > 0 {
				t.Errorf("%s is still there after sync %d: %v, asked about %q", gone, i, by.failed, by.asked)
			}
		}
	})
	t.Run("an older version noted the folder", func(t *testing.T) {
		d, root, files, _ := demo(t)
		state := d.a.cloudSyncStateDir()
		id := d.a.state.ActiveSpace().ID
		last := readSyncedFolder(state, id)
		d.must(os.Remove(filepath.Join(root, filepath.FromSlash(last.turnMark()))))
		b, err := json.Marshal(syncedFolder{Root: last.Root, ID: last.ID})
		d.must(err)
		d.must(os.WriteFile(syncedFolderFile(state, id), b, 0o600))
		d.must(os.Remove(filepath.Join(root, "计划.md")))
		d.sync()
		d.has(slices.DeleteFunc(files, func(rel string) bool { return rel == "计划.md" }))
		if now := readSyncedFolder(state, id); now.ID != last.ID || now.Turn == "" {
			t.Errorf("it notes %+v, before %+v", now, last)
		}
	})
	t.Run("a space from the cloud that fails leaves no folder", func(t *testing.T) {
		a, tt := newTestApp(t)
		diskFolderID = func(string) string { return other }
		t.Cleanup(func() { diskFolderID = fsutil.FolderID })
		installCloudSyncViaUI(t, a, tt)
		items := []remoteSpaceItem{{Name: "Work", Folder: "Work"}}
		a.setCloudSyncRemoteSpaces(items)
		root := ""
		a.pluginsUI.instances[cloudSyncPluginID] = pullCommand(func(req plugin.Request) *plugin.Response {
			root = a.state.Get(stringSliceValue(req.Args["spaceIds"])[0]).Root
			return &plugin.Response{Status: "同步失败", Data: map[string]any{"syncedSpaceIds": []any{}}}
		})
		a.pullAllRemoteSpaces(items)
		settle(tt)
		if root == "" || isDir(root) {
			t.Errorf("the folder %q is left", root)
		}
	})
	t.Run("the folder is moved before a version noted it", func(t *testing.T) {
		d, root, files, _ := demo(t)
		id := d.a.state.ActiveSpace().ID
		d.must(os.Remove(syncedFolderFile(d.a.cloudSyncStateDir(), id)))
		to := filepath.Join(t.TempDir(), "moved")
		d.must(os.Rename(root, to))
		if !d.a.applySpaceFolderRelocation(id, to) {
			t.Fatalf("setup: %q", d.a.notices)
		}
		d.sync()
		d.has(files)
		if isDir(root) {
			t.Error("the folder that was moved away is there again")
		}
	})
	t.Run("no mark where the disk tells", func(t *testing.T) {
		d := newMirrorDemo(t)
		root, _ := d.synced()
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(folderMark))); !os.IsNotExist(err) {
			t.Errorf("the folder has a mark: %v", err)
		}
	})
}

// The user moves the folder of a space while a sync still brings files, or puts
// another one in its place. The sync neither makes the old one again nor writes
// into the other, and what it did not write was not deleted.
func TestSyncWhoseFolderGoesAway(t *testing.T) {
	all := []string{"1.md", "2.md", "3.md", "4.md", "5.md"}
	begin := func(t *testing.T) (d *mirrorDemo, root, id string) {
		d = newMirrorDemo(t)
		sp := d.a.state.ActiveSpace()
		for _, rel := range filesUnder(t, sp.Root) {
			d.must(os.Remove(filepath.Join(sp.Root, filepath.FromSlash(rel))))
		}
		for _, rel := range all {
			d.cloud[rel] = "# " + rel + "\n"
		}
		return d, sp.Root, sp.ID
	}
	third := func(d *mirrorDemo, do func()) {
		n := 0
		d.writes = func() {
			if n++; n == 3 {
				do()
			}
		}
	}
	check := func(d *mirrorDemo, root string) {
		d.t.Helper()
		d.sync()
		d.must(d.failed)
		d.has(all)
		if got := filesUnder(d.t, root); !slices.Equal(got, all) {
			d.t.Errorf("the folder has %q, want %q", got, all)
		}
	}
	for _, told := range []string{"during the sync", "afterwards"} {
		for _, goesOn := range []bool{false, true} { // whether the plugin tries the other files
			t.Run(fmt.Sprintf("moved, ArcMD is told %s, goes on %v", told, goesOn), func(t *testing.T) {
				d, root, id := begin(t)
				d.goesOn = goesOn
				to := filepath.Join(t.TempDir(), "moved")
				tell := func() {
					if !d.a.applySpaceFolderRelocation(id, to) {
						t.Fatalf("setup: %q", d.a.notices)
					}
				}
				third(d, func() {
					d.must(os.Rename(root, to))
					if told == "during the sync" {
						tell()
					}
				})
				d.sync()
				if st := d.a.pluginRunState(cloudSyncPluginID); !strings.Contains(st.err, "「Personal」的文件夹在同步时被移走或换掉了") {
					t.Errorf("the user is told %q", st.err)
				}
				if isDir(root) {
					t.Errorf("the old folder is there again with %q", filesUnder(t, root))
				}
				if told == "afterwards" {
					tell()
				}
				check(d, to)
			})
		}
	}
	t.Run("another one is in its place", func(t *testing.T) {
		d, root, _ := begin(t)
		third(d, func() {
			d.must(os.Rename(root, filepath.Join(t.TempDir(), "moved")))
			writeTestFile(t, filepath.Join(root, "1.md"), "# 1.md\n")
		})
		d.sync()
		if got := filesUnder(t, root); d.failed == nil || !slices.Equal(got, []string{"1.md"}) {
			t.Errorf("%v, the other folder has %q", d.failed, got)
		}
		check(d, root)
	})
}

// The user keeps a large folder on another disk and has a link in its place. A
// sync does not follow it, and what is behind it was not deleted.
func TestSyncOfAFolderBehindALink(t *testing.T) {
	link := func(t *testing.T, at, to string) {
		if err := os.Symlink(to, at); err == nil {
			return
		} else if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, to).CombinedOutput(); err != nil {
			t.Skipf("no links here: %s", out)
		}
	}
	d := newMirrorDemo(t)
	root := d.a.state.ActiveSpace().Root
	writeTestFile(t, filepath.Join(root, "资料", "合同.md"), "# 合同\n")
	writeTestFile(t, filepath.Join(root, "资料", "assets", "照片.png"), "png")
	_, files := d.synced()
	at, away := filepath.Join(root, "资料"), filepath.Join(t.TempDir(), "资料")
	d.must(os.Rename(at, away))
	link(t, at, away)
	d.sync()
	d.has(files)
	if d.failed == nil || !strings.Contains(d.failed.Error(), "「资料」换成了链接") {
		t.Errorf("the user is told %v", d.failed)
	}

	// The folder is back, and there is a link to what was never synced.
	d.must(os.Remove(at))
	d.must(os.Rename(away, at))
	link(t, filepath.Join(root, "别处"), t.TempDir())
	d.must(os.Remove(filepath.Join(at, "合同.md")))
	d.sync()
	d.must(d.failed)
	d.has(slices.DeleteFunc(files, func(rel string) bool { return rel == "资料/合同.md" }))
}

// Windows takes aux for a device. Another computer may have a folder of that
// name, and the sync goes on with it.
func TestSyncOfAFolderWithTheNameOfADevice(t *testing.T) {
	d := newMirrorDemo(t)
	root, _ := d.synced()
	d.cloud["aux/x.md"] = "# x\n"
	d.sync()
	d.must(d.failed)
	if _, err := os.Stat(filepath.Join(root, "aux", "x.md")); err != nil {
		t.Skipf("no such folder here: %v", err)
	}
	writeTestFile(t, filepath.Join(root, "计划.md"), "# 计划\n\n第二版。\n")
	d.sync()
	d.must(d.failed)
	if d.cloud["aux/x.md"] == "" || !strings.Contains(d.cloud["计划.md"], "第二版") {
		t.Errorf("the cloud has %q", d.cloud)
	}
}

// Whoever deletes all files of a space deletes them in the cloud too.
func TestSyncOfAnEmptiedFolder(t *testing.T) {
	d := newMirrorDemo(t)
	root, files := d.synced()
	for _, rel := range files {
		d.must(os.Remove(filepath.Join(root, filepath.FromSlash(rel))))
	}
	d.sync()
	if d.failed != nil {
		t.Error(d.failed)
	}
	d.has(nil)
}

func writeTestFile(t *testing.T, full, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
