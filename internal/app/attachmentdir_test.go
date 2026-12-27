package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/uitest"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// testAttachmentFolder points a space's attachments at a folder inside it
// and returns that folder's name.
func testAttachmentFolder(t *testing.T, a *App, folder string) string {
	t.Helper()
	sp := a.state.ActiveSpace()
	abs := filepath.Join(sp.Root, filepath.FromSlash(folder))
	if err := os.MkdirAll(abs, 0o755); err != nil {
		t.Fatal(err)
	}
	a.setAttachmentsFolder(sp, abs)
	if sp.AttachmentsDir != folder {
		t.Fatalf("attachments folder = %q, want %q", sp.AttachmentsDir, folder)
	}
	return abs
}

// Every row of the menu of a space is one line. Those with something to choose
// say what it is now at their end.
func TestSpaceMenuRowsAreOneLine(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 960)
	settle(tt)
	if err := tt.RightClick(a.state.ActiveSpace().Name); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	rows := 0
	for _, item := range tt.AccessAll() {
		if item.Role != ui.RoleMenuItem {
			continue
		}
		rows++
		if item.Bounds.H != editor.GlassMenuRowHeight {
			t.Errorf("%q is %v high", item.Name, item.Bounds.H)
		}
	}
	if rows < 8 {
		t.Fatalf("%d rows", rows)
	}
	for label, now := range map[string]string{"附件目录": "文档旁的 assets", "版本历史位置": "内置"} {
		at, ok := tt.Find(label)
		is, found := tt.Find(now)
		if !ok || !found {
			t.Fatalf("%s: %q is missing in %q", label, now, tt.Texts())
		}
		end := at.X + at.W - is.X - is.W // the arrow stands there
		if d := at.Center().Y - is.Center().Y; d < -2 || d > 2 || end < 10 || end > 40 {
			t.Errorf("%q at %v is not at the end of %q at %v", now, is, label, at)
		}
	}
}

func TestAttachmentsFolderInSpaceMenu(t *testing.T) {
	a, tt := newTestApp(t)
	settle(tt)
	sp := a.state.ActiveSpace()
	if err := tt.RightClick(sp.Name); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(uitest.Menu(tt), "附件目录") {
		t.Fatalf("space menu has no attachments folder: %q", uitest.Menu(tt))
	}
	tt.Key(0, ui.KeyEscape)
	// Choosing the default folder resets a folder chosen before.
	testAttachmentFolder(t, a, "附件")
	if saved, err := a.store.Load(); err != nil || saved.Get(sp.ID).AttachmentsDir != "附件" {
		t.Fatalf("attachments folder was not saved: %+v, %v", saved, err)
	}
	settle(tt)
	if err := tt.RightClick(sp.Name); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "附件目录", "文档旁的 assets（默认）"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sp.AttachmentsDir != "" {
		t.Fatalf("default did not reset the folder: %q", sp.AttachmentsDir)
	}
	if saved, err := a.store.Load(); err != nil || saved.Get(sp.ID).AttachmentsDir != "" {
		t.Fatalf("reset was not saved: %+v, %v", saved, err)
	}
}

func TestAttachmentsGoToConfiguredFolder(t *testing.T) {
	a, _ := dropApp(t)
	testAttachmentFolder(t, a, "附件")
	img, data := pngFile(t, "one.png")
	a.insertImages([]string{img}, -1)
	if !a.flush() {
		t.Fatal("save failed")
	}
	if got := blockList(a); !slices.Contains(got, "image:附件/one.png") {
		t.Fatalf("blocks = %q", got)
	}
	stored, err := os.ReadFile(filepath.Join(root(a), "附件", "one.png"))
	if err != nil || string(stored) != string(data) {
		t.Fatal("picture not copied into the attachments folder", err)
	}
	if a.doc.loadImage("附件/one.png") == nil {
		t.Fatal("picture does not load from the attachments folder")
	}
	// The legacy assets folder is not created when a folder is chosen.
	if _, err := os.Stat(filepath.Join(root(a), "assets")); !os.IsNotExist(err) {
		t.Fatalf("assets folder was created anyway: %v", err)
	}
}

func TestAttachmentsFolderKeepsDocumentsInSubfolders(t *testing.T) {
	a, tt := dropApp(t)
	testAttachmentFolder(t, a, "附件")
	if _, err := os.Stat(filepath.Join(root(a), "Journal", "Ideas.md")); err != nil {
		t.Fatal(err)
	}
	a.open("Journal/Ideas.md")
	settle(tt)
	if a.doc == nil || a.doc.rel != "Journal/Ideas.md" {
		t.Fatalf("open = %+v", a.doc)
	}
	img, _ := pngFile(t, "nested.png")
	a.insertImages([]string{img}, -1)
	if !a.flush() {
		t.Fatal("save failed")
	}
	// The URL is relative to the document, so the Markdown also shows the
	// picture in GitHub, VS Code and the HTML export.
	if got := blockList(a); !slices.Contains(got, "image:../附件/nested.png") {
		t.Fatalf("blocks = %q", got)
	}
	if a.doc.loadImage("../附件/nested.png") == nil {
		t.Fatal("document-relative attachment does not load from a subfolder")
	}
}

func TestMovedAttachmentsRelinkDocuments(t *testing.T) {
	a, _ := dropApp(t)
	img, _ := pngFile(t, "pic.png")
	a.insertImages([]string{img}, -1)
	if !a.flush() {
		t.Fatal("save failed")
	}
	sp := a.state.ActiveSpace()
	folder := testAttachmentFolder(t, a, "附件")
	// The reader moves the old assets folder into the chosen folder.
	if err := os.Rename(filepath.Join(root(a), "assets"), filepath.Join(folder, "assets")); err != nil {
		t.Fatal(err)
	}
	// Reading finds the picture even before the links are rewritten.
	if a.doc.loadImage("assets/pic.png") == nil {
		t.Fatal("moved attachment does not resolve by its old URL")
	}
	a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "assets", Path: "附件/assets"}})
	if got := blockList(a); !slices.Contains(got, "image:附件/assets/pic.png") {
		t.Fatalf("open document was not relinked: %q", got)
	}
	if a.doc.loadImage("附件/assets/pic.png") == nil {
		t.Fatal("relinked picture does not load")
	}
	if !a.flush() {
		t.Fatal("save failed")
	}
	text, err := vault.Read(sp.Root, a.doc.rel)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "附件/assets/pic.png") || strings.Contains(text, "(assets/pic.png)") {
		t.Fatalf("saved Markdown = %q", text)
	}
}

func TestMovedAttachmentsRelinkClosedDocuments(t *testing.T) {
	a, _ := dropApp(t)
	sp := a.state.ActiveSpace()
	if err := vault.Write(sp.Root, "assets/wide.png", "picture"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Other.md", "# 其他\n\n![wide](assets/wide.png)\n"); err != nil {
		t.Fatal(err)
	}
	folder := testAttachmentFolder(t, a, "附件")
	if err := os.Rename(filepath.Join(root(a), "assets"), filepath.Join(folder, "assets")); err != nil {
		t.Fatal(err)
	}
	a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "assets", Path: "附件/assets"}})
	text, err := vault.Read(sp.Root, "Other.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "附件/assets/wide.png") || strings.Contains(text, "](assets/wide.png)") {
		t.Fatalf("closed document was not relinked: %q", text)
	}
}

func TestAttachmentsFolderRefusesOutsideTheSpace(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	outside := t.TempDir()
	a.setAttachmentsFolder(sp, outside)
	if sp.AttachmentsDir != "" {
		t.Fatalf("outside folder was kept: %q", sp.AttachmentsDir)
	}
}

func TestConfiguredAttachmentsFollowMovedDocument(t *testing.T) {
	for _, mode := range []string{"folder", "space"} {
		t.Run(mode, func(t *testing.T) {
			a, _ := dropApp(t)
			testAttachmentFolder(t, a, "附件")
			img, _ := pngFile(t, "moved.png")
			a.insertImages([]string{img}, -1)
			if !a.flush() {
				t.Fatal("save failed")
			}
			if got := blockList(a); !slices.Contains(got, "image:附件/moved.png") {
				t.Fatalf("blocks = %q", got)
			}
			if mode == "folder" {
				if err := os.Mkdir(filepath.Join(root(a), "Archive"), 0o755); err != nil {
					t.Fatal(err)
				}
				a.moveInto(a.doc.rel, "Archive")
				// The attachment stays in the folder; only the URL follows
				// the document's new directory. Nothing is copied.
				if got := blockList(a); !slices.Contains(got, "image:../附件/moved.png") {
					t.Fatalf("blocks after folder move = %q", got)
				}
				if _, err := os.Stat(filepath.Join(root(a), "Archive", "附件")); !os.IsNotExist(err) {
					t.Fatal("the attachment was copied beside the moved document")
				}
			} else {
				dst := a.state.Add("Other", filepath.Join(t.TempDir(), "space"))
				if err := os.MkdirAll(dst.Root, 0o700); err != nil {
					t.Fatal(err)
				}
				if a.moveAcross(a.doc.space.ID, a.doc.rel, dst.ID, "") == "" {
					t.Fatal("move failed")
				}
			}
			urls := a.doc.ed.ImageURLs()
			if len(urls) == 0 {
				t.Fatal("the picture was forgotten")
			}
			for _, url := range urls {
				if a.doc.loadImage(url) == nil {
					t.Fatalf("picture lost after move: %s", url)
				}
			}
		})
	}
}

func TestCrossSpaceCopiesIntoDestinationFolder(t *testing.T) {
	a, _ := dropApp(t)
	src := a.state.ActiveSpace()
	testAttachmentFolder(t, a, "附件")
	img, _ := pngFile(t, "shared.png")
	a.insertImages([]string{img}, -1)
	if !a.flush() {
		t.Fatal("save failed")
	}
	dst := a.state.Add("Other", filepath.Join(t.TempDir(), "space"))
	if err := os.MkdirAll(filepath.Join(dst.Root, "素材"), 0o755); err != nil {
		t.Fatal(err)
	}
	dst.SetAttachmentsDir("素材")
	if a.moveAcross(src.ID, a.doc.rel, dst.ID, "") == "" {
		t.Fatal("move failed")
	}
	if got := blockList(a); !slices.Contains(got, "image:素材/shared.png") {
		t.Fatalf("blocks = %q", got)
	}
	stored, err := os.ReadFile(filepath.Join(dst.Root, "素材", "shared.png"))
	if err != nil {
		t.Fatal("picture not copied into the destination's folder", err)
	}
	if len(stored) == 0 {
		t.Fatal("empty copy")
	}
	if _, err := os.Stat(filepath.Join(src.Root, "附件", "shared.png")); err != nil {
		t.Fatal("the source's copy was removed", err)
	}
	if a.doc.loadImage("素材/shared.png") == nil {
		t.Fatal("copied attachment does not load")
	}
}

func TestCrossSpaceNumbersConflictsInsideFolder(t *testing.T) {
	a, _ := dropApp(t)
	src := a.state.ActiveSpace()
	testAttachmentFolder(t, a, "附件")
	img, _ := pngFile(t, "shot.png")
	a.insertImages([]string{img}, -1)
	if !a.flush() {
		t.Fatal("save failed")
	}
	dst := a.state.Add("Other", filepath.Join(t.TempDir(), "space"))
	if err := os.MkdirAll(filepath.Join(dst.Root, "素材"), 0o755); err != nil {
		t.Fatal(err)
	}
	dst.SetAttachmentsDir("素材")
	if err := os.WriteFile(filepath.Join(dst.Root, "素材", "shot.png"), []byte("occupied"), 0o644); err != nil {
		t.Fatal(err)
	}
	if a.moveAcross(src.ID, a.doc.rel, dst.ID, "") == "" {
		t.Fatal("move failed")
	}
	if got := blockList(a); !slices.Contains(got, "image:素材/shot-1.png") {
		t.Fatalf("blocks = %q", got)
	}
	if data, err := os.ReadFile(filepath.Join(dst.Root, "素材", "shot.png")); err != nil || string(data) != "occupied" {
		t.Fatal("the occupied picture was replaced")
	}
	if a.doc.loadImage("素材/shot-1.png") == nil {
		t.Fatal("numbered attachment does not load")
	}
}

func TestRelinkSkipsAmbiguousNames(t *testing.T) {
	a, _ := dropApp(t)
	sp := a.state.ActiveSpace()
	if err := vault.Write(sp.Root, "Other.md", "# 其他\n\n![pic](assets/pic.png)\n"); err != nil {
		t.Fatal(err)
	}
	// Two pictures of the same name in the folder: no document may be bound
	// to the other one's picture by guessing.
	for _, dir := range []string{"附件/a", "附件/b"} {
		if err := os.MkdirAll(filepath.Join(sp.Root, filepath.FromSlash(dir)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sp.Root, dir, "pic.png"), []byte(dir), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a.setAttachmentsFolder(sp, filepath.Join(sp.Root, "附件"))
	if sp.AttachmentsDir != "附件" {
		t.Fatalf("folder = %q", sp.AttachmentsDir)
	}
	text, err := vault.Read(sp.Root, "Other.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "](assets/pic.png)") {
		t.Fatalf("an ambiguous name was written to disk: %q", text)
	}
}

func TestRelinkKeepsHistorySnapshot(t *testing.T) {
	a, _ := dropApp(t)
	sp := a.state.ActiveSpace()
	if err := vault.Write(sp.Root, "Other.md", "# 其他\n\n![pic](assets/pic.png)\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "附件/pic.png", "picture"); err != nil {
		t.Fatal(err)
	}
	a.setAttachmentsFolder(sp, filepath.Join(sp.Root, "附件"))
	a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "assets/pic.png", Path: "附件/pic.png"}})
	text, err := vault.Read(sp.Root, "Other.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "](附件/pic.png)") {
		t.Fatalf("closed document was not relinked: %q", text)
	}
	versions, err := history.List(sp.Root, "Other.md")
	if err != nil || len(versions) == 0 {
		t.Fatalf("no version kept before the rewrite: %v, %v", versions, err)
	}
	before, err := history.Read(sp.Root, "Other.md", versions[0])
	if err != nil || !strings.Contains(before, "](assets/pic.png)") {
		t.Fatalf("the kept version is not the content as it was: %q, %v", before, err)
	}
}

func TestAttachmentsTouchedIgnoresOwnWrites(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	testAttachmentFolder(t, a, "附件")
	// ArcMD's own asset writes and atomic publishes never trigger a scan.
	a.markSelfWrite(filepath.Join(root(a), "附件", "one.png"))
	own := []mygo.FileEvent{
		{Op: mygo.FileCreate, Path: "附件/one.png"},
		{Op: mygo.FileWrite, Path: "附件/one.png"},
		{Op: mygo.FileRename, OldPath: ".Paste.png.123.tmp", Path: "附件/Paste.png"},
	}
	if a.attachmentsTouched(sp, own) {
		t.Fatal("ArcMD's own writes triggered a relink scan")
	}
	// A new picture does not identify where any old reference pointed.
	if a.attachmentsTouched(sp, []mygo.FileEvent{{Op: mygo.FileCreate, Path: "附件/other.png"}}) {
		t.Fatal("an external copy triggered a scan without a recorded move")
	}
	// A real move of the folder or of files into it does.
	if !a.attachmentsTouched(sp, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "assets", Path: "附件/assets"}}) {
		t.Fatal("the moved assets folder was missed")
	}
	if !a.attachmentsTouched(sp, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "附件", Path: "素材"}}) {
		t.Fatal("the renamed folder was missed")
	}
	// Documents being saved never trigger a scan, even at the space's root.
	sp.SetAttachmentsDir(".")
	defer sp.SetAttachmentsDir("")
	if a.attachmentsTouched(sp, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: ".Welcome.md.1.tmp", Path: "Welcome.md"}}) {
		t.Fatal("an atomic save triggered a relink scan")
	}
	if a.attachmentsTouched(sp, []mygo.FileEvent{{Op: mygo.FileCreate, Path: "Welcome.md"}}) {
		t.Fatal("creating a document triggered a relink scan")
	}
}

func TestAttachmentFolderHiddenFromSidebar(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	testAttachmentFolder(t, a, "附件")
	if err := vault.Write(sp.Root, "附件/inside.md", "# Inside\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "附件/白板.excalidraw.svg", "<svg/>"); err != nil {
		t.Fatal(err)
	}
	nodes, err := readTree(sp)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		if n.Path == "附件" || strings.HasPrefix(n.Path, "附件/") {
			t.Fatalf("the attachment folder shows in the sidebar: %+v", n)
		}
	}
}

func TestAttachmentFolderFollowsRenameAndForget(t *testing.T) {
	var s space.Space
	s.SetAttachmentsDir("Journal/附件")
	s.Renamed("Journal", "Notes")
	if s.AttachmentsDir != "Notes/附件" {
		t.Fatalf("after Renamed: %q", s.AttachmentsDir)
	}
	s.Renamed("Notes/附件", "Notes/素材")
	if s.AttachmentsDir != "Notes/素材" {
		t.Fatalf("after renaming the folder itself: %q", s.AttachmentsDir)
	}
	s.Forget("Notes/素材")
	if s.AttachmentsDir != "" {
		t.Fatalf("after Forget: %q", s.AttachmentsDir)
	}
}

func TestPaletteHasAttachmentCommands(t *testing.T) {
	a, tt := newTestApp(t)
	settle(tt)
	tt.Key(ui.Cmd, ui.KeyK)
	a.palette.query = "附件"
	a.modelChanged()
	tt.Frame()
	if !a.palette.open || !tt.HasText("选择附件目录…") || !tt.HasText("使用文档同名的 .assets 附件目录") || !tt.HasText("恢复默认附件目录") {
		t.Fatalf("command bar misses the attachment commands: %v", tt.Texts())
	}
}

func TestAttachmentsFolderRefusesHiddenAndOutside(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	inside := filepath.Join(sp.Root, ".git", "objects")
	if err := os.MkdirAll(inside, 0o755); err != nil {
		t.Fatal(err)
	}
	a.setAttachmentsFolder(sp, inside)
	if sp.AttachmentsDir != "" {
		t.Fatalf("a hidden folder was kept: %q", sp.AttachmentsDir)
	}
	outside := t.TempDir()
	a.setAttachmentsFolder(sp, outside)
	if sp.AttachmentsDir != "" {
		t.Fatalf("an outside folder was kept: %q", sp.AttachmentsDir)
	}
}

func TestMissingImageResolutionRefreshes(t *testing.T) {
	a, _ := dropApp(t)
	sp := a.state.ActiveSpace()
	testAttachmentFolder(t, a, "附件")
	if err := vault.Write(sp.Root, "Ghost.md", "# Ghost\n\n![g](附件/ghost.png)\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Ghost.md")
	if res := a.imageResourceFor(a.doc, "附件/ghost.png"); res.Bitmap != nil {
		t.Fatal("the missing picture resolved")
	}
	// The picture turns up in the folder; the next file change must drop the
	// cached miss instead of hiding the picture forever.
	img, _ := pngFile(t, "ghost.png")
	data, err := os.ReadFile(img)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "附件/ghost.png", string(data)); err != nil {
		t.Fatal(err)
	}
	a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileCreate, Path: "附件/ghost.png"}})
	if res := a.imageResourceFor(a.doc, "附件/ghost.png"); res.Bitmap == nil {
		t.Fatal("the cached miss survived the file change")
	}
}

func TestPerDocumentAssetsLifecycle(t *testing.T) {
	a, tt := dropApp(t)
	settle(tt)
	sp := a.state.ActiveSpace()

	// 1. Choose "文档同名的 .assets" from the Space menu and verify persistence.
	if err := tt.RightClick(sp.Name); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "附件目录", "文档同名的 .assets"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !sp.PerDocAssets || sp.AttachmentsDir != "" {
		t.Fatalf("menu did not enable PerDocAssets: %+v", sp)
	}
	if saved, err := a.store.Load(); err != nil || !saved.Get(sp.ID).PerDocAssets {
		t.Fatalf("PerDocAssets was not persisted: %+v, %v", saved, err)
	}

	// 2. Insert image into a newly created untitled document, then let title auto-rename it.
	a.newDoc("")
	tt.Frame()
	if a.doc == nil || a.doc.rel != "未命名.md" {
		t.Fatalf("expected 未命名.md, got %+v", a.doc)
	}
	img, data := pngFile(t, "diagram.png")
	a.insertImages([]string{img}, -1)
	if !a.flush() {
		t.Fatal("flush after image insert failed")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "未命名.assets", "diagram.png")); err != nil {
		t.Fatalf("expected 未命名.assets/diagram.png: %v", err)
	}
	if vault.Find(a.tree, "未命名.assets") != nil {
		t.Fatal("sidebar tree exposed 未命名.assets folder")
	}

	// Type H1 title so followTitle renames 未命名.md -> Issue #108 方案.md.
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.Focus()
	tt.Frame()
	tt.Type("Issue #108 方案")
	saveSettle(tt)
	if a.doc.rel != "Issue #108 方案.md" {
		t.Fatalf("unexpected doc rel after title sync: %q", a.doc.rel)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "未命名.assets")); !os.IsNotExist(err) {
		t.Fatalf("old 未命名.assets remained: %v", err)
	}
	stored, err := os.ReadFile(filepath.Join(sp.Root, "Issue #108 方案.assets", "diagram.png"))
	if err != nil || string(stored) != string(data) {
		t.Fatalf("renamed .assets missing diagram.png: %v", err)
	}
	expectedURL := "Issue%20%23108%20方案.assets/diagram.png"
	if got := blockList(a); !slices.Contains(got, "image:"+expectedURL) {
		t.Fatalf("blocks after title rename = %q, want image:%s", got, expectedURL)
	}
	if a.doc.loadImage(expectedURL) == nil {
		t.Fatalf("image failed to resolve at %q", expectedURL)
	}

	// 3. Inline rename Issue #108 方案.md -> 架构总结.md updates .assets, disk text, and history.
	_ = history.Record(sp.Root, a.doc.rel, a.doc.diskText, time.Now(), true)
	a.startRename("Issue #108 方案.md")
	a.newName = "架构总结"
	a.commitRename()
	if a.doc.rel != "架构总结.md" {
		t.Fatalf("after commitRename: %q", a.doc.rel)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "架构总结.assets", "diagram.png")); err != nil {
		t.Fatalf("expected 架构总结.assets/diagram.png: %v", err)
	}
	diskMD, err := vault.Read(sp.Root, "架构总结.md")
	if err != nil || !strings.Contains(diskMD, "架构总结.assets/diagram.png") {
		t.Fatalf("disk markdown not updated on rename: %q, %v", diskMD, err)
	}

	// 4. Duplicate in the same folder creates an independent <copy>.assets directory.
	dupRel, err := a.copyWithResources(sp, "架构总结.md", sp, "")
	if err != nil || dupRel != "架构总结 2.md" {
		t.Fatalf("copyWithResources = %q, %v", dupRel, err)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "架构总结 2.assets", "diagram.png")); err != nil {
		t.Fatalf("duplicate missing 架构总结 2.assets/diagram.png: %v", err)
	}
	dupMD, err := vault.Read(sp.Root, "架构总结 2.md")
	if err != nil || !strings.Contains(dupMD, "架构总结%202.assets/diagram.png") {
		t.Fatalf("duplicate markdown = %q, %v", dupMD, err)
	}

	// 5. Move 架构总结.md into subfolder Archive moves 架构总结.assets along with it.
	if _, err := vault.Mkdir(sp.Root, "", "Archive"); err != nil {
		t.Fatal(err)
	}
	a.moveInto("架构总结.md", "Archive")
	if _, err := os.Stat(filepath.Join(sp.Root, "架构总结.assets")); !os.IsNotExist(err) {
		t.Fatalf("old root 架构总结.assets remained after move: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "Archive", "架构总结.assets", "diagram.png")); err != nil {
		t.Fatalf("moved Archive/架构总结.assets/diagram.png missing: %v", err)
	}

	// 6. Trashing Archive/架构总结.md trashes its .assets too; restoring when name is taken re-numbers both.
	var trashedPaths []string
	a.trashFile = func(p string) error {
		trashedPaths = append(trashedPaths, p)
		return os.RemoveAll(p)
	}
	a.trash("Archive/架构总结.md")
	if len(trashedPaths) != 2 {
		t.Fatalf("expected both doc and .assets to be trashed, got %v", trashedPaths)
	}
	if err := vault.Write(sp.Root, "Archive/架构总结.md", "# Placeholder\n"); err != nil {
		t.Fatal(err)
	}
	items, err := a.bin.List(time.Now())
	if err != nil || len(items) == 0 {
		t.Fatalf("trashbin empty: %+v, %v", items, err)
	}
	a.restoreDeleted(items[0])
	restoredMD, err := vault.Read(sp.Root, "Archive/架构总结 2.md")
	if err != nil || !strings.Contains(restoredMD, "架构总结%202.assets/diagram.png") {
		t.Fatalf("restored numbered doc did not rewrite .assets URL: %q, %v", restoredMD, err)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "Archive", "架构总结 2.assets", "diagram.png")); err != nil {
		t.Fatalf("restored Archive/架构总结 2.assets/diagram.png missing: %v", err)
	}
}

func TestPasteImageTimestampNaming(t *testing.T) {
	a, tt := dropApp(t)
	a.pasteNow = func() time.Time { return time.Date(2026, 12, 6, 19, 30, 45, 0, time.Local) }
	_, pngBytes := pngFile(t, "s.png")
	gifBytes := encodeAppTestAnimatedGIF(t, 16, 16, 2, 10)

	ed := a.doc.ed
	ed.SetSelection(ed.Len(), ed.Len())
	ed.Focus()
	tt.Frame()

	tt.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, pngBytes))))
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if got := blockList(a); got[len(got)-1] != "image:assets/20261206-193045.png" {
		t.Fatalf("pasted PNG URL = %q", got)
	}
	// Same-second collision gets -2.png.
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if got := blockList(a); got[len(got)-1] != "image:assets/20261206-193045-2.png" {
		t.Fatalf("second PNG URL = %q", got)
	}
	// Raw GIF saves as .gif with timestamp.
	a.pasteImage(gifBytes)
	tt.Frame()
	if got := blockList(a); got[len(got)-1] != "image:assets/20261206-193045.gif" {
		t.Fatalf("pasted GIF URL = %q", got)
	}
}

func TestBesideDocSubdirAssetsLifecycle(t *testing.T) {
	a, tt := dropApp(t)
	settle(tt)
	sp := a.state.ActiveSpace()

	// 1. Choose "文档旁的 assets/文档名" from Space menu.
	if err := tt.RightClick(sp.Name); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "附件目录", "文档旁的 assets/文档名"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !sp.DocSubdirAssets || sp.PerDocAssets || sp.AttachmentsDir != "" {
		t.Fatalf("menu did not enable beside-doc subdir mode: %+v", sp)
	}

	// 2. Create untitled doc, insert image -> assets/未命名/diagram.png, then title auto-renames.
	a.newDoc("")
	tt.Frame()
	img, data := pngFile(t, "diagram.png")
	a.insertImages([]string{img}, -1)
	if !a.flush() {
		t.Fatal("flush failed")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "assets", "未命名", "diagram.png")); err != nil {
		t.Fatalf("expected assets/未命名/diagram.png: %v", err)
	}
	a.doc.ed.SetSelection(0, 0)
	a.doc.ed.Focus()
	tt.Frame()
	tt.Type("Plan Notes")
	saveSettle(tt)
	if a.doc.rel != "Plan Notes.md" {
		t.Fatalf("doc rel = %q, want Plan Notes.md", a.doc.rel)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "assets", "未命名")); !os.IsNotExist(err) {
		t.Fatalf("old assets/未命名 survived: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(sp.Root, "assets", "Plan Notes", "diagram.png")); err != nil || string(got) != string(data) {
		t.Fatalf("renamed subdir missing diagram.png: %v", err)
	}
	if got := blockList(a); !slices.Contains(got, "image:assets/Plan%20Notes/diagram.png") {
		t.Fatalf("blocks after title rename = %q", got)
	}

	// 3. Inline rename Plan Notes.md -> Roadmap.md updates assets/Roadmap/ and disk markdown.
	_ = history.Record(sp.Root, a.doc.rel, a.doc.diskText, time.Now(), true)
	a.startRename("Plan Notes.md")
	a.newName = "Roadmap"
	a.commitRename()
	if a.doc.rel != "Roadmap.md" {
		t.Fatalf("after commitRename: %q", a.doc.rel)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "assets", "Roadmap", "diagram.png")); err != nil {
		t.Fatalf("expected assets/Roadmap/diagram.png: %v", err)
	}
	if md, err := vault.Read(sp.Root, "Roadmap.md"); err != nil || !strings.Contains(md, "assets/Roadmap/diagram.png") {
		t.Fatalf("disk markdown not updated: %q, %v", md, err)
	}

	// 4. Same-dir duplicate creates isolated assets/Roadmap 2/diagram.png.
	dupRel, err := a.copyWithResources(sp, "Roadmap.md", sp, "")
	if err != nil || dupRel != "Roadmap 2.md" {
		t.Fatalf("copyWithResources = %q, %v", dupRel, err)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "assets", "Roadmap 2", "diagram.png")); err != nil {
		t.Fatalf("duplicate missing assets/Roadmap 2/diagram.png: %v", err)
	}
	if md, err := vault.Read(sp.Root, "Roadmap 2.md"); err != nil || !strings.Contains(md, "assets/Roadmap%202/diagram.png") {
		t.Fatalf("duplicate markdown = %q, %v", md, err)
	}

	// 5. Move Roadmap.md into Archive/ -> moves assets/Roadmap/ to Archive/assets/Roadmap/ without double nesting.
	if _, err := vault.Mkdir(sp.Root, "", "Archive"); err != nil {
		t.Fatal(err)
	}
	a.moveInto("Roadmap.md", "Archive")
	if _, err := os.Stat(filepath.Join(sp.Root, "assets", "Roadmap")); !os.IsNotExist(err) {
		t.Fatalf("old assets/Roadmap remained: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "Archive", "assets", "Roadmap", "diagram.png")); err != nil {
		t.Fatalf("moved Archive/assets/Roadmap/diagram.png missing: %v", err)
	}

	// 6. Cleanup unused attachment inside Archive/assets/Roadmap/ removes file and empty subdirs.
	orphanFull := filepath.Join(sp.Root, "Archive", "assets", "Roadmap", "orphan.png")
	if err := os.WriteFile(orphanFull, data, 0o644); err != nil {
		t.Fatal(err)
	}
	// Also test an isolated empty-after-cleanup subdir for another doc.
	emptyOrphanDir := filepath.Join(sp.Root, "Archive", "assets", "EmptyDoc", "unused.png")
	_ = os.MkdirAll(filepath.Dir(emptyOrphanDir), 0o755)
	_ = os.WriteFile(emptyOrphanDir, data, 0o644)
	a.trashFile = os.RemoveAll
	a.openAttachmentCleanup(sp)
	tt.Frame()
	if !a.cleanupModal.open || !tt.HasText("Archive/assets/Roadmap/orphan.png") || !tt.HasText("Archive/assets/EmptyDoc/unused.png") {
		t.Fatalf("cleanup modal missed subdir orphans: %v", tt.Texts())
	}
	if err := tt.Click("移至废纸篓 (2)"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, err := os.Stat(filepath.Join(sp.Root, "Archive", "assets", "EmptyDoc")); !os.IsNotExist(err) {
		t.Fatalf("empty subdir Archive/assets/EmptyDoc was not pruned: %v", err)
	}

	// 7. Trash and restore Archive/Roadmap.md when name is taken -> Archive/Roadmap 2 + Archive/assets/Roadmap 2.
	var trashedPaths []string
	a.trashFile = func(p string) error {
		trashedPaths = append(trashedPaths, p)
		return os.RemoveAll(p)
	}
	a.trash("Archive/Roadmap.md")
	if len(trashedPaths) != 2 {
		t.Fatalf("expected both doc and assets/Roadmap trashed, got %v", trashedPaths)
	}
	_ = vault.Write(sp.Root, "Archive/Roadmap.md", "# Taken\n")
	items, _ := a.bin.List(time.Now())
	var docItemIdx = -1
	for i, it := range items {
		if it.Path == "Archive/Roadmap.md" {
			docItemIdx = i
			break
		}
	}
	if docItemIdx < 0 {
		t.Fatalf("trashed Archive/Roadmap.md missing from bin: %+v", items)
	}
	a.restoreDeleted(items[docItemIdx])
	restoredMD, err := vault.Read(sp.Root, "Archive/Roadmap 2.md")
	if err != nil || !strings.Contains(restoredMD, "assets/Roadmap%202/diagram.png") {
		t.Fatalf("restored doc URL not updated: %q, %v", restoredMD, err)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "Archive", "assets", "Roadmap 2", "diagram.png")); err != nil {
		t.Fatalf("restored Archive/assets/Roadmap 2/diagram.png missing: %v", err)
	}
}

func TestSpaceFolderDocSubdirAndConflictResolution(t *testing.T) {
	a, tt := dropApp(t)
	settle(tt)
	sp := a.state.ActiveSpace()
	testAttachmentFolder(t, a, "media")

	settle(tt)
	// Toggle "按文档名建子目录" from Space menu.
	if err := tt.RightClick(sp.Name); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "附件目录", "按文档名建子目录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if sp.AttachmentsDir != "media" || !sp.DocSubdirAssets {
		t.Fatalf("menu did not toggle DocSubdirAssets: %+v", sp)
	}

	// Unique stem doc uses media/unique/.
	_ = vault.Write(sp.Root, "a/unique.md", "# Unique\n")
	// Conflicting stem docs a/notes.md and b/notes.md use media/a-notes/ and media/b-notes/.
	_ = vault.Write(sp.Root, "a/notes.md", "# Notes A\n")
	_ = vault.Write(sp.Root, "b/notes.md", "# Notes B\n")
	a.refreshTree()

	img1, _ := pngFile(t, "u.png")
	a.open("a/unique.md")
	a.insertImages([]string{img1}, -1)
	if !a.flush() {
		t.Fatal("flush unique failed")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "media", "unique", "u.png")); err != nil {
		t.Fatalf("expected media/unique/u.png: %v", err)
	}

	imgA, _ := pngFile(t, "ca.png")
	a.open("a/notes.md")
	a.insertImages([]string{imgA}, -1)
	if !a.flush() {
		t.Fatal("flush a/notes failed")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "media", "a-notes", "ca.png")); err != nil {
		t.Fatalf("expected media/a-notes/ca.png: %v", err)
	}

	imgB, _ := pngFile(t, "cb.png")
	a.open("b/notes.md")
	a.insertImages([]string{imgB}, -1)
	if !a.flush() {
		t.Fatal("flush b/notes failed")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "media", "b-notes", "cb.png")); err != nil {
		t.Fatalf("expected media/b-notes/cb.png: %v", err)
	}

	// Moving a/unique.md to root updates ../media/unique/u.png -> media/unique/u.png.
	a.moveInto("a/unique.md", "")
	if md, err := vault.Read(sp.Root, "unique.md"); err != nil || !strings.Contains(md, "(media/unique/u.png)") {
		t.Fatalf("moved doc did not rebase relative URL: %q, %v", md, err)
	}

	// Renaming unique.md -> solo.md migrates media/unique/ -> media/solo/ and relinks.
	a.startRename("unique.md")
	a.newName = "solo"
	a.commitRename()
	if _, err := os.Stat(filepath.Join(sp.Root, "media", "solo", "u.png")); err != nil {
		t.Fatalf("renamed media/solo/u.png missing: %v", err)
	}
	if md, err := vault.Read(sp.Root, "solo.md"); err != nil || !strings.Contains(md, "(media/solo/u.png)") {
		t.Fatalf("renamed doc URL not updated: %q, %v", md, err)
	}

	// Orphan cleanup finds files under media/a-notes/orphan.png.
	orphan := filepath.Join(sp.Root, "media", "a-notes", "orphan.png")
	_ = os.WriteFile(orphan, []byte("png"), 0o644)
	unused := a.scanUnusedAttachments(sp)
	found := false
	for _, it := range unused {
		if it.rel == "media/a-notes/orphan.png" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("orphan under media/a-notes/ not detected: %+v", unused)
	}
}

func TestCustomAssetsDirNameModalAndTreeHiding(t *testing.T) {
	a, tt := dropApp(t)
	settle(tt)
	sp := a.state.ActiveSpace()

	// Open modal via Space menu -> "自定义默认目录名…".
	if err := tt.RightClick(sp.Name); err != nil {
		t.Fatal(err)
	}
	if err := uitest.ChooseMenuItem(tt, "附件目录", "自定义默认目录名…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.assetsNameModal.open {
		t.Fatal("expected assetsDirNameModal to open")
	}

	// Invalid name shows warning and keeps modal open on OK click.
	if err := tt.Focus("默认目录名"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("bad/name")
	tt.Frame()
	if !tt.HasText("目录名不能为空白符号") {
		t.Fatalf("expected validation hint, got %v", tt.Texts())
	}

	// Valid custom name "images" persists, hides images/ in tree, and is used on insert.
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("images")
	tt.Frame()
	if err := tt.Click("确定"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.assetsNameModal.open || sp.AssetsDirName != "images" {
		t.Fatalf("modal failed to save custom name: open=%v dir=%q", a.assetsNameModal.open, sp.AssetsDirName)
	}

	img, _ := pngFile(t, "pic.png")
	a.insertImages([]string{img}, -1)
	if !a.flush() {
		t.Fatal("flush failed")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "images", "pic.png")); err != nil {
		t.Fatalf("expected images/pic.png: %v", err)
	}
	a.refreshTree()
	if vault.Find(a.tree, "images") != nil {
		t.Fatal("sidebar tree exposed custom attachment folder images/")
	}

	// Enable beside-doc subdir mode with custom name -> images/<doc>/pic2.png.
	a.setBesideDocSubdirAssets(sp)
	img2, _ := pngFile(t, "pic2.png")
	a.insertImages([]string{img2}, -1)
	if !a.flush() {
		t.Fatal("flush failed")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "images", "Drop", "pic2.png")); err != nil {
		t.Fatalf("expected images/Drop/pic2.png: %v", err)
	}

	// Orphan cleanup covers custom images/ and images/<doc>/ directories.
	orphan := filepath.Join(sp.Root, "images", "Drop", "unused.png")
	_ = os.WriteFile(orphan, []byte("unused"), 0o644)
	unused := a.scanUnusedAttachments(sp)
	if len(unused) != 1 || unused[0].rel != "images/Drop/unused.png" {
		t.Fatalf("scanUnusedAttachments under custom dir = %+v", unused)
	}
}

func TestAgentCtlSpaceUpdateDocSubdirAndAssetsName(t *testing.T) {
	cfg := testControlConfig(t)
	created, live := mustControl(t, cfg, "space.create", map[string]any{
		"name":    "CliSpace",
		"starter": true,
		"switch":  true,
	})
	if live || created["name"] != "CliSpace" {
		t.Fatalf("unexpected space.create: %+v, live=%v", created, live)
	}

	res1, _ := mustControl(t, cfg, "space.update", map[string]any{
		"space":           "CliSpace",
		"docSubdirAssets": true,
		"assetsDirName":   "media-box",
	})
	if res1["docSubdirAssets"] != true || res1["assetsDirName"] != "media-box" {
		t.Fatalf("space.update mismatch: %+v", res1)
	}

	// Alias attachmentsDir = "assets/${filename}" clears folder and turns on docSubdirAssets.
	res2, _ := mustControl(t, cfg, "space.update", map[string]any{
		"space":          "CliSpace",
		"attachmentsDir": "media",
	})
	if res2["attachmentsDir"] != "media" || res2["docSubdirAssets"] != true {
		t.Fatalf("space.update attachmentsDir+docSubdir mismatch: %+v", res2)
	}
	res3, _ := mustControl(t, cfg, "space.update", map[string]any{
		"space":          "CliSpace",
		"attachmentsDir": "assets/${filename}",
	})
	if res3["attachmentsDir"] != nil || res3["docSubdirAssets"] != true {
		t.Fatalf("space.update alias mismatch: %+v", res3)
	}

	// Invalid assetsDirName is rejected.
	raw, _ := json.Marshal(map[string]any{
		"space":         "CliSpace",
		"assetsDirName": "../bad",
	})
	if _, _, err := ExecuteControl(context.Background(), cfg, ControlRequest{
		Action: "space.update",
		Params: raw,
	}); err == nil {
		t.Fatal("expected invalid assetsDirName error")
	}
}
