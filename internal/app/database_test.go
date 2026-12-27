package app

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/agent"
	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/search"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func seedAppDatabase(t *testing.T, a *App, title string) (*database.Database, string) {
	t.Helper()
	sp := a.state.ActiveSpace()
	db := database.NewDefault(title, database.SourceConfig{Type: database.SourceFolder})
	db.Properties = append(db.Properties,
		database.Property{ID: "prop_done", Key: "done", Name: "完成", Type: database.PropCheckbox, Width: 72},
		database.Property{ID: "prop_score", Key: "score", Name: "权重", Type: database.PropNumber, Width: 90},
	)
	for i := range db.Views {
		db.Views[i].Properties = append(db.Views[i].Properties,
			database.ViewProperty{PropertyID: "prop_done", Visible: true, Width: 72},
			database.ViewProperty{PropertyID: "prop_score", Visible: true, Width: 90},
		)
	}
	raw, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	dbRel := title + vault.ExtDatabase
	if err := vault.Write(sp.Root, dbRel, raw); err != nil {
		t.Fatal(err)
	}
	return db, dbRel
}

func TestDatabaseShortcutCreateAndBrowseNoWrite(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()

	// Create a new database via Cmd+Alt+G.
	tt.Key(ui.Cmd|ui.Alt, ui.KeyG)
	tt.Frame()

	if a.doc == nil || !a.doc.isDatabase() || !vault.IsDatabase(a.doc.rel) {
		t.Fatalf("expected active .db.md database after Cmd+Alt+D, got doc=%v rel=%v", a.doc, func() string {
			if a.doc == nil {
				return ""
			}
			return a.doc.rel
		}())
	}
	if !tt.HasText("名称") || !tt.HasText("状态") || !tt.HasText("标签") {
		t.Fatalf("expected default database columns in table UI, texts=%v", tt.Texts())
	}

	// Unmodified browsing must never write .db.md back to disk.
	dbRel := a.doc.rel
	beforeBytes, err := vault.Read(root(a), dbRel)
	if err != nil {
		t.Fatal(err)
	}
	full, err := resolveFile(a.state.ActiveSpace(), dbRel)
	if err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-10 * time.Second)
	_ = os.Chtimes(full, past, past)
	beforeInfo, err := os.Stat(full)
	if err != nil {
		t.Fatal(err)
	}

	// Browse/click search toggle without editing any data or schema.
	a.doc.dbView.SearchOpen.Set(true)
	tt.Frame()
	a.doc.dbView.SearchOpen.Set(false)
	tt.Advance(2 * time.Second)
	tt.Frame()

	if a.doc.dirty() {
		t.Fatal("unmodified database browsing unexpectedly marked dirty")
	}
	afterBytes, _ := vault.Read(root(a), dbRel)
	afterInfo, _ := os.Stat(full)
	if afterBytes != beforeBytes || !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("unmodified browsing rewrote .db.md on disk (mtime %v -> %v)", beforeInfo.ModTime(), afterInfo.ModTime())
	}
}

func TestDatabaseRecordCreationAndFrontmatterSync(t *testing.T) {
	a, tt := newTestApp(t)
	_, dbRel := seedAppDatabase(t, a, "Roadmap")
	if err := vault.Write(root(a), "Roadmap/alpha.md",
		"---\nauthor: Cizai\nstatus: 未开始\ndone: false\nscore: 42\n---\n\n# Alpha\n\nKeep **ArcMD** formatting.\n\nSecond paragraph.\n",
	); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open(dbRel)
	tt.Frame()

	if !a.doc.isDatabase() || !tt.HasText("Alpha") {
		t.Fatalf("expected Roadmap.db.md with Alpha row, texts=%v", tt.Texts())
	}

	// Create a new row via "+ 新建" -> creates backing .md file under Roadmap/.
	if err := tt.Click("+ 新建"); err != nil {
		t.Fatalf("click + 新建 failed: %v", err)
	}
	tt.Frame()

	entries, err := os.ReadDir(filepath.Join(root(a), "Roadmap"))
	if err != nil || len(entries) < 2 {
		t.Fatalf("expected backing .md created in Roadmap/, got err=%v entries=%d", err, len(entries))
	}

	// Edit Status & Title on alpha.md via Store + syncDatabaseEditsToDocs and verify lossless frontmatter flush.
	store := a.doc.dbView.Store
	rec := store.RecordByPath("Roadmap/alpha.md")
	if rec == nil {
		t.Fatal("missing Roadmap/alpha.md record")
	}
	affected, err := store.SetCellsBatch([]database.CellEdit{
		{RecordID: rec.ID, PropID: "prop_status", Value: database.TextValue("进行中")},
		{RecordID: rec.ID, PropID: "prop_title", Value: database.TextValue("Alpha Updated")},
		{RecordID: rec.ID, PropID: "prop_done", Value: database.BoolValue(true)},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.syncDatabaseEditsToDocs(a.state.ActiveSpace(), a.doc, store, affected)
	tt.Frame()

	flushed, err := vault.Read(root(a), "Roadmap/alpha.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"author: Cizai", "status: 进行中", "done: true", "# Alpha Updated", "Keep **ArcMD** formatting.", "Second paragraph."} {
		if !strings.Contains(flushed, want) {
			t.Fatalf("expected %q preserved/synced in alpha.md, got:\n%s", want, flushed)
		}
	}
}

func TestDatabasePeekTwoWaySyncAndFullPage(t *testing.T) {
	a, tt := newTestApp(t)
	_, dbRel := seedAppDatabase(t, a, "Tasks")
	if err := vault.Write(root(a), "Tasks/spec.md",
		"---\nstatus: 未开始\nscore: 10\n---\n\n# 设计评审\n\n评审正文。\n",
	); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(dbRel)
	tt.Frame()

	store := a.doc.dbView.Store
	rec := store.RecordByPath("Tasks/spec.md")
	if rec == nil {
		t.Fatal("missing Tasks/spec.md record")
	}

	// Open Side Peek.
	a.openRecordPeek(a.doc, store, a.state.ActiveSpace(), rec, dbview.OpenSidePeek)
	tt.Frame()

	if !a.dbPeek.open || a.dbPeek.mode != dbview.OpenSidePeek || a.dbPeek.doc == nil {
		t.Fatalf("Side Peek failed to open: %+v", a.dbPeek)
	}
	if !tt.HasText("页面属性") || !strings.Contains(a.dbPeek.doc.ed.Doc.PlainText(), "评审正文。") {
		t.Fatalf("expected Side Peek property sheet & body, plain=%q texts=%v", a.dbPeek.doc.ed.Doc.PlainText(), tt.Texts())
	}
	if !a.dbPeek.propsExpanded || !tt.HasText("添加属性") {
		t.Fatalf("expected Side Peek properties expanded by default, expanded=%v texts=%v", a.dbPeek.propsExpanded, tt.Texts())
	}

	// Live sync Peek H1 -> Database Table.
	h1 := a.dbPeek.doc.ed.Doc.Blocks[0]
	a.dbPeek.doc.ed.Engine.ReplaceBlockRuns(h1.ID, []model.Run{{Text: "最终评审"}}, 0, 0, model.Style{}, false)
	tt.Frame()

	if got := a.doc.dbView.Store.Record(rec.ID).Title; got != "最终评审" {
		t.Fatalf("expected live sync Peek H1 -> DB Title '最终评审', got %q", got)
	}
	tt.Frame() // The database store delivers revision notifications on the UI queue.
	if !tt.HasText("最终评审") {
		t.Fatalf("expected table UI updated live with '最终评审'")
	}

	// Live sync Database Table -> Peek frontmatter without clobbering Peek body.
	affected, err := store.SetCell(rec.ID, "prop_status", database.TextValue("已完成"))
	if err != nil {
		t.Fatal(err)
	}
	a.syncDatabaseEditsToDocs(a.state.ActiveSpace(), a.doc, store, affected)
	tt.Frame()
	if !strings.Contains(a.dbPeek.doc.ed.Doc.Frontmatter, "status: 已完成") {
		t.Fatalf("expected Peek frontmatter updated live, got %q", a.dbPeek.doc.ed.Doc.Frontmatter)
	}

	// Switch Side Peek -> Center Peek.
	if err := tt.Click("居中弹窗"); err != nil {
		t.Fatalf("switch to Center Peek failed: %v", err)
	}
	tt.Frame()
	if !a.dbPeek.open || a.dbPeek.mode != dbview.OpenCenterPeek {
		t.Fatalf("expected Center Peek mode, got open=%v mode=%q", a.dbPeek.open, a.dbPeek.mode)
	}

	// Switch Center Peek -> Full Page (with PagePropertiesView header above editor).
	if err := tt.Click("打开为整页"); err != nil {
		t.Fatalf("open full page failed: %v", err)
	}
	tt.Frame()
	if a.dbPeek.open {
		t.Fatal("expected dbPeek closed after opening full page")
	}
	if a.doc == nil || a.doc.rel != "Tasks/spec.md" {
		t.Fatalf("expected active document Tasks/spec.md, got %#v", a.doc)
	}
	if !tt.HasText("页面属性") {
		t.Fatalf("expected collapsible PagePropertiesView on full-page database record, texts=%v", tt.Texts())
	}
	if tt.HasText("添加属性") {
		t.Fatalf("expected full-page database properties collapsed by default, texts=%v", tt.Texts())
	}
	if err := tt.Click("页面属性"); err != nil {
		t.Fatalf("expand full-page properties failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("添加属性") {
		t.Fatalf("expected full-page properties expanded after click, texts=%v", tt.Texts())
	}
}

func TestDatabaseRecordPropertyPopovers(t *testing.T) {
	for _, mode := range []string{dbview.OpenSidePeek, dbview.OpenCenterPeek, "split"} {
		t.Run(mode, func(t *testing.T) {
			a, tt := newTestApp(t)
			_, dbRel := seedAppDatabase(t, a, "Tasks")
			const path = "Tasks/spec.md"
			if err := vault.Write(root(a), path, "---\nstatus: 未开始\n---\n\n# 设计评审\n\n评审正文。\n"); err != nil {
				t.Fatal(err)
			}
			a.refreshTree()
			a.open(dbRel)
			tt.Frame()
			store := a.doc.dbView.Store
			// With four properties, the In Progress option overlaps Add property (#397).
			if _, err := store.DeleteProperty("prop_score"); err != nil {
				t.Fatal(err)
			}
			rec := store.RecordByPath(path)
			if rec == nil {
				t.Fatal("missing record")
			}
			if mode == "split" {
				a.openSplit(a.state.ActiveSpace(), path, false, false)
				settle(tt)
				if err := tt.Click("页面属性"); err != nil {
					t.Fatal(err)
				}
			} else {
				a.openRecordPeek(a.doc, store, a.state.ActiveSpace(), rec, mode)
			}
			settle(tt)

			// Both views display this value. Target the one under the record header.
			header, ok := tt.Find("页面属性")
			if !ok {
				t.Fatal("missing record properties")
			}
			var status ui.Rect
			for _, el := range tt.AccessAll() {
				if el.Name == "未开始" && !el.Offscreen && el.Bounds.X > header.X && el.Bounds.Y > header.Y {
					status = el.Bounds
					break
				}
			}
			if status.W == 0 {
				t.Fatal("missing record status")
			}

			requireCount := func(label string, want int) {
				t.Helper()
				n := 0
				for _, text := range tt.Texts() {
					if text == label {
						n++
					}
				}
				if n != want {
					t.Fatalf("found %d occurrences of %q, want %d in %v", n, label, want, tt.Texts())
				}
			}

			tt.ClickAt(status.Center())
			settle(tt)
			requireCount("选项搜索", 1)
			if err := tt.Click("进行中"); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			requireCount("选项搜索", 0)
			requireCount("属性名称", 0)
			if got := store.Record(rec.ID).Props["prop_status"].Text; got != "进行中" {
				t.Fatalf("status = %q, want 进行中", got)
			}
			if raw, err := vault.Read(root(a), path); err != nil || !strings.Contains(raw, "status: 进行中") {
				t.Fatalf("status was not saved to the record: %q, %v", raw, err)
			}
			requireCount("进行中", 2)

			if err := tt.Click("添加属性"); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			requireCount("属性名称", 1)
			tt.Key(0, ui.KeyEscape)
			settle(tt)
			requireCount("属性名称", 0)
			requireCount("页面属性", 1)
		})
	}
}

// A locked record has its own order of the databases in it, and shows them as
// they are now, in the preview and on the phone too.
func TestDatabaseInALockedRecord(t *testing.T) {
	page := func(target string) string {
		return "# 设计评审\n\n" + editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{Target: target, Height: 300}, "| 名称 |\n| --- |\n") + "\n"
	}
	for _, where := range []string{"preview", "phone"} {
		t.Run(where, func(t *testing.T) {
			a, tt := newTestApp(t)
			if where == "phone" {
				a, tt = phoneTest(t, 390, 844)
			}
			sp := a.state.ActiveSpace()
			_, books := seedAppDatabase(t, a, "Books")
			_, tasks := seedAppDatabase(t, a, "Tasks")
			for rel, text := range map[string]string{"Books/First.md": "# First book\n", "Tasks/spec.md": page("../" + books), "Page.md": page(books)} {
				if err := vault.Write(sp.Root, rel, text); err != nil {
					t.Fatal(err)
				}
			}
			a.refreshTree()
			sp.SetReadOnly("Page.md", true)
			sp.SetReadOnly("Tasks/spec.md", true)
			settle(tt)
			if where == "phone" {
				phoneTap(t, tt, "Page")
			} else {
				a.open(tasks)
				settle(tt)
				store := a.doc.dbView.Store
				a.openRecordPeek(a.doc, store, sp, store.RecordByPath("Tasks/spec.md"), dbview.OpenSidePeek)
			}
			settle(tt)
			if !tt.HasText("First book") {
				t.Fatalf("the database does not show: %q", tt.Texts())
			}
			if _, err := a.openStore(sp, books).CreateRecord("Second book", nil, ""); err != nil {
				t.Fatal(err)
			}
			a.modelChanged()
			settle(tt)
			if !tt.HasText("Second book") {
				t.Errorf("the page has the old records: %q", tt.Texts())
			}
		})
	}
}

// The properties of a locked record are to read, as its text is.
func TestDatabaseRecordPropertiesOfALockedDocument(t *testing.T) {
	for _, mode := range []string{dbview.OpenSidePeek, dbview.OpenCenterPeek, dbview.OpenFullPage} {
		t.Run(mode, func(t *testing.T) {
			a, tt := newTestApp(t)
			_, dbRel := seedAppDatabase(t, a, "Tasks")
			const path = "Tasks/spec.md"
			if err := vault.Write(root(a), path, "---\nstatus: 未开始\n---\n\n# 设计评审\n\n评审正文。\n"); err != nil {
				t.Fatal(err)
			}
			a.refreshTree()
			sp := a.state.ActiveSpace()
			sp.SetReadOnly(path, true)
			a.open(dbRel)
			tt.Frame()
			store := a.doc.dbView.Store
			rec := store.RecordByPath(path)
			a.openRecordPeek(a.doc, store, sp, rec, mode)
			settle(tt)
			if mode == dbview.OpenFullPage {
				if err := tt.Click("页面属性"); err != nil {
					t.Fatal(err)
				}
				settle(tt)
			}
			choose := func() bool {
				t.Helper()
				header, _ := tt.Find("页面属性")
				for _, el := range tt.AccessAll() {
					if el.Name == "未开始" && !el.Offscreen && el.Bounds.X > header.X && el.Bounds.Y > header.Y {
						tt.ClickAt(el.Bounds.Center())
						settle(tt)
						return tt.HasText("选项搜索")
					}
				}
				t.Fatalf("no status in %q", tt.Texts())
				return false
			}
			if choose() || tt.HasText("添加属性") || tt.HasText("重命名") {
				t.Errorf("the properties can be changed: %q", tt.Texts())
			}
			a.setDocumentReadOnly(a.residentDocument(sp.ID, path), false)
			a.modelChanged()
			settle(tt)
			if !tt.HasText("添加属性") || !choose() {
				t.Errorf("unlocked, the properties cannot be changed: %q", tt.Texts())
			}
		})
	}
}

func TestDatabaseSidebarManagedFolderFoldingAndExternalRefresh(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	_, dbRel := seedAppDatabase(t, a, "Backlog")
	if err := vault.Write(sp.Root, "Backlog/story.md", "---\nstatus: 未开始\n---\n\n# 需求一\n\n内容。\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	tt.Frame()

	// Backlog/ is folded collapsed under Backlog.db.md by default.
	if !tt.HasText("Backlog") {
		t.Fatalf("expected Backlog.db.md in sidebar, texts=%v", tt.Texts())
	}
	if tt.HasText("story") && a.doc != nil && a.doc.rel != "Backlog/story.md" {
		// Check sidebar node expansion state specifically.
		t.Fatalf("did not expect folded child 'story' before expanding Backlog folder")
	}

	// Expanding "Backlog" shows Backlog/story.md beneath Backlog.db.md.
	sp.SetExpanded("Backlog", true)
	a.sidebarChanged()
	tt.Frame()
	if !tt.HasText("story") && !tt.HasText("需求一") {
		t.Fatalf("expected Backlog children after expanding managed folder, texts=%v", tt.Texts())
	}

	// Open Backlog.db.md and simulate external disk modification of Backlog/story.md.
	a.open(dbRel)
	tt.Frame()
	if err := vault.Write(sp.Root, "Backlog/story.md", "---\nstatus: 已完成\n---\n\n# 需求一（外部更新）\n\n内容。\n"); err != nil {
		t.Fatal(err)
	}
	fullStory, _ := resolveFile(sp, "Backlog/story.md")
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(fullStory, future, future)
	a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileWrite, Path: "Backlog/story.md"}})
	tt.Frame()

	rec := a.doc.dbView.Store.RecordByPath("Backlog/story.md")
	if rec == nil || rec.Title != "需求一（外部更新）" {
		t.Fatalf("expected external refresh to update title, got %#v", rec)
	}
	if a.doc.dirty() {
		t.Fatal("external record refresh should not mark .db.md dirty")
	}
}

func writeSampleCoverPNG(t *testing.T, full string, r1, g1, b1, r2, g2, b2 uint8) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	w, h := 320, 160
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			tRatio := float32(x+y) / float32(w+h)
			c := color.RGBA{
				R: uint8(float32(r1)*(1-tRatio) + float32(r2)*tRatio),
				G: uint8(float32(g1)*(1-tRatio) + float32(g2)*tRatio),
				B: uint8(float32(b1)*(1-tRatio) + float32(b2)*tRatio),
				A: 255,
			}
			// Soft decorative geometric diagonal band.
			if (x-y*2) > -20 && (x-y*2) < 40 {
				c.R = uint8(min(255, int(c.R)+24))
				c.G = uint8(min(255, int(c.G)+24))
				c.B = uint8(min(255, int(c.B)+24))
			}
			img.SetRGBA(x, y, c)
		}
	}
	f, err := os.Create(full)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestDatabasePhase2ViewsCoverAndPersistence(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	db := database.NewDefault("Roadmap", database.SourceConfig{Type: database.SourceFolder})
	db.Properties = append(db.Properties,
		database.Property{ID: "prop_done", Key: "done", Name: "完成", Type: database.PropCheckbox, Width: 72},
		database.Property{ID: "prop_score", Key: "score", Name: "权重", Type: database.PropNumber, Width: 90},
	)
	vis := append(slices.Clone(db.Views[0].Properties),
		database.ViewProperty{PropertyID: "prop_done", Visible: true, Width: 72},
		database.ViewProperty{PropertyID: "prop_score", Visible: true, Width: 90},
	)
	db.Views = append(db.Views,
		database.ViewConfig{
			ID:         "view_board",
			Name:       "看板",
			Type:       database.ViewBoard,
			Group:      &database.GroupConfig{PropertyID: "prop_status", StatusBy: "option"},
			OpenMode:   dbview.OpenSidePeek,
			Properties: slices.Clone(vis),
			Board:      &database.BoardViewConfig{CardSize: "medium", ColorColumn: true, ShowCount: true},
		},
		database.ViewConfig{
			ID:         "view_list",
			Name:       "列表",
			Type:       database.ViewList,
			OpenMode:   dbview.OpenSidePeek,
			Properties: slices.Clone(vis),
		},
		database.ViewConfig{
			ID:         "view_gallery",
			Name:       "画廊",
			Type:       database.ViewGallery,
			OpenMode:   dbview.OpenSidePeek,
			Properties: slices.Clone(vis),
			Gallery:    &database.GalleryViewConfig{CardSize: "medium", CoverSource: "cover", ShowIcon: true},
		},
	)
	rawDB, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Roadmap.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	writeSampleCoverPNG(t, filepath.Join(sp.Root, "Roadmap/assets/cover.png"), 59, 130, 246, 139, 92, 246)
	if err := vault.Write(sp.Root, "Roadmap/alpha.md",
		"---\ncover: assets/cover.png\nstatus: 未开始\ntags:\n  - 重要\ndone: false\nscore: 88\n---\n\n# Alpha Card\n\nAlpha body.\n",
	); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open("Roadmap.db.md")
	tt.Frame()

	// Verify cover image loading, caching, negative path cache, and traversal/remote rejection.
	bmp := a.loadDatabaseRecordImage(sp, a.doc, nil, "Roadmap/alpha.md", "assets/cover.png")
	if bmp == nil {
		t.Fatal("expected loadDatabaseRecordImage to load Roadmap/assets/cover.png")
	}
	if a.loadDatabaseRecordImage(sp, a.doc, nil, "Roadmap/alpha.md", "assets/cover.png") != bmp {
		t.Fatal("expected cached *ui.Bitmap hit on repeated cover load")
	}
	// Linked View (dbDoc == nil) must cache decoded thumbnails in a.dbThumbCache instead of leaking a fresh Bitmap per frame.
	embedBmp := a.loadDatabaseRecordImage(sp, nil, a.doc, "Roadmap/alpha.md", "assets/cover.png")
	if embedBmp == nil || a.loadDatabaseRecordImage(sp, nil, a.doc, "Roadmap/alpha.md", "assets/cover.png") != embedBmp {
		t.Fatal("expected App-level dbThumbCache hit when dbDoc == nil")
	}
	if a.loadDatabaseRecordImage(sp, nil, a.doc, "Roadmap/alpha.md", "missing-bare-cover.png") != nil {
		t.Fatal("expected missing cover image to return nil")
	}
	if len(a.imgResolved) == 0 {
		t.Fatal("expected a.imgResolved to cache resolved and negative lookup results")
	}
	if a.loadDatabaseRecordImage(sp, a.doc, nil, "Roadmap/alpha.md", "../../etc/passwd") != nil {
		t.Fatal("expected traversal path ../../etc/passwd to be rejected")
	}
	if a.loadDatabaseRecordImage(sp, a.doc, nil, "Roadmap/alpha.md", "https://example.com/cover.png") != nil {
		t.Fatal("expected remote URL to return nil")
	}

	// Switch through Board, List, and Gallery tabs and verify records render & flush cleanly.
	for _, tab := range []string{"看板", "列表", "画廊"} {
		if err := tt.Click(tab); err != nil {
			t.Fatalf("switch to %s view failed: %v", tab, err)
		}
		tt.Frame()
		if !tt.HasText("Alpha Card") {
			t.Fatalf("expected Alpha Card in %s view, texts=%v", tab, tt.Texts())
		}
	}
}

func TestDatabasePhase3CalendarTimelinePersistence(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	now := a.services.Now()
	todayStr := now.Format("2006-01-02")
	endStr := now.AddDate(0, 0, 4).Format("2006-01-02")

	db := database.NewDefault("Sprint", database.SourceConfig{Type: database.SourceFolder})
	vis := slices.Clone(db.Views[0].Properties)
	db.Views = append(db.Views,
		database.ViewConfig{
			ID:         "view_cal",
			Name:       "日历",
			Type:       database.ViewCalendar,
			OpenMode:   dbview.OpenSidePeek,
			Properties: slices.Clone(vis),
			Calendar: &database.CalendarViewConfig{
				DatePropID:   "prop_date",
				Mode:         "month",
				ShowWeekends: true,
				WeekStart:    1,
			},
		},
		database.ViewConfig{
			ID:         "view_tl",
			Name:       "时间轴",
			Type:       database.ViewTimeline,
			OpenMode:   dbview.OpenSidePeek,
			Properties: slices.Clone(vis),
			Timeline: &database.TimelineViewConfig{
				StartPropID: "prop_date",
				Zoom:        "week",
				ShowTable:   true,
			},
		},
	)
	rawDB, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Sprint.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Sprint/task.md",
		"---\nstatus: 进行中\ndate: "+todayStr+"\ndate_end: "+endStr+"\n---\n\n# 核心任务\n\n周期规划。\n",
	); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open("Sprint.db.md")
	tt.Frame()

	for _, tab := range []string{"日历", "时间轴"} {
		if err := tt.Click(tab); err != nil {
			t.Fatalf("switch to %s view failed: %v", tab, err)
		}
		tt.Frame()
		if !tt.HasText("核心任务") {
			t.Fatalf("expected 核心任务 in %s view, texts=%v", tab, tt.Texts())
		}
	}

	// Modify range via Store and verify lossless date + date_end frontmatter flush to disk.
	store := a.doc.dbView.Store
	rec := store.RecordByPath("Sprint/task.md")
	if rec == nil {
		t.Fatal("missing Sprint/task.md")
	}
	nextStart := now.AddDate(0, 0, 1).Format("2006-01-02")
	nextEnd := now.AddDate(0, 0, 6).Format("2006-01-02")
	affected, err := store.SetCell(rec.ID, "prop_date", database.DateRangeValue(nextStart, nextEnd, false))
	if err != nil {
		t.Fatal(err)
	}
	a.syncDatabaseEditsToDocs(sp, a.doc, store, affected)
	tt.Frame()

	flushed, err := vault.Read(sp.Root, "Sprint/task.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(flushed, "date: "+nextStart) || !strings.Contains(flushed, "date_end: "+nextEnd) {
		t.Fatalf("expected date/date_end synced in task.md, got:\n%s", flushed)
	}
}

func TestDatabasePhase4ChartFeedFormPersistence(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 860)
	sp := a.state.ActiveSpace()

	db := database.NewDefault("Feedback", database.SourceConfig{Type: database.SourceFolder})
	db.Properties = append(db.Properties,
		database.Property{ID: "prop_score", Key: "score", Name: "权重", Type: database.PropNumber, Width: 90},
	)
	vis := append(slices.Clone(db.Views[0].Properties),
		database.ViewProperty{PropertyID: "prop_score", Visible: true, Width: 90},
	)
	db.Views[0].Properties = vis
	db.Views = append(db.Views,
		database.ViewConfig{
			ID:       "view_chart",
			Name:     "图表",
			Type:     database.ViewChart,
			OpenMode: dbview.OpenSidePeek,
			Chart: &database.ChartViewConfig{
				Kind:       "bar",
				XPropID:    "prop_status",
				YMode:      "prop",
				YPropID:    "prop_score",
				YAgg:       database.AggSum,
				ShowLegend: true,
				ShowValues: true,
			},
		},
		database.ViewConfig{
			ID:         "view_feed",
			Name:       "信息流",
			Type:       database.ViewFeed,
			OpenMode:   dbview.OpenSidePeek,
			Properties: slices.Clone(vis),
			Feed:       &database.FeedViewConfig{ShowExcerpt: true, ShowImage: true},
		},
		database.ViewConfig{
			ID:       "view_form",
			Name:     "表单",
			Type:     database.ViewForm,
			OpenMode: dbview.OpenSidePeek,
			Form: &database.FormViewConfig{
				Title:       "需求收集单",
				Description: "提交需求并持久化为空间 Markdown 文件",
				SubmitText:  "提交需求",
			},
		},
	)
	rawDB, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Feedback.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Feedback/seed.md", "---\nstatus: 已完成\nscore: 40\n---\n\n# 种子需求\n\n已有需求摘要。\n"); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open("Feedback.db.md")
	tt.Frame()

	// Switch to Chart and verify grand total.
	if err := tt.Click("图表"); err != nil {
		t.Fatalf("switch to 图表 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("总计 40") {
		t.Fatalf("expected 总计 40 in Chart view, texts=%v", tt.Texts())
	}

	// Switch to Feed and verify Markdown excerpt renders.
	if err := tt.Click("信息流"); err != nil {
		t.Fatalf("switch to 信息流 failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("已有需求摘要。") {
		t.Fatalf("expected 已有需求摘要。 in Feed view, texts=%v", tt.Texts())
	}

	// Switch to Form and submit a complete new record.
	if err := tt.Click("表单"); err != nil {
		t.Fatalf("switch to 表单 failed: %v", err)
	}
	tt.Frame()

	clickAppRole := func(role ui.AccessRole, name string) {
		t.Helper()
		info, ok := tt.AccessByRole(role, name)
		if !ok {
			t.Fatalf("missing role=%v name=%q, access=%+v", role, name, tt.AccessAll())
		}
		if info.Bounds.Y+info.Bounds.H > 840 {
			tt.Scroll(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: 420}, 0, info.Bounds.Y+info.Bounds.H-740)
			tt.Frame()
			info, _ = tt.AccessByRole(role, name)
		} else if info.Bounds.Y < 100 {
			tt.Scroll(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: 420}, 0, info.Bounds.Y-160)
			tt.Frame()
			info, _ = tt.AccessByRole(role, name)
		}
		tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
		tt.Frame()
	}

	clickAppRole(ui.RoleTextField, "名称")
	tt.Type("持久化表单任务")
	tt.Frame()

	clickAppRole(ui.RoleListItem, "进行中")

	clickAppRole(ui.RoleTextField, "权重")
	tt.Type("88")
	tt.Frame()

	clickAppRole(ui.RoleTextField, "正文内容")
	tt.Type("来自表单提交的详细正文")
	tt.Frame()

	clickAppRole(ui.RoleButton, "提交需求")
	tt.Frame()

	if !tt.HasText("已提交「持久化表单任务」") {
		t.Fatalf("expected submission banner, texts=%v", tt.Texts())
	}

	var created *database.Record
	for _, r := range a.doc.dbView.Store.Records() {
		if r.Title == "持久化表单任务" {
			created = r
			break
		}
	}
	if created == nil {
		t.Fatalf("expected newly submitted record in Store, records=%d", len(a.doc.dbView.Store.Records()))
	}
	mdRaw, err := vault.Read(sp.Root, created.Path)
	if err != nil {
		t.Fatalf("read submitted markdown %q: %v", created.Path, err)
	}
	for _, want := range []string{"status: 进行中", "score: 88", "# 持久化表单任务", "来自表单提交的详细正文"} {
		if !strings.Contains(mdRaw, want) {
			t.Fatalf("submitted markdown missing %q, content:\n%s", want, mdRaw)
		}
	}
}

func TestDatabasePhase5RelationRollupFormulaColorsTemplates(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	todayStr := a.services.Now().Format("2006-01-02")

	// Seed Tasks database.
	tasksDB := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
	tasksDB.Properties = append(tasksDB.Properties,
		database.Property{ID: "t_score", Key: "score", Name: "权重", Type: database.PropNumber, Width: 80},
	)
	for i := range tasksDB.Views {
		tasksDB.Views[i].Properties = append(tasksDB.Views[i].Properties,
			database.ViewProperty{PropertyID: "t_score", Visible: true, Width: 80},
		)
	}
	rawTasks, err := database.EncodeDatabaseMarkdown(tasksDB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Tasks.db.md", rawTasks); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Tasks/task1.md", "---\nstatus: 进行中\nscore: 60\n---\n\n# 核心任务 A\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Tasks/task2.md", "---\nstatus: 未开始\nscore: 50\n---\n\n# 核心任务 B\n"); err != nil {
		t.Fatal(err)
	}

	// Seed Projects database with Relation, Rollup, Formula 2.0, ColorRule, and Template.
	projDB := database.NewDefault("Projects", database.SourceConfig{Type: database.SourceFolder})
	projDB.Properties = append(projDB.Properties,
		database.Property{
			ID:       "p_rel",
			Key:      "tasks",
			Name:     "关联任务",
			Type:     database.PropRelation,
			Relation: &database.RelationConfig{TargetDB: "Tasks.db.md"},
			Width:    150,
		},
		database.Property{
			ID:     "p_sum",
			Key:    "task_sum",
			Name:   "总权重",
			Type:   database.PropRollup,
			Rollup: &database.RollupConfig{RelationPropID: "p_rel", TargetPropID: "t_score", Calculate: database.AggSum},
			Width:  90,
		},
		database.Property{
			ID:      "p_badge",
			Key:     "badge",
			Name:    "等级",
			Type:    database.PropFormula,
			Formula: &database.FormulaConfig{Expression: `if(prop("总权重") >= 100, "🔥 高优先级", "常规")`},
			Width:   130,
		},
	)
	for _, pid := range []string{"p_rel", "p_sum", "p_badge"} {
		projDB.Views[0].Properties = append(projDB.Views[0].Properties, database.ViewProperty{PropertyID: pid, Visible: true, Width: 130})
	}
	projDB.Views[0].Colors = []database.ColorRule{
		{
			ID:    "cr_hot",
			Color: "red",
			Filter: database.FilterGroup{
				Conjunction: "and",
				Rules:       []database.FilterRule{{ID: "r1", PropertyID: "p_badge", Op: database.OpEquals, Value: database.TextValue("🔥 高优先级")}},
			},
		},
	}
	projDB.Templates = []database.Template{
		{
			ID:   "tpl_sprint",
			Name: "冲刺任务 {{date}}",
			Icon: "🚀",
			Props: map[string]database.Value{
				"prop_status": database.TextValue("进行中"),
			},
			Body: "## 目标\n{{title}} - {{date}}\n",
		},
	}
	rawProj, err := database.EncodeDatabaseMarkdown(projDB, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Projects.db.md", rawProj); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Projects/core.md", "---\nstatus: 进行中\n---\n\n# 核心项目 Alpha\n"); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open("Projects.db.md")
	tt.Frame()

	store := a.doc.dbView.Store
	if _, err := store.SetupTwoWayRelation("p_rel", "Tasks.db.md", "所属项目"); err != nil {
		t.Fatalf("SetupTwoWayRelation: %v", err)
	}

	// Open Relation picker UI on Projects/core and link both tasks.
	coreRec := store.RecordByPath("Projects/core.md")
	if coreRec == nil {
		t.Fatal("missing Projects/core.md record")
	}
	pRel, _ := store.Database().PropertyByID("p_rel")
	a.doc.dbView.OpenCellPopover(coreRec, *pRel, a.services.Now())
	tt.Frame()

	for _, title := range []string{"核心任务 A", "核心任务 B"} {
		opt, ok := tt.AccessByRole(ui.RoleListItem, title)
		if !ok {
			t.Fatalf("missing relation candidate %q, access=%+v", title, tt.AccessAll())
		}
		tt.ClickAt(ui.Point{X: opt.Bounds.X + opt.Bounds.W/2, Y: opt.Bounds.Y + opt.Bounds.H/2})
		tt.Frame()
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// Verify Rollup + Formula + Conditional Color update on screen and symmetric YAML links on disk.
	if !tt.HasText("🔥 高优先级") {
		t.Fatalf("expected Formula output 🔥 高优先级 rendered in Table, texts=%v", tt.Texts())
	}
	res := store.Query("", database.QueryOptions{Now: a.services.Now()})
	if res.RowColors[coreRec.ID] != "red" {
		t.Fatalf("expected conditional row color red for %s, got %+v", coreRec.ID, res.RowColors)
	}
	for _, tp := range []string{"Tasks/task1.md", "Tasks/task2.md"} {
		raw, rerr := vault.Read(sp.Root, tp)
		if rerr != nil {
			t.Fatal(rerr)
		}
		if !strings.Contains(raw, "[[Projects/core]]") {
			t.Fatalf("expected symmetric reverse relation [[Projects/core]] in %s:\n%s", tp, raw)
		}
	}

	// Instantiate Record Template via Templates dropdown.
	tplBtn, ok := tt.AccessByRole(ui.RoleButton, "模板菜单")
	if !ok {
		t.Fatalf("missing 模板菜单 button, access=%+v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: tplBtn.Bounds.X + tplBtn.Bounds.W/2, Y: tplBtn.Bounds.Y + tplBtn.Bounds.H/2})
	tt.Frame()
	if err := tt.Click("冲刺任务 {{date}}"); err != nil {
		t.Fatalf("click template item failed: %v", err)
	}
	tt.Frame()

	wantTitle := "冲刺任务 " + todayStr
	var tplRec *database.Record
	for _, r := range store.Records() {
		if r.Title == wantTitle {
			tplRec = r
			break
		}
	}
	if tplRec == nil {
		t.Fatalf("expected record created from template %q", wantTitle)
	}
	tplDisk, err := vault.Read(sp.Root, tplRec.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"icon: 🚀", "status: 进行中", "# " + wantTitle, "## 目标\n" + wantTitle + " - " + todayStr} {
		if !strings.Contains(tplDisk, want) {
			t.Fatalf("template record markdown missing %q:\n%s", want, tplDisk)
		}
	}
}

func TestDatabaseSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render database views")

	buildShowcase := func(t *testing.T, dark bool) (*App, *ui.Tester, string) {
		t.Helper()
		a, tt := newTestApp(t)
		tt.Resize(1240, 780)
		if dark {
			tt.SetDark(true)
		}
		now := a.services.Now()
		dayOff := func(d int) string { return now.AddDate(0, 0, d).Format("2006-01-02") }

		_, dbRel := seedAppDatabase(t, a, "产品路线图")
		writeSampleCoverPNG(t, filepath.Join(root(a), "产品路线图/assets/engine-cover.png"), 37, 99, 235, 124, 58, 237)
		writeSampleCoverPNG(t, filepath.Join(root(a), "产品路线图/assets/wb-cover.png"), 16, 185, 129, 14, 165, 233)
		recs := []struct {
			file, md string
		}{
			{"database-engine.md", "---\ncover: assets/engine-cover.png\nstatus: 进行中\ntags:\n  - 重要\ndate: " + dayOff(-3) + "\ndate_end: " + dayOff(3) + "\ndone: false\nscore: 95\n---\n\n# 多维数据库引擎 (Phase 3)\n\n实现日历、甘特时间轴视图与双向日期范围 Frontmatter 同步。\n\n- [x] Board / List / Gallery\n- [x] Calendar / Timeline\n- [ ] Chart / Feed / Form\n"},
			{"quick-notes.md", "---\nstatus: 已完成\ntags:\n  - 灵感\ndate: " + dayOff(-6) + "\ndate_end: " + dayOff(-2) + "\ndone: true\nscore: 80\n---\n\n# 快捷键与命令栏体验\n\n支持 `⌥⌘G` 一键创建数据库，与拼音首字母筛选。\n"},
			{"pdf-export.md", "---\nstatus: 已完成\ntags:\n  - 重要\ndate: " + dayOff(-9) + "\ndate_end: " + dayOff(-4) + "\ndone: true\nscore: 72\n---\n\n# 纯 Go 矢量 PDF 导出\n\n支持 Type 3 字形子集、目录大纲与超链接。\n"},
			{"whiteboard.md", "---\ncover: assets/wb-cover.png\nstatus: 未开始\ntags:\n  - 灵感\ndate: " + dayOff(2) + "\ndate_end: " + dayOff(8) + "\ndone: false\nscore: 64\n---\n\n# 手绘白板协作扩展\n\n双栖 `.excalidraw.svg` 文档编辑与组件素材库。\n"},
			{"ai-qa.md", "---\nstatus: 进行中\ntags:\n  - 重要\ndate: " + dayOff(-1) + "\ndate_end: " + dayOff(5) + "\ndone: false\nscore: 88\n---\n\n# 空间只读问答 Agent\n\n像阅读代码库一样搜索空间文档并输出行级引用。\n"},
			{"perf-bench.md", "---\nstatus: 未开始\ntags:\n  - 重要\ndone: false\nscore: 76\n---\n\n# 万行表格性能压测\n\n验证万级记录查询、虚拟滚动与增量缓存延迟。\n"},
		}
		for _, r := range recs {
			if err := vault.Write(root(a), "产品路线图/"+r.file, r.md); err != nil {
				t.Fatal(err)
			}
		}
		a.refreshTree()
		a.open(dbRel)
		if a.doc != nil && a.doc.isDatabase() {
			store := a.doc.dbView.Store
			db := store.Database()
			vc := a.doc.dbView.ActiveView().Clone()
			if vc.Table == nil {
				vc.Table = &database.TableViewConfig{}
			}
			vc.Table.Aggregations = map[string]database.AggregationType{
				"prop_title": database.AggCountAll,
				"prop_score": database.AggSum,
			}
			_ = store.UpdateView(vc)
			vis := slices.Clone(db.Views[0].Properties)
			_ = store.AddView(database.ViewConfig{
				ID:         "view_board",
				Name:       "看板",
				Type:       database.ViewBoard,
				Group:      &database.GroupConfig{PropertyID: "prop_status", StatusBy: "option"},
				OpenMode:   dbview.OpenSidePeek,
				Properties: slices.Clone(vis),
				Board:      &database.BoardViewConfig{CardSize: "medium", CoverSource: "cover", ColorColumn: true, ShowCount: true},
			}, false)
			_ = store.AddView(database.ViewConfig{
				ID:         "view_list",
				Name:       "列表",
				Type:       database.ViewList,
				OpenMode:   dbview.OpenSidePeek,
				Properties: slices.Clone(vis),
			}, false)
			_ = store.AddView(database.ViewConfig{
				ID:         "view_gallery",
				Name:       "画廊",
				Type:       database.ViewGallery,
				OpenMode:   dbview.OpenSidePeek,
				Properties: slices.Clone(vis),
				Gallery:    &database.GalleryViewConfig{CardSize: "medium", CoverSource: "cover", ShowIcon: true},
			}, false)
			_ = store.AddView(database.ViewConfig{
				ID:         "view_calendar",
				Name:       "日历",
				Type:       database.ViewCalendar,
				OpenMode:   dbview.OpenSidePeek,
				Properties: slices.Clone(vis),
				Calendar:   &database.CalendarViewConfig{DatePropID: "prop_date", Mode: "month", ShowWeekends: true, WeekStart: 1},
			}, false)
			_ = store.AddView(database.ViewConfig{
				ID:         "view_timeline",
				Name:       "时间轴",
				Type:       database.ViewTimeline,
				OpenMode:   dbview.OpenSidePeek,
				Properties: slices.Clone(vis),
				Timeline:   &database.TimelineViewConfig{StartPropID: "prop_date", Zoom: "week", ShowTable: true},
			}, false)
			_ = store.AddView(database.ViewConfig{
				ID:       "view_chart",
				Name:     "图表",
				Type:     database.ViewChart,
				OpenMode: dbview.OpenSidePeek,
				Chart: &database.ChartViewConfig{
					Kind:       "bar",
					XPropID:    "prop_status",
					YMode:      "prop",
					YPropID:    "prop_score",
					YAgg:       database.AggSum,
					ShowLegend: true,
					ShowValues: true,
				},
			}, false)
			_ = store.AddView(database.ViewConfig{
				ID:         "view_feed",
				Name:       "信息流",
				Type:       database.ViewFeed,
				OpenMode:   dbview.OpenSidePeek,
				Properties: slices.Clone(vis),
				Feed:       &database.FeedViewConfig{ShowExcerpt: true, ShowImage: true},
			}, false)
			_ = store.AddView(database.ViewConfig{
				ID:       "view_form",
				Name:     "表单",
				Type:     database.ViewForm,
				OpenMode: dbview.OpenSidePeek,
				Form: &database.FormViewConfig{
					Title:       "新功能提案收集",
					Description: "填写标题、状态与优先级，提交后自动生成空间 Markdown 文档。",
					SubmitText:  "提交提案",
				},
			}, false)
			_ = a.doc.save()
		}
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		return a, tt, dbRel
	}

	t.Run("light-table", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		if vault.Find(a.tree, "产品路线图.db.md") == nil {
			t.Fatal("expected 产品路线图.db.md in sidebar tree")
		}
		savePNG(t, filepath.Join(dir, "db-table-light.png"), tt)
	})

	t.Run("dark-table", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, true)
		_ = a
		savePNG(t, filepath.Join(dir, "db-table-dark.png"), tt)
	})

	t.Run("side-peek", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		rec := a.doc.dbView.Store.RecordByPath("产品路线图/database-engine.md")
		a.openRecordPeek(a.doc, a.doc.dbView.Store, a.state.ActiveSpace(), rec, dbview.OpenSidePeek)
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-side-peek.png"), tt)
	})

	t.Run("board-light", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_board")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-board-light.png"), tt)
	})

	t.Run("board-dark", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, true)
		a.doc.dbView.SetActiveView("view_board")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-board-dark.png"), tt)
	})

	t.Run("board-swimlanes", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_board")
		bv := a.doc.dbView.ActiveView().Clone()
		bv.Board.SubGroup = &database.GroupConfig{PropertyID: "prop_done"}
		_ = a.doc.dbView.Store.UpdateView(bv)
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-board-swimlanes.png"), tt)
	})

	t.Run("list", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_list")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-list.png"), tt)
	})

	t.Run("gallery", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_gallery")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-gallery.png"), tt)
	})

	t.Run("calendar-month", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_calendar")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-calendar-month.png"), tt)
	})

	t.Run("calendar-week", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_calendar")
		cv := a.doc.dbView.ActiveView().Clone()
		cv.Calendar.Mode = "week"
		_ = a.doc.dbView.Store.UpdateView(cv)
		a.doc.dbView.CalendarUnscheduledOpen.Set(true)
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-calendar-week.png"), tt)
	})

	t.Run("timeline-light", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_timeline")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-timeline-light.png"), tt)
	})

	t.Run("timeline-dark", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, true)
		a.doc.dbView.SetActiveView("view_timeline")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-timeline-dark.png"), tt)
	})

	t.Run("chart-bar", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_chart")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-chart-bar.png"), tt)
	})

	t.Run("chart-donut-dark", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, true)
		a.doc.dbView.SetActiveView("view_chart")
		cv := a.doc.dbView.ActiveView().Clone()
		cv.Chart.Kind = "donut"
		cv.Chart.Donut = true
		_ = a.doc.dbView.Store.UpdateView(cv)
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-chart-donut-dark.png"), tt)
	})

	t.Run("chart-line", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_chart")
		cv := a.doc.dbView.ActiveView().Clone()
		cv.Chart.Kind = "line"
		cv.Chart.Smooth = true
		cv.Chart.XPropID = "prop_date"
		cv.Chart.YMode = "prop"
		cv.Chart.YPropID = "prop_score"
		cv.Chart.YAgg = database.AggSum
		_ = a.doc.dbView.Store.UpdateView(cv)
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-chart-line.png"), tt)
	})

	t.Run("feed", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_feed")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-feed.png"), tt)
	})

	t.Run("form", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		a.doc.dbView.SetActiveView("view_form")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-form.png"), tt)
	})

	t.Run("sidebar-record-peek", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		rec := a.doc.dbView.Store.RecordByPath("产品路线图/database-engine.md")
		a.openRecordPeek(a.doc, a.doc.dbView.Store, a.state.ActiveSpace(), rec, dbview.OpenFullPage)
		settle(tt)
		savePNG(t, filepath.Join(dir, "db-sidebar-record-peek.png"), tt)
	})

	t.Run("sidebar-files-expanded", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		sp := a.state.ActiveSpace()
		// Keep a compact 2-view list so the 数据文件 collapsible header and records fit in frame.
		for _, v := range append([]database.ViewConfig(nil), a.doc.dbView.Store.Database().Views...) {
			if v.ID != "view_table" && v.ID != "view_board" {
				_ = a.doc.dbView.Store.DeleteView(v.ID)
			}
		}
		sp.SetExpanded("产品路线图", true)
		settle(tt)
		savePNG(t, filepath.Join(dir, "db-sidebar-files-expanded.png"), tt)
	})

	setupPhase5Showcase := func(a *App, tt *ui.Tester) {
		store := a.doc.dbView.Store
		_ = store.AddProperty(database.Property{
			ID:       "p_deps",
			Key:      "deps",
			Name:     "前置依赖",
			Type:     database.PropRelation,
			Relation: &database.RelationConfig{},
			Width:    150,
		})
		_ = store.AddProperty(database.Property{
			ID:     "p_roll",
			Key:    "dep_avg",
			Name:   "依赖均分",
			Type:   database.PropRollup,
			Rollup: &database.RollupConfig{RelationPropID: "p_deps", TargetPropID: "prop_score", Calculate: database.AggAverage},
			Number: &database.NumberConfig{Format: "number", ShowAs: "bar", DivideBy: 100, BarColor: "blue", ShowNumber: true},
			Width:  130,
		})
		_ = store.AddProperty(database.Property{
			ID:      "p_grade",
			Key:     "grade",
			Name:    "综合评级",
			Type:    database.PropFormula,
			Formula: &database.FormulaConfig{Expression: `if(prop("权重") >= 85, "S · 核心主线", if(prop("权重") >= 70, "A · 重要推进", "B · 待规划"))`},
			Width:   130,
		})
		if engineRec := store.RecordByPath("产品路线图/database-engine.md"); engineRec != nil {
			_, _ = store.SetCell(engineRec.ID, "p_deps", database.ListValue("产品路线图/quick-notes", "产品路线图/pdf-export"))
		}
		if aiRec := store.RecordByPath("产品路线图/ai-qa.md"); aiRec != nil {
			_, _ = store.SetCell(aiRec.ID, "p_deps", database.ListValue("产品路线图/quick-notes"))
		}
		colorRules := []database.ColorRule{
			{
				ID:    "cr_s",
				Color: "blue",
				Filter: database.FilterGroup{
					Conjunction: "and",
					Rules:       []database.FilterRule{{ID: "r1", PropertyID: "p_grade", Op: database.OpContains, Value: database.TextValue("核心主线")}},
				},
			},
			{
				ID:    "cr_todo",
				Color: "orange",
				Filter: database.FilterGroup{
					Conjunction: "and",
					Rules:       []database.FilterRule{{ID: "r2", PropertyID: "prop_status", Op: database.OpEquals, Value: database.TextValue("未开始")}},
				},
			},
		}
		for _, v := range store.Database().Views {
			vc := v.Clone()
			vc.Colors = slices.Clone(colorRules)
			_ = store.UpdateView(vc)
		}
		_ = store.AddTemplate(database.Template{
			ID:   "tpl_1",
			Name: "周版本规划 {{date}}",
			Icon: "🚀",
			Body: "## 本周目标\n",
		})
		_ = store.AddTemplate(database.Template{
			ID:   "tpl_2",
			Name: "性能压测单",
			Icon: "⚡",
			Body: "## 压测指标\n",
		})
		tt.Frame()
	}

	t.Run("phase5-table-computed-colors", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		setupPhase5Showcase(a, tt)
		if v := a.doc.dbView.ActiveView(); v != nil {
			vc := v.Clone()
			for i := range vc.Properties {
				switch vc.Properties[i].PropertyID {
				case "prop_tags", "prop_date", "prop_done":
					vc.Properties[i].Visible = false
				case "p_deps":
					vc.Properties[i].Width = 200
					vc.Properties[i].Wrap = true
				}
			}
			_ = a.doc.dbView.Store.UpdateView(vc)
		}
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-phase5-table.png"), tt)
	})

	t.Run("phase5-formula-editor", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, false)
		setupPhase5Showcase(a, tt)
		if gp, idx := a.doc.dbView.Store.Database().PropertyByID("p_grade"); idx >= 0 {
			a.doc.dbView.OpenPropertyConfig(*gp)
		}
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-phase5-formula.png"), tt)
	})

	t.Run("phase5-board-colors-templates", func(t *testing.T) {
		a, tt, _ := buildShowcase(t, true)
		setupPhase5Showcase(a, tt)
		a.doc.dbView.SetActiveView("view_board")
		a.doc.dbView.TemplatesOpen.Set(true)
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-phase5-board-dark.png"), tt)
	})

	t.Run("phase6-embedded-linked-view", func(t *testing.T) {
		a, tt, dbRel := buildShowcase(t, false)
		setupPhase5Showcase(a, tt)
		snap := database.RenderGFMSnapshot("", a.doc.dbView.Store.Database(), a.doc.dbView.Store.Query("view_table", database.QueryOptions{Now: a.services.Now()}))
		embedBlock := editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{
			Target: dbRel,
			ViewID: "view_table",
			Height: 340,
		}, snap)
		noteMD := strings.Join([]string{
			"# Q4 研发周报与里程碑联动",
			"",
			"下面在普通 Markdown 正文中直接嵌入《产品路线图》的 **实时关联视图**（外部编辑器打开时自动降级为标准 GFM 表格）：",
			"",
			embedBlock,
			"",
			"结论：核心主线按期推进，所有公式汇总与条件着色均在嵌入式视图内实时同步。",
		}, "\n")
		if err := vault.Write(root(a), "研发周报.md", noteMD); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		a.open("研发周报.md")
		tt.Frame()
		tt.Frame()
		savePNG(t, filepath.Join(dir, "db-phase6-embed.png"), tt)
	})
}

func TestDatabasePhase6EmbeddedLinkedViewAndExport(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 820)
	sp := a.state.ActiveSpace()

	_, dbRel := seedAppDatabase(t, a, "产品路线图")
	if err := vault.Write(sp.Root, "产品路线图/alpha.md", "---\nstatus: 进行中\ntags:\n  - 核心\nscore: 95\n---\n\n# Alpha Core\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "产品路线图/beta.md", "---\nstatus: 已完成\ntags:\n  - 发布\nscore: 80\n---\n\n# Beta Polish\n"); err != nil {
		t.Fatal(err)
	}
	embedBlock := editor.FormatDatabaseEmbed(editor.DatabaseEmbedSpec{
		Target: dbRel,
		ViewID: "view_table",
		Height: 360,
	}, "| 名称 | 状态 |\n| --- | --- |\n| Alpha Core | 进行中 |\n")
	weeklyMD := "# 周会同步\n\n" + embedBlock + "\n\n后续跟踪事项。\n"
	if err := vault.Write(sp.Root, "Weekly.md", weeklyMD); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.open("Weekly.md")
	tt.Frame()
	tt.Frame()

	for _, want := range []string{"关联视图", "Alpha Core", "Beta Polish"} {
		if !tt.HasText(want) {
			t.Fatalf("expected embedded Linked View text %q in editor, texts=%v", want, tt.Texts())
		}
	}

	// Verify Markdown and HTML export automatically refresh stale embedded database snapshots with all live records.
	a.exportMarkdown()
	exportedMD, err := os.ReadFile(filepath.Join(root(a), "Weekly Export.md"))
	if err != nil {
		t.Fatalf("expected Weekly Export.md exported: %v", err)
	}
	if !strings.Contains(string(exportedMD), "Alpha Core") || !strings.Contains(string(exportedMD), "Beta Polish") {
		t.Fatalf("expected Markdown export to include all live records, got:\n%s", string(exportedMD))
	}

	a.exportHTML()
	exportedHTML, err := os.ReadFile(filepath.Join(root(a), "Weekly.html"))
	if err != nil {
		t.Fatalf("expected Weekly.html exported: %v", err)
	}
	if !strings.Contains(string(exportedHTML), `<figure class="arcmd-database">`) ||
		!strings.Contains(string(exportedHTML), "Alpha Core") ||
		!strings.Contains(string(exportedHTML), "Beta Polish") {
		t.Fatalf("expected HTML export to include all live records, got:\n%s", string(exportedHTML))
	}

	// Verify Vector PDF export renders without error and produces valid PDF output.
	a.exportPDF()
	finishTestPDF(t, a, tt)
	pdfBytes, err := os.ReadFile(filepath.Join(root(a), "Weekly.pdf"))
	if err != nil {
		t.Fatalf("expected Weekly.pdf exported: %v", err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("expected valid %%PDF- output, got %q", pdfBytes[:min(16, len(pdfBytes))])
	}

	// Click "全屏打开" inside the embedded Linked View card header -> opens 产品路线图.db.md.
	fullBtn, ok := tt.AccessByRole(ui.RoleButton, "全屏打开")
	if !ok {
		t.Fatalf("missing 全屏打开 button in embedded Linked View, access=%+v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: fullBtn.Bounds.X + fullBtn.Bounds.W/2, Y: fullBtn.Bounds.Y + fullBtn.Bounds.H/2})
	tt.Frame()
	if a.doc == nil || a.doc.rel != dbRel {
		t.Fatalf("expected full-page navigation to %q, got %+v", dbRel, a.doc)
	}
}

func TestDatabasePhase6SearchAndQACitation(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1200, 760)
	sp := a.state.ActiveSpace()

	db := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
	db.Properties = append(db.Properties,
		database.Property{ID: "t_score", Key: "score", Name: "权重", Type: database.PropNumber, Width: 90},
		database.Property{ID: "t_double", Key: "double", Name: "双倍分", Type: database.PropFormula, Formula: &database.FormulaConfig{Expression: `prop("权重") * 2`}, Width: 90},
	)
	for i := range db.Views {
		db.Views[i].Properties = append(db.Views[i].Properties,
			database.ViewProperty{PropertyID: "t_score", Visible: true, Width: 90},
			database.ViewProperty{PropertyID: "t_double", Visible: true, Width: 90},
		)
	}
	rawDB, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Tasks.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "Tasks/perf.md", "---\nstatus: 进行中\ntags:\n  - 性能关键里程碑\nscore: 42\n---\n\n# 压测专项执行\n\n正文中不重复标签关键词。\n"); err != nil {
		t.Fatal(err)
	}

	a.refreshTree()
	a.refreshSearch()
	hits := a.liveIndex().SearchMulti("性能关键里程碑", nil, 10)
	if !slices.ContainsFunc(hits, func(h search.Hit) bool { return h.Path == "Tasks/perf.md" }) {
		t.Fatalf("expected Tasks/perf.md found via frontmatter search index, got hits=%+v", hits)
	}

	// Open Tasks.db.md and confirm qaSpace serves live evaluated Formula (84) and frontmatter on perf.md.
	a.open("Tasks.db.md")
	tt.Frame()

	fs := a.qaSpace(sp.ID)
	dbPage, err := fs.Page("Tasks.db.md")
	if err != nil {
		t.Fatalf("fs.Page(Tasks.db.md): %v", err)
	}
	recLine := 0
	for i, line := range dbPage.Lines {
		if strings.Contains(line, "压测专项执行") && strings.Contains(line, "84") {
			recLine = i + 1
			break
		}
	}
	if recLine == 0 {
		t.Fatalf("expected structured DB QA row with live Formula output 84, lines=%v", dbPage.Lines)
	}

	mdPage, err := fs.Page("Tasks/perf.md")
	if err != nil {
		t.Fatalf("fs.Page(Tasks/perf.md): %v", err)
	}
	if !strings.Contains(strings.Join(mdPage.Lines, "\n"), "性能关键里程碑") {
		t.Fatalf("expected frontmatter exposed in QA page for Tasks/perf.md, lines=%v", mdPage.Lines)
	}

	// Citing the database record row opens Side Peek directly on that record.
	a.open("Welcome.md")
	tt.Frame()
	a.openCitation(sp.ID, agent.Citation{Path: "Tasks.db.md", From: recLine, To: recLine})
	tt.Frame()
	if !a.dbPeek.open || a.doc == nil || a.doc.rel != "Tasks.db.md" {
		t.Fatalf("expected Side Peek opened on cited DB record, dbPeek=%+v doc=%+v", a.dbPeek, a.doc)
	}
	rec := a.doc.dbView.Store.RecordByPath("Tasks/perf.md")
	if rec == nil || a.dbPeek.recordID != rec.ID {
		t.Fatalf("expected Side Peek recordID=%v, got %q", rec, a.dbPeek.recordID)
	}
}

func TestDatabasePhase6CSVAndNotionImportExport(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()

	_, dbRel := seedAppDatabase(t, a, "OKR看板")
	if err := vault.Write(sp.Root, "OKR看板/goal1.md", "---\nstatus: 进行中\nscore: 92\n---\n\n# 指标达成率\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(dbRel)
	tt.Frame()

	// 1. Export active view to CSV beside OKR看板.db.md.
	csvRel, err := a.exportDatabaseCSV(a.doc)
	if err != nil {
		t.Fatalf("exportDatabaseCSV: %v", err)
	}
	csvRaw, err := vault.Read(sp.Root, csvRel)
	if err != nil {
		t.Fatalf("read exported CSV %q: %v", csvRel, err)
	}
	if !strings.HasPrefix(csvRaw, "\xEF\xBB\xBF") || !strings.Contains(csvRaw, "指标达成率") || !strings.Contains(csvRaw, "92") {
		t.Fatalf("unexpected exported CSV contents:\n%s", csvRaw)
	}

	// 2. Import CSV both as a brand new database and appending into existing OKR看板.db.md.
	extDir := t.TempDir()
	newCSV := filepath.Join(extDir, "Sprint 导入.csv")
	if err := os.WriteFile(newCSV, []byte("Name,Status,Done\nTask X,进行中,Yes\nTask Y,已完成,No\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	newDBRel, ires, err := a.importCSVFromPath(sp, "", newCSV, nil)
	if err != nil || ires.CreatedRecords != 2 || !vault.IsDatabase(newDBRel) {
		t.Fatalf("importCSVFromPath new DB failed: rel=%q res=%+v err=%v", newDBRel, ires, err)
	}

	a.open(dbRel)
	tt.Frame()
	appendCSV := filepath.Join(extDir, "more.csv")
	if err := os.WriteFile(appendCSV, []byte("名称,权重\n新增目标,77\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, ares, err := a.importCSVFromPath(sp, "", appendCSV, a.doc)
	if err != nil || ares.CreatedRecords != 1 {
		t.Fatalf("importCSVFromPath append failed: res=%+v err=%v", ares, err)
	}
	if len(a.doc.dbView.Store.Records()) != 2 {
		t.Fatalf("expected 2 records in OKR看板 after append CSV, got %d", len(a.doc.dbView.Store.Records()))
	}

	// 3. Import Notion export ZIP through App wrapper.
	zipPath := filepath.Join(extDir, "notion.zip")
	zf, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	entries := map[string]string{
		"Roadmap aabbccddeeff00112233445566778899_all.csv":                                                "Name,Status\nLaunch Day,进行中\n",
		"Roadmap aabbccddeeff00112233445566778899/Launch Day 1234567890abcdef1234567890abcdef.md":         "# Launch Day\n\nStatus: 进行中\n\n![Poster](Launch%20Day%201234567890abcdef1234567890abcdef/poster.png)\n",
		"Roadmap aabbccddeeff00112233445566778899/Launch Day 1234567890abcdef1234567890abcdef/poster.png": "IMGDATA",
	}
	for name, body := range entries {
		w, _ := zw.Create(name)
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	_ = zf.Close()

	nres, err := a.importNotionFromPath(sp, "", zipPath)
	if err != nil {
		t.Fatalf("importNotionFromPath: %v", err)
	}
	if len(nres.Databases) != 1 || nres.Records != 1 || nres.Assets != 1 {
		t.Fatalf("unexpected notion import summary: %+v", nres)
	}
	if a.doc == nil || a.doc.rel != nres.Databases[0] {
		t.Fatalf("expected app to open imported Notion database %q, got %+v", nres.Databases[0], a.doc)
	}
}

func TestDatabaseSidebarTreeViewsAndGanttCreation(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1200, 760)
	sp := a.state.ActiveSpace()

	// Creating a new database defaults to 1 primary Table view and expands its view tree in the sidebar.
	a.newDatabase("")
	tt.Frame()
	if a.doc == nil || !a.doc.isDatabase() {
		t.Fatalf("expected new database opened, got %+v", a.doc)
	}
	dbRel := a.doc.rel
	if !sp.IsExpanded(dbRel) {
		t.Fatalf("expected new database %q expanded in sidebar view tree", dbRel)
	}
	if !tt.HasText("表格视图") || !tt.HasText("主视图") {
		t.Fatalf("expected primary Table view row in sidebar tree, texts=%v", tt.Texts())
	}

	// Enabled view specs expose all 9 registered views.
	specs := dbview.EnabledViewSpecs()
	wantSpecs := []database.ViewType{
		database.ViewTable,
		database.ViewTimeline,
		database.ViewBoard,
		database.ViewCalendar,
		database.ViewList,
		database.ViewGallery,
		database.ViewChart,
		database.ViewFeed,
		database.ViewForm,
	}
	if len(specs) != len(wantSpecs) {
		t.Fatalf("unexpected EnabledViewSpecs len=%d: %+v", len(specs), specs)
	}
	for i, want := range wantSpecs {
		if specs[i].Type != want {
			t.Fatalf("EnabledViewSpecs[%d]=%v, want %v", i, specs[i].Type, want)
		}
	}

	// Add a Gantt view and a Board view from the sidebar action and verify they appear under the database node and activate.
	a.addDatabaseViewInSidebar(sp, dbRel, database.ViewTimeline)
	tt.Frame()
	if got := a.doc.dbView.ActiveView(); got == nil || got.Type != database.ViewTimeline {
		t.Fatalf("expected active view to be Gantt (timeline), got %+v", got)
	}
	if !tt.HasText("甘特视图") {
		t.Fatalf("expected 甘特视图 child item in sidebar tree, texts=%v", tt.Texts())
	}

	a.addDatabaseViewInSidebar(sp, dbRel, database.ViewBoard)
	tt.Frame()
	if got := a.doc.dbView.ActiveView(); got == nil || got.Type != database.ViewBoard {
		t.Fatalf("expected active view to be Board, got %+v", got)
	}
	if !tt.HasText("看板") {
		t.Fatalf("expected 看板 child item in sidebar tree, texts=%v", tt.Texts())
	}

	boardID := a.doc.dbView.ActiveViewID()
	a.renameDatabaseViewInSidebar(sp, dbRel, boardID, "冲刺看板")
	tt.Frame()
	if !tt.HasText("冲刺看板") {
		t.Fatalf("expected renamed view 冲刺看板 in sidebar tree, texts=%v", tt.Texts())
	}

	// Clicking the primary Table view in the sidebar switches back to Table view cleanly.
	a.openDatabaseView(sp, dbRel, "view_table")
	tt.Frame()
	if got := a.doc.dbView.ActiveView(); got == nil || got.ID != "view_table" {
		t.Fatalf("expected openDatabaseView to switch back to view_table, got %+v", got)
	}

	// Collapsing the database view tree hides all view tabs and "+ 新建视图" (no duplicate in-page view bar).
	sp.SetExpanded(dbRel, false)
	a.sidebarChanged()
	tt.Frame()
	for _, hidden := range []string{"主视图", "甘特视图", "冲刺看板", "新建视图"} {
		if tt.HasText(hidden) {
			t.Fatalf("expected %q hidden once sidebar view tree is collapsed, texts=%v", hidden, tt.Texts())
		}
	}
}

func hasSidebarRow(a *App, rel string) bool {
	for _, rf := range a.rows {
		if rf.rel == rel {
			return true
		}
	}
	return false
}

func TestDatabaseSidebarRecordOpenDoesNotExpandAndCollapseControls(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1200, 760)
	a.state.Favorites = nil
	sp := a.state.ActiveSpace()

	// Seed a database inside a folder with multiple backing record files.
	db := database.NewDefault("DayFlow", database.SourceConfig{Type: database.SourceFolder})
	raw, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	dbRel := "数据库演示/DayFlow.db.md"
	mdirRel := "数据库演示/DayFlow"
	if err := vault.Write(sp.Root, dbRel, raw); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"alpha.md", "beta.md", "gamma.md"} {
		if err := vault.Write(sp.Root, mdirRel+"/"+name, "# "+strings.TrimSuffix(name, ".md")+"\n\n正文。\n"); err != nil {
			t.Fatal(err)
		}
	}
	sp.SetExpanded("数据库演示", false)
	sp.SetExpanded(mdirRel, false)
	a.refreshTree()
	a.open(dbRel)
	tt.Frame()

	if !sp.IsExpanded("数据库演示") || !sp.IsExpanded(dbRel) {
		t.Fatalf("expected parent folder and view tree expanded, parent=%v db=%v", sp.IsExpanded("数据库演示"), sp.IsExpanded(dbRel))
	}
	if sp.IsExpanded(mdirRel) {
		t.Fatalf("managed folder %q must stay collapsed on database open", mdirRel)
	}
	for _, recRel := range []string{mdirRel + "/alpha.md", mdirRel + "/beta.md", mdirRel + "/gamma.md"} {
		if hasSidebarRow(a, recRel) {
			t.Fatalf("did not expect sidebar row %q while viewing database", recRel)
		}
	}

	// Opening one record full-page must NOT expand the folded database folder:
	// only the active record peeks in the sidebar, and sibling records stay hidden.
	store := a.doc.dbView.Store
	recAlpha := store.RecordByPath(mdirRel + "/alpha.md")
	if recAlpha == nil {
		t.Fatalf("missing alpha record in store")
	}
	a.openRecordPeek(a.doc, store, sp, recAlpha, dbview.OpenFullPage)
	tt.Frame()

	if a.doc == nil || a.doc.rel != mdirRel+"/alpha.md" {
		t.Fatalf("expected alpha opened full-page, got %+v", a.doc)
	}
	if sp.IsExpanded(mdirRel) {
		t.Fatalf("opening a database record must NOT expand folded managed folder %q", mdirRel)
	}
	if !hasSidebarRow(a, mdirRel+"/alpha.md") {
		t.Fatalf("expected active record alpha peeked in sidebar while open, rows=%+v", a.rows)
	}
	if hasSidebarRow(a, mdirRel+"/beta.md") || hasSidebarRow(a, mdirRel+"/gamma.md") {
		t.Fatalf("sibling records must stay hidden when opening one record, rows=%+v", a.rows)
	}

	// Returning to a database view immediately clears the peeked record row.
	a.openDatabaseView(sp, dbRel, "view_table")
	tt.Frame()
	if hasSidebarRow(a, mdirRel+"/alpha.md") || hasSidebarRow(a, mdirRel+"/beta.md") {
		t.Fatalf("expected peeked record hidden after returning to database view, rows=%+v", a.rows)
	}

	// When data files are explicitly expanded (or already persisted expanded),
	// a collapsible "数据文件" header lets the user fold them without collapsing views.
	sp.SetExpanded(mdirRel, true)
	a.sidebarChanged()
	settle(tt)
	if !tt.HasText("数据文件") || !hasSidebarRow(a, mdirRel+"/beta.md") {
		t.Fatalf("expected 数据文件 header and expanded records, hasHdr=%v rows=%+v", tt.HasText("数据文件"), a.rows)
	}
	if err := tt.Click("收起数据文件"); err != nil {
		t.Fatalf("click 数据文件 collapse header: %v", err)
	}
	settle(tt)
	if sp.IsExpanded(mdirRel) {
		t.Fatalf("expected managed folder collapsed after clicking 数据文件 header")
	}
	if !sp.IsExpanded(dbRel) {
		t.Fatalf("expected database views to remain expanded after collapsing only data files")
	}
	if hasSidebarRow(a, mdirRel+"/beta.md") {
		t.Fatalf("expected data files hidden after collapsing 数据文件 header")
	}

	// Clicking the database row's collapse chevron collapses BOTH views and expanded data files.
	sp.SetExpanded(mdirRel, true)
	a.sidebarChanged()
	settle(tt)
	if err := tt.Click("收起视图"); err != nil {
		t.Fatalf("click database collapse chevron: %v", err)
	}
	settle(tt)
	if sp.IsExpanded(dbRel) || sp.IsExpanded(mdirRel) {
		t.Fatalf("expected database chevron to collapse both views (%v) and data folder (%v)", sp.IsExpanded(dbRel), sp.IsExpanded(mdirRel))
	}
	if tt.HasText("主视图") || hasSidebarRow(a, mdirRel+"/beta.md") {
		t.Fatalf("expected views and data files hidden after collapsing database chevron")
	}

	// Re-expanding via the chevron expands views only, leaving raw data files folded.
	hoverRow(t, a, tt, dbRel)
	if err := tt.Click("展开视图"); err != nil {
		t.Fatalf("click database expand chevron: %v", err)
	}
	settle(tt)
	if !sp.IsExpanded(dbRel) || sp.IsExpanded(mdirRel) {
		t.Fatalf("expected expand chevron to expand views only: views=%v mdir=%v", sp.IsExpanded(dbRel), sp.IsExpanded(mdirRel))
	}

	// If views are collapsed while data files are expanded, the database row chevron
	// still offers to collapse the data files.
	sp.SetExpanded(dbRel, false)
	sp.SetExpanded(mdirRel, true)
	a.sidebarChanged()
	settle(tt)
	if err := tt.Click("收起数据文件"); err != nil {
		t.Fatalf("click collapse data files when views collapsed: %v", err)
	}
	settle(tt)
	if sp.IsExpanded(mdirRel) {
		t.Fatalf("expected managed folder collapsed when views were already closed")
	}

	// Closing a pinned database with "-" ("关闭并保持置顶") collapses both views and data files.
	a.togglePin(sp, dbRel)
	sp.SetExpanded(dbRel, true)
	sp.SetExpanded(mdirRel, true)
	a.sidebarChanged()
	settle(tt)
	hoverRow(t, a, tt, dbRel)
	if err := tt.Click("关闭并保持置顶"); err != nil {
		t.Fatalf("click close-and-keep-pinned on database: %v", err)
	}
	settle(tt)
	if a.isOpen(sp, dbRel) {
		t.Fatalf("expected pinned database closed after clicking minus")
	}
	if sp.IsExpanded(dbRel) || sp.IsExpanded(mdirRel) {
		t.Fatalf("expected closing pinned database to collapse views (%v) and data folder (%v)", sp.IsExpanded(dbRel), sp.IsExpanded(mdirRel))
	}
}

func TestDatabaseSidePeekSwitchRecordDoesNotSpawnSecondDrawer(t *testing.T) {
	a, tt := newTestApp(t)
	a.reduceMotion = false
	tt.Resize(1240, 800)

	_, dbRel := seedAppDatabase(t, a, "Tasks")
	sp := a.state.ActiveSpace()
	if err := vault.Write(root(a), "Tasks/first.md",
		"---\nstatus: 未开始\n---\n\n# 第一条记录\n\n第一条正文。\n",
	); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root(a), "Tasks/second.md",
		"---\nstatus: 进行中\n---\n\n# 第二条记录\n\n第二条正文。\n",
	); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open(dbRel)
	tt.Frame()

	store := a.doc.dbView.Store
	rec1 := store.RecordByPath("Tasks/first.md")
	rec2 := store.RecordByPath("Tasks/second.md")
	if rec1 == nil || rec2 == nil {
		t.Fatalf("missing records: rec1=%v rec2=%v", rec1, rec2)
	}

	a.openRecordPeek(a.doc, store, sp, rec1, dbview.OpenSidePeek)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	newBtnBefore, ok := tt.Find("新建")
	if !ok {
		t.Fatalf("missing toolbar 新建 button: texts=%v", tt.Texts())
	}
	divBefore, ok := tt.Find("调整预览面板宽度")
	if !ok {
		t.Fatalf("missing side peek divider: texts=%v", tt.Texts())
	}

	// Switching to another record must keep the same drawer instance without spawning an exiting second drawer.
	a.openRecordPeek(a.doc, store, sp, rec2, dbview.OpenSidePeek)
	for _, step := range []time.Duration{0, 30 * time.Millisecond, 50 * time.Millisecond} {
		if step > 0 {
			tt.Advance(step)
		}
		tt.Frame()

		newBtnAfter, ok := tt.Find("新建")
		if !ok {
			t.Fatalf("step %v: missing toolbar 新建 button", step)
		}
		if diff := newBtnAfter.X - newBtnBefore.X; diff < -1 || diff > 1 {
			t.Fatalf("step %v: toolbar 新建 button shifted horizontally from %v to %v (ghost exiting drawer?)", step, newBtnBefore.X, newBtnAfter.X)
		}
		divAfter, ok := tt.Find("调整预览面板宽度")
		if !ok {
			t.Fatalf("step %v: missing side peek divider", step)
		}
		if diff := divAfter.X - divBefore.X; diff < -1 || diff > 1 {
			t.Fatalf("step %v: divider shifted horizontally from %v to %v", step, divBefore.X, divAfter.X)
		}
		propCount := 0
		for _, txt := range tt.Texts() {
			if txt == "页面属性" {
				propCount++
			}
		}
		if propCount != 1 {
			t.Fatalf("step %v: expected exactly 1 页面属性 header, got %d in %v", step, propCount, tt.Texts())
		}
	}
	if a.dbPeek.doc == nil || !strings.Contains(a.dbPeek.doc.ed.Doc.PlainText(), "第二条正文。") {
		t.Fatalf("expected switched peek body to show second record, got %v", a.dbPeek.doc)
	}

	// Closing the drawer runs cleanly without leaving peek UI behind.
	a.closeRecordPeek()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if a.dbPeek.open || tt.HasText("页面属性") {
		t.Fatalf("expected peek drawer closed cleanly, open=%v texts=%v", a.dbPeek.open, tt.Texts())
	}
}

func TestInlineDatabasePeekThemeTitlePropsAndMarkdown(t *testing.T) {
	a, tt := newTestApp(t)
	a.setPaperPreset("sepia")

	db := database.NewDefault("项目任务", database.SourceConfig{Type: database.SourceInline})
	raw, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	sp := a.state.ActiveSpace()
	if err := vault.Write(root(a), "Tasks.db.md", raw); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.openIn(sp, "Tasks.db.md")
	tt.Frame()
	store := a.doc.dbView.Store
	rec, err := store.CreateRecord("旧任务标题", map[string]database.Value{
		"prop_status": database.TextValue("待办"),
	}, "# 任务详情\n\n- **重点** 事项")
	if err != nil {
		t.Fatal(err)
	}

	a.openRecordPeek(a.doc, store, sp, rec, dbview.OpenSidePeek)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	// 1. Properties expanded by default.
	if !a.dbPeek.propsExpanded || !tt.HasText("添加属性") {
		t.Fatalf("expected inline Side Peek properties expanded by default, expanded=%v texts=%v", a.dbPeek.propsExpanded, tt.Texts())
	}

	// 2. Inline Markdown body parsed & rendered via editor.Editor (heading + bold list item).
	if a.dbPeek.inlineEd == nil {
		t.Fatal("expected inlineEd initialized for inline database record")
	}
	if len(a.dbPeek.inlineEd.Doc.Blocks) < 2 {
		t.Fatalf("expected >=2 parsed markdown blocks, got %d", len(a.dbPeek.inlineEd.Doc.Blocks))
	}
	if plain := a.dbPeek.inlineEd.Doc.PlainText(); !strings.Contains(plain, "任务详情") || !strings.Contains(plain, "重点 事项") || strings.Contains(plain, "**") {
		t.Fatalf("expected markdown parsed cleanly without raw ** markers, plain=%q", plain)
	}

	// 3. Side Peek drawer matches custom paper background (#F4ECD8).
	div, ok := tt.Find("调整预览面板宽度")
	if !ok {
		t.Fatalf("missing side peek divider, texts=%v", tt.Texts())
	}
	img := tt.Image()
	gotBg := img.RGBAAt(int(div.X+div.W+24), int(div.Y+div.H-12))
	wantBg := a.documentTheme(a.paperDark).Background
	if gotBg.R != wantBg.R || gotBg.G != wantBg.G || gotBg.B != wantBg.B {
		t.Fatalf("expected Side Peek background %+v, got %+v", wantBg, gotBg)
	}

	// 4. Clicking peek title edits and saves the record title.
	if err := tt.Click("重命名"); err != nil {
		t.Fatalf("click peek title failed: %v", err)
	}
	tt.Frame()
	if !a.dbPeek.editingTitle {
		t.Fatal("expected clicking peek title to enter editingTitle mode")
	}
	tp := store.SchemaSnapshot().TitleProperty()
	if !tt.Focused(tp.Name) {
		if err := tt.Focus(tp.Name); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("新任务标题")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := store.Record(rec.ID).Title; got != "新任务标题" {
		t.Fatalf("expected peek title updated to 新任务标题, got %q", got)
	}
}

func TestInlineDatabasePeekLiveSyncStatusTitleAndBody(t *testing.T) {
	a, tt := newTestApp(t)

	db := database.NewDefault("项目任务", database.SourceConfig{Type: database.SourceInline})
	for i := range db.Properties {
		if db.Properties[i].ID == "prop_status" {
			db.Properties[i].Options = []database.SelectOption{
				{ID: "opt_todo", Name: "待办", Color: "gray"},
				{ID: "opt_doing", Name: "进行中", Color: "blue"},
				{ID: "opt_confirm", Name: "待确认", Color: "yellow"},
				{ID: "opt_done", Name: "已完成", Color: "green"},
			}
		}
	}
	boardViewID := "view_board"
	hasBoard := false
	for _, v := range db.Views {
		if v.Type == database.ViewBoard {
			boardViewID = v.ID
			hasBoard = true
			break
		}
	}
	if !hasBoard {
		db.Views = append(db.Views, database.ViewConfig{
			ID:    boardViewID,
			Name:  "状态",
			Type:  database.ViewBoard,
			Group: &database.GroupConfig{PropertyID: "prop_status"},
		})
	}
	db.ActiveView = boardViewID

	raw, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	sp := a.state.ActiveSpace()
	if err := vault.Write(root(a), "项目任务.db.md", raw); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.openIn(sp, "项目任务.db.md")
	tt.Frame()

	store := a.doc.dbView.Store
	rec, err := store.CreateRecord("示例任务卡片", map[string]database.Value{
		"prop_status": database.TextValue("待确认"),
	}, "初始正文内容")
	if err != nil {
		t.Fatal(err)
	}

	a.openRecordPeek(a.doc, store, sp, rec, dbview.OpenSidePeek)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	div, ok := tt.Find("调整预览面板宽度")
	if !ok {
		t.Fatalf("missing side peek divider, texts=%v", tt.Texts())
	}
	sidePeekHasText := func(needle string) bool {
		for _, info := range tt.AccessAll() {
			if !info.Offscreen && info.Bounds.W > 0 && info.Bounds.X > div.X && strings.Contains(info.Name, needle) {
				return true
			}
		}
		return false
	}

	if !sidePeekHasText("待确认") {
		t.Fatalf("expected Side Peek to initially show 待确认, access=%v", tt.AccessAll())
	}

	// 1. Move card on the Kanban board (SetCellsAndManualOrder + syncDatabaseEditsToDocs):
	// Side Peek status must update immediately without reopening.
	affected, err := store.SetCellsAndManualOrder([]database.CellEdit{{
		RecordID: rec.ID,
		PropID:   "prop_status",
		Value:    database.TextValue("已完成"),
	}}, boardViewID, []string{rec.ID})
	if err != nil {
		t.Fatal(err)
	}
	a.syncDatabaseEditsToDocs(sp, a.doc, store, affected)
	tt.Frame()
	tt.Frame()

	if !sidePeekHasText("已完成") || sidePeekHasText("待确认") {
		t.Fatalf("expected Side Peek status updated live to 已完成 (without 待确认), access=%v", tt.AccessAll())
	}

	// 2. Rename record externally in store: Side Peek header and title must update live.
	tp := store.SchemaSnapshot().TitleProperty()
	if tp == nil {
		t.Fatal("missing title property")
	}
	if affected, err := store.SetCell(rec.ID, tp.ID, database.TextValue("更新后的任务标题")); err != nil {
		t.Fatal(err)
	} else {
		a.syncDatabaseEditsToDocs(sp, a.doc, store, affected)
	}
	tt.Frame()
	tt.Frame()
	if !sidePeekHasText("更新后的任务标题") {
		t.Fatalf("expected Side Peek title updated live, access=%v", tt.AccessAll())
	}

	// 3. Typing inside Side Peek inline editor preserves the editor instance and updates store.Record.Body.
	edBefore := a.dbPeek.inlineEd
	if edBefore == nil {
		t.Fatal("expected inlineEd initialized")
	}
	edBefore.Focus()
	tt.Frame()
	tt.Type("追加行")
	tt.Frame()
	if a.dbPeek.inlineEd != edBefore {
		t.Fatal("expected inlineEd preserved while typing in Side Peek")
	}
	if got := store.Record(rec.ID).Body; !strings.Contains(got, "追加行") {
		t.Fatalf("expected inline typing synced to record body, got %q", got)
	}

	// 4. Control API (MCP/CLI) record:update refreshes Side Peek status and inline body.
	rawArgs, err := json.Marshal(map[string]any{
		"space":  sp.Name,
		"op":     "update",
		"path":   "项目任务.db.md",
		"record": rec.ID,
		"fields": map[string]any{"状态": "进行中"},
		"body":   "控制面更新后的正文",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.ctlDatabaseRecords(rawArgs); err != nil {
		t.Fatalf("ctlDatabaseRecords update failed: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !sidePeekHasText("进行中") || sidePeekHasText("已完成") {
		t.Fatalf("expected Side Peek status updated to 进行中 after control update, access=%v", tt.AccessAll())
	}
	if a.dbPeek.inlineEd == nil || !strings.Contains(a.dbPeek.inlineEd.Doc.PlainText(), "控制面更新后的正文") {
		t.Fatalf("expected Side Peek inlineEd body refreshed after control update, ed=%v", a.dbPeek.inlineEd)
	}

	// 5. Center Peek also updates live when status changes in the store.
	if err := tt.Click("居中弹窗"); err != nil {
		t.Fatalf("switch to Center Peek failed: %v", err)
	}
	tt.Frame()
	if !a.dbPeek.open || a.dbPeek.mode != dbview.OpenCenterPeek {
		t.Fatalf("expected Center Peek open, got %+v", a.dbPeek)
	}
	propsToggle, ok := tt.Find("页面属性")
	if !ok {
		t.Fatalf("missing 页面属性 in Center Peek, texts=%v", tt.Texts())
	}
	if affected, err := store.SetCell(rec.ID, "prop_status", database.TextValue("待办")); err != nil {
		t.Fatal(err)
	} else {
		a.syncDatabaseEditsToDocs(sp, a.doc, store, affected)
	}
	tt.Frame()
	tt.Frame()
	centerHasText := func(needle string) bool {
		for _, info := range tt.AccessAll() {
			if !info.Offscreen && info.Bounds.W > 0 && info.Bounds.X >= propsToggle.X && info.Bounds.Y > propsToggle.Y && strings.Contains(info.Name, needle) {
				return true
			}
		}
		return false
	}
	if !centerHasText("待办") || centerHasText("进行中") {
		t.Fatalf("expected Center Peek status updated live to 待办, access=%v", tt.AccessAll())
	}
}

func TestDatabaseHeaderTitleRenameSyncsSidebarAndHandlesConflicts(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1200, 760)
	sp := a.state.ActiveSpace()

	// Seed an existing database for conflict testing and a note linking to the new database.
	a.newDatabaseNamed("", "已存在")
	tt.Frame()

	a.newDatabase("")
	tt.Frame()
	if a.doc == nil || !a.doc.isDatabase() {
		t.Fatalf("expected new database opened, got %+v", a.doc)
	}
	origRel := a.doc.rel
	origTitle := vault.Title(origRel)

	if err := vault.Write(sp.Root, "索引.md", "# 索引\n\n参考 [["+origTitle+"]]\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	tt.Frame()

	// Full-page database header displays the active view indicator badge in the right pane.
	hasRightPaneText := func(needle string) bool {
		for _, info := range tt.AccessAll() {
			if !info.Offscreen && info.Bounds.W > 0 && info.Bounds.X > 260 && info.Name == needle {
				return true
			}
		}
		return false
	}
	clickRightPaneText := func(needle string) {
		t.Helper()
		for _, info := range tt.AccessAll() {
			if !info.Offscreen && info.Bounds.W > 0 && info.Bounds.X > 260 && info.Name == needle {
				tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
				return
			}
		}
		t.Fatalf("missing right-pane text %q, access=%v", needle, tt.AccessAll())
	}

	if !hasRightPaneText("表格视图") {
		t.Fatalf("expected active view badge 表格视图 in right-pane database header, access=%v", tt.AccessAll())
	}

	// 1. Editing the right-side header title and pressing Enter renames file, sidebar, title, and wikilinks.
	clickRightPaneText(origTitle)
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("灵感记录")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if a.doc.rel != "灵感记录.db.md" {
		t.Fatalf("expected doc rel 灵感记录.db.md after header rename, got %q", a.doc.rel)
	}
	if got := a.doc.dbView.Store.Database().Title; got != "灵感记录" {
		t.Fatalf("expected db.Title 灵感记录, got %q", got)
	}
	if !hasSidebarRow(a, "灵感记录.db.md") || hasSidebarRow(a, origRel) {
		t.Fatalf("expected sidebar updated to 灵感记录.db.md, rows=%+v", a.rows)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "灵感记录.db.md")); err != nil {
		t.Fatalf("expected renamed file on disk: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, origRel)); !os.IsNotExist(err) {
		t.Fatalf("expected old file %q removed, err=%v", origRel, err)
	}
	if raw, err := vault.Read(sp.Root, "灵感记录.db.md"); err != nil || !strings.Contains(raw, "# 灵感记录") {
		t.Fatalf("expected persisted db markdown title updated, err=%v raw=%q", err, raw)
	}
	if linkRaw, err := vault.Read(sp.Root, "索引.md"); err != nil || !strings.Contains(linkRaw, "[[灵感记录]]") {
		t.Fatalf("expected wikilink updated to [[灵感记录]], err=%v raw=%q", err, linkRaw)
	}

	// 2. Blurring the title input also commits the rename and syncs the sidebar.
	clickRightPaneText("灵感记录")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("灵感库")
	tt.ClickAt(ui.Point{X: 900, Y: 400})
	tt.Frame()

	if a.doc.rel != "灵感库.db.md" {
		t.Fatalf("expected doc rel 灵感库.db.md after blur commit, got %q", a.doc.rel)
	}
	if got := a.doc.dbView.Store.Database().Title; got != "灵感库" {
		t.Fatalf("expected db.Title 灵感库 after blur commit, got %q", got)
	}
	if !hasSidebarRow(a, "灵感库.db.md") {
		t.Fatalf("expected sidebar updated to 灵感库.db.md after blur commit")
	}

	// 3. Pressing Escape cancels without renaming or triggering a blur commit.
	clickRightPaneText("灵感库")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("不应保存")
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	if a.doc.rel != "灵感库.db.md" || a.doc.dbView.Store.Database().Title != "灵感库" {
		t.Fatalf("expected Escape to keep 灵感库.db.md, got rel=%q title=%q", a.doc.rel, a.doc.dbView.Store.Database().Title)
	}

	// 4. Conflicting target name notifies and keeps file, sidebar, and db.Title unchanged.
	a.notices = nil
	clickRightPaneText("灵感库")
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("已存在")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if a.doc.rel != "灵感库.db.md" {
		t.Fatalf("expected conflict to keep rel 灵感库.db.md, got %q", a.doc.rel)
	}
	if got := a.doc.dbView.Store.Database().Title; got != "灵感库" {
		t.Fatalf("expected conflict to keep db.Title 灵感库, got %q", got)
	}
	if !tt.HasText("重命名") {
		t.Fatalf("expected failure notification toast on conflict, texts=%v notices=%v", tt.Texts(), a.notices)
	}
}

// The records of a database go along when it, or the folder it is in, gets
// another name or place, wherever they are open: what is typed there is saved,
// and their versions and their order stay. So does a record that gets a name.
func TestRecordsFollowTheirDatabase(t *testing.T) {
	for _, shown := range []string{"split", "window", "side", "center", "pinned", "nowhere"} {
		for _, how := range []string{"title", "sidebar", "outside", "folder", "parent", "record"} {
			t.Run(shown+" "+how, func(t *testing.T) {
				a, tt := newTestApp(t)
				a.newWindow = func(title string, view func(), close func() bool) windowHandle {
					return &fakeWindow{title: title, view: view, close: close}
				}
				sp := a.state.ActiveSpace()
				from, to, b := "Tasks", "Plan", "b.md"
				_, dbRel := seedAppDatabase(t, a, from)
				switch how {
				case "folder":
					to = "Journal/Tasks"
				case "parent":
					from, to = "Work/Tasks", "Job/Tasks"
					if err := errors.Join(os.Mkdir(filepath.Join(sp.Root, "Work"), 0o755), os.Rename(filepath.Join(sp.Root, dbRel), filepath.Join(sp.Root, "Work", dbRel))); err != nil {
						t.Fatal(err)
					}
					dbRel = "Work/" + dbRel
				case "record":
					to, b = from, "renamed.md"
				}
				for _, name := range []string{"a", "b", "c"} {
					if err := vault.Write(sp.Root, from+"/"+name+".md", "# Task "+name+"\n\nText.\n"); err != nil {
						t.Fatal(err)
					}
				}
				if err := history.Record(sp.Root, from+"/b.md", "# An older one\n", time.Now().Add(-time.Hour), true); err != nil {
					t.Fatal(err)
				}
				a.refreshTree()
				var d *document
				if shown == "pinned" {
					a.togglePin(sp, from+"/b.md")
					a.open(from + "/b.md")
					d = a.doc
				}
				a.open(dbRel)
				tt.Frame()
				db, store := a.doc, a.doc.dbView.Store
				view := store.Database().Views[0].ID
				if err := store.SetManualOrder(view, []string{from + "/c.md", from + "/a.md", from + "/b.md"}); err != nil {
					t.Fatal(err)
				}

				switch shown {
				case "split":
					a.openSplit(sp, from+"/b.md", false, false)
					d = a.doc
					a.focusPane(0, true)
				case "window":
					a.openInWindow(sp, from+"/b.md")
					d = a.windows[0].doc
				case "side", "center":
					a.openRecordPeek(db, store, sp, store.RecordByPath(from+"/b.md"), map[string]string{"side": dbview.OpenSidePeek, "center": dbview.OpenCenterPeek}[shown])
					d = a.dbPeek.doc
				}
				tt.Frame()
				if a.doc != db || shown != "nowhere" && (d == nil || d.rel != from+"/b.md") {
					t.Fatalf("setup: %+v, %+v", a.doc, d)
				}

				rename := func(rel, name string) {
					a.startRename(rel)
					a.newName = name
					a.commitRename()
				}
				switch how {
				case "title":
					if err := a.renameDatabaseTitle(sp, db, "Plan"); err != nil {
						t.Fatal(err)
					}
				case "sidebar":
					rename(dbRel, "Plan")
				case "outside":
					// Another program renames the file, while something is not saved.
					if d != nil {
						d.ed.ReplaceText(nil, "Not saved. ")
					}
					if err := os.Rename(filepath.Join(sp.Root, dbRel), filepath.Join(sp.Root, "Plan.db.md")); err != nil {
						t.Fatal(err)
					}
					a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: dbRel, Path: "Plan.db.md"}})
					a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: from, Path: to}})
				case "folder":
					a.moveInto(dbRel, "Journal")
				case "parent":
					rename("Work", "Job")
				case "record":
					rename("Tasks/b.md", "renamed")
				}
				tt.Frame()
				tt.Frame()
				if db.rel != to+vault.ExtDatabase {
					t.Fatalf("the database is %s", db.rel)
				}
				if peek := shown == "side" || shown == "center"; peek != a.dbPeek.open || peek && (a.dbPeek.doc != d || a.dbPeek.recordID != to+"/"+b) {
					t.Errorf("the record does not show any more: %q", tt.Texts())
				}
				if d != nil {
					if d.rel != to+"/"+b {
						t.Errorf("the record is %s", d.rel)
					}
					end := d.ed.Len()
					d.ed.SetSelection(end, end)
					d.ed.ReplaceText(nil, " Written later.")
					if err := d.save(); err != nil {
						t.Errorf("the record is not saved: %v", err)
					}
					if text, err := vault.Read(sp.Root, to+"/"+b); err != nil || !strings.Contains(text, "Written later.") {
						t.Errorf("the file has %q, %v", text, err)
					}
				}
				if _, err := os.Stat(filepath.Join(sp.Root, from, "b.md")); !os.IsNotExist(err) {
					t.Errorf("there still is a file at the old place: %v", err)
				}
				kept, err := history.List(sp.Root, to+"/"+b)
				if err != nil || !slices.ContainsFunc(kept, func(v history.Version) bool {
					text, _ := history.Read(sp.Root, to+"/"+b, v)
					return text == "# An older one\n"
				}) {
					t.Errorf("the versions are %v, %v", kept, err)
				}
				var order []string
				for _, v := range db.dbView.Store.Database().Views {
					if v.ID == view {
						order = v.ManualOrder
					}
				}
				if want := []string{to + "/c.md", to + "/a.md", to + "/" + b}; !slices.Equal(order, want) {
					t.Errorf("the order is %q", order)
				}
				if err := db.save(); err != nil {
					t.Fatal(err)
				}
				if text, err := vault.Read(sp.Root, db.rel); err != nil || len(db.dbView.Store.Records()) != 3 || !strings.Contains(text, "Task a") {
					t.Errorf("the database has %d records, its file %q, %v", len(db.dbView.Store.Records()), text, err)
				}
			})
		}
	}
}

func TestDatabaseHeaderTitleDoesNotStealFocusFromSidePeek(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 760)
	sp := a.state.ActiveSpace()

	a.newDatabaseNamed("", "灵感记录")
	tt.Frame()
	if a.doc == nil || !a.doc.isDatabase() {
		t.Fatalf("expected database opened, got %+v", a.doc)
	}
	rec, err := a.doc.dbView.Store.CreateRecord("123", nil, "")
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}
	a.syncDatabaseEditsToDocs(sp, a.doc, a.doc.dbView.Store, []string{rec.Path})
	tt.Frame()

	// Open the backing record in Side Peek.
	a.openRecordPeek(a.doc, a.doc.dbView.Store, sp, rec, dbview.OpenSidePeek)
	tt.Frame()
	if !a.dbPeek.open || a.dbPeek.doc == nil || a.dbPeek.doc.ed == nil {
		t.Fatalf("expected Side Peek backing doc opened, got %+v", a.dbPeek)
	}

	// Simulate the user clicking the database title without pressing Enter, then moving into the Side Peek editor.
	for _, info := range tt.AccessAll() {
		if !info.Offscreen && info.Bounds.W > 0 && info.Bounds.X > 260 && info.Bounds.X < 650 && info.Name == "灵感记录" {
			tt.ClickAt(ui.Point{X: info.Bounds.X + info.Bounds.W/2, Y: info.Bounds.Y + info.Bounds.H/2})
			break
		}
	}
	tt.Frame()
	if !a.doc.dbView.EditingTitle.Peek() {
		t.Fatalf("expected EditingTitle true after clicking database title")
	}

	// Focus the Side Peek editor: title input must blur-commit and exit editing.
	a.dbPeek.doc.ed.Focus()
	tt.Frame()
	if a.doc.dbView.EditingTitle.Peek() {
		t.Fatalf("expected database title input to exit editing on blur")
	}

	// Even if EditingTitle were somehow true without TitleFocusPending, a store revision rebuild must NOT steal focus.
	a.doc.dbView.EditingTitle.Set(true)
	a.doc.dbView.TitleDraft = "灵感记录"
	a.doc.dbView.TitleFocusPending = false
	a.dbPeek.doc.ed.Focus()
	tt.Frame()

	// Type in Side Peek body, press Enter (triggers syncPeekBodyEdits -> store.Refresh -> DynamicOn rebuild), and type more.
	tt.Type("第一行")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Frame()
	tt.Type("第二行")
	tt.Frame()

	if got := a.doc.dbView.Store.Database().Title; got != "灵感记录" {
		t.Fatalf("expected database title untouched, got %q", got)
	}
	if body := a.dbPeek.doc.ed.Doc.PlainText(); !strings.Contains(body, "第一行") || !strings.Contains(body, "第二行") {
		t.Fatalf("expected both lines typed into Side Peek body without focus theft, got %q", body)
	}
}

func TestDatabaseSidePeekTypingKeepsLeftViewPixelStable(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 760)
	sp := a.state.ActiveSpace()

	a.newDatabaseNamed("", "开发进度管理")
	tt.Frame()
	if a.doc == nil || !a.doc.isDatabase() {
		t.Fatalf("expected database opened, got %+v", a.doc)
	}
	st := a.doc.dbView.Store
	db := st.Database()
	boardView := dbview.NewViewConfig(database.ViewBoard, "看板", db)
	if err := st.AddView(boardView, true); err != nil {
		t.Fatalf("AddView(board): %v", err)
	}
	galleryView := dbview.NewViewConfig(database.ViewGallery, "画廊", db)
	galleryView.Gallery = &database.GalleryViewConfig{CardSize: "medium", CoverSource: "cover", ShowIcon: true}
	if err := st.AddView(galleryView, false); err != nil {
		t.Fatalf("AddView(gallery): %v", err)
	}
	calDayView := dbview.NewViewConfig(database.ViewCalendar, "日历日", db)
	calDayView.Calendar = &database.CalendarViewConfig{Mode: "day"}
	if err := st.AddView(calDayView, false); err != nil {
		t.Fatalf("AddView(calendar day): %v", err)
	}
	timelineView := dbview.NewViewConfig(database.ViewTimeline, "时间轴", db)
	if err := st.AddView(timelineView, false); err != nil {
		t.Fatalf("AddView(timeline): %v", err)
	}
	initial := map[string]database.Value{}
	if boardView.Group != nil {
		if gp, idx := db.PropertyByID(boardView.Group.PropertyID); idx >= 0 && len(gp.Options) > 0 {
			initial[gp.ID] = database.TextValue(gp.Options[0].Name)
		}
	}
	rec, err := st.CreateRecord("UI功能优化列表", initial, "1. 初始内容")
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}
	// Give the record a real PNG cover so Gallery's "cover" mode renders the cover image
	// instead of falling back to live body excerpt text.
	var coverBuf bytes.Buffer
	coverImg := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			coverImg.SetRGBA(x, y, color.RGBA{R: 72, G: 132, B: 224, A: 255})
		}
	}
	if err := png.Encode(&coverBuf, coverImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	coverDir := filepath.Dir(filepath.Join(sp.Root, filepath.FromSlash(rec.Path)))
	if err := os.WriteFile(filepath.Join(coverDir, "cover.png"), coverBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("WriteFile cover.png: %v", err)
	}
	rawRec, err := vault.Read(sp.Root, rec.Path)
	if err != nil {
		t.Fatalf("vault.Read record: %v", err)
	}
	withCover := strings.Replace(rawRec, "---\n", "---\ncover: cover.png\n", 1)
	if withCover == rawRec {
		withCover = "---\ncover: cover.png\n---\n\n" + rawRec
	}
	if err := vault.Write(sp.Root, rec.Path, withCover); err != nil {
		t.Fatalf("Write record with cover: %v", err)
	}
	a.refreshOpenDatabases(sp.ID)
	if got := st.Record(rec.ID); got == nil || got.Cover != "cover.png" {
		t.Fatalf("expected refreshed record cover=cover.png, got %+v", got)
	}
	tt.Frame()

	// Open the record in Side Peek and settle past any initial mount animations.
	a.openRecordPeek(a.doc, st, sp, rec, dbview.OpenSidePeek)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	if !a.dbPeek.open || a.dbPeek.doc == nil || a.dbPeek.doc.ed == nil {
		t.Fatalf("expected Side Peek doc open, got %+v", a.dbPeek)
	}

	// Capture the entire left database pane region (including right-edge vertical & bottom-edge horizontal scrollbars).
	// Sidebar is ~230px wide; Side Peek is ~500px on the right of 1280px.
	sampleRect := func(img *image.RGBA) (x0, y0, x1, y1 int) {
		b := img.Bounds()
		return min(b.Max.X, 245), min(b.Max.Y, 110), min(b.Max.X, 765), min(b.Max.Y, 755)
	}
	diffRegion := func(img1, img2 *image.RGBA) (int, image.Rectangle) {
		x0, y0, x1, y1 := sampleRect(img1)
		diff := 0
		minX, minY, maxX, maxY := x1, y1, x0, y0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if img1.RGBAAt(x, y) != img2.RGBAAt(x, y) {
					diff++
					if x < minX {
						minX = x
					}
					if y < minY {
						minY = y
					}
					if x+1 > maxX {
						maxX = x + 1
					}
					if y+1 > maxY {
						maxY = y + 1
					}
				}
			}
		}
		if diff == 0 {
			return 0, image.Rectangle{}
		}
		return diff, image.Rect(minX, minY, maxX, maxY)
	}

	verifyTypingStable := func(viewLabel, viewID, input string) {
		t.Helper()
		a.doc.dbView.SetActiveView(viewID)
		tt.Frame()
		tt.Advance(2500 * time.Millisecond)
		tt.Frame()
		tt.Frame()

		a.dbPeek.doc.ed.Focus()
		a.dbPeek.doc.ed.Engine.SetSelection(1<<20, 1<<20)
		tt.Frame()
		before := tt.Image()
		revBefore := st.Revision()

		// Type in Side Peek body: this triggers syncPeekBodyEdits -> store.Refresh -> revision bump.
		tt.Type(input)
		// Check frame 1 immediately (catches 1-frame size==0 layout flashes and native scrollbar flashes).
		tt.Frame()
		frame1 := tt.Image()
		// Check frame 2 at 16ms (catches replayed Enter animations and scrollbar flash on frame 2).
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		frame2 := tt.Image()

		if st.Revision() == revBefore {
			t.Fatalf("%s: expected typing in Side Peek body to refresh store revision (stayed %d)", viewLabel, revBefore)
		}
		cur := st.Record(rec.ID)
		if cur == nil || cur.Title != "UI功能优化列表" {
			t.Fatalf("%s: expected body typing to keep record title intact, got %+v", viewLabel, cur)
		}
		if !strings.Contains(cur.Excerpt, input) {
			t.Fatalf("%s: expected typed text %q in record excerpt, got %q", viewLabel, input, cur.Excerpt)
		}
		if changed, rect := diffRegion(before, frame1); changed != 0 {
			t.Fatalf("%s: left database view flashed on frame 1 while typing in Side Peek: %d pixels changed in %v (title=%q cover=%q excerpt=%q)", viewLabel, changed, rect, cur.Title, cur.Cover, cur.Excerpt)
		}
		if changed, rect := diffRegion(before, frame2); changed != 0 {
			t.Fatalf("%s: left database view jumped/flashed on frame 2 while typing in Side Peek: %d pixels changed in %v", viewLabel, changed, rect)
		}
	}

	verifyTypingStable("board", boardView.ID, "看板稳定")
	verifyTypingStable("gallery", galleryView.ID, "画廊稳定")
	verifyTypingStable("calendar_day", calDayView.ID, "日历稳定")
	verifyTypingStable("timeline", timelineView.ID, "时间轴稳")

	// Creating a new record must also update the top-right record count badge immediately.
	if !tt.HasText("1 条记录") {
		t.Fatalf("expected top-right badge '1 条记录', texts=%v", tt.Texts())
	}
	rec2, err := st.CreateRecord("第二条记录", nil, "")
	if err != nil {
		t.Fatalf("CreateRecord(2): %v", err)
	}
	a.syncDatabaseEditsToDocs(sp, a.doc, st, []string{rec2.Path})
	tt.Frame()
	tt.Frame()
	if !tt.HasText("2 条记录") {
		t.Fatalf("expected top-right badge to update to '2 条记录', texts=%v", tt.Texts())
	}
}

// A database that a page shows is changed there just after the sync has written
// its file, which ArcMD has not heard of yet. The file stays as the sync wrote
// it, and what the page shows next, and changes, is that.
func TestDatabaseInAPageKeepsWhatTheSyncWrote(t *testing.T) {
	for how, storeOf := range map[string]func(a *App) *database.Store{
		"embedded": func(a *App) *database.Store {
			st, _, _, err := a.loadDatabaseFor(a.doc, "Tasks.db.md")
			if err != nil {
				t.Fatal(err)
			}
			return st
		},
		"properties": func(a *App) *database.Store {
			st, _, _ := a.owningDatabaseFor(a.doc)
			return st
		},
	} {
		t.Run(how, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			_, dbRel := seedAppDatabase(t, a, "Tasks")
			if err := vault.Write(sp.Root, "Tasks/a.md", "# A\n"); err != nil {
				t.Fatal(err)
			}
			a.refreshTree()
			a.open("Tasks/a.md")
			tt.Frame()
			add := func(name string) {
				t.Helper()
				st := storeOf(a)
				if err := st.AddProperty(database.Property{ID: "prop_" + name, Key: name, Name: name, Type: database.PropText}); err != nil {
					t.Fatal(err)
				}
				a.syncDatabaseEditsToDocs(sp, nil, st, nil)
			}
			read := func() string {
				t.Helper()
				text, err := vault.Read(sp.Root, dbRel)
				if err != nil {
					t.Fatal(err)
				}
				return text
			}

			add("first")
			synced := strings.Replace(read(), `"title": "Tasks"`, `"title": "Synced"`, 1)
			if !strings.Contains(synced, `"name": "first"`) || !strings.Contains(synced, "Synced") || len(a.notices) != 0 {
				t.Fatalf("setup: %q, %v", synced, a.notices)
			}
			if err := vault.Write(sp.Root, dbRel, synced); err != nil {
				t.Fatal(err)
			}
			add("second")
			if now := read(); now != synced || len(a.notices) != 1 {
				t.Fatalf("the file has %q, notices %v", now, a.notices)
			}
			add("third")
			add("fourth")
			if now := read(); !strings.Contains(now, "Synced") || !strings.Contains(now, `"name": "third"`) || !strings.Contains(now, `"name": "fourth"`) || len(a.notices) != 1 {
				t.Fatalf("the file has %q, notices %v", now, a.notices)
			}
		})
	}
}

// A relation has the other database, which is not open, link back. The sync
// may write that one at the same moment.
func TestLinkBackTakesTurns(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	for i := range 8 {
		db := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceInline})
		db.Properties = append(db.Properties, database.Property{ID: "p_plan", Key: "plan", Name: "Plan", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Plan.db.md", SyncedPropID: "p_tasks"}})
		db.InlineRows = []*database.Record{{ID: "r1", Title: "One"}}
		was, err := database.EncodeDatabaseMarkdown(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		synced := strings.Replace(was, `"title": "Tasks"`, `"title": "Synced"`, 1)
		if err := vault.Write(sp.Root, "Tasks.db.md", was); err != nil {
			t.Fatal(err)
		}
		host := &appRelationHost{app: a, sp: sp}
		turn := fsutil.Exclusive()
		linked := make(chan error, 1)
		go func() {
			_, err := host.SyncExternalRelation(sp.Root, "Tasks.db.md", "p_plan", database.RelationDelta{Source: "Plan/a.md", Add: []string{"One"}})
			linked <- err
		}()
		err = vault.Write(sp.Root, "Tasks.db.md", synced)
		turn()
		if err := errors.Join(err, <-linked); err != nil {
			t.Fatal(err)
		}
		if text, err := vault.Read(sp.Root, "Tasks.db.md"); err != nil || !strings.Contains(text, "Synced") || !strings.Contains(text, "Plan/a.md") {
			t.Fatalf("round %d: the file has %q, %v", i, text, err)
		}
	}
}

// Columns that two devices add to one database merge, whatever the language of
// their names is.
func TestColumnsAddedOnTwoDevices(t *testing.T) {
	for _, names := range [][2]string{{"Owner", "Due"}, {"负责人", "截止日期"}, {"Q4 负责人", "Q4 截止日期"}} {
		t.Run(names[0], func(t *testing.T) {
			base := encodedDatabase(t, "", database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder}))
			var sides [2]string
			for i, name := range names {
				a, tt := newTestApp(t)
				tt.Resize(1600, 900)
				sp := a.state.ActiveSpace()
				writeSpaceFiles(t, sp, map[string]string{"Tasks.db.md": base})
				a.refreshTree()
				a.open("Tasks.db.md")
				settle(tt)
				if err := tt.Click("新建属性"); err != nil {
					t.Fatal(err)
				}
				settle(tt)
				tt.Type(name)
				if err := tt.Click("创建"); err != nil {
					t.Fatal(err)
				}
				settle(tt)
				if !a.flush() {
					t.Fatalf("not saved: %v", a.notices)
				}
				sides[i] = spaceFiles(t, sp)["Tasks.db.md"]
			}
			_, local, remote, ok := database.MergeTexts(base, sides[0], sides[1])
			if !ok {
				t.Fatal("one side has to be taken whole")
			}
			for _, side := range []string{local, remote} {
				for _, name := range names {
					if !strings.Contains(side, `"name": "`+name+`"`) {
						t.Errorf("%s is missing", name)
					}
				}
			}
		})
	}
}

// Undoing and redoing a change of a two-way relation changes both databases,
// from either of them, also when what is linked has another name by then.
func TestUndoOfATwoWayRelation(t *testing.T) {
	for _, linked := range []bool{false, true} {
		for _, how := range []string{"closed", "open", "undone in the other", "renamed"} {
			t.Run(how+map[bool]string{false: " made", true: " removed"}[linked], func(t *testing.T) {
				a, tt := newTestApp(t)
				tt.Resize(2400, 900)
				sp := a.state.ActiveSpace()
				tasks := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
				goals := database.NewDefault("Goals", database.SourceConfig{Type: database.SourceFolder})
				tasks.Properties = append(tasks.Properties, database.Property{ID: "p_goals", Key: "goals", Name: "Goals", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Goals.db.md", SyncedPropID: "p_tasks"}})
				goals.Properties = append(goals.Properties, database.Property{ID: "p_tasks", Key: "tasks", Name: "Tasks", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Tasks.db.md", SyncedPropID: "p_goals"}})
				task, goal := "# Task\n", "---\ntasks:\n  - \"[[Tasks/other]]\"\n---\n\n# Goal\n"
				if linked {
					task, goal = "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# Task\n", "---\ntasks:\n  - \"[[Tasks/other]]\"\n  - \"[[Tasks/t]]\"\n---\n\n# Goal\n"
				}
				writeSpaceFiles(t, sp, map[string]string{
					"Tasks.db.md":    encodedDatabase(t, "", tasks),
					"Goals.db.md":    encodedDatabase(t, "", goals),
					"Tasks/t.md":     task,
					"Tasks/other.md": "---\ngoals:\n  - \"[[Goals/g]]\"\n---\n\n# Other\n",
					"Goals/g.md":     goal,
				})
				a.refreshTree()
				a.open("Tasks.db.md")
				settle(tt)
				db := a.doc
				if how == "open" || how == "undone in the other" {
					a.openSplit(sp, "Goals.db.md", false, false)
					settle(tt)
				}
				name := "Goals/g"
				check := func(when string, want bool) {
					t.Helper()
					settle(tt)
					if !a.flush() {
						t.Fatalf("not saved: %v", a.notices)
					}
					files := spaceFiles(t, sp)
					if there, back := strings.Contains(files["Tasks/t.md"], "[["+name+"]]"), strings.Contains(files[name+".md"], "[[Tasks/t]]"); there != want || back != want {
						t.Fatalf("%s: linked %v, back %v, want %v", when, there, back, want)
					}
					if !strings.Contains(files[name+".md"], "[[Tasks/other]]") {
						t.Fatalf("%s: another link is gone: %q", when, files[name+".md"])
					}
				}
				value := database.ListValue(name)
				if linked {
					value = database.EmptyValue()
				}
				affected, err := db.dbView.Store.SetCell("Tasks/t.md", "p_goals", value)
				if err != nil {
					t.Fatal(err)
				}
				a.syncDatabaseEditsToDocs(sp, db, db.dbView.Store, affected)
				check("changed", !linked)
				if how == "renamed" {
					renameInList(a, "Goals/g.md", "new")
					name = "Goals/new"
					check("renamed", !linked)
				}
				if how == "undone in the other" {
					db = a.residentDocument(sp.ID, "Goals.db.md")
				}
				if a.split != nil {
					a.activateDocument(db)
				}
				settle(tt)
				db.dbView.Focus()
				tt.Frame()
				for range 2 {
					tt.Key(ui.Cmd, ui.KeyZ)
					check("undone", linked)
					tt.Key(ui.Cmd|ui.Shift, ui.KeyZ)
					check("done again", !linked)
				}
			})
		}
	}
}

// What the user has just written into the page of a record stays when they
// change a cell of that record in the database beside it.
func TestCellKeepsTheRestOfAnOpenPage(t *testing.T) {
	const rel = "Tasks/b.md"
	for name, noAutosave := range map[string]bool{"autosave": false, "no autosave": true} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.Resize(2400, 900)
			a.prefs.NoAutosave = noAutosave
			sp := a.state.ActiveSpace()
			_, dbRel := seedAppDatabase(t, a, "Tasks")
			writeSpaceFiles(t, sp, map[string]string{rel: otherTask})
			a.refreshTree()
			a.open(dbRel)
			settle(tt)
			a.openSplit(sp, rel, false, false)
			settle(tt)
			page := a.residentDocument(sp.ID, rel)
			row, ok := tt.Find("Beta")
			if !ok || page == nil {
				t.Fatal("the database and the page are not open")
			}

			page.ed.Focus()
			page.ed.Engine.SetFrontmatter(strings.Replace(page.ed.Doc.Frontmatter, "score: 7", "score: 8", 1))
			title := page.ed.Doc.Blocks[0]
			page.ed.Engine.ReplaceBlockRuns(title.ID, []model.Run{{Text: "Beta, written"}}, page.ed.Engine.Anchor, page.ed.Engine.Caret, page.ed.Engine.Typing, page.ed.Engine.Explicit)
			for _, el := range tt.AccessAll() {
				if el.Role == ui.RoleCheckBox && el.Bounds.Y < row.Y+row.H && el.Bounds.Y+el.Bounds.H > row.Y {
					tt.ClickAt(el.Bounds.Center())
					break
				}
			}
			settle(tt)
			if !a.flush() {
				t.Fatal("not saved")
			}
			text, err := vault.Read(sp.Root, rel)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"done: true", "score: 8", "# Beta, written"} {
				if !strings.Contains(text, want) || !strings.Contains(page.text(), want) {
					t.Errorf("%q is missing in\n%s\nor in\n%s", want, text, page.text())
				}
			}
			if !tt.HasText("Beta, written") {
				t.Errorf("the table does not show the new title: %v", tt.Texts())
			}
		})
	}
}

// cellIn changes a value of the record called title in the open database db, as
// its table does.
func cellIn(t *testing.T, a *App, tt *ui.Tester, db *document, title, prop string, v database.Value) {
	t.Helper()
	store := db.dbView.Store
	i := slices.IndexFunc(store.Records(), func(r *database.Record) bool { return r.Title == title })
	if i < 0 {
		t.Fatalf("no record %q", title)
	}
	affected, err := store.SetCell(store.Records()[i].ID, prop, v)
	if err != nil {
		t.Fatal(err)
	}
	a.syncDatabaseEditsToDocs(db.space, db, store, affected)
	saveSettle(tt)
}

// The page of a record can show as Markdown source. A cell and the title of
// that record, changed in the database beside it, reach what the page shows
// and saves, and nothing written there is lost.
func TestCellReachesAPageShownAsSource(t *testing.T) {
	const rel = "Tasks/b.md"
	for _, name := range []string{"untouched", "written and saved", "written, not saved", "written in the preview"} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.Resize(2400, 900)
			sp := a.state.ActiveSpace()
			_, dbRel := seedAppDatabase(t, a, "Tasks")
			writeSpaceFiles(t, sp, map[string]string{rel: otherTask})
			a.refreshTree()
			a.open(dbRel)
			settle(tt)
			db := a.doc
			a.openSplit(sp, rel, false, false)
			settle(tt)
			page := a.doc
			a.toggleSource()
			settle(tt)
			if page.rel != rel || !page.source {
				t.Fatalf("%s is open, source: %v", page.rel, page.source)
			}
			wants := []string{"score: 100", "# Gamma"}
			switch name {
			case "written, not saved":
				a.prefs.NoAutosave = true
				fallthrough
			case "written and saved":
				writeInSource(a, tt, page.preview+"\n*  Written  here.\n")
				wants = append(wants, "*  Written  here.")
			case "written in the preview":
				a.toggleSourceSplit(page)
				settle(tt)
				page.sourcePreviewEd.Engine.InsertAt(1, model.NewBlock("paragraph", "Written here."))
				page.sourcePreviewEd.OnChange()
				saveSettle(tt)
				wants = append(wants, "Written here.")
			}

			cellIn(t, a, tt, db, "Beta", "prop_score", database.NumberValue(100))
			cellIn(t, a, tt, db, "Beta", "prop_title", database.TextValue("Gamma"))
			if !a.flush() {
				t.Fatalf("not saved: %v", a.notices)
			}
			check := func(when string) {
				t.Helper()
				text, err := vault.Read(sp.Root, rel)
				if err != nil {
					t.Fatal(err)
				}
				for _, want := range wants {
					if !strings.Contains(text, want) || !strings.Contains(page.text(), want) {
						t.Errorf("%s: %q is missing in\n%s\nor in\n%s", when, want, text, page.text())
					}
				}
			}
			check("as source")
			a.toggleSource()
			saveSettle(tt)
			check("as rich text")
			if page.dirty() {
				t.Error("there is still something to save")
			}
		})
	}
}

// The title of a record, changed in the table, reaches its page the same way
// whether that is open or not, and whatever it begins with.
func TestTitleCellReachesTheOpenPage(t *testing.T) {
	const rel = "Tasks/a.md"
	for name, text := range map[string]string{
		"heading first":         "---\nscore: 1\n---\n\n# Old\n\nText.\n",
		"no heading":            "---\nscore: 1\n---\n\nText.\n",
		"nothing":               "",
		"heading after text":    "Text.\n\n# Old\n\nMore.\n",
		"second level first":    "## Part\n\nText.\n\n# Old\n",
		"no first level":        "## Part\n\nText.\n",
		"empty heading, second": "Text.\n\n# \n\nMore.\n",
	} {
		for _, title := range []string{"New", "a"} {
			t.Run(name+" "+title, func(t *testing.T) {
				var files []string
				for _, open := range []bool{false, true} {
					a, tt := newTestApp(t)
					tt.Resize(2400, 900)
					sp := a.state.ActiveSpace()
					_, dbRel := seedAppDatabase(t, a, "Tasks")
					writeSpaceFiles(t, sp, map[string]string{rel: text})
					a.refreshTree()
					a.open(dbRel)
					settle(tt)
					db := a.doc
					if open {
						a.openSplit(sp, rel, false, false)
						settle(tt)
						a.doc.ed.SetSelection(a.doc.ed.Len(), a.doc.ed.Len())
					}
					cellIn(t, a, tt, db, db.dbView.Store.RecordByPath(rel).Title, "prop_title", database.TextValue(title))
					if page := a.doc; open && text != "" && page.ed.Engine.Caret != page.ed.Len() {
						t.Errorf("the caret went from the end to %d of %d", page.ed.Engine.Caret, page.ed.Len())
					}
					file, err := vault.Read(sp.Root, rel)
					if err != nil {
						t.Fatal(err)
					}
					read, err := database.Open(sp.Root, dbRel, nil)
					if err != nil {
						t.Fatal(err)
					}
					if got, shown := read.Records()[0].Title, db.dbView.Store.Records()[0].Title; got != title || shown != title {
						t.Errorf("open %v: the file is titled %q, the table shows %q: %q", open, got, shown, file)
					}
					files = append(files, strings.TrimSpace(file))
				}
				if files[0] != files[1] {
					t.Errorf("the closed page has %q, the open one %q", files[0], files[1])
				}
			})
		}
	}
}

// Whatever writes the file of a database leaves there what others wrote into
// it: YAML of their own, a note under the heading, a chapter under the table.
func TestDatabaseFileKeepsWhatOthersWrote(t *testing.T) {
	const (
		rel  = "Tasks.db.md"
		page = "Tasks/a.md"
	)
	by := func(text, who string) string {
		return "---\naliases: [" + who + "]\n---\n\n" + strings.Replace(text, "\n\n", "\n\nNoted by "+who+".\n\n", 1) + "\n## Below\n\nWritten by " + who + ".\n"
	}
	add := func(t *testing.T, a *App, st *database.Store) {
		t.Helper()
		if err := st.AddProperty(database.Property{ID: "p_new", Key: "new", Name: "New", Type: database.PropText}); err != nil {
			t.Fatal(err)
		}
		a.syncDatabaseEditsToDocs(a.state.ActiveSpace(), nil, st, nil)
	}
	for name, change := range map[string]func(t *testing.T, a *App, tt *ui.Tester) (rel, who string){
		"open": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			a.open(rel)
			add(t, a, a.doc.dbView.Store)
			if err := a.doc.write(false); err != nil {
				t.Fatal(err)
			}
			return rel, "Mia"
		},
		"autosave": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			a.open(rel)
			tt.Frame()
			add(t, a, a.doc.dbView.Store)
			d := a.doc
			d.startAsyncDatabaseAutosave(func(func()) {})
			d.waitAsyncSave()
			return rel, "Mia"
		},
		"embedded": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			a.open(page)
			st, _, _, err := a.loadDatabaseFor(a.doc, rel)
			if err != nil {
				t.Fatal(err)
			}
			add(t, a, st)
			return rel, "Mia"
		},
		"of a page": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			a.open(page)
			st, _, _ := a.owningDatabaseFor(a.doc)
			add(t, a, st)
			return rel, "Mia"
		},
		"relation": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			host := &appRelationHost{app: a, sp: a.state.ActiveSpace()}
			if _, err := host.SyncExternalRelation(a.state.ActiveSpace().Root, rel, "p_plan", database.RelationDelta{Source: "Plan/a", Add: []string{"Record a"}}); err != nil {
				t.Fatal(err)
			}
			return rel, "Mia"
		},
		"command": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			if _, err := a.ctlDatabaseRecords([]byte(`{"path":"Tasks.db.md","op":"update","record":"Record a","title":"Renamed"}`)); err != nil {
				t.Fatal(err)
			}
			return rel, "Mia"
		},
		"moved": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			a.moveInto(rel, "Journal")
			return "Journal/" + rel, "Mia"
		},
		"merged": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			a.open(rel)
			if err := a.doc.saveMerged(strings.ReplaceAll(a.doc.diskText, "Mia", "Both")); err != nil {
				t.Fatal(err)
			}
			return rel, "Both"
		},
		"restored": func(t *testing.T, a *App, tt *ui.Tester) (string, string) {
			a.open(rel)
			d := a.doc
			d.recordVersion(strings.ReplaceAll(d.diskText, "Mia", "Ann"))
			a.openVersions()
			for i := range a.versions.versions {
				if a.selectVersion(i); strings.Contains(a.versions.dbText, "Ann") {
					a.restoreVersion()
					return rel, "Ann"
				}
			}
			t.Fatal("no version of Ann")
			return "", ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			db, _ := seedAppDatabase(t, a, "Tasks")
			db.Properties = append(db.Properties, database.Property{ID: "p_plan", Key: "plan", Name: "Plan", Type: database.PropRelation, Relation: &database.RelationConfig{TargetDB: "Plan.db.md"}})
			writeSpaceFiles(t, sp, map[string]string{rel: by(encodedDatabase(t, "", db), "Mia"), page: "# Record a\n"})
			a.refreshTree()
			rel, who := change(t, a, tt)
			text, err := vault.Read(sp.Root, rel)
			if err != nil {
				t.Fatal(err)
			}
			now, err := database.DecodeDatabaseMarkdown(text)
			if err != nil {
				t.Fatal(err)
			}
			if want := by("# Tasks\n\n", who); !strings.HasPrefix(text, want[:strings.Index(want, "\n## Below")]) || !strings.HasSuffix(text, want[strings.Index(want, "\n## Below"):]) {
				t.Errorf("the file has\n%s", text)
			}
			if strings.Count(text, "Noted by") != 1 || !strings.Contains(database.SnapshotMarkdown(text), "| ") || now.Title != "Tasks" {
				t.Errorf("the file has\n%s", text)
			}
		})
	}
}

// unwritable has nobody write a file until the function it returns is called.
func unwritable(t *testing.T, full string) (writable func()) {
	t.Helper()
	mode := func(dir, file os.FileMode) {
		if err := errors.Join(os.Chmod(filepath.Dir(full), dir), os.Chmod(full, file)); err != nil {
			t.Fatal(err)
		}
	}
	mode(0o555, 0o444)
	writable = func() { mode(0o755, 0o644) }
	t.Cleanup(writable)
	if f, err := os.OpenFile(full, os.O_WRONLY, 0); err == nil {
		f.Close()
		t.Skip("this user can write every file")
	}
	return writable
}

// pageWithDatabase shows a page with a table of two rows that are in the file
// of their database, Work/Tasks.db.md, which has another view, too.
func pageWithDatabase(t *testing.T) (*App, *ui.Tester, *space.Space) {
	t.Helper()
	a, tt := newTestApp(t)
	tt.Resize(1600, 1400)
	sp := a.state.ActiveSpace()
	db := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceInline})
	db.InlineRows = []*database.Record{{ID: "r1", Title: "one"}, {ID: "r2", Title: "two"}}
	other := db.Views[0]
	other.ID, other.Name = "other", "Other"
	db.Views = append(db.Views, other)
	writeSpaceFiles(t, sp, map[string]string{
		"Work/Tasks.db.md": encodedDatabase(t, "Work", db),
		"Page.md":          "# Page\n" + databaseEmbed("Work/Tasks.db.md"),
		"Other.md":         "# Other\n",
	})
	a.refreshTree()
	a.open("Page.md")
	settle(tt)
	return a, tt, sp
}

// enterOnPage gives a row on the page another title, and returns the store
// that the page shows and what the user is told.
func enterOnPage(t *testing.T, a *App, tt *ui.Tester, id, title string) (*database.Store, []string) {
	t.Helper()
	st, opts, _, err := a.loadDatabaseFor(a.doc, "Work/Tasks.db.md")
	if err != nil {
		t.Fatal(err)
	}
	affected, err := st.SetCell(id, st.Database().TitleProperty().ID, database.TextValue(title))
	if err != nil {
		t.Fatal(err)
	}
	a.notices = nil
	opts.OnChanged(affected)
	told := slices.Clone(a.notices)
	settle(tt)
	return st, told
}

func rowTitles(t *testing.T, sp *space.Space) string {
	t.Helper()
	var out []string
	for _, r := range readDatabase(t, sp, "Work/Tasks.db.md").InlineRows {
		out = append(out, r.Title)
	}
	return strings.Join(out, ", ")
}

// A change on a page to a database whose file cannot be written is not lost:
// the user is told, the page keeps it, nobody can quit without it, and it is
// written once that works.
func TestDatabaseOnAPageThatCannotBeWritten(t *testing.T) {
	const notSaved = "保存 Tasks 失败"
	for _, autosave := range []bool{true, false} {
		t.Run(fmt.Sprintf("autosave %v", autosave), func(t *testing.T) {
			a, tt, sp := pageWithDatabase(t)
			if !autosave {
				a.toggleAutosave()
			}
			writable := unwritable(t, filepath.Join(sp.Root, "Work", "Tasks.db.md"))

			st, told := enterOnPage(t, a, tt, "r1", "first")
			if len(told) != 1 || !strings.Contains(told[0], notSaved) {
				t.Errorf("told %q", told)
			}
			if !tt.HasText("first") {
				t.Error("the page does not show the change")
			}
			again, told := enterOnPage(t, a, tt, "r2", "second")
			if again != st || len(told) != 1 || !strings.Contains(told[0], notSaved) {
				t.Errorf("the same store %v, told %q", again == st, told)
			}
			a.invalidatePageDBCache("")
			settle(tt)
			if !tt.HasText("first") || !tt.HasText("second") {
				t.Error("the page lost the changes")
			}
			if !autosave {
				a.open("Other.md")
				settle(tt)
			}
			if a.closeMain(nil, "linux") {
				t.Error("ArcMD quits without the changes")
			}
			a.unsaved = unsavedPrompt{}
			if got := rowTitles(t, sp); got != "one, two" {
				t.Fatalf("the file has %s", got)
			}

			writable()
			if !a.flush() {
				t.Fatalf("not saved: %q", a.notices)
			}
			if got := rowTitles(t, sp); got != "first, second" {
				t.Errorf("the file has %s", got)
			}
			settle(tt)
			a.open("Page.md")
			settle(tt)
			if _, told := enterOnPage(t, a, tt, "r1", "third"); len(told) > 0 || rowTitles(t, sp) != "third, second" {
				t.Errorf("the file has %s, told %q", rowTitles(t, sp), told)
			}
		})
	}
}

// Once the file can be written again, the next change on the page writes all,
// and the page goes on with the same steps to undo.
func TestDatabaseOnAPageThatCanBeWrittenAgain(t *testing.T) {
	a, tt, sp := pageWithDatabase(t)
	a.toggleAutosave() // so nothing but the change writes
	writable := unwritable(t, filepath.Join(sp.Root, "Work", "Tasks.db.md"))
	st, told := enterOnPage(t, a, tt, "r1", "first")
	if len(told) != 1 || !a.residentDocument(sp.ID, "Work/Tasks.db.md").hasUnsavedChanges() {
		t.Errorf("told %q", told)
	}
	writable()
	again, told := enterOnPage(t, a, tt, "r2", "second")
	if got := rowTitles(t, sp); got != "first, second" || again != st || len(told) > 0 {
		t.Errorf("the file has %s, the same store %v, told %q", got, again == st, told)
	}
	if a.residentDocument(sp.ID, "Work/Tasks.db.md") != nil {
		t.Error("the database is still open")
	}
	now, opts, _, err := a.loadDatabaseFor(a.doc, "Work/Tasks.db.md")
	if err != nil {
		t.Fatal(err)
	}
	affected, ok := now.Undo()
	if now != st || !ok {
		t.Fatal("the steps to undo are gone")
	}
	opts.OnChanged(affected)
	if got := rowTitles(t, sp); got != "first, two" {
		t.Errorf("after undo the file has %s", got)
	}
}

// What another program writes meanwhile is not overwritten.
func TestDatabaseOnAPageThatChangedWhileItCouldNotBeWritten(t *testing.T) {
	a, tt, sp := pageWithDatabase(t)
	full := filepath.Join(sp.Root, "Work", "Tasks.db.md")
	text, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	writable := unwritable(t, full)
	enterOnPage(t, a, tt, "r1", "first")
	theirs := strings.ReplaceAll(string(text), "two", "theirs")
	writable()
	if err := os.WriteFile(full, []byte(theirs), 0o644); err != nil {
		t.Fatal(err)
	}
	if a.flush() || rowTitles(t, sp) != "one, theirs" {
		t.Errorf("the file has %s", rowTitles(t, sp))
	}
	if d := a.doc; d.rel != "Work/Tasks.db.md" || !d.conflict || d.dbView.Store.Record("r1").Title != "first" {
		t.Errorf("shown is %s, conflict %v", d.rel, d.conflict)
	}
}

// The same goes for a property added on the page of a record.
func TestPropertyOnAPageThatCannotBeWritten(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	db := database.NewDefault("Tasks", database.SourceConfig{Type: database.SourceFolder})
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks.db.md":    encodedDatabase(t, "", db),
		"Tasks/Alpha.md": "# Alpha\n",
	})
	a.refreshTree()
	a.open("Tasks/Alpha.md")
	settle(tt)
	store, _, dbDoc := a.owningDatabaseFor(a.doc)
	if store == nil || dbDoc != nil {
		t.Fatal("the page is no record")
	}
	writable := unwritable(t, filepath.Join(sp.Root, "Tasks.db.md"))
	if err := store.AddProperty(database.Property{ID: "effort", Key: "effort", Name: "Effort", Type: database.PropNumber}); err != nil {
		t.Fatal(err)
	}
	a.notices = nil
	a.syncDatabaseEditsToDocs(sp, nil, store, nil)
	if len(a.notices) != 1 {
		t.Errorf("told %q", a.notices)
	}
	settle(tt)
	if now, _, _ := a.owningDatabaseFor(a.doc); now != store {
		t.Error("the page lost the property")
	}
	writable()
	if !a.flush() {
		t.Fatalf("not saved: %q", a.notices)
	}
	if _, at := readDatabase(t, sp, "Tasks.db.md").PropertyByID("effort"); at < 0 {
		t.Error("the file lacks the property")
	}
}

// Which view a page shows is not worth a message when it cannot be saved.
func TestViewOnAPageThatCannotBeWritten(t *testing.T) {
	a, tt, sp := pageWithDatabase(t)
	unwritable(t, filepath.Join(sp.Root, "Work", "Tasks.db.md"))
	st, opts, _, err := a.loadDatabaseFor(a.doc, "Work/Tasks.db.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetActiveView("other"); err != nil {
		t.Fatal(err)
	}
	a.notices = nil
	opts.OnChanged(nil)
	if len(a.notices) > 0 || !a.flush() {
		t.Errorf("told %q", a.notices)
	}
	settle(tt)
}

func TestDatabaseTrashRecordOffersRestoreToastAndBlocksStoreUndo(t *testing.T) {
	a, tt := newTestApp(t)
	a.trashFile = os.RemoveAll
	sp := a.state.ActiveSpace()
	seedAppDatabase(t, a, "Tasks")
	writeSpaceFiles(t, sp, map[string]string{
		"Tasks/alpha.md": "---\nstatus: 进行中\n---\n\n# Alpha\n",
		"Tasks/beta.md":  "---\nstatus: 未开始\n---\n\n# A/B v1.2\n",
	})
	a.refreshTree()
	a.open("Tasks.db.md")
	tt.Frame()

	table := a.doc
	st := table.dbView.Store

	// Edit alpha's status first, then delete beta into Trash.
	if affected, err := st.SetCell("Tasks/alpha.md", "prop_status", database.TextValue("已完成")); err != nil {
		t.Fatal(err)
	} else {
		a.syncDatabaseEditsToDocs(sp, table, st, affected)
	}
	bp, err := st.DeleteRecord("Tasks/beta.md")
	if err != nil {
		t.Fatal(err)
	}
	a.databaseOptionsFor(table).OnTrashRecords([]string{bp})
	tt.Frame()

	// Undo must stop at the DeleteRecord barrier instead of reverting alpha's status.
	if paths, ok := st.Undo(); ok || len(paths) > 0 {
		t.Fatalf("Undo unexpectedly reverted earlier edit after trash: ok=%v paths=%v", ok, paths)
	}
	if got := st.Record("Tasks/alpha.md").Props["prop_status"].Text; got != "已完成" {
		t.Fatalf("alpha status unexpectedly reverted: %q", got)
	}
	if msg := st.UndoBlockedMessage(); !strings.Contains(msg, "最近删除") {
		t.Fatalf("unexpected undo blocked message: %q", msg)
	}

	// Trashing the record should display an undo toast that restores the file right back into the database.
	if !tt.HasText("已移到废纸篓") {
		t.Fatalf("expected trash undo toast visible, texts=%v", tt.Texts())
	}
	if !tt.HasText("A/B v1.2") {
		t.Fatalf("expected the record's title in the toast, texts=%v", tt.Texts())
	}
	undoRect, ok := tt.Find("撤销")
	if !ok {
		t.Fatalf("expected visible 撤销 action text in trash toast, texts=%v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: undoRect.X + undoRect.W/2, Y: undoRect.Y + undoRect.H/2})
	tt.Frame()

	if a.doc != table {
		t.Fatalf("restoring a trashed database record navigated away from database to %v", a.doc)
	}
	if st.Record("Tasks/beta.md") == nil {
		t.Fatal("expected Tasks/beta.md restored back into database store")
	}
	if !tt.HasText("A/B v1.2") {
		t.Fatalf("expected the restored record visible in database view, texts=%v", tt.Texts())
	}
}

// TestNewRecordOfALongTableTakesItsName makes a record from the top of a table
// longer than the page. A little longer matters: the rows may all fit the
// height the list is first measured with.
func TestNewRecordOfALongTableTakesItsName(t *testing.T) {
	for _, n := range []int{10, 14, 16, 18, 20, 40} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.Frame()
			_, rel := seedAppDatabase(t, a, "长表")
			sp := a.state.ActiveSpace()
			for i := range n {
				if err := vault.Write(sp.Root, fmt.Sprintf("长表/r%02d.md", i), fmt.Sprintf("# 记录 %02d\n", i)); err != nil {
					t.Fatal(err)
				}
			}
			a.refreshTree()
			a.open(rel)
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			if err := tt.Click("+ 新建"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(time.Second)
			tt.Frame()
			tt.Type("新的一条")
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			records := a.doc.dbView.Store.Records()
			if len(records) != n+1 {
				t.Fatalf("%d records became %d", n, len(records))
			}
			if !slices.ContainsFunc(records, func(r *database.Record) bool { return r.Title == "新的一条" }) {
				t.Fatal("the typed name is lost")
			}
		})
	}
}
