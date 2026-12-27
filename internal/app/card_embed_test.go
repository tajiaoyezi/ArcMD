package app

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/cards"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestEmbeddedCardCoverSnapshotAndSave(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover.png"), color.RGBA{66, 85, 180, 255})
	card, _, err := cards.Save(sp.Root, cards.Card{Title: "插图", Kind: cards.KindMixed, Body: "![](assets/cover.png)\n\n保留正文"})
	if err != nil {
		t.Fatal(err)
	}
	if err = vault.Write(sp.Root, "预览.md", "![[卡片/插图]]\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshCards()
	a.refreshTree()
	a.open("预览.md")
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	original := editor.ExportMarkdown(a.doc.ed.Doc)
	header, ok := tt.Find("标准尺寸")
	if !ok {
		t.Fatalf("missing card header: %v", tt.Texts())
	}
	center := ui.Point{X: header.X - 60, Y: header.Y + 100}
	hover := func() {
		tt.MoveTo(ui.Point{X: header.X, Y: header.Y})
		tt.MoveTo(center)
		tt.Frame()
	}
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
	}
	get := func() cards.Card {
		t.Helper()
		saved, ok := a.cardIndex.FindByRel(sp.ID, card.RelPath)
		if !ok {
			t.Fatal("missing saved card")
		}
		return saved
	}
	initial := get()
	hover()
	click("调整位置")
	target := center
	target.Y -= 45
	tt.Drag(center, target)
	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		savePNG(t, filepath.Join(snapshotDir(t, ""), "embedded-cover-adjust.png"), tt)
	}
	click("取消")
	if get().CoverY != 0 {
		t.Fatal("cancel persisted the drag")
	}
	hover()
	click("调整位置")
	tt.Drag(center, target)
	click("保存位置")
	saved := get()
	if saved.CoverY <= 0 || saved.CoverY > 1 || saved.CoverX != 0 || saved.Body != initial.Body {
		t.Fatalf("bad crop or changed body: %+v", saved)
	}
	hover()
	click("完整显示")
	if !get().IsCoverContain() || get().CoverY != saved.CoverY {
		t.Fatal("contain lost crop")
	}
	hover()
	click("裁切定位")
	if get().IsCoverContain() || get().CoverY != saved.CoverY {
		t.Fatal("crop not restored")
	}
	hover()
	click("调整位置")
	click("居中")
	click("保存位置")
	if get().CoverY != 0 || editor.ExportMarkdown(a.doc.ed.Doc) != original {
		t.Fatal("reset changed the host document or did not center the image")
	}
}

func TestCardCoverRefreshRetainsOtherImages(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover.png"), color.RGBA{30, 80, 190, 255})
	for _, title := range []string{"First", "Second"} {
		if _, _, err := cards.Save(sp.Root, cards.Card{Title: title, Body: "![](assets/cover.png)"}); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshCards()
	load := func(title string) editor.NoteSection {
		t.Helper()
		section, err := a.loadNoteSectionFor(a.doc, "卡片/"+title)
		if err != nil || section.Card == nil {
			t.Fatalf("load %s: %v", title, err)
		}
		return section
	}
	first, second := load("First"), load("Second")
	r1, r2 := a.noteCache[first.Key].resource, a.noteCache[second.Key].resource
	c, _ := a.cardIndex.FindByRel(sp.ID, "卡片/First.md")
	a.cardCoverImage(c)
	holder := a.cardImgDocs[sp.ID]
	if !a.saveCardCoverSettings(c, c.Cover, cards.CoverFitContain, .4, .2) {
		t.Fatal("save failed")
	}
	gen := a.cardGen
	for _, watch := range []bool{false, true} {
		if watch {
			a.filesChanged(sp.ID, []mygo.FileEvent{{Path: c.RelPath, Op: mygo.FileWrite}})
		}
		updated := load("First")
		stable := load("Second")
		if a.cardGen != gen || updated.Card.CoverFit != cards.CoverFitContain || updated.Card.CoverX != .4 || stable.Revision != second.Revision ||
			a.noteCache[first.Key].resource != r1 || a.noteCache[second.Key].resource != r2 || r1.closed.Load() || r2.closed.Load() || holder == nil || holder != a.cardImgDocs[sp.ID] {
			t.Fatalf("cover change disturbed cached images (watch=%t)", watch)
		}
	}
	a.filesChanged(sp.ID, []mygo.FileEvent{{Path: "卡片/assets/cover.png", Op: mygo.FileWrite}})
	if load("Second").Revision == second.Revision {
		t.Fatal("asset update was missed")
	}
}

func TestCardPickerLayoutSnapshot(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	tt.Frame()
	sp := a.state.ActiveSpace()
	for i := range 16 {
		if _, _, err := cards.Save(sp.Root, cards.Card{Title: fmt.Sprintf("创作笔记 · 第 %02d 章", i+1), Kind: cards.KindText, Tags: []string{"故事设定", "人物"}, Body: "窗外的雨刚停，车站上只剩下两个人。\n\n- 人物关系与场景\n- 下一章的线索"}); err != nil {
			t.Fatal(err)
		}
	}
	a.openCardPicker()
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("卡片预览") {
		t.Fatalf("missing preview: %v", tt.Texts())
	}
	shot := func(name string) {
		if os.Getenv("ARCMD_SNAPSHOT") != "" {
			savePNG(t, filepath.Join(snapshotDir(t, ""), name+".png"), tt)
		}
	}
	shot("card-picker-wide")
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	if a.cardPicker.selected != 15 {
		t.Fatalf("keyboard wrap selected %d", a.cardPicker.selected)
	}
	tt.Resize(600, 650)
	tt.Advance(200 * time.Millisecond)
	shot("card-picker-narrow")
	if tt.HasText("卡片预览") || !tt.HasText(i18n.T("引用嵌入 (↩)")) {
		t.Fatal("narrow picker should show one list with actions")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.cardPicker.open {
		t.Fatal("did not insert selected card")
	}
}
