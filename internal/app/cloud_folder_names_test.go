package app

import (
	"testing"

	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/egoist/mygo/ui"
)

func TestCloudDiscoveryPreservesBindableFolderNames(t *testing.T) {
	a, tt := newTestApp(t)
	installCloudSyncViaUI(t, a, tt)
	p := a.findInstalledPlugin(cloudSyncPluginID)
	p.Manifest.Contributes.Commands = append(p.Manifest.Contributes.Commands, plugin.Command{ID: "list-remote-spaces", Hidden: true})
	ss := &a.pluginsUI.settings
	const notice = "已跳过 2 个目录，云同步插件无法按原名关联。"
	items := []remoteSpaceItem{{Folder: "Work:2026", Name: "Project"}, {Folder: "Work-2026", Name: "Work"}, {Folder: " Archive. ", Name: "Archive"}}
	data := map[string]any{"remoteSpaces": items}
	a.applyCloudDiscoveryResult(data)
	tt.Frame()
	if len(ss.remoteSpaces) != 1 || ss.remoteSpaces[0].Folder != "Work-2026" || !tt.HasText(notice) {
		t.Fatalf("previous plugin shows %+v; notice present = %v", ss.remoteSpaces, tt.HasText(notice))
	}
	if a.canBindCloudFolder("", items[0]) || !a.canBindCloudFolder("", items[1]) {
		t.Fatal("previous plugin can select a folder it rewrites")
	}
	data["exactRemoteFolderNames"] = true
	a.applyCloudDiscoveryResult(data)
	tt.Frame()
	if len(ss.remoteSpaces) != len(items) || tt.HasText(notice) {
		t.Fatalf("exact names result = %+v; notice present = %v", ss.remoteSpaces, tt.HasText(notice))
	}
	for _, item := range items {
		if !a.canBindCloudFolder("", item) {
			t.Fatalf("cannot bind %q", item.Folder)
		}
		vals := map[string]any{}
		setPluginSpaceBinding(vals, "new", item.Folder, "")
		if got := pluginSpaceBindingsMap(vals)["new"].RemoteFolder; got != item.Folder {
			t.Fatalf("persisted folder = %q, want %q", got, item.Folder)
		}
	}
}

func TestCloudRememberedAutomaticFolderAfterRename(t *testing.T) {
	a, _ := newTestApp(t)
	renamed := a.state.ActiveSpace()
	renamed.Name = "BB"
	other := a.state.Add("AA", t.TempDir())
	ss := &a.pluginsUI.settings
	ss.values = map[string]any{"spaces": []string{renamed.ID, other.ID}}
	ss.open, ss.pluginID = true, cloudSyncPluginID
	items := []remoteSpaceItem{{Folder: "AA", Name: "BB", RemoteID: renamed.ID}, {Folder: "Other"}}
	data := map[string]any{"remoteSpaces": items, "exactRemoteFolderNames": true, "automaticSpaceFolders": map[string]any{renamed.ID: "AA", other.ID: "../invalid"}}
	a.applyCloudDiscoveryResult(data)
	a.ensureSpacesViewCache()
	if ss.cachedLocalFolders[renamed.ID] != "AA" || ss.cachedLocalFolders[other.ID] != "AA-"+other.ID[:6] || len(ss.cachedUnpulled) != 1 || ss.cachedUnpulled[0].Folder != "Other" {
		t.Fatalf("automatic folders = %v, unpulled = %v", ss.cachedLocalFolders, ss.cachedUnpulled)
	}
	if a.canBindCloudFolder(other.ID, items[0]) || !a.canBindCloudFolder(renamed.ID, items[0]) || len(pluginSpaceBindingsMap(ss.values)) != 0 {
		t.Fatal("automatic folder should be reserved without altering explicit bindings")
	}
	setPluginSpaceBinding(ss.values, renamed.ID, "Other", "")
	ss.spacesViewDirty = true
	a.ensureSpacesViewCache()
	if ss.cachedFolderOwners["Other"] != renamed.ID || ss.cachedFolderOwners["AA"] != other.ID {
		t.Fatal("an explicit binding must override automatic discovery")
	}
	a.invalidateCloudDiscovery()
	if ss.autoCloudFolders != nil {
		t.Fatal("old connection retained its automatic mappings")
	}
	setPluginSpaceBinding(ss.values, renamed.ID, "", "")
	a.applyCloudDiscoveryResult(data)
	a.applyCloudDiscoveryResult(map[string]any{"remoteSpaces": items})
	a.ensureSpacesViewCache()
	if ss.cachedLocalFolders[renamed.ID] != "BB" || ss.autoCloudFolders != nil {
		t.Fatal("a previous plugin version must still map by name")
	}
}

// TestCloudOnlySpacesLeaveOutLocalOnes has a space that is not synced beside a
// cloud folder of its name: it is one of the local spaces, not of those that only
// the cloud has, where pulling it would make a second space of the same name.
func TestCloudOnlySpacesLeaveOutLocalOnes(t *testing.T) {
	a, tt := newTestApp(t)
	installCloudSyncViaUI(t, a, tt)
	p := a.findInstalledPlugin(cloudSyncPluginID)
	p.Manifest.Contributes.Commands = append(p.Manifest.Contributes.Commands, plugin.Command{ID: "list-remote-spaces", Hidden: true})
	ss := &a.pluginsUI.settings
	here := a.state.ActiveSpace()
	renamed := a.state.Add("Journey", t.TempDir())
	a.savePluginSettings() // with the defaults filled in, so that a tick later is no new connection
	if ids := stringSliceValue(ss.values["spaces"]); len(ids) > 0 {
		t.Fatalf("setup: %v are synced already", ids)
	}
	same, before, only := remoteSpaceItem{Folder: here.Name, Name: here.Name}, remoteSpaceItem{Folder: "Travel", Name: "Travel"}, remoteSpaceItem{Folder: "Only", Name: "Only"}
	find := func(items ...remoteSpaceItem) {
		a.applyCloudDiscoveryResult(map[string]any{"remoteSpaces": items, "exactRemoteFolderNames": true, "automaticSpaceFolders": map[string]any{renamed.ID: "Travel"}})
		tt.Frame()
	}
	find(same, before, only)
	if len(ss.cachedUnpulled) != 1 || ss.cachedUnpulled[0].Folder != "Only" || tt.HasText("全部拉取") {
		t.Fatalf("only in the cloud: %+v", ss.cachedUnpulled)
	}
	if !tt.HasText("匹配远端："+here.Name) || !tt.HasText("匹配远端：Travel") {
		t.Fatalf("no match shown beside the local spaces: %q", tt.Texts())
	}
	if !a.canBindCloudFolder(renamed.ID, same) {
		t.Fatal("a space that is not synced keeps another from taking the folder")
	}

	find(same)
	const some, all = "云端的空间在本机都有，打开上面的开关就会同步。", "所有云端空间都已关联到本地。"
	if !tt.HasText(some) || tt.HasText(all) {
		t.Fatalf("a space that is not synced is said to be linked: %q", tt.Texts())
	}
	here.Name = "Garden" // a name that nothing else on the page has
	find(remoteSpaceItem{Folder: "Garden", Name: "Garden"})
	for range 6 {
		tt.Scroll(ui.Point{X: 600, Y: 380}, 0, 180)
	}
	if err := tt.Click("Garden"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText(some) || !tt.HasText(all) {
		t.Fatalf("a synced space is not said to be linked: %q", tt.Texts())
	}
}
