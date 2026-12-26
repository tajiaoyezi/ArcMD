package editor

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/pdf"
	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
	"github.com/egoist/mygo/ui"
)

func exportEditorPDFBytes(t *testing.T, e *Editor, opts Options) ([]byte, []pdf.OutlineItem) {
	t.Helper()
	const (
		paperW      = float32(794)
		paperH      = float32(1123)
		paperMargin = float32(48)
	)
	opts.Width = paperW
	if opts.Theme == nil {
		opts.Theme = ui.LightTheme()
	}
	var tops []float32
	ui.Render(func() {
		tops = e.Paginate(opts, paperH-2*paperMargin)
	}, 1, 1, 1)
	if len(tops) == 0 {
		t.Fatal("Paginate returned no pages")
	}

	var buf bytes.Buffer
	w := pdf.NewWriter(&buf, "Fold Export Test")
	w.ReservePages(len(tops))
	outlines := e.ExportOutlines(tops, paperH, paperMargin, pdf.A4Height)
	w.SetOutlines(outlines)

	body := paperH - 2*paperMargin
	for i, top := range tops {
		bottom := top + body
		if i+1 < len(tops) {
			bottom = tops[i+1]
		}
		vp := w.NewVectorPage(pdf.A4Width, pdf.A4Height)
		e.ExportVectorPage(vp, opts, top, bottom, i, len(tops), tops, paperW, paperH, paperMargin)
		if err := w.FinishVectorPage(vp); err != nil {
			t.Fatalf("FinishVectorPage page %d: %v", i, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close PDF: %v", err)
	}
	return buf.Bytes(), outlines
}

func extractPDFAllText(t *testing.T, data []byte) string {
	t.Helper()
	doc, err := pdfdoc.OpenBytesPureGo(data)
	if err != nil {
		t.Fatalf("pdfdoc.OpenBytesPureGo: %v", err)
	}
	defer doc.Close()
	var b strings.Builder
	for i := 0; i < doc.PageCount(); i++ {
		b.WriteString(doc.PageText(i))
		b.WriteByte('\n')
	}
	return b.String()
}

func TestVectorPDFExportsAllFoldedTogglesHeadingsAndLists(t *testing.T) {
	md := strings.Join([]string{
		"# 文档标题",
		"",
		"<details>",
		"<summary>COLLAPSED-TOGGLE-TITLE</summary>",
		"",
		"COLLAPSED-TOGGLE-BODY",
		"",
		"<details>",
		"<summary>NESTED-INNER-TITLE</summary>",
		"",
		"NESTED-INNER-BODY",
		"",
		"</details>",
		"",
		"</details>",
		"",
		"<details open>",
		"<summary>OPEN-TOGGLE-TITLE</summary>",
		"",
		"OPEN-TOGGLE-BODY",
		"",
		"<details>",
		"<summary>OPEN-NESTED-CLOSED-TITLE</summary>",
		"",
		"OPEN-NESTED-CLOSED-BODY",
		"",
		"</details>",
		"",
		"</details>",
		"",
		"## FOLDED-HEADING-TITLE",
		"",
		"FOLDED-HEADING-BODY",
		"",
		"### FOLDED-SUBHEADING-TITLE",
		"",
		"FOLDED-SUBHEADING-BODY",
		"",
		"## LIST-SECTION-TITLE",
		"",
		"- FOLDED-LIST-PARENT",
		"  - FOLDED-LIST-CHILD",
		"    - FOLDED-LIST-GRANDCHILD",
	}, "\n")

	doc := ImportMarkdown(md)
	e := FromDocument(doc)

	// Fold the heading and the top-level list item; keep the collapsed toggle folded
	// and explicitly keep the open toggle open so we test both fold states.
	var collapsedToggleID, openToggleID, foldedHeadingID, foldedListID string
	for _, b := range e.Doc.Blocks {
		switch b.Text() {
		case "COLLAPSED-TOGGLE-TITLE":
			collapsedToggleID = b.ID
		case "OPEN-TOGGLE-TITLE":
			openToggleID = b.ID
		case "FOLDED-HEADING-TITLE":
			foldedHeadingID = b.ID
		case "FOLDED-LIST-PARENT":
			foldedListID = b.ID
		}
	}
	if collapsedToggleID == "" || openToggleID == "" || foldedHeadingID == "" || foldedListID == "" {
		t.Fatalf("missing expected blocks: collapsed=%q open=%q heading=%q list=%q",
			collapsedToggleID, openToggleID, foldedHeadingID, foldedListID)
	}
	e.Engine.ToggleFold(foldedHeadingID)
	e.Engine.ToggleFold(foldedListID)

	if !e.IsFolded(e.blockByID(collapsedToggleID)) {
		t.Fatal("expected collapsed toggle folded before export")
	}
	if e.IsFolded(e.blockByID(openToggleID)) {
		t.Fatal("expected open toggle unfolded before export")
	}
	if !e.IsFolded(e.blockByID(foldedHeadingID)) {
		t.Fatal("expected heading folded before export")
	}
	if !e.IsFolded(e.blockByID(foldedListID)) {
		t.Fatal("expected list item folded before export")
	}
	hiddenBefore := len(e.HiddenBlocks())
	if hiddenBefore == 0 {
		t.Fatal("expected hidden blocks before export")
	}

	pdfBytes, outlines := exportEditorPDFBytes(t, e, Options{})
	allText := extractPDFAllText(t, pdfBytes)

	for _, want := range []string{
		"COLLAPSED-TOGGLE-TITLE",
		"COLLAPSED-TOGGLE-BODY",
		"NESTED-INNER-TITLE",
		"NESTED-INNER-BODY",
		"OPEN-TOGGLE-TITLE",
		"OPEN-TOGGLE-BODY",
		"OPEN-NESTED-CLOSED-TITLE",
		"OPEN-NESTED-CLOSED-BODY",
		"FOLDED-HEADING-TITLE",
		"FOLDED-HEADING-BODY",
		"FOLDED-SUBHEADING-TITLE",
		"FOLDED-SUBHEADING-BODY",
		"FOLDED-LIST-PARENT",
		"FOLDED-LIST-CHILD",
		"FOLDED-LIST-GRANDCHILD",
	} {
		if !strings.Contains(allText, want) {
			t.Errorf("exported PDF missing %q\nextracted text:\n%s", want, allText)
		}
	}

	foundSubOutline := false
	for _, it := range outlines {
		if strings.Contains(it.Title, "FOLDED-SUBHEADING-TITLE") {
			foundSubOutline = true
			break
		}
	}
	if !foundSubOutline {
		t.Errorf("ExportOutlines missing subheading under folded heading: %+v", outlines)
	}

	// Exporting must not mutate editor fold states.
	if !e.IsFolded(e.blockByID(collapsedToggleID)) {
		t.Error("collapsed toggle fold state changed after export")
	}
	if e.IsFolded(e.blockByID(openToggleID)) {
		t.Error("open toggle fold state changed after export")
	}
	if !e.IsFolded(e.blockByID(foldedHeadingID)) {
		t.Error("folded heading state changed after export")
	}
	if !e.IsFolded(e.blockByID(foldedListID)) {
		t.Error("folded list item state changed after export")
	}
	if got := len(e.HiddenBlocks()); got != hiddenBefore {
		t.Errorf("hidden block count changed from %d to %d after export", hiddenBefore, got)
	}
}
