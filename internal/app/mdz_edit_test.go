package app

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/color"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/mdz"
)

func sha256OfBytes(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func readZIPRawMap(t testing.TB, fullPath string) map[string][]byte {
	t.Helper()
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", fullPath, err)
	}
	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("zip.NewReader(%s): %v", fullPath, err)
	}
	out := make(map[string][]byte, len(zr.File))
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			t.Fatalf("open zip entry %q: %v", zf.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("read zip entry %q: %v", zf.Name, err)
		}
		out[zf.Name] = data
	}
	return out
}

func buildRichEditableTestMDZ(t testing.TB) ([]byte, map[string][]byte) {
	t.Helper()
	banner := makeBookSnapshotPNG(t, 320, 120, color.RGBA{37, 99, 235, 255}, color.RGBA{239, 246, 255, 255}, color.RGBA{96, 165, 250, 255})
	diagram := makeBookSnapshotPNG(t, 240, 120, color.RGBA{16, 138, 92, 255}, color.RGBA{240, 253, 244, 255}, color.RGBA{52, 211, 153, 255})
	customBin := []byte{0x00, 0x01, 0x02, 0xfe, 0xff, 'A', 'R', 'C', 'M', 'D'}
	manifest := `{
  "spec": {
    "name": "mdzip-spec",
    "version": "1.2.0",
    "x-negotiated": ["1.1.0", "1.2.0"]
  },
  "producer": {
    "application": {
      "name": "external-tool",
      "version": "2.0.0",
      "x-build": {"channel": "beta", "number": 99}
    }
  },
  "author": {
    "name": "Kyle",
    "x-orcid": null
  },
  "title": "Portable Spec",
  "mode": "project",
  "entryPoint": "index.md",
  "cover": "images/banner.png",
  "x-unknown-flag": false,
  "x-unknown-null": null,
  "profiles": [{"id": "https://example.com/p", "x-hint": "keep"}]
}
`
	indexMD := "# Portable Spec\n\nFirst editable paragraph.\n\n<details data-custom=\"keep\">\n<summary>Unsupported raw HTML block</summary>\n\nRaw inner body.\n</details>\n\nSee [Setup](guide/setup.md).\n"
	setupMD := "# Setup Guide\r\n\r\nOriginal CRLF content.\r\n"

	entries := map[string][]byte{
		"manifest.json":               []byte(manifest),
		"index.md":                    []byte(indexMD),
		"guide/setup.md":              []byte(setupMD),
		"AGENTS.md":                   []byte("# Agents\nDo not drop this file.\n"),
		"extensions/custom-state.bin": customBin,
		"images/banner.png":           banner,
		"images/diagram.png":          diagram,
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		hdr := &zip.FileHeader{Name: k, Method: zip.Deflate}
		if strings.HasSuffix(k, ".png") {
			hdr.Method = zip.Store
		}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(entries[k]); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), entries
}

func TestMDZInPlaceEditUnlockAndSavePreservesUntouchedEntries(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1200, 760)
	sp := a.state.ActiveSpace()
	raw, orig := buildRichEditableTestMDZ(t)
	mdzFull := filepath.Join(sp.Root, "Pack.mdz")
	if err := os.WriteFile(mdzFull, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Pack.mdz")
	settle(tt)

	// 1. Opens read-only by default.
	if a.doc == nil || !a.doc.isMDZ() || a.doc.mdz.writable {
		t.Fatalf("expected .mdz to open read-only by default")
	}
	ed := a.doc.mdz.activeEditor()
	if ed == nil || !ed.ReadOnly {
		t.Fatalf("expected active MDZ editor ReadOnly=true initially")
	}
	if a.doc.dirty() {
		t.Fatalf("freshly opened .mdz must not be dirty")
	}
	// Synthetic manifest cover should be displayed visually without making the page dirty.
	if ed.Doc.Cover != "images/banner.png" {
		t.Fatalf("expected manifest cover wired for preview, got %q", ed.Doc.Cover)
	}

	// 2. Click the toolbar lock button to switch to editable mode.
	tt.Click("只读，点击恢复编辑")
	settle(tt)
	if !a.doc.mdz.writable || ed.ReadOnly {
		t.Fatalf("clicking lock button did not unlock .mdz for editing: writable=%v ro=%v", a.doc.mdz.writable, ed.ReadOnly)
	}
	if sp.IsReadOnly("Pack.mdz") {
		t.Fatalf("MDZ unlock must not write Space readOnly preference")
	}

	// 3. Edit title and paragraph, keeping the unsupported <details> block untouched.
	// Save twice consecutively to match MDZip round-trip requirements.
	for pass, suffix := range []string{" Edited pass 1.", " Edited pass 2."} {
		ed = a.doc.mdz.activeEditor()
		ed.Engine.Edit(func() {
			if len(ed.Doc.Blocks) > 0 {
				ed.Doc.Blocks[0].Runs = []model.Run{{Text: "Changed Heading" + suffix}}
			}
			for _, b := range ed.Doc.Blocks {
				if strings.Contains(b.Text(), "First editable paragraph") {
					b.Runs = []model.Run{{Text: "First editable paragraph." + suffix}}
					break
				}
			}
		})
		a.modelChanged()
		settle(tt)
		if !a.doc.dirty() || !tt.HasText("已修改") {
			t.Fatalf("pass %d: expected dirty MDZ with modified status, dirty=%v", pass+1, a.doc.dirty())
		}

		// Save explicitly (⌘S).
		a.saveNow()
		settle(tt)
		if a.doc.dirty() || a.doc.saveErr != nil {
			t.Fatalf("pass %d: saveNow failed: dirty=%v err=%v", pass+1, a.doc.dirty(), a.doc.saveErr)
		}
		// Rename-on-title must remain disabled for pages inside an archive.
		if a.doc.rel != "Pack.mdz" {
			t.Fatalf("pass %d: archive file was unexpectedly renamed to %q", pass+1, a.doc.rel)
		}

		got := readZIPRawMap(t, mdzFull)
		// Every untouched entry must match original byte length & SHA-256 verbatim.
		for _, kept := range []string{"AGENTS.md", "extensions/custom-state.bin", "guide/setup.md", "images/banner.png", "images/diagram.png"} {
			if len(got[kept]) != len(orig[kept]) || sha256OfBytes(got[kept]) != sha256OfBytes(orig[kept]) {
				t.Fatalf("pass %d: untouched entry %q changed!", pass+1, kept)
			}
		}
		// Untouched guide/setup.md must preserve CRLF.
		if !bytes.Contains(got["guide/setup.md"], []byte("\r\n")) {
			t.Fatalf("pass %d: untouched guide/setup.md lost CRLF", pass+1)
		}
		// Edited index.md must contain new text, preserve unsupported HTML block,
		// use LF line endings, and NOT gain a synthetic frontmatter cover.
		idxText := string(got["index.md"])
		if !strings.Contains(idxText, "First editable paragraph."+suffix) {
			t.Fatalf("pass %d: edited paragraph missing in index.md: %q", pass+1, idxText)
		}
		if !strings.Contains(idxText, `<details data-custom="keep">`) || !strings.Contains(idxText, "Unsupported raw HTML block") {
			t.Fatalf("pass %d: unsupported Markdown/HTML block was dropped on save: %q", pass+1, idxText)
		}
		if strings.Contains(idxText, "cover: images/banner.png") {
			t.Fatalf("pass %d: synthetic manifest cover leaked into index.md frontmatter: %q", pass+1, idxText)
		}
		if strings.Contains(idxText, "\r") {
			t.Fatalf("pass %d: edited index.md must use LF line endings", pass+1)
		}

		// Manifest must preserve all unknown top-level & nested fields and update modified.
		var origM, gotM map[string]any
		if err := json.Unmarshal(orig["manifest.json"], &origM); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(got["manifest.json"], &gotM); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"spec", "producer", "author", "x-unknown-flag", "x-unknown-null", "profiles"} {
			if !reflect.DeepEqual(gotM[k], origM[k]) {
				t.Fatalf("pass %d: manifest[%q] = %#v, want %#v", pass+1, k, gotM[k], origM[k])
			}
		}
		if gotM["entryPoint"] != "index.md" {
			t.Fatalf("pass %d: entryPoint changed to %v", pass+1, gotM["entryPoint"])
		}
		modObj, ok := gotM["modified"].(map[string]any)
		if !ok || modObj["when"] == "" {
			t.Fatalf("pass %d: expected manifest.modified.when updated, got %#v", pass+1, gotM["modified"])
		}
	}

	// 4. Reopening the archive starts read-only again with saved content intact.
	a.openSpaceHome()
	settle(tt)
	a.open("Pack.mdz")
	settle(tt)
	if a.doc.mdz.writable || !a.doc.mdz.activeEditor().ReadOnly {
		t.Fatalf("reopened .mdz must start read-only")
	}
	if !strings.Contains(a.doc.mdz.activeEditor().Text(), "Edited pass 2.") {
		t.Fatalf("reopened .mdz missing saved content: %q", a.doc.mdz.activeEditor().Text())
	}
}

func TestMDZInPlaceEditMultiPageLRUAndDebouncedAutosave(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()

	files := make([]mdz.File, 0, 9)
	files = append(files, mdz.File{Path: "index.md", Data: []byte("# Page 1\n\nBody 1.\n")})
	for i := 2; i <= 9; i++ {
		files = append(files, mdz.File{
			Path: fmt.Sprintf("p%d.md", i),
			Data: []byte(fmt.Sprintf("# Page %d\n\nBody %d.\n", i, i)),
		})
	}
	raw, err := mdz.Build(mdz.WriteOptions{
		Manifest: mdz.Manifest{Title: "Multi", Mode: mdz.ModeProject, EntryPoint: "index.md"},
		Files:    files,
	})
	if err != nil {
		t.Fatal(err)
	}
	mdzFull := filepath.Join(sp.Root, "Multi.mdz")
	if err := os.WriteFile(mdzFull, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	origRaw := readZIPRawMap(t, mdzFull)

	a.refreshTree()
	a.open("Multi.mdz")
	settle(tt)

	a.setDocumentReadOnly(a.doc, false)
	settle(tt)

	// Edit page 1 (index.md) and page 2 (p2.md), then browse pages 3..9 (exceeding maxCachedMDZEditors=6).
	ed1 := a.doc.mdz.activeEditor()
	ed1.Engine.Edit(func() {
		ed1.Doc.Blocks[1].Runs = []model.Run{{Text: "Body 1 modified"}}
	})
	a.doc.mdz.openPage("p2.md", true, "")
	ed2 := a.doc.mdz.activeEditor()
	ed2.Engine.Edit(func() {
		ed2.Doc.Blocks[1].Runs = []model.Run{{Text: "Body 2 modified"}}
	})
	for i := 3; i <= 9; i++ {
		a.doc.mdz.openPage(fmt.Sprintf("p%d.md", i), true, "")
	}
	a.modelChanged()
	tt.Frame()

	// Dirty editors for index.md and p2.md must survive LRU cache browsing.
	if a.doc.mdz.editors["index.md"] == nil || a.doc.mdz.editors["p2.md"] == nil {
		t.Fatalf("dirty page editors were evicted by LRU!")
	}
	if !a.doc.dirty() {
		t.Fatalf("expected archive dirty after multi-page edits")
	}

	// Debounced autosave must NOT run before mdzAutosaveDelay (3s).
	tt.Advance(2 * time.Second)
	tt.Frame()
	if !a.doc.dirty() {
		t.Fatalf("MDZ autosave fired too early (before 3s debounce)")
	}

	// Advancing past mdzAutosaveDelay writes both edited pages automatically.
	tt.Advance(1100 * time.Millisecond)
	tt.Frame()
	if a.doc.dirty() || a.doc.saveErr != nil {
		t.Fatalf("MDZ debounced autosave did not complete cleanly: dirty=%v err=%v", a.doc.dirty(), a.doc.saveErr)
	}

	got := readZIPRawMap(t, mdzFull)
	if !strings.Contains(string(got["index.md"]), "Body 1 modified") || !strings.Contains(string(got["p2.md"]), "Body 2 modified") {
		t.Fatalf("multi-page edits missing on disk: p1=%q p2=%q", string(got["index.md"]), string(got["p2.md"]))
	}
	for i := 3; i <= 9; i++ {
		name := fmt.Sprintf("p%d.md", i)
		if sha256OfBytes(got[name]) != sha256OfBytes(origRaw[name]) {
			t.Fatalf("untouched page %q changed SHA-256", name)
		}
	}
}

func TestMDZInPlaceEditImagesIntoArchiveAssets(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	raw, _ := buildRichEditableTestMDZ(t)
	mdzFull := filepath.Join(sp.Root, "Media.mdz")
	if err := os.WriteFile(mdzFull, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Media.mdz")
	settle(tt)

	a.setDocumentReadOnly(a.doc, false)
	a.doc.mdz.openPage("guide/setup.md", true, "")
	a.modelChanged()
	settle(tt)

	// 1. Paste PNG into guide/setup.md -> staged under guide/assets/.
	pastePNG := makeBookSnapshotPNG(t, 120, 80, color.RGBA{220, 60, 60, 255}, color.RGBA{255, 240, 240, 255}, color.RGBA{240, 120, 120, 255})
	a.pasteNow = func() time.Time { return time.Date(2026, 12, 21, 14, 30, 0, 0, time.UTC) }
	a.mdzPasteImage(a.doc, pastePNG)
	settle(tt)

	// 2. Drop a capitalized PNG file and a non-image .txt file onto the page.
	tmpDir := t.TempDir()
	dropPNGPath := filepath.Join(tmpDir, "ChartPhoto.png")
	dropPNG := makeBookSnapshotPNG(t, 96, 64, color.RGBA{20, 140, 80, 255}, color.RGBA{240, 255, 245, 255}, color.RGBA{80, 200, 140, 255})
	if err := os.WriteFile(dropPNGPath, dropPNG, 0o644); err != nil {
		t.Fatal(err)
	}
	dropTXTPath := filepath.Join(tmpDir, "notes.txt")
	if err := os.WriteFile(dropTXTPath, []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	a.notices = nil
	a.handleEditorFileDrop(a.doc, []string{dropPNGPath, dropTXTPath}, -1)
	if len(a.notices) == 0 || !strings.Contains(a.notices[len(a.notices)-1], "notes.txt") {
		t.Fatalf("expected skip notice for non-image drop, got notices=%v", a.notices)
	}
	tt.Frame()

	// Both staged images must decode & render immediately BEFORE saving to disk!
	if res := a.mdzLoadImage(a.doc, "assets/20261221-143000.png"); res.Bitmap == nil || res.Problem != 0 {
		t.Fatalf("pasted image did not render immediately before save: %+v", res)
	}
	if res := a.mdzLoadImage(a.doc, "assets/ChartPhoto.png"); res.Bitmap == nil || res.Problem != 0 {
		t.Fatalf("dropped image did not render immediately before save: %+v", res)
	}

	// 3. Paste a third image then undo it before save -> must NOT be saved as an orphan in the archive.
	a.pasteNow = func() time.Time { return time.Date(2026, 12, 21, 14, 31, 0, 0, time.UTC) }
	a.mdzPasteImage(a.doc, pastePNG)
	a.doc.mdz.activeEditor().Engine.Undo()
	settle(tt)

	// 4. Save archive and verify assets landed inside guide/assets/ (NOT in Space root!).
	a.saveNow()
	settle(tt)
	if a.doc.saveErr != nil || a.doc.dirty() {
		t.Fatalf("save with staged images failed: dirty=%v err=%v", a.doc.dirty(), a.doc.saveErr)
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "assets")); !os.IsNotExist(err) {
		t.Fatalf("images must NOT be written to Space assets/ directory")
	}

	arc, err := mdz.Open(mdzFull)
	if err != nil {
		t.Fatalf("reopen saved archive: %v", err)
	}
	defer func() { _ = arc.Close() }()
	for _, want := range []string{"guide/assets/20261221-143000.png", "guide/assets/ChartPhoto.png"} {
		if !arc.HasFile(want) {
			t.Fatalf("saved archive missing %q; files=%v", want, arc.Files())
		}
	}
	if arc.HasFile("guide/assets/20261221-143100.png") {
		t.Fatalf("undone pasted image leaked as orphan into archive")
	}
	setupMD, err := arc.ReadMarkdown("guide/setup.md")
	if err != nil || !strings.Contains(setupMD, "assets/20261221-143000.png") || !strings.Contains(setupMD, "assets/ChartPhoto.png") {
		t.Fatalf("unexpected saved guide/setup.md: %q (err=%v)", setupMD, err)
	}
}

// An .mdz has no versions, so the side of a conflict that goes can be brought
// back from what was deleted recently.
func TestTheSideOfAnMDZConflictThatGoes(t *testing.T) {
	for _, press := range []string{"用磁盘上的版本", "保留我的修改"} {
		for _, external := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s external=%v", press, external), func(t *testing.T) {
				a, tt := newTestApp(t)
				raw, orig := buildRichEditableTestMDZ(t)
				full := filepath.Join(a.state.ActiveSpace().Root, "Trip.mdz")
				if external {
					full = filepath.Join(t.TempDir(), "Trip.mdz")
				}
				if err := os.WriteFile(full, raw, 0o644); err != nil {
					t.Fatal(err)
				}
				a.refreshTree()
				a.openSystemFile(full)
				settle(tt)
				d := a.doc
				if d == nil || !d.isMDZ() || d.space.IsExternal() != external {
					t.Fatalf("setup: %+v", d)
				}
				a.setDocumentReadOnly(d, false)
				ed := d.mdz.activeEditor()
				ed.Engine.Edit(func() { ed.Doc.Blocks[1].Runs = []model.Run{{Text: "What I wrote"}} })
				theirs, err := mdz.Build(mdz.WriteOptions{
					Manifest: mdz.Manifest{Title: "Other", EntryPoint: "index.md"},
					Files:    []mdz.File{{Path: "index.md", Data: []byte("# Written elsewhere\n")}},
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, theirs, 0o644); err != nil {
					t.Fatal(err)
				}
				a.checkDisk()
				settle(tt)
				click := func() {
					t.Helper()
					if err := tt.Click(press); err != nil {
						t.Fatalf("%v: %q", err, tt.Texts())
					}
					settle(tt)
				}
				click()
				if external { // nothing could bring a copy back
					if !d.conflict || !tt.HasText("另一份留不下副本") || !tt.HasText("MDZ 文件没有版本历史") {
						t.Fatalf("not told: %q", tt.Texts())
					}
					click()
				}
				if a.doc.conflict || a.doc.dirty() {
					t.Fatalf("the conflict stays: %q", tt.Texts())
				}
				in, out := "What I wrote", "Written elsewhere"
				if press == "用磁盘上的版本" {
					in, out = out, in
				}
				if got := string(readZIPRawMap(t, full)["index.md"]); !strings.Contains(got, in) {
					t.Fatalf("the file has %q", got)
				}
				items, err := a.bin.List(time.Now())
				if err != nil || len(items) == 0 != external {
					t.Fatalf("kept %v, %v", items, err)
				}
				if external {
					return
				}
				if !tt.HasText("已经放进「最近删除」") {
					t.Fatalf("nothing tells of the copy: %q", tt.Texts())
				}
				if err := tt.Click("查看"); err != nil {
					t.Fatal(err)
				}
				settle(tt)
				if !a.library.open || a.library.page != libTrash {
					t.Fatal("the copy does not show")
				}
				a.restoreDeleted(items[0])
				settle(tt)
				copy := readZIPRawMap(t, a.doc.fullPath())
				if a.doc.rel == d.rel || !strings.Contains(string(copy["index.md"]), out) {
					t.Fatalf("%s has %q", a.doc.rel, copy["index.md"])
				}
				if press == "用磁盘上的版本" && sha256OfBytes(copy["extensions/custom-state.bin"]) != sha256OfBytes(orig["extensions/custom-state.bin"]) {
					t.Fatal("the copy is not whole")
				}
			})
		}
	}
}

func TestMDZInPlaceEditExternalConflictAndMissing(t *testing.T) {
	t.Run("external_modify_use_disk_version", func(t *testing.T) {
		a, tt := newTestApp(t)
		sp := a.state.ActiveSpace()
		raw, _ := buildRichEditableTestMDZ(t)
		mdzFull := filepath.Join(sp.Root, "Conflict.mdz")
		if err := os.WriteFile(mdzFull, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		a.open("Conflict.mdz")
		settle(tt)

		a.setDocumentReadOnly(a.doc, false)
		ed := a.doc.mdz.activeEditor()
		ed.Engine.Edit(func() {
			ed.Doc.Blocks[1].Runs = []model.Run{{Text: "Local unsaved edit"}}
		})
		a.modelChanged()

		// Simulate another program modifying Conflict.mdz on disk.
		extArc, err := mdz.Open(mdzFull)
		if err != nil {
			t.Fatal(err)
		}
		extBytes, err := extArc.BuildModified(mdz.ModifyOptions{
			WriteFiles: []mdz.File{{Path: "index.md", Data: []byte("# Portable Spec\n\nExternal disk version.\n")}},
		})
		_ = extArc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mdzFull, extBytes, 0o644); err != nil {
			t.Fatal(err)
		}

		// Saving detects conflict and displays existing conflict bar (without text 3-way merge).
		if err := a.doc.save(); !errors.Is(err, errConflict) {
			t.Fatalf("expected errConflict, got %v", err)
		}
		a.modelChanged()
		settle(tt)
		if !a.doc.conflict || !tt.HasText("用磁盘上的版本") || !tt.HasText("保留我的修改") {
			t.Fatalf("expected conflict bar for externally modified .mdz")
		}
		if tt.HasText("逐处选择") {
			t.Fatalf("conflict bar must not expose text three-way merge for binary .mdz archives")
		}
		for _, act := range a.actions() {
			if strings.Contains(act.title, "逐处选择") {
				t.Fatalf("command palette must not expose three-way merge for .mdz conflict, got %q", act.title)
			}
		}
		a.settleOn(a.doc)
		if len(a.merges) != 0 {
			t.Fatalf("a .mdz archive must not be merged as text")
		}
		// The changes panel tells of it, and leaves the choice to the strip.
		waits := a.cloudConflicts()
		if len(waits) != 1 || waits[0].rel != a.doc.rel || !waits[0].whole {
			t.Fatalf("the changes panel lists %+v for a binary .mdz disk conflict", waits)
		}
		if card := a.cloudConflictCards()[waits[0].id()]; card.says != "文件在别处改过" {
			t.Fatalf("the card of a binary .mdz disk conflict says %q", card.says)
		}
		a.cloudResolve(waits[0].id())
		if len(a.merges) != 0 {
			t.Fatalf("a .mdz archive must not be merged as text from the changes panel")
		}

		// Choose "使用磁盘上的版本".
		a.useDisk()
		settle(tt)
		if a.doc.conflict || a.doc.dirty() {
			t.Fatalf("expected conflict cleared after useDisk")
		}
		if !strings.Contains(a.doc.mdz.activeEditor().Text(), "External disk version.") {
			t.Fatalf("expected external disk version loaded, got %q", a.doc.mdz.activeEditor().Text())
		}
	})

	t.Run("external_modify_and_delete_keep_mine", func(t *testing.T) {
		a, tt := newTestApp(t)
		sp := a.state.ActiveSpace()
		raw, orig := buildRichEditableTestMDZ(t)
		mdzFull := filepath.Join(sp.Root, "KeepMine.mdz")
		if err := os.WriteFile(mdzFull, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		a.open("KeepMine.mdz")
		settle(tt)

		a.setDocumentReadOnly(a.doc, false)
		ed := a.doc.mdz.activeEditor()
		ed.Engine.Edit(func() {
			ed.Doc.Blocks[1].Runs = []model.Run{{Text: "My local winning edit"}}
		})

		// Replace disk file externally with completely different archive.
		otherZIP, err := mdz.Build(mdz.WriteOptions{
			Manifest: mdz.Manifest{Title: "Other", EntryPoint: "index.md"},
			Files:    []mdz.File{{Path: "index.md", Data: []byte("# Overwritten Externally\n")}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mdzFull, otherZIP, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := a.doc.save(); !errors.Is(err, errConflict) {
			t.Fatalf("expected errConflict, got %v", err)
		}

		// Choose "保留我的修改": must rebuild cleanly from base snapshot + local edits,
		// preserving original AGENTS.md and extensions/custom-state.bin!
		a.keepMine()
		settle(tt)
		if a.doc.conflict || a.doc.dirty() || a.doc.saveErr != nil {
			t.Fatalf("keepMine after conflict failed: conflict=%v dirty=%v err=%v", a.doc.conflict, a.doc.dirty(), a.doc.saveErr)
		}
		got := readZIPRawMap(t, mdzFull)
		if !strings.Contains(string(got["index.md"]), "My local winning edit") {
			t.Fatalf("keepMine lost local edit: %q", string(got["index.md"]))
		}
		if sha256OfBytes(got["AGENTS.md"]) != sha256OfBytes(orig["AGENTS.md"]) ||
			sha256OfBytes(got["extensions/custom-state.bin"]) != sha256OfBytes(orig["extensions/custom-state.bin"]) {
			t.Fatalf("keepMine failed to preserve original untouched archive entries from snapshot")
		}

		// Now externally delete the file while editing and verify keepMine restores it intact.
		ed = a.doc.mdz.activeEditor()
		ed.Engine.Edit(func() {
			ed.Doc.Blocks[1].Runs = []model.Run{{Text: "Restored after delete"}}
		})
		if err := os.Remove(mdzFull); err != nil {
			t.Fatal(err)
		}
		if err := a.doc.save(); !errors.Is(err, errMissing) || !a.doc.missing {
			t.Fatalf("expected errMissing after external delete, got %v (missing=%v)", err, a.doc.missing)
		}
		a.keepMine()
		settle(tt)
		if a.doc.missing || a.doc.dirty() || a.doc.saveErr != nil {
			t.Fatalf("keepMine after delete failed: missing=%v dirty=%v err=%v", a.doc.missing, a.doc.dirty(), a.doc.saveErr)
		}
		gotAfterDel := readZIPRawMap(t, mdzFull)
		if !strings.Contains(string(gotAfterDel["index.md"]), "Restored after delete") ||
			sha256OfBytes(gotAfterDel["AGENTS.md"]) != sha256OfBytes(orig["AGENTS.md"]) {
			t.Fatalf("keepMine after delete did not restore complete archive")
		}
	})
}

func TestMDZInPlaceEditSymlinkNoticeNoManifestAndLeavePrompt(t *testing.T) {
	t.Run("skipped_symlink_preserved_with_user_notice", func(t *testing.T) {
		a, tt := newTestApp(t)
		sp := a.state.ActiveSpace()
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, _ := zw.Create("index.md")
		_, _ = w.Write([]byte("# Doc\n\nBody.\n"))
		symHdr := &zip.FileHeader{Name: "escape.md", Method: zip.Deflate}
		symHdr.SetMode(fs.ModeSymlink | 0o777)
		sw, _ := zw.CreateHeader(symHdr)
		_, _ = sw.Write([]byte("../secret.md"))
		_ = zw.Close()

		mdzFull := filepath.Join(sp.Root, "WithSym.mdz")
		if err := os.WriteFile(mdzFull, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		a.open("WithSym.mdz")
		settle(tt)

		a.setDocumentReadOnly(a.doc, false)
		ed := a.doc.mdz.activeEditor()
		ed.Engine.Edit(func() {
			ed.Doc.Blocks[1].Runs = []model.Run{{Text: "Body edited."}}
		})
		a.notices = nil
		a.saveNow()
		if len(a.notices) == 0 || !strings.Contains(a.notices[len(a.notices)-1], "符号链接") {
			t.Fatalf("expected notice informing user about preserved symlink entry, got %v", a.notices)
		}
		tt.Frame()
		// Verify raw ZIP still contains escape.md as a symlink.
		raw, err := os.ReadFile(mdzFull)
		if err != nil {
			t.Fatal(err)
		}
		zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, zf := range zr.File {
			if zf.Name == "escape.md" && zf.Mode()&fs.ModeSymlink != 0 {
				found = true
			}
		}
		if !found {
			t.Fatalf("skipped symlink entry was dropped on save")
		}
	})

	t.Run("no_autosave_leave_prompt_and_discard", func(t *testing.T) {
		a, tt := newTestApp(t)
		a.prefs.NoAutosave = true
		sp := a.state.ActiveSpace()
		raw, _ := buildRichEditableTestMDZ(t)
		mdzFull := filepath.Join(sp.Root, "Manual.mdz")
		if err := os.WriteFile(mdzFull, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sp.Root, "Other.md"), []byte("# Other\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		a.open("Manual.mdz")
		settle(tt)

		a.setDocumentReadOnly(a.doc, false)
		ed := a.doc.mdz.activeEditor()
		ed.Engine.Edit(func() {
			ed.Doc.Blocks[1].Runs = []model.Run{{Text: "Manual unsaved edit"}}
		})
		a.modelChanged()
		settle(tt)

		// Advancing past mdzAutosaveDelay must NOT save when NoAutosave is true.
		tt.Advance(2 * mdzAutosaveDelay)
		settle(tt)
		if !a.doc.dirty() {
			t.Fatalf("saved despite NoAutosave=true")
		}

		// Navigating away opens the unsaved prompt.
		a.open("Other.md")
		settle(tt)
		if !a.unsaved.open {
			t.Fatalf("expected unsaved prompt when leaving dirty .mdz with NoAutosave")
		}

		// Choosing "不保存" discards cleanly and opens Other.md.
		tt.Click("不保存")
		settle(tt)
		if a.unsaved.open || a.doc == nil || a.doc.rel != "Other.md" {
			t.Fatalf("expected Other.md opened after discarding .mdz edits, doc=%v", a.doc)
		}
		got := readZIPRawMap(t, mdzFull)
		if strings.Contains(string(got["index.md"]), "Manual unsaved edit") {
			t.Fatalf("discarded edit should not have been written to disk")
		}
	})

	t.Run("no_manifest_resolved_archive_adds_manifest_on_save", func(t *testing.T) {
		a, tt := newTestApp(t)
		sp := a.state.ActiveSpace()
		raw := makeCustomZIPForTest(t, map[string][]byte{
			"guide.md":  []byte("# Guide\n\nOriginal.\n"),
			"AGENTS.md": []byte("Keep untouched.\n"),
		}, false)
		mdzFull := filepath.Join(sp.Root, "NoManifest.mdz")
		if err := os.WriteFile(mdzFull, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		a.open("NoManifest.mdz")
		settle(tt)

		a.setDocumentReadOnly(a.doc, false)
		ed := a.doc.mdz.activeEditor()
		ed.Engine.Edit(func() {
			ed.Doc.Blocks[1].Runs = []model.Run{{Text: "Edited without manifest."}}
		})
		a.saveNow()
		settle(tt)

		reopened, err := mdz.Open(mdzFull)
		if err != nil {
			t.Fatalf("reopen NoManifest.mdz: %v", err)
		}
		defer func() { _ = reopened.Close() }()
		if !reopened.HasManifest() || reopened.EntryPoint() != "guide.md" {
			t.Fatalf("expected synthesized manifest pointing to guide.md, got hasManifest=%v ep=%q", reopened.HasManifest(), reopened.EntryPoint())
		}
		agents, _ := reopened.ReadFile("AGENTS.md")
		if string(agents) != "Keep untouched.\n" {
			t.Fatalf("AGENTS.md changed: %q", string(agents))
		}
	})

	t.Run("async_autosave_and_replace_image", func(t *testing.T) {
		a, tt := newTestApp(t)
		sp := a.state.ActiveSpace()
		raw, _ := buildRichEditableTestMDZ(t)
		mdzFull := filepath.Join(sp.Root, "Async.mdz")
		if err := os.WriteFile(mdzFull, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		a.refreshTree()
		a.open("Async.mdz")
		settle(tt)

		a.setDocumentReadOnly(a.doc, false)
		ed := a.doc.mdz.activeEditor()
		ed.Engine.Edit(func() {
			ed.Doc.Blocks[1].Runs = []model.Run{{Text: "Async saved edit"}}
		})

		// Run the background goroutine autosave path directly.
		done := make(chan func(), 1)
		a.doc.startAsyncMDZAutosave(func(fn func()) { done <- fn })
		if !a.doc.saving {
			t.Fatalf("expected saving=true while async MDZ autosave runs")
		}
		cb := <-done
		cb()
		if a.doc.saving || a.doc.dirty() || a.doc.saveErr != nil {
			t.Fatalf("async MDZ autosave failed: saving=%v dirty=%v err=%v", a.doc.saving, a.doc.dirty(), a.doc.saveErr)
		}
		got := readZIPRawMap(t, mdzFull)
		if !strings.Contains(string(got["index.md"]), "Async saved edit") {
			t.Fatalf("async saved content missing: %q", string(got["index.md"]))
		}

		// Replace an image block inside the archive using pickFiles hook.
		pastePNG := makeBookSnapshotPNG(t, 80, 60, color.RGBA{40, 80, 200, 255}, color.RGBA{240, 244, 255, 255}, color.RGBA{96, 165, 250, 255})
		a.pasteNow = func() time.Time { return time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC) }
		a.mdzPasteImage(a.doc, pastePNG)
		var imgID, imgURL string
		for _, b := range a.doc.mdz.activeEditor().Doc.Blocks {
			if b.Kind == "image" && strings.Contains(b.URL, "20261221-150000.png") {
				imgID, imgURL = b.ID, b.URL
				break
			}
		}
		if imgID == "" {
			t.Fatalf("expected pasted image block")
		}
		repPath := filepath.Join(t.TempDir(), "ReplacedChart.png")
		if err := os.WriteFile(repPath, pastePNG, 0o644); err != nil {
			t.Fatal(err)
		}
		a.pickFiles = func(fn func([]string)) { fn([]string{repPath}) }
		a.mdzReplaceImage(a.doc, imgID, imgURL)
		a.saveNow()
		settle(tt)

		reopened, err := mdz.Open(mdzFull)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = reopened.Close() }()
		if !reopened.HasFile("assets/ReplacedChart.png") {
			t.Fatalf("replaced image missing in archive; files=%v", reopened.Files())
		}
		// Original pasted image was replaced before saving, so it must NOT leak as orphan.
		if reopened.HasFile("assets/20261221-150000.png") {
			t.Fatalf("superseded staged image leaked into archive")
		}
	})
}

func TestMDZRejectedSaveKeepsOriginal(t *testing.T) {
	raw, _ := buildRichEditableTestMDZ(t)
	full := filepath.Join(t.TempDir(), "Original.mdz")
	if err := os.WriteFile(full, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	arc, snapPath, hash, mod, size, err := openMDZSnapshot(full)
	if err != nil {
		t.Fatal(err)
	}
	defer arc.Close()
	if snapPath != "" {
		defer os.Remove(snapPath)
	}

	// The reader rejects an entry over 1 MiB with a compression ratio above 200.
	doc := model.New()
	doc.Blocks[0].Runs = []model.Run{{Text: strings.Repeat("abcd", 300000)}}
	snap := mdzSaveSnapshot{
		baseArchive: arc, fullPath: full, expectedModNano: mod, expectedSize: size,
		expectedHash: hash, hashKnown: true,
		pages: map[string]mdzPageSaveInput{"index.md": {doc: doc}},
	}
	res := executeMDZSave(snap, false)
	if !errors.Is(res.err, mdz.ErrLimitExceeded) {
		t.Fatalf("expected the reader's safety limit, got %v", res.err)
	}
	got, err := os.ReadFile(full)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("rejected save changed the original archive (read error %v)", err)
	}
}

func TestMDZSaveStagedInlineImage(t *testing.T) {
	a, tt := newTestApp(t)
	raw, entries := buildRichEditableTestMDZ(t)
	full := filepath.Join(a.state.ActiveSpace().Root, "Inline.mdz")
	if err := os.WriteFile(full, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("Inline.mdz")
	settle(tt)
	a.setDocumentReadOnly(a.doc, false)
	m := a.doc.mdz
	m.openPage("guide/setup.md", true, "")
	ed := m.activeEditor()
	data := entries["images/diagram.png"]
	name, url := m.stageAsset(m.currentPage, "inline.png", data)
	ed.Engine.Edit(func() {
		ed.Doc.Blocks[1].Runs = []model.Run{
			{Text: "See "},
			model.InlineImageRun(model.InlineImage{URL: url, Alt: "diagram"}, model.Style{}),
			{Text: " for details."},
		}
	})
	if err := a.doc.save(); err != nil {
		t.Fatal(err)
	}
	got := readZIPRawMap(t, full)
	if !bytes.Contains(got["guide/setup.md"], []byte(url)) || !bytes.Equal(got[name], data) {
		t.Fatalf("inline image %s not saved with its page: %q", name, got["guide/setup.md"])
	}
}
