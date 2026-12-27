package app

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/cards"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func writeSamplePNG(t *testing.T, dst string, c color.RGBA) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 160, 110))
	for y := 0; y < 110; y++ {
		for x := 0; x < 160; x++ {
			img.Set(x, y, color.RGBA{
				R: uint8((int(c.R) + x/2) % 256),
				G: uint8((int(c.G) + y/2) % 256),
				B: c.B,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCardAssetsResolveAfterConversionAndCrossSpaceInsertion(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	other := a.state.Get(addSpace(t, a, "Images", nil))
	card, _, err := cards.Save(sp.Root, cards.Card{Title: "Figure", SpaceID: sp.ID, Body: "![图](assets/sample.png)", Source: cards.Source{Kind: cards.SourceDoc, Path: "引用.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "卡片/assets/sample.png", "original image"); err != nil {
		t.Fatal(err)
	}
	a.refreshCards()
	for _, room := range []*space.Space{sp, other} {
		for rel, data := range map[string]string{"notes/target.md": "", "notes/assets/sample.png": "other image", "引用.md": room.Name} {
			if err := vault.Write(room.Root, rel, data); err != nil {
				t.Fatal(err)
			}
		}
		a.openAnywhere(room.ID, "notes/target.md")
		tt.Frame()
		a.insertCardIntoActiveDoc(card, false)
		d := a.doc
		b := d.ed.Doc.Blocks[0]
		copy, ok := a.resolveCardByRef(d, b.URL)
		if !ok {
			t.Fatalf("unresolved embed %q", b.URL)
		}
		if room != sp && copy.ID == card.ID {
			t.Error("an independent cross-space copy retained the original card ID")
		}
		a.convertCardEmbedToPlain(d, b.ID, b.URL)
		img := d.ed.Doc.Blocks[0]
		full, err := resolveSpaceImage(room, d.rel, img.URL)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(full)
		if err != nil || string(data) != "original image" {
			t.Errorf("converted image in %s = %q (%s), %v", room.Name, data, img.URL, err)
		}
		if room != sp {
			a.openCardSource(copy)
			tt.Frame()
			if a.doc.space != sp || a.doc.rel != "引用.md" {
				t.Fatal("opening the copy's source navigated to the wrong space")
			}
			if related := a.relatedCardsForDoc(a.doc); len(related) != 2 {
				t.Errorf("the original document shows %d related cards, want both copies", len(related))
			}
		}
	}
}

func TestCardCropPublishesOnlyInChosenSpace(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	other := a.state.Get(addSpace(t, a, "Clippings", nil))
	pdf := &document{space: sp, rel: "Books/source.pdf"}
	a.openCreateCardFromPDFCrop(pdf, []byte("captured pixels"), "excerpt", 2)
	tt.Frame()
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	a.openCreateCardFromPDFCrop(pdf, []byte("captured pixels"), "excerpt", 2)
	a.cardModal.spaceID = other.ID
	if !a.saveCardModal() {
		t.Fatal("save crop in another space")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, cards.DirName, "assets")); !os.IsNotExist(err) {
		t.Errorf("draft left attachments in the initial space: %v", err)
	}
	found := a.cardIndex.ForSource(sp.ID, cards.SourcePDF, pdf.rel)
	if len(found) != 1 || found[0].SpaceID != other.ID || found[0].Source.Locator != "page=3" {
		t.Fatalf("saved crop origin = %+v", found)
	}
	full, err := resolveSpaceImage(other, found[0].RelPath, found[0].CoverImage)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(full); err != nil || string(got) != "captured pixels" {
		t.Fatalf("saved crop image = %q, %v", got, err)
	}
}

func TestCrossSpaceInsertionFailureKeepsDocumentAndExistingAssets(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	other := a.state.Get(addSpace(t, a, "Target", nil))
	card, _, err := cards.Save(sp.Root, cards.Card{Title: "Pictures", SpaceID: sp.ID,
		Body: "![](assets/keep.png)\n\n![](assets/new.png)\n\n![](assets/missing.png)"})
	if err != nil {
		t.Fatal(err)
	}
	for _, asset := range []string{"keep.png", "new.png"} {
		if err := vault.Write(sp.Root, "卡片/assets/"+asset, asset); err != nil {
			t.Fatal(err)
		}
	}
	if err := vault.Write(other.Root, "卡片/assets/keep.png", "keep.png"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(other.Root, "target.md", "untouched"); err != nil {
		t.Fatal(err)
	}
	a.openAnywhere(other.ID, "target.md")
	tt.Frame()
	before := editor.ExportMarkdown(a.doc.ed.Doc)
	a.insertCardIntoActiveDoc(card, false)
	if got := editor.ExportMarkdown(a.doc.ed.Doc); got != before {
		t.Errorf("insertion left a dangling embed: %q", got)
	}
	files, err := os.ReadDir(filepath.Join(other.Root, cards.DirName, "assets"))
	if err != nil || len(files) != 1 || files[0].Name() != "keep.png" {
		t.Fatalf("partial copy changed assets: %v, %v", files, err)
	}
}

func TestExternalCardEditRefreshesLibraryAndKeepsModalDraft(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	card, _, err := cards.Save(sp.Root, cards.Card{Title: "Local", Body: "old body", SpaceID: sp.ID})
	if err != nil {
		t.Fatal(err)
	}
	a.openCardsLibrary()
	a.openCardModal(card, false)
	a.cardModal.body = "draft"
	card.Body = "edited externally"
	if err := vault.Write(sp.Root, card.RelPath, cards.Format(card)); err != nil {
		t.Fatal(err)
	}
	a.filesChanged(sp.ID, []mygo.FileEvent{{Path: card.RelPath, Op: mygo.FileWrite}})
	tt.Frame()
	if got := a.cardIndex.Query(cards.Filter{Query: "externally"}); len(got) != 1 {
		t.Error("disk edit was not reflected in the open card index")
	}
	if a.saveCardModal() || !a.cardModal.open || a.cardModal.body != "draft" {
		t.Error("saving a stale modal overwrote the external edit or discarded the draft")
	}
	raw, _ := vault.Read(sp.Root, card.RelPath)
	if !strings.Contains(raw, "edited externally") {
		t.Error("on-disk card content was overwritten")
	}
}

func TestOpenCardDocumentFollowsModalRename(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	card, _, err := cards.Save(sp.Root, cards.Card{Title: "Before", SpaceID: sp.ID, Body: "first"})
	if err != nil {
		t.Fatal(err)
	}
	a.openIn(sp, card.RelPath)
	tt.Frame()
	a.openCardModal(card, false)
	a.cardModal.title, a.cardModal.body = "After", "updated"
	if !a.saveCardModal() || a.doc.rel != "卡片/After.md" || !strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "updated") {
		t.Fatal("the open Markdown document did not follow the saved card")
	}
	updated, ok := a.cardIndex.FindByRel(sp.ID, a.doc.rel)
	if !ok {
		t.Fatal("missing saved card")
	}
	a.doc.ed.Engine.Insert(model.NewBlock("paragraph", "unsaved"))
	a.openCardModal(updated, false)
	a.cardModal.title = "Conflicting"
	if a.saveCardModal() || !a.cardModal.open || !strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "unsaved") {
		t.Fatal("a second editor overwrote a dirty card document")
	}
}

func TestUndoNewCardInsertionCanBeRedone(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	if err := vault.Write(sp.Root, "target.md", "original text\n"); err != nil {
		t.Fatal(err)
	}
	a.openIn(sp, "target.md")
	tt.Frame()
	d := a.doc
	before := editor.ExportMarkdown(d.ed.Doc)
	a.openCardPicker()
	tt.Frame()
	if err := tt.Click("+ 新建并插入卡片"); err != nil {
		t.Fatal(err)
	}
	a.cardModal.title = "New card"
	a.cardModal.body = "card body"
	if !a.saveCardModal() {
		t.Fatal("could not save card from the picker")
	}
	tt.Frame()
	after := editor.ExportMarkdown(d.ed.Doc)
	if !strings.Contains(after, "![[卡片/New card]]") {
		t.Fatalf("missing insertion in %q", after)
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if got := editor.ExportMarkdown(d.ed.Doc); got != before {
		t.Fatalf("undo left an embed in the document: %q", got)
	}
	d.ed.Redo()
	if got := editor.ExportMarkdown(d.ed.Doc); got != after {
		t.Fatalf("redo did not restore the embed: %q", got)
	}
	if card, ok := a.resolveCardByRef(d, d.ed.Doc.Blocks[1].URL); !ok || strings.TrimSpace(card.Body) != "card body" {
		t.Fatalf("redo could not resolve the original card body: found=%v, body=%q", ok, card.Body)
	}
}

func TestDeleteOpenCardProtectsEditsAndRestoresOriginalPath(t *testing.T) {
	a, tt := newTestApp(t)
	a.trashFile = os.Remove
	sp := a.state.ActiveSpace()
	card, _, err := cards.Save(sp.Root, cards.Card{Title: "Figure", SpaceID: sp.ID, Body: "![figure](Figure.assets/sample.png)"})
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(sp.Root, "卡片/Figure.assets/sample.png", "picture"); err != nil {
		t.Fatal(err)
	}
	a.openIn(sp, card.RelPath)
	tt.Frame()
	a.doc.ed.Engine.Insert(model.NewBlock("paragraph", "unsaved"))
	a.deleteCard(card)
	if _, err := vault.Read(sp.Root, card.RelPath); err != nil || !strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "unsaved") {
		t.Fatal("deleting the library card removed a file still being edited")
	}
	a.doc.ed.Undo()
	a.deleteCard(card)
	tt.Frame()
	if a.residentDocument(sp.ID, card.RelPath) != nil {
		t.Fatal("deleted card is still open as a document")
	}
	if err := tt.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	if raw, err := vault.Read(sp.Root, card.RelPath); err != nil || !card.MatchesContent(raw) {
		t.Fatal("undo did not restore the card under its original name")
	}
}

func TestCardsEndToEndWorkflow(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 800)
	tt.Frame()

	sp := a.state.ActiveSpace()
	if sp == nil {
		t.Fatal("missing active space")
	}

	// Create a source article.
	if err := vault.Write(sp.Root, "原文章.md", "# 原文章\n\n费曼学习法强调以教代学。\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("原文章.md")
	tt.Frame()

	// Create a knowledge card from selection in the article.
	a.openCreateCardFromSelection(a.doc, "费曼学习法强调以教代学。", "", a.doc.ed.Doc.Blocks[1].ID)
	tt.Frame()
	if !a.cardModal.open {
		t.Fatal("card modal should open")
	}
	a.cardModal.title = "费曼学习法"
	a.cardModal.tags = []string{"学习", "思维"}
	if !a.saveCardModal() {
		t.Fatal("saveCardModal failed")
	}
	tt.Frame()

	// Verify 卡片/ folder is hidden from sidebar file tree.
	a.refreshTree()
	for _, n := range a.tree {
		if n.Dir && n.Name == cards.DirName {
			t.Fatalf("sidebar tree should hide %q folder", cards.DirName)
		}
	}

	// Open Library -> Cards and verify the card appears and filters work.
	a.openCardsLibrary()
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("知识卡片") || !tt.HasText("费曼学习法") {
		t.Fatalf("card library missing expected card")
	}

	// Pinyin search filter matches "费曼" via "feiman".
	a.cardUI.query = "feiman"
	a.modelChanged()
	tt.Frame()
	if !tt.HasText("费曼学习法") {
		t.Fatalf("pinyin search did not match card")
	}
	a.cardUI.query = ""
	a.closeLibrary()
	tt.Frame()

	// Create a target article and insert the card as a live embed.
	if err := vault.Write(sp.Root, "新文章.md", "# 新文章\n\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.open("新文章.md")
	tt.Frame()

	all := a.ensureCardIndex().All()
	if len(all) != 1 {
		t.Fatalf("expected 1 indexed card, got %d", len(all))
	}
	a.insertCardIntoActiveDoc(all[0], false)
	tt.Frame()

	md := editor.ExportMarkdown(a.doc.ed.Doc)
	if !strings.Contains(md, "![[卡片/费曼学习法]]") {
		t.Fatalf("expected live card embed in markdown, got:\n%s", md)
	}

	// Convert the live embed into plain editable content in one undoable step.
	var embedID string
	for _, b := range a.doc.ed.Doc.Blocks {
		if b.Kind == "image" && strings.Contains(b.URL, "卡片/费曼学习法") {
			embedID = b.ID
			break
		}
	}
	if embedID == "" {
		t.Fatal("missing embedded card block")
	}
	a.convertCardEmbedToPlain(a.doc, embedID, "卡片/费曼学习法")
	tt.Frame()
	mdPlain := editor.ExportMarkdown(a.doc.ed.Doc)
	if strings.Contains(mdPlain, "![[卡片/费曼学习法]]") || !strings.Contains(mdPlain, "以教代学") {
		t.Fatalf("convertCardEmbedToPlain failed:\n%s", mdPlain)
	}

	// Single undo restores the live card embed.
	a.doc.ed.Undo()
	tt.Frame()
	if !strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "![[卡片/费曼学习法]]") {
		t.Fatalf("undo did not restore live card embed")
	}

	// Verify related cards appear for the original article.
	a.open("原文章.md")
	tt.Frame()
	relCards := a.relatedCardsForDoc(a.doc)
	if len(relCards) != 1 || relCards[0].Title != "费曼学习法" {
		t.Fatalf("relatedCardsForDoc = %+v, want 费曼学习法", relCards)
	}
}

func TestCardSelectionStagesImagesWithMath(t *testing.T) {
	a, tt := newTestApp(t)
	src := a.state.ActiveSpace()
	dest := a.state.Get(addSpace(t, a, "Cards", nil))
	const md = "Inline $x^2$.\n\n![plot](plots/graph.png)\n\n`![example](plots/graph.png)`"
	if err := vault.Write(src.Root, "notes/example.md", md); err != nil {
		t.Fatal(err)
	}
	writeSamplePNG(t, filepath.Join(src.Root, "notes/plots/graph.png"), color.RGBA{84, 132, 224, 255})
	a.openAnywhere(src.ID, "notes/example.md")
	settle(tt)
	a.doc.ed.SetSelection(0, a.doc.ed.Len())
	body, id := a.doc.ed.CardSelectionMarkdown()
	a.openCreateCardFromSelection(a.doc, body, "", id)
	a.cardModal.spaceID = dest.ID
	if !a.saveCardModal() {
		t.Fatal("could not save the mixed selection")
	}
	items := a.ensureCardIndex().All()
	if len(items) != 1 || items[0].SpaceID != dest.ID || items[0].CoverImage == "" ||
		!strings.Contains(items[0].Body, "Inline $x^2$") ||
		!strings.Contains(items[0].Body, "`![example](plots/graph.png)`") {
		t.Fatalf("reopened selection = %+v", items)
	}
	if res := a.cardCoverImage(items[0]); res.Bitmap == nil {
		t.Fatal("selected image could not be loaded relative to the saved card")
	}
}

func TestKnowledgeCardFormulaPreviewSnapshot(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1180, 760)
	const inline = `Inline $x^2$ and $g=(1,1)^\top$.`
	const matrix = `\mathcal I_1=\operatorname{Diag}(1,3)`
	const fraction = `\frac{1}{2}`
	body := inline + "\n\n$$\n" + matrix + "\n$$\n\n$$\n" + fraction + "\n$$"
	if err := writeNative(root(a), "Formulas.arcmd", "# Source\n\n"+body); err != nil {
		t.Fatal(err)
	}
	a.open("Formulas.arcmd")
	settle(tt)
	ed := a.doc.ed
	ed.SetSelection(ed.Doc.Leaves()[1].Start, ed.Len())
	a.editorActions(func(title, _ string, run func()) {
		if title == "从选区创建知识卡片…" {
			run()
		}
	})
	if !a.cardModal.open || a.cardModal.body != body {
		t.Fatalf("card draft = %q, want %q", a.cardModal.body, body)
	}
	settle(tt)
	if err := tt.Click("文字"); err != nil {
		t.Fatal(err)
	}
	a.cardModal.title = "Matrix notation"
	t.Run("DraftSnapshot", func(t *testing.T) {
		dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the card creation preview")
		a.modelChanged()
		settle(tt)
		savePNG(t, filepath.Join(dir, "knowledge-card-formulas-draft.png"), tt)
	})
	if !a.saveCardModal() {
		t.Fatal("could not save the card")
	}
	a.cardIndex = nil
	items := a.ensureCardIndex().All()
	if len(items) != 1 || items[0].Kind != cards.KindText || strings.TrimSpace(items[0].Body) != body {
		t.Fatalf("reopened cards = %+v", items)
	}
	a.openCardsLibrary()
	settle(tt)
	if err := tt.Click("Matrix notation"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if !a.cardUI.detailOpen || !tt.HasExactText(body) {
		t.Fatal("the detail should expose the full formula source for accessibility")
	}
	t.Run("Snapshot", func(t *testing.T) {
		dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render the formula card in the grid and detail")
		savePNG(t, filepath.Join(dir, "knowledge-card-formulas.png"), tt)
		tt.Resize(720, 760)
		settle(tt)
		savePNG(t, filepath.Join(dir, "knowledge-card-formulas-narrow.png"), tt)
		a.closeLibrary()
		a.openCardPicker()
		tt.Resize(1180, 760)
		settle(tt)
		savePNG(t, filepath.Join(dir, "knowledge-card-formulas-picker.png"), tt)
	})
}

func TestCardsSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render knowledge cards")
	for _, mode := range []string{"library", "library-dark", "library-narrow", "album", "modal", "modal-short", "embed"} {
		t.Run(mode, func(t *testing.T) {
			a, tt := newTestApp(t)
			tt.Resize(1280, 820)
			if mode == "library-narrow" || mode == "modal-short" {
				tt.Resize(760, 560)
			}
			if mode == "library-dark" {
				tt.SetDark(true)
			}
			tt.Frame()

			sp := a.state.ActiveSpace()
			writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover1.png"), color.RGBA{72, 132, 224, 255})
			writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover2.png"), color.RGBA{220, 128, 64, 255})

			seedCards := []cards.Card{
				{
					Kind:  cards.KindQuote,
					Title: "费曼学习法的核心",
					Tags:  []string{"学习方法", "认知"},
					Source: cards.Source{
						Kind:    cards.SourceEPUB,
						Path:    "书库/认知觉醒.epub",
						Locator: "chapter=4",
						Label:   "《认知觉醒》第 5 章",
					},
					Body: "如果你不能把一个概念简单地讲给外行听，说明你自己还没有真正理解它。",
				},
				{
					Kind:  cards.KindMixed,
					Title: "渐进式披露界面原则",
					Tags:  []string{"设计", "交互"},
					Source: cards.Source{
						Kind:  cards.SourceURL,
						URL:   "https://design.example.com/progressive-disclosure",
						Label: "design.example.com",
					},
					Body: "![](assets/cover1.png)\n\n先呈现最常用的核心操作，把高级选项自然收进二级菜单，降低认知负担。",
				},
				{
					Kind:  cards.KindImage,
					Title: "莫兰迪配色灵感",
					Tags:  []string{"灵感相册", "配色"},
					Body:  "![](assets/cover2.png)",
				},
				{
					Kind:  cards.KindImage,
					Title: "极简版式构图参考",
					Tags:  []string{"灵感相册"},
					Body:  "![](assets/cover1.png)",
				},
				{
					Kind:  cards.KindText,
					Title: "卡片盒笔记法三条准则",
					Tags:  []string{"写作", "PKM"},
					Body:  "1. 每张卡片只表达一个原子观点。\n2. 用自己的话重写而不是复制粘贴。\n3. 随时建立卡片之间的关联。",
				},
			}
			var firstCard cards.Card
			for i, c := range seedCards {
				saved, _, err := cards.Save(sp.Root, c)
				if err != nil {
					t.Fatal(err)
				}
				if i == 0 {
					firstCard = saved
				}
			}
			a.refreshCards()

			switch mode {
			case "library", "library-dark", "library-narrow":
				a.openCardInLibrary(firstCard.ID, sp.ID)
				tt.Advance(250 * time.Millisecond)
			case "album":
				a.cardUI.kind = cards.KindImage
				a.openCardsLibrary()
				tt.Advance(250 * time.Millisecond)
			case "modal", "modal-short":
				a.openCardModal(firstCard, false)
				if mode == "modal-short" {
					a.cardModal.editSource = true
				}
				tt.Advance(200 * time.Millisecond)
			case "embed":
				md := "# 长文写作草稿\n\n在文章中直接引入已经整理好的知识卡片，修改原卡片时此处自动同步：\n\n![[卡片/费曼学习法的核心]]\n\n接下来展开详细案例分析。\n"
				if err := vault.Write(sp.Root, "长文写作草稿.md", md); err != nil {
					t.Fatal(err)
				}
				a.refreshTree()
				a.open("长文写作草稿.md")
				tt.Advance(250 * time.Millisecond)
			}
			tt.Frame()
			savePNG(t, filepath.Join(dir, "cards-"+mode+".png"), tt)
		})
	}
}

func TestCardLibraryFilterAndSaveThroughControls(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	tt.Frame()
	sp := a.state.ActiveSpace()
	if _, _, err := cards.Save(sp.Root, cards.Card{Title: "Reference", Body: "reference body"}); err != nil {
		t.Fatal(err)
	}
	a.openCardsLibrary()
	tt.Advance(300 * time.Millisecond)
	if err := tt.Focus("搜索卡片标题、内容、标签或来源…"); err != nil {
		t.Fatal(err)
	}
	tt.Type("absent")
	tt.Frame()
	if !tt.HasText("没有匹配的卡片") || tt.HasText("Reference") {
		t.Error("typing in the library search did not filter the results")
	}
	a.openNewCardModal()
	tt.Frame()
	tt.Type("Fresh card")
	tt.Frame()
	// Source selector is visible by default with no expand/collapse jitter,
	// redundant markdown placeholder heading is removed, and "添加图片…" sits in the footer.
	if !tt.HasText("从空间选择") {
		t.Error("source selector should be visible by default")
	}
	if tt.HasText("卡片内容（支持 Markdown）") {
		t.Error("redundant markdown label should be removed")
	}
	if !tt.HasText("添加图片…") {
		t.Error("add image button should be visible in modal footer")
	}
	titleBefore, okBefore := tt.Find("Fresh card")
	// Top pure-icon mode switcher toggles cleanly between content editing and card preview
	// while keeping the title input fixed in place.
	if err := tt.Click("卡片预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.cardModal.previewMode {
		t.Error("clicking 卡片预览 did not switch to preview mode")
	}
	if titleAfter, okAfter := tt.Find("Fresh card"); okBefore && okAfter && titleBefore != titleAfter {
		t.Errorf("title input moved across preview toggle: before=%+v after=%+v", titleBefore, titleAfter)
	}
	if err := tt.Click("保存卡片"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.cardModal.open || len(a.ensureCardIndex().Query(cards.Filter{Query: "Fresh card"})) != 1 {
		t.Fatal("save stayed disabled after entering a title")
	}
}

func TestCardPickerInsertsFilteredResultWithEnter(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	sp := a.state.ActiveSpace()
	for _, title := range []string{"First title", "Second title"} {
		if _, _, err := cards.Save(sp.Root, cards.Card{Title: title, Body: title}); err != nil {
			t.Fatal(err)
		}
	}
	a.openCardPicker()
	tt.Frame()
	tt.Type("First")
	tt.Frame()
	if tt.HasText("Second title") || !tt.HasText("First title") {
		t.Fatal("picker did not filter after typing")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.cardPicker.open || !strings.Contains(editor.ExportMarkdown(a.doc.ed.Doc), "![[卡片/First title]]") {
		t.Fatal("Enter did not embed the filtered card")
	}
}

func TestRenamedCardPreservesLiveEditsAndCodeExamples(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Frame()
	sp := a.state.ActiveSpace()
	card, _, err := cards.Save(sp.Root, cards.Card{Title: "Alpha", Body: "card"})
	if err != nil {
		t.Fatal(err)
	}
	body := "![[卡片/Alpha|Alias]]\n\n```md\n![[卡片/Alpha]]\n```\n"
	for _, rel := range []string{"Live.md", "Closed.md"} {
		if err := vault.Write(sp.Root, rel, body); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshTree()
	a.open("Live.md")
	tt.Frame()
	d := a.doc
	d.ed.Engine.Insert(model.NewBlock("paragraph", "unsaved prose"))
	a.openCardModal(card, false)
	a.cardModal.title = "Beta"
	if !a.saveCardModal() {
		t.Fatal("rename failed")
	}
	if err := d.save(); err != nil {
		t.Fatalf("a card rename conflicted with unsaved prose: %v", err)
	}
	for _, rel := range []string{"Live.md", "Closed.md"} {
		raw, err := vault.Read(sp.Root, rel)
		if err != nil {
			t.Fatal(err)
		}
		doc := editor.ImportMarkdown(raw)
		var embed, example bool
		for _, b := range doc.Blocks {
			if b.Kind == "image" && strings.TrimPrefix(b.URL, "/") == "卡片/Beta" && b.Text() == "Alias" {
				embed = true
			}
			if b.Kind == "code" && strings.Contains(b.Text(), "![[卡片/Alpha]]") {
				example = true
			}
		}
		if !embed || !example || (rel == "Live.md" && !strings.Contains(raw, "unsaved prose")) {
			t.Errorf("%s after rename:\n%s", rel, raw)
		}
	}
}

func TestCardDraftPreviewsAndSavesResizedImage(t *testing.T) {
	a, _ := newTestApp(t)
	src := a.state.ActiveSpace()
	dest := a.state.Get(addSpace(t, a, "Album", nil))
	const body = "<img src=\"plots/fig.png\" alt=\"plot\" width=\"48\">"
	source := &document{space: src, rel: "notes/lab.md"}
	writeSamplePNG(t, filepath.Join(src.Root, "notes/plots/fig.png"), color.RGBA{15, 30, 233, 255})
	a.openCreateCardFromSelection(source, body, "", "")
	m := &a.cardModal
	m.spaceID = dest.ID
	c := a.cardModalPreview()
	if !m.open || c.CoverImage == "" || len((*m.assets)[c.CoverImage]) == 0 || !strings.Contains(c.Body, `width="48"`) {
		t.Fatalf("resized image not staged in draft: %q", c.Body)
	}
	checkPixels := func(preview cardPreviewOptions) {
		t.Helper()
		tt := ui.NewTester(func() {
			th := ui.Current().Theme()
			a.cardBodyPreview(th, c, 12, 1.45, th.Text, preview)
		}, 250, 90)
		tt.Frame()
		img := tt.Image()
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				p := img.RGBAAt(x, y)
				if p.B == 233 && p.R < 100 && p.G < 100 {
					return
				}
			}
		}
		t.Fatal("the image-only preview has no pixels from the illustration")
	}
	checkPixels(cardPreviewOptions{lines: 2, draftAssets: *m.assets})
	if !a.saveCardModal() {
		t.Fatal("resized image was not saved")
	}
	c = a.ensureCardIndex().All()[0]
	checkPixels(cardPreviewOptions{lines: 2})
}

func TestCardAssetScopeAndReadLimit(t *testing.T) {
	sp := &space.Space{Root: t.TempDir()}
	if err := vault.Write(sp.Root, "plots/figure.png", "small"); err != nil {
		t.Fatal(err)
	}
	file, err := locateCardAsset(sp, "notes/lab.md", "../plots/figure.png")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := file.read(5); err != nil || string(data) != "small" {
		t.Fatalf("bounded read = %q, %v", data, err)
	}
	if _, err := file.read(4); err == nil {
		t.Fatal("accepted an oversized asset")
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(sp.Root, "elsewhere")); err != nil {
		t.Skip(err)
	}
	if _, err := locateCardAsset(sp, "notes/lab.md", "../elsewhere"); !errors.Is(err, vault.ErrOutside) {
		t.Fatalf("out-of-space location = %v, want ErrOutside", err)
	}
}

func TestPassiveCardPreviewUsesOnlyCachedRemoteImages(t *testing.T) {
	a, _ := newTestApp(t)
	c := cards.Card{SpaceID: a.state.ActiveSpace().ID, CoverImage: "https://example.invalid/figure.png"}
	a.search.async = true
	a.runAsync = func(func()) {}
	if res := a.cardCoverImage(c); res.Loading || res.HasVisual() || res.Problem != editor.ImageRemote {
		t.Fatalf("uncached remote thumbnail = %+v", res)
	}
	writeSamplePNG(t, a.remoteImageCachePath(c.CoverImage), color.RGBA{100, 98, 24, 255})
	a.search.async = false
	if res := a.cardCoverImage(c); !res.HasVisual() || res.Local {
		t.Fatal("cached remote thumbnail unavailable")
	}
}

func TestCardMultiImageCoverPickerAndPositionPersistence(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	tt.Frame()
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "one.png"), color.RGBA{200, 60, 40, 255})
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "two.png"), color.RGBA{40, 120, 220, 255})

	a.openNewCardModal()
	a.cardModal.title = "双图封面测试"
	a.cardModal.body = "![图一](assets/one.png)\n\n说明文字\n\n![图二](assets/two.png)"
	a.modelChanged()
	tt.Frame()

	// Pick the second image as cover through the modal's thumbnail picker,
	// switch to preview, and enable full-fit cover mode ("完整显示").
	if err := tt.Click("设为封面 2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("卡片预览"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("完整显示"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.cardModal.coverFull {
		t.Fatal("clicking 完整显示 did not enable coverFull")
	}
	a.cardModal.coverX = 0.35
	a.cardModal.coverY = -0.5
	if !a.saveCardModal() {
		t.Fatal("save multi-image card failed")
	}
	saved, ok := a.cardIndex.FindByRel(sp.ID, "卡片/双图封面测试.md")
	if !ok {
		t.Fatal("saved card not indexed")
	}
	if saved.Cover != "assets/two.png" || saved.CoverImage != "assets/two.png" {
		t.Fatalf("saved cover = (%q, %q), want assets/two.png", saved.Cover, saved.CoverImage)
	}
	if !saved.IsCoverContain() {
		t.Fatalf("saved CoverFit = %q, want contain", saved.CoverFit)
	}
	if saved.CoverX != 0.35 || saved.CoverY != -0.5 {
		t.Fatalf("saved cover pos = (%v, %v), want (0.35, -0.5)", saved.CoverX, saved.CoverY)
	}

	// Verify full-fit cover height auto-fits wide images and never exceeds maxH for tall images.
	wideBmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 400, 100)))
	tallBmp := ui.NewBitmap(image.NewRGBA(image.Rect(0, 0, 100, 400)))
	if h := cardCoverDisplayHeight(wideBmp, 300, 188, true); h != 75 {
		t.Fatalf("wide full-fit height = %v, want 75", h)
	}
	if h := cardCoverDisplayHeight(tallBmp, 300, 188, true); h != 188 {
		t.Fatalf("tall full-fit height = %v, want capped 188", h)
	}
}

func TestCardSourceSearchReusesSpacesAndFullTextIndex(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	otherID := addSpace(t, a, "读书库", map[string]string{
		"深度学习笔记.md": "# 深度学习笔记\n\n这里讨论了独特的反向传播优化技巧。\n",
	})
	if err := vault.Write(sp.Root, "项目计划.md", "# 项目计划\n\n核心关键词：量子退火算法。\n"); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.refreshSearch()
	tt.Frame()

	// Empty query lists existing documents in the scoped space.
	allDocs := a.cardSourceCandidates("", "")
	if len(allDocs) < 2 {
		t.Fatalf("expected documents across spaces, got %+v", allDocs)
	}

	// Fuzzy filename search across all spaces finds document in the other space.
	byTitle := a.cardSourceCandidates("", "深度学习")
	if len(byTitle) == 0 || byTitle[0].SpaceID != otherID || byTitle[0].RelPath != "深度学习笔记.md" {
		t.Fatalf("title search failed: %+v", byTitle)
	}

	// Full-text content search reuses ArcMD's search index and surfaces snippet.
	byBody := a.cardSourceCandidates("", "量子退火算法")
	if len(byBody) == 0 || byBody[0].RelPath != "项目计划.md" || byBody[0].Snippet == "" {
		t.Fatalf("full-text source search failed: %+v", byBody)
	}

	// Applying a candidate populates source metadata cleanly.
	a.openNewCardModal()
	a.applyCardModalSourceCandidate(byTitle[0])
	src := a.cardModalSource()
	if src.SpaceID != otherID || src.Path != "深度学习笔记.md" || src.Kind != cards.SourceDoc || src.Label != "深度学习笔记" {
		t.Fatalf("applied source = %+v", src)
	}
}

func TestCardDeleteModalOptionalAssetRemovalAndUndo(t *testing.T) {
	a, tt := newTestApp(t)
	a.trashFile = os.Remove
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "only.png"), color.RGBA{10, 120, 80, 255})
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "shared.png"), color.RGBA{80, 10, 120, 255})
	if err := vault.Write(sp.Root, "other.md", "![](卡片/assets/shared.png)\n"); err != nil {
		t.Fatal(err)
	}
	c, _, err := cards.Save(sp.Root, cards.Card{
		Title:   "带图卡片",
		SpaceID: sp.ID,
		Body:    "![](assets/only.png)\n\n![](assets/shared.png)",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCards()
	tt.Frame()

	// Requesting delete opens the optional assets confirmation modal.
	a.requestDeleteCard(c)
	tt.Frame()
	if !a.cardDeleteModal.open || len(a.cardDeleteModal.assets) != 2 {
		t.Fatalf("delete modal state = %+v", a.cardDeleteModal)
	}
	var onlyIdx, sharedIdx = -1, -1
	for i, it := range a.cardDeleteModal.assets {
		if it.name == "only.png" {
			onlyIdx = i
		}
		if it.name == "shared.png" {
			sharedIdx = i
		}
	}
	if onlyIdx < 0 || sharedIdx < 0 || a.cardDeleteModal.assets[onlyIdx].shared || !a.cardDeleteModal.assets[sharedIdx].shared {
		t.Fatalf("shared detection mismatch: %+v", a.cardDeleteModal.assets)
	}

	// Toggle master checkbox: selects unshared asset, skips shared asset.
	label := fmt.Sprintf("同时删除关联的附件文件（%d 个，共 %s）", 1, formatAttachmentBytes(a.cardDeleteModal.assets[onlyIdx].size))
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.cardDeleteModal.assets[onlyIdx].selected || a.cardDeleteModal.assets[sharedIdx].selected {
		t.Fatalf("master toggle selection mismatch: %+v", a.cardDeleteModal.assets)
	}

	a.confirmDeleteCardModal()
	tt.Frame()
	if _, err := os.Stat(filepath.Join(sp.Root, cards.DirName, "assets", "only.png")); !os.IsNotExist(err) {
		t.Fatal("selected unshared asset was not deleted")
	}
	if _, err := os.Stat(filepath.Join(sp.Root, cards.DirName, "assets", "shared.png")); err != nil {
		t.Fatal("shared asset should have been preserved")
	}

	// Undo restores both the card and the deleted asset.
	if err := tt.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if _, err := os.Stat(filepath.Join(sp.Root, cards.DirName, "assets", "only.png")); err != nil {
		t.Fatal("undo did not restore the deleted card asset")
	}
	if _, err := vault.Read(sp.Root, c.RelPath); err != nil {
		t.Fatal("undo did not restore the card file")
	}
}

func TestCardDetailQuickEditReadOnlyToggleAndCopy(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	c, _, err := cards.Save(sp.Root, cards.Card{
		Title:   "原子概念",
		SpaceID: sp.ID,
		Body:    "原始内容段落",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.openCardInLibrary(c.ID, sp.ID)
	settle(tt)

	// Default read-only mode exposes the top-right copy button, quick-edit toggle,
	// and reuses the persistent rich-text editor.
	if _, ok := tt.Find("复制卡片内容"); !ok {
		t.Fatalf("missing top-right copy icon button in read-only detail: %q", tt.Texts())
	}
	if a.cardUI.detailEd == nil || !a.cardUI.detailEd.ReadOnly {
		t.Fatal("expected read-only rich editor in card detail preview")
	}
	if err := tt.Click("快速编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.cardUI.detailEditing || a.cardUI.detailEd == nil || a.cardUI.detailEd.ReadOnly {
		t.Fatal("clicking quick-edit icon did not unlock the inline rich editor")
	}

	// Edit through the reused rich editor directly and save via the top-right read-only toggle.
	a.cardUI.detailEd.Engine.Edit(func() {
		a.cardUI.detailEd.Doc.Blocks = []*model.Block{model.NewBlock("paragraph", "快速修改后的内容")}
	})
	if err := tt.Click("只读模式"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.cardUI.detailEditing {
		t.Fatal("clicking read-only icon did not save and return to read-only mode")
	}
	updated, ok := a.cardIndex.FindByID(c.ID)
	if !ok || strings.TrimSpace(updated.Body) != "快速修改后的内容" {
		t.Fatalf("quick edit did not persist body: %+v", updated)
	}

	// Reveal card file location invokes the file-manager reveal hook on the exact card path.
	var revealed string
	a.revealFile = func(full string) { revealed = full }
	a.revealCardFile(updated)
	wantFull, _ := resolveFile(sp, updated.RelPath)
	if revealed != wantFull {
		t.Fatalf("revealCardFile = %q, want %q", revealed, wantFull)
	}

	// Scrolling a long card to the bottom must not leave the full-page 140px
	// document breathing margin below the metadata footer.
	longBody := strings.Repeat("这是一段较长的知识卡片正文内容，用于验证滚动到底部时不会出现大片多余空白。\n\n", 18)
	longCard, _, err := cards.Save(sp.Root, cards.Card{
		Title:   "长文本卡片",
		SpaceID: sp.ID,
		Tags:    []string{"AI"},
		Body:    longBody,
	})
	if err != nil {
		t.Fatal(err)
	}
	a.openCardInLibrary(longCard.ID, sp.ID)
	settle(tt)
	if a.cardUI.detailEd == nil {
		t.Fatal("missing detail editor for long card")
	}
	_, _, _, contentEnd, contentH := a.cardUI.detailEd.ScrollMetrics()
	// Metadata footer is ~55px tall; trailing blank space after contentEnd+footer
	// must stay compact (well below the 140px full-page document pageBottom).
	if tail := contentH - contentEnd; tail > 120 {
		t.Fatalf("excessive blank space at bottom of card detail: contentH=%v contentEnd=%v tail=%v", contentH, contentEnd, tail)
	}
}

func TestCardDigestAndDetailHeadingScaleSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render card digest and detail heading scale")
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	tt.Frame()

	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "art1.png"), color.RGBA{130, 140, 210, 255})
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "art2.png"), color.RGBA{45, 70, 130, 255})

	richCard, _, err := cards.Save(sp.Root, cards.Card{
		Kind:  cards.KindMixed,
		Title: "代码手绘线条感",
		Tags:  []string{"AI"},
		Body:  "# TASK OVERVIEW\n\n![](assets/art1.png)\n\nCreate one original, **human-drawn** artwork with `canvas` and [spec](https://example.com).\n\n---\n\n> Keep generous sky and tactile strokes.\n\n```js\nctx.strokeStyle = '#222';\nctx.lineWidth = 2;\n```\n\n| Layer | Opacity |\n| --- | --- |\n| Sky | 0.9 |\n\n## 1. REFERENCE ANALYSIS\n\nStudy the attached images strictly.\n\n![](assets/art2.png)\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	multiImgCard, _, err := cards.Save(sp.Root, cards.Card{
		Kind:  cards.KindMixed,
		Title: "3d破框视图",
		Tags:  []string{"AI"},
		Body:  "![](assets/art1.png)\n\n![](assets/art2.png)\n\n双图构图参考与说明文字。",
	})
	if err != nil {
		t.Fatal(err)
	}
	if multiImgCard.ImageCount != 2 {
		t.Fatalf("multiImgCard.ImageCount = %d, want 2", multiImgCard.ImageCount)
	}
	if _, _, err := cards.Save(sp.Root, cards.Card{
		Kind:  cards.KindText,
		Title: "列表样式卡片",
		Tags:  []string{"AI"},
		Body:  "1. 每张卡片只表达一个原子观点。\n2. 用自己的话重写而不是复制粘贴。\n3. 随时建立卡片之间的关联。",
	}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := cards.Save(sp.Root, cards.Card{
		Kind:  cards.KindText,
		Title: "Dot短篇小说工作流非常长的标题测试省略号风格",
		Tags:  []string{"AI"},
		Body:  "我上传了一个短篇小说的创作包，需要你帮助我用以下工作流程进行工作：\n\n一、工作流程：\n\n1. 先梳理人物小传与世界观设定。",
	}); err != nil {
		t.Fatal(err)
	}

	a.refreshCards()
	a.openCardInLibrary(richCard.ID, sp.ID)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("+1 图") {
		t.Fatalf("expected +1 图 badge on multi-image card cover, texts=%q", tt.Texts())
	}
	savePNG(t, filepath.Join(dir, "cards-digest-library.png"), tt)

	// Switching between cards must reuse cached digests and warm up detailEdCache.
	a.selectLibraryCard(multiImgCard)
	tt.Frame()
	prevEd := a.cardUI.detailEd
	a.selectLibraryCard(richCard)
	tt.Frame()
	a.selectLibraryCard(multiImgCard)
	tt.Frame()
	if a.cardUI.detailEd != prevEd {
		t.Fatal("expected switching back to a recently viewed card to reuse its cached detail editor")
	}

	// Also render all three embed sizes + compact alignments (left/center/right)
	// in a document: two manually paired compact cards side by side (pair=1),
	// left/center/right aligned standalone compact cards, one medium, one large.
	md := "# 创作笔记\n\n![[卡片/代码手绘线条感|size=compact]]\n\n![[卡片/3d破框视图|size=compact|pair=1]]\n\n![[卡片/Dot短篇小说工作流非常长的标题测试省略号风格|size=compact|align=left]]\n\n![[卡片/列表样式卡片|size=compact|align=center]]\n\n![[卡片/3d破框视图|size=compact|align=right]]\n\n![[卡片/代码手绘线条感]]\n\n![[卡片/代码手绘线条感|size=large]]\n"
	if err := vault.Write(sp.Root, "创作笔记.md", md); err != nil {
		t.Fatal(err)
	}
	a.closeLibrary()
	a.refreshTree()
	a.open("创作笔记.md")
	tt.Resize(1280, 2600)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	savePNG(t, filepath.Join(dir, "cards-digest-embed.png"), tt)
}

func TestCardDeleteRechecksAssetsAndUsesTrash(t *testing.T) {
	for _, mode := range []string{"shared", "new-reference", "replaced", "trash-error"} {
		t.Run(mode, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			asset := "卡片/assets/p.png"
			write := func(rel, body string) {
				t.Helper()
				if err := vault.Write(sp.Root, rel, body); err != nil {
					t.Fatal(err)
				}
			}
			write(asset, "original")
			c, _, err := cards.Save(sp.Root, cards.Card{SpaceID: sp.ID, Title: "A", Body: "![](assets/p.png)"})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "shared" {
				write("卡片/B.md", "![](assets/p.png)")
			}
			var calls int
			a.trashFile = func(p string) error {
				calls++
				if filepath.Base(p) != "A.md" {
					t.Fatalf("unexpected trash %q", p)
				}
				if mode == "trash-error" {
					return os.ErrPermission
				}
				return os.Remove(p)
			}
			a.requestDeleteCard(c)
			tt.Frame()
			if len(a.cardDeleteModal.assets) != 1 || a.cardDeleteModal.assets[0].shared != (mode == "shared") {
				t.Fatalf("assets: %+v", a.cardDeleteModal.assets)
			}
			if mode == "new-reference" {
				write("B.md", "![](卡片/assets/p.png)")
			}
			if mode == "replaced" {
				write(asset, "replacement")
			}
			a.cardDeleteModal.assets[0].selected = true
			a.confirmDeleteCardModal()
			if calls != 1 {
				t.Fatalf("trash calls %d", calls)
			}
			if _, err := vault.Read(sp.Root, asset); err != nil {
				t.Fatal(err)
			}
			if _, err := vault.Read(sp.Root, c.RelPath); (err == nil) != (mode == "trash-error") {
				t.Fatalf("card state: %v", err)
			}
		})
	}
}

func TestCrossSpaceCardPreservesChosenCoverOnNameCollision(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	dest := a.state.Get(addSpace(t, a, "Destination", nil))
	for _, url := range []string{"first.png", "chosen.png"} {
		if err := vault.Write(sp.Root, "卡片/assets/"+url, url); err != nil {
			t.Fatal(err)
		}
	}
	if err := vault.Write(dest.Root, "卡片/assets/chosen.png", "unrelated"); err != nil {
		t.Fatal(err)
	}
	c, _, err := cards.Save(sp.Root, cards.Card{SpaceID: sp.ID, Title: "multiple", Body: "![](assets/first.png)\n\n![](assets/chosen.png)", Cover: "assets/chosen.png", CoverX: .5, CoverFit: cards.CoverFitContain})
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(dest.Root, "target.md", ""); err != nil {
		t.Fatal(err)
	}
	a.openAnywhere(dest.ID, "target.md")
	tt.Frame()
	a.insertCardIntoActiveDoc(c, false)
	items := a.ensureCardIndex().Query(cards.Filter{SpaceID: dest.ID})
	if len(items) != 1 {
		t.Fatal("missing local copy")
	}
	got := items[0]
	full, err := resolveSpaceImage(dest, got.RelPath, got.CoverImage)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(full)
	if err != nil || string(raw) != "chosen.png" || got.Cover != got.CoverImage || got.CoverX != .5 || !got.IsCoverContain() {
		t.Fatalf("wrong cover: %+v %q %v", got, raw, err)
	}
}

func TestCardQuickEditSurvivesFilterAndCoverRefresh(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 800)
	sp := a.state.ActiveSpace()
	c, _, err := cards.Save(sp.Root, cards.Card{SpaceID: sp.ID, Title: "Draft", Body: "old"})
	if err != nil {
		t.Fatal(err)
	}
	a.openCardInLibrary(c.ID, sp.ID)
	settle(tt)
	if err := tt.Click("快速编辑"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	ed := a.cardUI.detailEd
	ed.Engine.Insert(model.NewBlock("paragraph", "unsaved"))
	a.cardUI.query = "no match"
	a.modelChanged()
	tt.Frame()
	if !tt.HasText("只读模式") {
		t.Fatal("filter hid the active draft")
	}
	changed := c
	changed.CoverImage = "assets/new.png"
	if a.ensureCardDetailEditor(changed, true) != ed {
		t.Fatal("cover change replaced editor")
	}
	a.selectLibraryCard(cards.Card{SpaceID: sp.ID, ID: "other"})
	if err := tt.Click("关闭详情"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.cardUI.detailEditing || !a.cardUI.detailOpen || a.cardUI.selectedID != c.ID || !strings.Contains(a.detailEditedBody(c), "unsaved") {
		t.Fatal("navigation discarded draft")
	}
	if err := tt.Click("只读模式"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	raw, err := vault.Read(sp.Root, c.RelPath)
	if err != nil || !strings.Contains(raw, "unsaved") {
		t.Fatalf("quick edit not saved: %v", err)
	}
}

func TestSpaceModalDarknessAndAccentInkLegibility(t *testing.T) {
	contrast := func(a, b style.Color) float64 {
		l1, l2 := relLuminance(a), relLuminance(b)
		if l1 < l2 {
			l1, l2 = l2, l1
		}
		return (l1 + 0.05) / (l2 + 0.05)
	}

	lightColors := []string{"#6CBAD9", "#A6729D", "#666789", "#F25E6B", "#B2B2B2"}
	for _, hex := range lightColors {
		for _, sysDark := range []bool{false, true} {
			look := lookOf(space.Theme{Colors: []string{hex}, Intensity: 1, Appearance: space.AppearanceLight}, sysDark)
			base := spaceTheme(ui.LightTheme(), look)
			mt := spaceModalTheme(base, look)
			if d := darknessOf(mt); d != 0 {
				t.Errorf("light modal (%s sysDark=%v) darknessOf = %v, want 0", hex, sysDark, d)
			}
			if ink := libraryInk(mt); ink != black {
				t.Errorf("light modal (%s sysDark=%v) libraryInk = %+v, want pure black", hex, sysDark, ink)
			}
			if cr := contrast(accentInk(mt), white); cr < 4.5 {
				t.Errorf("light modal (%s) accentInk contrast vs white = %.2f < 4.5", hex, cr)
			}
		}
	}

	for _, hex := range lightColors {
		look := lookOf(space.Theme{Colors: []string{hex}, Intensity: 1, Appearance: space.AppearanceDark}, true)
		base := spaceTheme(ui.DarkTheme(), look)
		mt := spaceModalTheme(base, look)
		if d := darknessOf(mt); d != 1 {
			t.Errorf("dark modal (%s) darknessOf = %v, want 1", hex, d)
		}
		if ink := libraryInk(mt); ink != white {
			t.Errorf("dark modal (%s) libraryInk = %+v, want pure white", hex, ink)
		}
		darkCard := style.RGB(42, 40, 50)
		if cr := contrast(accentInk(mt), darkCard); cr < 4.5 {
			t.Errorf("dark modal (%s) accentInk contrast vs dark card = %.2f < 4.5 (ink=%+v)", hex, cr, accentInk(mt))
		}
	}
}

func TestCardModalBodyScrollbarDraggableAndPreviewCentered(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 820)
	sp := a.state.ActiveSpace()
	var lines []string
	for i := range 45 {
		lines = append(lines, fmt.Sprintf("第 %02d 行知识卡片正文内容，用于验证左侧编辑区的新滚动条组件与拖动滚动能力。", i+1))
	}
	c, _, err := cards.Save(sp.Root, cards.Card{
		SpaceID: sp.ID,
		Title:   "长文编辑测试卡",
		Kind:    cards.KindQuote,
		Tags:    []string{"阅读", "方法论"},
		Body:    strings.Join(lines, "\n\n"),
	})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCards()
	a.openCardModal(c, false)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	maxY := a.cardModal.bodyScroll.Track().MaxY()
	if maxY <= 100 {
		t.Fatalf("expected card-modal-body uiscroll container to overflow: maxY=%v", maxY)
	}
	box, ok := tt.Find("卡片正文滚动区")
	if !ok {
		t.Fatal("missing card-modal-body-scroll")
	}
	beforeY := a.cardModal.bodyScroll.Track().Y()
	barX := box.X + box.W - 4
	tt.MoveTo(ui.Point{X: barX, Y: box.Y + 30})
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	tt.Press(ui.Point{X: barX, Y: box.Y + 24}, 0)
	tt.MoveTo(ui.Point{X: barX, Y: box.Y + box.H - 40})
	tt.Release(ui.Point{X: barX, Y: box.Y + box.H - 40})
	tt.Frame()
	afterY := a.cardModal.bodyScroll.Track().Y()
	if afterY <= beforeY+100 {
		t.Fatalf("dragging card-modal-body scrollbar did not scroll: before=%v after=%v maxY=%v", beforeY, afterY, maxY)
	}

	// Switch to preview mode with a compact card and verify vertical centering.
	a.cardModal.body = "简短正文预览内容。"
	a.cardModal.previewMode = true
	a.modelChanged()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	scrollRect, okScroll := tt.Find("预览画布")
	cardRect, okCard := tt.Find("预览卡片")
	if !okScroll || !okCard {
		t.Fatalf("missing preview rects: scroll=%v card=%v", okScroll, okCard)
	}
	topGap := cardRect.Y - scrollRect.Y
	botGap := (scrollRect.Y + scrollRect.H) - (cardRect.Y + cardRect.H)
	if topGap < 20 || botGap < 20 || abs32Test(topGap-botGap) > 8 {
		t.Fatalf("preview card not vertically centered: scroll=%+v card=%+v topGap=%v botGap=%v", scrollRect, cardRect, topGap, botGap)
	}
}

func abs32Test(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func TestCardPickerUnifiedLayoutFiltersAndListScrollbarDrag(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	// The index prefers created over file mtime. Give the first two cards
	// stable positions in the viewport even when saving spans a second.
	baseTime := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for i := range 18 {
		kind := cards.AllKinds[i%len(cards.AllKinds)]
		tag := "通用"
		if i == 0 {
			tag = "精选"
		}
		_, _, err := cards.Save(sp.Root, cards.Card{
			Created: baseTime.Add(-time.Duration(i) * time.Minute),
			Title:   fmt.Sprintf("知识条目 · %02d", i+1),
			Kind:    kind,
			Tags:    []string{tag},
			Body:    "正文包含 **加粗** 与列表：\n\n- 要点一\n- 要点二",
			Source:  cards.Source{Kind: cards.SourceDoc, Path: "笔记.md", Label: "笔记"},
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	a.openCardPicker()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	// Unified Library-aligned controls are present.
	for _, want := range []string{"插入知识卡片", "全部来源", "#精选", "卡片预览", "新建卡片", i18n.T("普通内容 (⌘↩)"), i18n.T("引用嵌入 (↩)")} {
		if !tt.HasText(want) {
			t.Fatalf("card picker missing %q in %v", want, tt.Texts())
		}
	}

	// List scrollbar uses uiscroll and supports dragging.
	if a.cardPicker.listScroll.Track().MaxY() <= 100 {
		t.Fatalf("expected picker list to overflow: maxY=%v", a.cardPicker.listScroll.Track().MaxY())
	}
	listRect, ok := tt.Find("待插入卡片列表")
	if !ok {
		t.Fatal("missing card-picker-results:wrap")
	}
	beforeY := a.cardPicker.listScroll.Track().Y()
	barX := listRect.X + listRect.W - 4
	tt.MoveTo(ui.Point{X: barX, Y: listRect.Y + 30})
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	tt.Press(ui.Point{X: barX, Y: listRect.Y + 24}, 0)
	tt.MoveTo(ui.Point{X: barX, Y: listRect.Y + listRect.H - 40})
	tt.Release(ui.Point{X: barX, Y: listRect.Y + listRect.H - 40})
	tt.Frame()
	if afterY := a.cardPicker.listScroll.Track().Y(); afterY <= beforeY+100 {
		t.Fatalf("dragging picker list scrollbar did not scroll: before=%v after=%v", beforeY, afterY)
	}

	// Tag chip filtering + clear filters works identically to Library -> Cards.
	if err := tt.Click("#精选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("清除筛选") || tt.HasText("知识条目 · 02") || !tt.HasText("知识条目 · 01") {
		t.Fatalf("tag filter did not narrow picker list: %v", tt.Texts())
	}
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(a.cardPicker.tags) != 0 || tt.HasText("清除筛选") || !tt.HasText("知识条目 · 01") || !tt.HasText("知识条目 · 02") {
		t.Fatalf("clearing filters did not restore picker list: tags=%v, visible=%v", a.cardPicker.tags, tt.Texts())
	}
	if y := a.cardPicker.listScroll.Track().Y(); y != 0 {
		t.Fatalf("clearing filters left the picker scrolled to %v", y)
	}
}

func TestCardsVisualPolishSnapshots(t *testing.T) {
	if os.Getenv("ARCMD_SNAPSHOT") == "" {
		return
	}
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	sp.SetTheme(space.Theme{Colors: []string{"#6CBAD9", "#A6729D"}, Intensity: 0.9, Noise: 0.5, Appearance: space.AppearanceLight})
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover.png"), color.RGBA{72, 118, 196, 255})

	samples := []cards.Card{
		{Title: "文字卡 · 结构化表达", Kind: cards.KindText, Tags: []string{"写作", "思考"}, Body: strings.Repeat("这是一段较长的文字卡片摘要内容，用于验证多行截断末尾的省略号干净自然且绝对不露出背景色块。", 3), Source: cards.Source{Kind: cards.SourceDoc, Path: "写作手册.md", Label: "写作手册"}},
		{Title: "摘录卡 · 认知觉醒", Kind: cards.KindQuote, Tags: []string{"阅读", "认知"}, Body: "真正决定长期成长速度的不是焦虑式努力，而是每天持续的元认知复盘与高质量输入输出闭环。这里继续补充第二句以触发精准字符边界截断。", Source: cards.Source{Kind: cards.SourceEPUB, Path: "认知觉醒.epub", Label: "认知觉醒"}},
		{Title: "图文卡 · 视觉层级", Kind: cards.KindMixed, Tags: []string{"设计"}, Body: "![封面](assets/cover.png)\n\n好的信息卡片应当在浅色与深色背景上都具备稳定清晰的可读性与克制的视觉美感。", Source: cards.Source{Kind: cards.SourceDoc, Path: "设计笔记.md", Label: "设计笔记"}},
		{Title: "链接卡 · 色彩对比指南", Kind: cards.KindLink, Tags: []string{"规范"}, Body: "WCAG 2.1 AA 级对比度建议常规文本至少达到 4.5:1，同时兼顾饱和度与背景融合。", Source: cards.Source{Kind: cards.SourceURL, URL: "https://example.com/contrast", Label: "Contrast Guide"}},
		{Title: "图片卡 · 封面示例", Kind: cards.KindImage, Tags: []string{"素材"}, Body: "![封面](assets/cover.png)"},
	}
	for i := range 8 {
		kind := []string{cards.KindText, cards.KindQuote, cards.KindMixed, cards.KindLink}[i%4]
		samples = append(samples, cards.Card{
			Title: fmt.Sprintf("延伸笔记 · 第 %02d 条", i+1),
			Kind:  kind,
			Tags:  []string{"知识库"},
			Body:  "补充卡片用于填充列表高度，测试插入窗口与资料库的滚动条表现与多行摘要截断效果，确保末尾省略号干净不漏背景色。",
		})
	}
	var saved []cards.Card
	for _, sc := range samples {
		c, _, err := cards.Save(sp.Root, sc)
		if err != nil {
			t.Fatal(err)
		}
		saved = append(saved, c)
	}
	a.refreshCards()
	shot := func(name string) {
		tt.Advance(220 * time.Millisecond)
		tt.Frame()
		savePNG(t, filepath.Join(snapshotDir(t, ""), name+".png"), tt)
	}

	// 1. Library Cards (tinted light Space) with detail panel open.
	a.openCardInLibrary(saved[1].ID, sp.ID)
	shot("cards-library-light-tinted")

	// 2. Edit Card modal: content editor (long text + scrollbar) & centered preview.
	a.closeLibrary()
	longCard := saved[1]
	longCard.Body = strings.Repeat(longCard.Body+"\n\n", 10)
	a.openCardModal(longCard, false)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if box, ok := tt.Find("卡片正文滚动区"); ok {
		tt.MoveTo(ui.Point{X: box.X + box.W - 4, Y: box.Y + 40})
	}
	shot("cards-edit-body-light")

	a.cardModal.body = saved[1].Body
	a.cardModal.previewMode = true
	a.modelChanged()
	shot("cards-edit-preview-light")
	a.cardModal.open = false
	a.modelChanged()
	tt.Frame()

	// 3. Insert Card Picker (tinted light Space) with scrollbar visible.
	a.openCardPicker()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if box, ok := tt.Find("待插入卡片列表"); ok {
		tt.MoveTo(ui.Point{X: box.X + box.W - 4, Y: box.Y + 40})
	}
	shot("cards-picker-light-tinted")
	a.cardPicker.open = false
	a.modelChanged()
	tt.Frame()

	// 4. Dark Space: Library Cards + Insert Card Picker.
	sp.SetTheme(space.Theme{Colors: []string{"#6CBAD9", "#A6729D"}, Intensity: 0.9, Noise: 0.5, Appearance: space.AppearanceDark})
	a.modelChanged()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	a.openCardInLibrary(saved[1].ID, sp.ID)
	shot("cards-library-dark")
	a.closeLibrary()
	a.openCardPicker()
	shot("cards-picker-dark")

	// Also capture the picker preview scrolled down so cover scrolls away cleanly.
	if box, ok := tt.Find("卡片预览滚动区"); ok {
		tt.Scroll(ui.Point{X: box.X + box.W/2, Y: box.Y + box.H/2}, 0, 140)
	}
	shot("cards-picker-dark-scrolled")

	// Capture picker preview in inline quick-edit mode (scrolled back to top so title input + cover + editor are all visible).
	if a.cardPicker.detailEd != nil {
		a.cardPicker.detailEd.Scroll.SetY(0)
	}
	_ = tt.Click("快速编辑")
	shot("cards-picker-quickedit-dark")
	a.exitPickerCardQuickEdit(false)
	a.cardPicker.open = false
	a.modelChanged()

	// Capture Edit Card modal with 1:1 Library preview + # heading hierarchy picker open.
	_ = vault.Write(sp.Root, "系统设计.md", "# 一级总览\n\n简介。\n\n## 二级架构\n\n细节。\n\n### 三级存储引擎\n\n实现。\n\n<details>\n<summary>展开存储配置项</summary>\n\n详细参数说明。\n\n</details>\n\n- 核心模块列表\n  - 子模块 A\n  - 子模块 B\n")
	a.refreshTree()
	a.openCardModal(saved[1], false)
	a.cardModal.previewMode = true
	a.cardModal.sourceSpace = sp.ID
	a.cardModal.sourceKind = cards.SourceDoc
	a.cardModal.sourcePath = "系统设计.md"
	a.cardModal.sourceLabel = "系统设计"
	a.cardModal.sourceLoc = "#"
	a.cardModal.headingOpen = true
	a.cardModal.headingMode = locModeHeading
	a.modelChanged()
	shot("cards-modal-preview-and-headings-dark")

	// Also capture the foldable block ("b 折叠块") picker state.
	a.cardModal.sourceLoc = "b"
	a.cardModal.headingMode = locModeBlock
	a.modelChanged()
	shot("cards-modal-source-foldable-blocks-dark")
}

func TestLibraryCardModularGridUniformHeightsAndAlignment(t *testing.T) {
	if want := 3*cardTileHeightCompact + 2*cardGridGap; want != 2*cardTileHeightMedia+cardGridGap {
		t.Fatalf("modular 3:2 grid mismatch: 3*compact+2*gap=%v != 2*media+gap=%v", want, 2*cardTileHeightMedia+cardGridGap)
	}

	a, tt := newTestApp(t)
	tt.Resize(1320, 860)
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover.png"), color.RGBA{90, 130, 190, 255})

	fixtures := []cards.Card{
		{Title: "图文-空正文", Kind: cards.KindMixed, Body: "![封面](assets/cover.png)"},
		{Title: "图文-多段含标题", Kind: cards.KindMixed, Tags: []string{"AI", "设计", "视觉", "更多"}, Body: "![封面](assets/cover.png)\n\n# TASK OVERVIEW\n\n第一段文字。\n\n第二段文字补充。", Source: cards.Source{Kind: cards.SourceDoc, Path: "手册.md", Label: "手册"}},
		{Title: "图文-完整显示封面", Kind: cards.KindMixed, CoverFit: cards.CoverFitContain, Tags: []string{"AI"}, Body: "![封面](assets/cover.png)\n\n单段文字简介。"},
		{Title: "文字-极短", Kind: cards.KindText, Body: "一句话。"},
		{Title: "文字-三段超多标签", Kind: cards.KindText, Tags: []string{"A", "B", "C", "D", "E"}, Body: "第一段目标。\n\n第二段流程说明，内容较长自动换行。\n\n1. 列表步骤一\n2. 列表步骤二", Source: cards.Source{Kind: cards.SourceDoc, Path: "指南.md", Label: "指南"}},
		{Title: "文字-单段四行", Kind: cards.KindText, Tags: []string{"AI"}, Body: strings.Repeat("这是一段连续的单段落中文摘要，用于校验同类型文字卡无论段落数与标签数如何变化都严格等高。", 2)},
		{Title: "图片-纯裁切", Kind: cards.KindImage, Body: "![封面](assets/cover.png)"},
		{Title: "图片-完整含标签", Kind: cards.KindImage, CoverFit: cards.CoverFitContain, Tags: []string{"摄影", "素材"}, Body: "![封面](assets/cover.png)", Source: cards.Source{Kind: cards.SourceDoc, Path: "相册.md", Label: "相册"}},
	}
	for _, fc := range fixtures {
		if _, _, err := cards.Save(sp.Root, fc); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshCards()
	a.openCardsLibrary()
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	for _, name := range []string{"图文-空正文", "图文-多段含标题", "图文-完整显示封面"} {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("missing tile %q", name)
		}
		if abs32Test(r.H-cardTileHeightMedia) > 1 {
			t.Errorf("mixed card %q height = %v, want %v", name, r.H, cardTileHeightMedia)
		}
	}
	for _, name := range []string{"文字-极短", "文字-三段超多标签", "文字-单段四行", "图片-纯裁切", "图片-完整含标签"} {
		r, ok := tt.Find(name)
		if !ok {
			t.Fatalf("missing tile %q", name)
		}
		if abs32Test(r.H-cardTileHeightCompact) > 1 {
			t.Errorf("compact/image card %q height = %v, want %v", name, r.H, cardTileHeightCompact)
		}
	}
}

func TestCardModalPreviewNoJitterOnMetadataChanges(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 820)
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover.png"), color.RGBA{70, 120, 180, 255})
	c, _, err := cards.Save(sp.Root, cards.Card{
		SpaceID: sp.ID,
		Title:   "无抖动预览测试",
		Kind:    cards.KindMixed,
		Tags:    []string{"AI"},
		Body:    "![封面](assets/cover.png)\n\n这是用于验证切换卡片类型和编辑标题时不会整卡重建抖动的正文。",
		Source:  cards.Source{Kind: cards.SourceDoc, Path: "笔记.md", Label: "笔记"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCards()
	a.openCardModal(c, false)
	a.cardModal.previewMode = true
	a.modelChanged()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	baseRect, ok := tt.Find("预览卡片")
	if !ok {
		t.Fatal("missing preview card")
	}

	// Toggling between text/quote/mixed/link and updating title must keep the
	// preview card anchored at the exact same Y and height on the very first frame
	// (no scroll-viewport teardown or 1-frame snap to top).
	for _, kindLabel := range []string{"文字", "摘录", "链接", "图文"} {
		if err := tt.Click(kindLabel); err != nil {
			t.Fatalf("click kind %q: %v", kindLabel, err)
		}
		tt.Frame()
		after, ok := tt.Find("预览卡片")
		if !ok {
			t.Fatalf("preview card disappeared after switching to %q", kindLabel)
		}
		if abs32Test(after.Y-baseRect.Y) > 1 || abs32Test(after.H-baseRect.H) > 1 {
			t.Fatalf("preview card jittered after switching to %q: before=%+v after=%+v", kindLabel, baseRect, after)
		}
	}

	a.cardModal.title = "更新后的卡片标题"
	a.modelChanged()
	tt.Frame()
	afterTitle, ok := tt.Find("预览卡片")
	if !ok || abs32Test(afterTitle.Y-baseRect.Y) > 1 || abs32Test(afterTitle.H-baseRect.H) > 1 {
		t.Fatalf("preview card jittered after title edit: before=%+v after=%+v", baseRect, afterTitle)
	}
}

func TestCardPickerPreviewScrollsCoverAndBodyTogether(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover.png"), color.RGBA{60, 100, 170, 255})
	var paras []string
	paras = append(paras, "![封面](assets/cover.png)")
	for i := range 16 {
		paras = append(paras, fmt.Sprintf("第 %02d 段详细笔记内容，用于验证插入知识卡片弹窗右侧预览区中封面与正文可以一起通过滚动条滑动查看。", i+1))
	}
	if _, _, err := cards.Save(sp.Root, cards.Card{
		Title:  "长图文预览滚动测试",
		Kind:   cards.KindMixed,
		Tags:   []string{"阅读"},
		Body:   strings.Join(paras, "\n\n"),
		Source: cards.Source{Kind: cards.SourceDoc, Path: "文档.md", Label: "文档"},
	}); err != nil {
		t.Fatal(err)
	}
	a.openCardPicker()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	if a.cardPicker.detailEd == nil {
		t.Fatal("missing picker detail editor")
	}
	maxY := a.cardPicker.detailEd.Scroll.Track().MaxY()
	if maxY <= 150 {
		t.Fatalf("expected picker preview (cover+body) to overflow and scroll: maxY=%v", maxY)
	}
	box, ok := tt.Find("卡片预览滚动区")
	if !ok {
		t.Fatal("missing picker preview scroll area")
	}
	// Wheel scroll over the cover inside the unified preview container scrolls cover + body together.
	tt.Scroll(ui.Point{X: box.X + box.W/2, Y: box.Y + 60}, 0, 160)
	tt.Frame()
	if y := a.cardPicker.detailEd.Scroll.Track().Y(); y <= 50 {
		t.Fatalf("wheel over cover in picker preview did not scroll: y=%v", y)
	}
	// Dragging the uiscroll overlay thumb scrolls further.
	beforeDrag := a.cardPicker.detailEd.Scroll.Track().Y()
	barX := box.X + box.W - 4
	tt.MoveTo(ui.Point{X: barX, Y: box.Y + 40})
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	tt.Press(ui.Point{X: barX, Y: box.Y + 40}, 0)
	tt.MoveTo(ui.Point{X: barX, Y: box.Y + box.H - 30})
	tt.Release(ui.Point{X: barX, Y: box.Y + box.H - 30})
	tt.Frame()
	if afterDrag := a.cardPicker.detailEd.Scroll.Track().Y(); afterDrag <= beforeDrag+100 {
		t.Fatalf("dragging picker preview scrollbar did not scroll: before=%v after=%v", beforeDrag, afterDrag)
	}
}

func TestCardPickerPreviewMouseSelectCopyAndQuickEdit(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1280, 820)
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover.png"), color.RGBA{60, 110, 180, 255})
	saved, _, err := cards.Save(sp.Root, cards.Card{
		Title:  "选择器快速编辑测试",
		Kind:   cards.KindMixed,
		Tags:   []string{"效率"},
		Body:   "![封面](assets/cover.png)\n\n第一行用于鼠标拖选复制测试的中文句子。\n\n第二行补充说明。",
		Source: cards.Source{Kind: cards.SourceDoc, Path: "笔记.md", Label: "笔记"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCards()
	a.openCardPicker()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	ed := a.cardPicker.detailEd
	if ed == nil || !ed.ReadOnly {
		t.Fatalf("expected read-only picker preview editor, got ed=%v", ed)
	}
	// 1. Mouse drag text selection + Cmd+C copy in read-only picker preview.
	r0, _, ok0 := ed.BoundsForRange(ui.TextInputRange{Start: 0, End: 0})
	r1, _, ok1 := ed.BoundsForRange(ui.TextInputRange{Start: 8, End: 8})
	box, okBox := tt.Find("卡片预览滚动区")
	if !ok0 || !ok1 || !okBox {
		t.Fatalf("missing bounds for selection test: ok0=%v ok1=%v okBox=%v", ok0, ok1, okBox)
	}
	p0 := ui.Point{X: box.X + r0.X + 2, Y: box.Y + r0.Y + r0.H/2}
	p1 := ui.Point{X: box.X + r1.X + 2, Y: box.Y + r1.Y + r1.H/2}
	tt.Press(p0, 0)
	tt.MoveTo(p1)
	tt.Release(p1)
	tt.Frame()
	if ed.SelectedText() == "" {
		t.Fatalf("expected mouse drag in picker preview to select text, got empty selection (anchor=%d caret=%d)", ed.Anchor, ed.Caret)
	}
	wantCopied := ed.SelectedText()
	tt.Key(ui.Cmd, ui.KeyC)
	tt.Frame()
	if got := tt.Clipboard(); got != wantCopied {
		t.Fatalf("Cmd+C in picker preview clipboard = %q, want %q", got, wantCopied)
	}

	// 2. Enter quick-edit mode inside picker preview.
	if err := tt.Click("快速编辑"); err != nil {
		t.Fatalf("click quick edit in picker: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if !a.cardPicker.detailEditing || a.cardPicker.detailEd == nil || a.cardPicker.detailEd.ReadOnly {
		t.Fatalf("expected picker preview to enter editable quick-edit mode")
	}

	// Pressing Up/Down/Enter while quick-editing must NOT close or insert from the picker.
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !a.cardPicker.open || !a.cardPicker.detailEditing {
		t.Fatalf("Up/Enter during picker quick-edit unexpectedly left quick-edit/picker: open=%v editing=%v", a.cardPicker.open, a.cardPicker.detailEditing)
	}

	// Edit title & body, then Esc cancels quick-edit WITHOUT closing the picker.
	a.cardPicker.detailEditTitle = "临时未保存标题"
	a.cardPicker.detailEd.Engine.Edit(func() {
		a.cardPicker.detailEd.Doc.Blocks = append(a.cardPicker.detailEd.Doc.Blocks, model.NewBlock("paragraph", "临时改动"))
	})
	a.modelChanged()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if !a.cardPicker.open {
		t.Fatal("Esc during picker quick-edit closed the whole picker modal instead of cancelling quick-edit")
	}
	if a.cardPicker.detailEditing {
		t.Fatal("Esc did not exit picker quick-edit mode")
	}
	raw, err := vault.Read(sp.Root, saved.RelPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "临时未保存标题") || strings.Contains(raw, "临时改动") {
		t.Fatalf("cancelled picker quick-edit leaked into disk file:\n%s", raw)
	}

	// 3. Re-enter quick-edit, edit title & body, and save with Cmd+Enter.
	if err := tt.Click("快速编辑"); err != nil {
		t.Fatalf("re-click quick edit: %v", err)
	}
	tt.Frame()
	tt.Frame()
	a.cardPicker.detailEditTitle = "选择器快速编辑已保存"
	a.cardPicker.detailEd.Engine.Edit(func() {
		a.cardPicker.detailEd.Doc.Blocks = append(a.cardPicker.detailEd.Doc.Blocks, model.NewBlock("paragraph", "追加的正文内容"))
	})
	a.modelChanged()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	tt.Frame()

	if !a.cardPicker.open {
		t.Fatal("Cmd+Enter during picker quick-edit should save quick-edit without closing picker")
	}
	if a.cardPicker.detailEditing {
		t.Fatal("Cmd+Enter did not exit picker quick-edit after saving")
	}
	idx := a.ensureCardIndex()
	gotCard, ok := idx.FindByID(saved.ID)
	if !ok {
		t.Fatal("saved card missing from index")
	}
	if gotCard.Title != "选择器快速编辑已保存" {
		t.Fatalf("saved title = %q, want %q", gotCard.Title, "选择器快速编辑已保存")
	}
	if !strings.Contains(gotCard.Body, "assets/cover.png") || !strings.Contains(gotCard.Body, "追加的正文内容") {
		t.Fatalf("saved body lost cover or edit:\n%s", gotCard.Body)
	}
}

func TestCardModalPreviewMatchesLibraryTileExactly(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 820)
	sp := a.state.ActiveSpace()
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover1.png"), color.RGBA{60, 120, 190, 255})
	writeSamplePNG(t, filepath.Join(sp.Root, cards.DirName, "assets", "cover2.png"), color.RGBA{180, 90, 80, 255})

	// 1. Mixed card with 2 images + body + tags + source => exact 280x285 modular dimensions + "+1 图" + space name.
	mixed, _, err := cards.Save(sp.Root, cards.Card{
		SpaceID: sp.ID,
		Title:   "一致预览-图文",
		Kind:    cards.KindMixed,
		Tags:    []string{"AI", "设计"},
		Body:    "![图1](assets/cover1.png)\n\n![图2](assets/cover2.png)\n\n这是一段用于校验预览与资料库卡片完全一致的正文摘录。",
		Source:  cards.Source{Kind: cards.SourceDoc, Path: "手册.md", Label: "手册", Locator: "#架构"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCards()
	a.openCardModal(mixed, false)
	a.cardModal.previewMode = true
	a.modelChanged()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	rect, ok := tt.Find("预览卡片")
	if !ok {
		t.Fatal("missing preview card")
	}
	if abs32Test(rect.W-cardModalPreviewWidth) > 1 || abs32Test(rect.H-cardTileHeightMedia) > 1 {
		t.Fatalf("mixed preview size = %.1fx%.1f, want %.1fx%.1f", rect.W, rect.H, cardModalPreviewWidth, cardTileHeightMedia)
	}
	if !tt.HasText("+1 图") {
		t.Error("expected multi-image '+1 图' badge in modal preview")
	}
	if !tt.HasText(sp.Name) {
		t.Errorf("expected space name %q in modal preview footer", sp.Name)
	}
	if !tt.HasText("手册 #架构") {
		t.Error("expected source with #heading anchor in modal preview footer")
	}

	// 2. Switching to KindImage snaps cleanly to compact 186px height matching Library's image card.
	if err := tt.Click("图片"); err != nil {
		t.Fatalf("click image kind: %v", err)
	}
	tt.Frame()
	tt.Frame()
	imgRect, ok := tt.Find("预览卡片")
	if !ok {
		t.Fatal("missing image preview card")
	}
	if abs32Test(imgRect.H-cardTileHeightCompact) > 1 {
		t.Fatalf("image preview height = %.1f, want %v", imgRect.H, cardTileHeightCompact)
	}

	// 3. Text card without cover matches compact 186px height.
	textCard, _, err := cards.Save(sp.Root, cards.Card{
		SpaceID: sp.ID,
		Title:   "一致预览-纯文字",
		Kind:    cards.KindText,
		Body:    "简短纯文字内容。",
	})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCards()
	a.openCardModal(textCard, false)
	a.cardModal.previewMode = true
	a.modelChanged()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	txtRect, ok := tt.Find("预览卡片")
	if !ok {
		t.Fatal("missing text preview card")
	}
	if abs32Test(txtRect.H-cardTileHeightCompact) > 1 {
		t.Fatalf("text preview height = %.1f, want %v", txtRect.H, cardTileHeightCompact)
	}
}

func TestCardModalSourceHashHeadingAnchorAndJump(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 820)
	sp := a.state.ActiveSpace()

	var docBody strings.Builder
	docBody.WriteString("# 一级总览\n\n")
	for i := range 20 {
		docBody.WriteString(fmt.Sprintf("总览占位段落 %02d，用来确保文档足够长以便验证标题跳转滚动。\n\n", i+1))
	}
	docBody.WriteString("## 二级架构设计\n\n架构正文说明。\n\n")
	for i := range 20 {
		docBody.WriteString(fmt.Sprintf("架构占位段落 %02d。\n\n", i+1))
	}
	docBody.WriteString("### 三级存储引擎\n\n存储引擎细节说明。\n")

	if err := vault.Write(sp.Root, "系统设计.md", docBody.String()); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()

	a.openNewCardModal()
	a.cardModal.title = "标题锚点测试卡"
	a.cardModal.body = "摘自系统设计的存储引擎设计要点。"
	a.modelChanged()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	// Select the Markdown document as source.
	if err := tt.Click("系统设计 " + sp.Name); err != nil {
		t.Fatalf("click source doc: %v", err)
	}
	tt.Frame()
	tt.Frame()

	// Way A: Typing "#" in locator opens heading hierarchy picker; clicking H3 sets "#三级存储引擎".
	a.cardModal.sourceLoc = "#"
	a.modelChanged()
	tt.Frame()
	tt.Frame()
	if !a.cardModal.headingOpen {
		t.Fatal("expected typing '#' in sourceLoc to open heading hierarchy picker")
	}
	for _, want := range []string{"H1 一级总览", "H2 二级架构设计", "H3 三级存储引擎"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("missing heading item %q in # heading picker", want)
		}
	}
	if err := tt.Click("H3 三级存储引擎"); err != nil {
		t.Fatalf("click H3 heading: %v", err)
	}
	tt.Frame()
	tt.Frame()
	if a.cardModal.sourceLoc != "#三级存储引擎" {
		t.Fatalf("sourceLoc after clicking H3 = %q, want %q", a.cardModal.sourceLoc, "#三级存储引擎")
	}
	if a.cardModal.headingOpen {
		t.Fatal("expected heading picker to close after selecting heading")
	}

	// Way B: Typing "#架构" in source search filters heading hierarchy and selects H2.
	a.cardModal.sourceQuery = "#架构"
	a.modelChanged()
	tt.Frame()
	tt.Frame()
	if _, ok := tt.Find("H2 二级架构设计"); !ok {
		t.Fatal("expected '#架构' in source search to display matching H2 heading")
	}
	if err := tt.Click("H2 二级架构设计"); err != nil {
		t.Fatalf("click filtered H2 heading: %v", err)
	}
	tt.Frame()
	if a.cardModal.sourceLoc != "#二级架构设计" || a.cardModal.sourceQuery != "" {
		t.Fatalf("after picking from search #: loc=%q query=%q", a.cardModal.sourceLoc, a.cardModal.sourceQuery)
	}

	// Save card and verify openCardSource jumps to the exact H2 heading block.
	if !a.saveCardModal() {
		t.Fatal("saveCardModal failed")
	}
	tt.Frame()
	savedCards := a.ensureCardIndex().Query(cards.Filter{SpaceID: sp.ID})
	if len(savedCards) == 0 {
		t.Fatal("expected saved card in index")
	}
	saved := savedCards[0]
	if saved.Source.Locator != "#二级架构设计" {
		t.Fatalf("saved Source.Locator = %q, want %q", saved.Source.Locator, "#二级架构设计")
	}

	a.openCardSource(saved)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if a.doc == nil || a.doc.rel != "系统设计.md" || a.doc.ed == nil {
		t.Fatalf("openCardSource did not open 系统设计.md: doc=%v", a.doc)
	}
	if a.doc.ed.Scroll.Y() <= 100 {
		t.Fatalf("openCardSource did not scroll to '#二级架构设计' heading: scrollY=%v", a.doc.ed.Scroll.Y())
	}
}

func TestCardSmartLocatorsSelectionHeadingAndFoldableBlockPageChapter(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1240, 820)
	sp := a.state.ActiveSpace()

	// 1. Selection-to-card prioritizes nearest enclosing heading over raw block excerpt,
	//    falls back to foldable block when no heading precedes it, and skips 1-char noise like "转".
	docWithHeadings := editor.ImportMarkdown("# 第一章 概览\n\n## 核心机制\n\n转\n\n普通摘录段落。")
	lastParaID := docWithHeadings.Blocks[len(docWithHeadings.Blocks)-1].ID
	if got := cardSelectionLocator(docWithHeadings, lastParaID); got != "#核心机制" {
		t.Fatalf("cardSelectionLocator under heading = %q, want %q", got, "#核心机制")
	}
	docNoHeading := editor.ImportMarkdown("转\n\n<details>\n<summary>折叠配置说明</summary>\n\n子段落说明\n\n</details>\n")
	if got := cardSelectionLocator(docNoHeading, docNoHeading.Blocks[0].ID); got != "" {
		t.Fatalf("1-char orphan paragraph should not emit noisy locator, got %q", got)
	}
	if got := cardSelectionLocator(docNoHeading, docNoHeading.Blocks[1].ID); got != "block=折叠配置说明" {
		t.Fatalf("foldable toggle without heading = %q, want %q", got, "block=折叠配置说明")
	}

	// 2. Markdown "b" foldable-block locator picker lists ONLY foldable blocks
	//    (toggle / nested list / foldable code), never ordinary paragraphs, and jumps accurately.
	var mdBuf strings.Builder
	mdBuf.WriteString("转\n\n展开配置项的普通前言段落，不应被误识别。\n\n")
	for i := range 22 {
		mdBuf.WriteString(fmt.Sprintf("前置填充段落 %02d，用来拉开普通段落与可折叠块的距离。\n\n", i+1))
	}
	mdBuf.WriteString("<details>\n<summary>展开配置项</summary>\n\n内部配置细节。\n\n</details>\n\n")
	mdBuf.WriteString("- 嵌套任务清单\n  - 子步骤一\n  - 子步骤二\n")
	if err := vault.Write(sp.Root, "折叠文档.md", mdBuf.String()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sp.Root, "架构蓝皮书.pdf"), buildRichSamplePDF(t), 0o644); err != nil {
		t.Fatal(err)
	}
	htmlDoc := `<!doctype html><html><head><title>阅读手记</title></head><body><h1 id="ch1">第一章 启程</h1><p>正文一</p><h2 id="sec2">第二节 实践</h2><p>正文二</p></body></html>`
	if err := vault.Write(sp.Root, "阅读手记.html", htmlDoc); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()

	a.openNewCardModal()
	a.cardModal.title = "智能定位测试"
	a.cardModal.body = "测试 # / b / p / c 快捷定位。"
	a.modelChanged()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	tt.Frame()

	// Select Markdown document and trigger "b" foldable block picker.
	if err := tt.Click("折叠文档 " + sp.Name); err != nil {
		t.Fatalf("select markdown source: %v", err)
	}
	tt.Frame()
	a.cardModal.sourceLoc = "b"
	a.modelChanged()
	tt.Frame()
	tt.Frame()
	if !a.cardModal.headingOpen || a.cardModal.headingMode != locModeBlock {
		t.Fatalf("typing 'b' did not open foldable block picker: open=%v mode=%q", a.cardModal.headingOpen, a.cardModal.headingMode)
	}
	if _, ok := tt.Find("折叠 展开配置项"); !ok {
		t.Fatalf("missing toggle foldable item in 'b' picker: %v", tt.Texts())
	}
	if _, ok := tt.Find("列表 嵌套任务清单"); !ok {
		t.Fatalf("missing nested list foldable item in 'b' picker: %v", tt.Texts())
	}
	if tt.HasText("转") || tt.HasText("展开配置项的普通前言段落，不应被误识别。") {
		t.Fatalf("ordinary non-foldable paragraphs must not appear in 'b' foldable picker: %v", tt.Texts())
	}
	if err := tt.Click("折叠 展开配置项"); err != nil {
		t.Fatalf("click foldable toggle item: %v", err)
	}
	tt.Frame()
	if a.cardModal.sourceLoc != "block=展开配置项" {
		t.Fatalf("sourceLoc after selecting foldable toggle = %q, want %q", a.cardModal.sourceLoc, "block=展开配置项")
	}
	if !tt.HasText("折叠 · 展开配置项") {
		t.Fatalf("expected friendly foldable locator badge in source indicator, got %v", tt.Texts())
	}

	// Verify openCardSource jumps to the foldable toggle block (NOT the earlier ordinary paragraph at scrollY=0).
	if !a.saveCardModal() {
		t.Fatal("saveCardModal failed for foldable block card")
	}
	tt.Frame()
	saved := a.ensureCardIndex().Query(cards.Filter{SpaceID: sp.ID})[0]
	a.openCardSource(saved)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	tt.Frame()
	if a.doc == nil || a.doc.rel != "折叠文档.md" || a.doc.ed == nil {
		t.Fatalf("openCardSource did not open 折叠文档.md")
	}
	if a.doc.ed.Scroll.Y() <= 150 {
		t.Fatalf("openCardSource matched earlier plain paragraph instead of foldable toggle: scrollY=%v", a.doc.ed.Scroll.Y())
	}

	// 3. PDF "p" page locator picker.
	a.openNewCardModal()
	a.modelChanged()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("架构蓝皮书 " + sp.Name); err != nil {
		t.Fatalf("select pdf source: %v", err)
	}
	tt.Frame()
	a.cardModal.sourceLoc = "p2"
	a.modelChanged()
	tt.Frame()
	tt.Frame()
	if !a.cardModal.headingOpen || a.cardModal.headingMode != locModePage {
		t.Fatalf("typing 'p2' on PDF did not open page picker: open=%v mode=%q", a.cardModal.headingOpen, a.cardModal.headingMode)
	}
	if err := tt.Click("P2 第 2 页 · 第二章 多级缓存与分屏阅读"); err != nil {
		t.Fatalf("click PDF page 2 item: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if a.cardModal.sourceLoc != "page=2" {
		t.Fatalf("PDF sourceLoc = %q, want %q", a.cardModal.sourceLoc, "page=2")
	}

	// 4. HTML/EPUB "c" chapter locator picker.
	if err := tt.Click("阅读手记 " + sp.Name); err != nil {
		t.Fatalf("select html source: %v", err)
	}
	tt.Frame()
	a.cardModal.sourceLoc = "c"
	a.modelChanged()
	tt.Frame()
	tt.Frame()
	if !a.cardModal.headingOpen || a.cardModal.headingMode != locModeChapter {
		t.Fatalf("typing 'c' on HTML did not open chapter picker: open=%v mode=%q", a.cardModal.headingOpen, a.cardModal.headingMode)
	}
	if err := tt.Click("C1 第一章 启程"); err != nil {
		t.Fatalf("click chapter item: %v (texts=%v)", err, tt.Texts())
	}
	tt.Frame()
	if !strings.HasPrefix(a.cardModal.sourceLoc, "chapter=1") {
		t.Fatalf("HTML sourceLoc = %q, want chapter=1...", a.cardModal.sourceLoc)
	}
}
