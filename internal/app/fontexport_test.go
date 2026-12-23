package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/fontlib"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
)

func TestFontPreferencesReachHTMLAndDOCX(t *testing.T) {
	a, _ := newTestApp(t)
	a.prefs.FontFamily, a.prefs.LatinFontFamily, a.prefs.CodeFontFamily = "Source Han Serif SC", "Georgia", "JetBrains Mono"
	a.exportDOCX()
	opts := a.docxExport.buildDOCXOptions()
	if opts.FontFamily != a.prefs.FontFamily || opts.LatinFontFamily != a.prefs.LatinFontFamily || opts.CodeFontFamily != a.prefs.CodeFontFamily {
		t.Fatalf("DOCX fonts: %+v", opts)
	}
	css := a.htmlFontCSS()
	if !strings.Contains(css, `body { font-family: "Source Han Serif SC", sans-serif; }`) ||
		!strings.Contains(css, `.arcmd-latin { font-family: "Georgia", "Source Han Serif SC", sans-serif; }`) ||
		!strings.Contains(css, `pre, code { font-family: "JetBrains Mono", monospace; }`) {
		t.Fatalf("HTML fonts: %s", css)
	}
	// Preset body font (kai) + CJK-capable Latin font must keep kai on body and isolate Latin in .arcmd-latin.
	kaiApp := &App{prefs: &prefs.Prefs{Font: "kai", LatinFontFamily: "Maple Mono NF CN"}}
	kaiCSS := kaiApp.htmlFontCSS()
	if !strings.Contains(kaiCSS, "body { font-family: Kaiti SC,") || strings.Contains(strings.Split(kaiCSS, "\n")[0], "Maple") ||
		!strings.Contains(kaiCSS, `.arcmd-latin { font-family: "Maple Mono NF CN", Kaiti SC,`) {
		t.Fatalf("kai preset HTML CSS: %s", kaiCSS)
	}
	malicious := &App{prefs: &prefs.Prefs{FontFamily: `</style><script>alert(1)</script>`, LatinFontFamily: `</style><script>alert(2)</script>`}}
	if strings.Contains(malicious.htmlFontCSS(), "</style>") {
		t.Fatal("font name escaped the HTML style element")
	}
}

func TestImportedFontsAreUsedInPDF(t *testing.T) {
	a, tt := newTestApp(t)
	for _, data := range [][]byte{goregular.TTF, gomono.TTF} {
		asset, err := fontlib.Inspect(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.registerFontAsset(asset); err != nil {
			t.Fatal(err)
		}
		a.fonts.assets = append(a.fonts.assets, asset)
	}
	a.prefs.FontFamily, a.prefs.CodeFontFamily = "Go", "Go Mono"
	if err := vault.Write(root(a), "Font.md", "Body words\n\n```go\nfmt.Println(123)\n```\n"); err != nil {
		t.Fatal(err)
	}
	a.open("Font.md")
	a.exportPDF()
	job := a.pdfExport
	finishTestPDF(t, a, tt)
	if !job.opts.PDFBodyFont || !job.opts.PDFCodeFont || !strings.Contains(job.opts.FontFamily, `"Go"`) || !strings.Contains(job.opts.CodeFontFamily, `"Go Mono"`) {
		t.Fatalf("PDF font options: %+v", job.opts)
	}
	data, err := os.ReadFile(filepath.Join(root(a), "Font.pdf"))
	if err != nil || !bytes.Contains(data, []byte("/Subtype /Type3")) || !bytes.Contains(data, []byte("/ToUnicode")) {
		t.Fatalf("PDF did not embed selectable font outlines: %v", err)
	}
}

func TestAgentCtlPDFExportFollowsFontPreferences(t *testing.T) {
	a, tt := newTestApp(t)
	for _, data := range [][]byte{goregular.TTF, gomono.TTF} {
		asset, err := fontlib.Inspect(data)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.registerFontAsset(asset); err != nil {
			t.Fatal(err)
		}
		a.fonts.assets = append(a.fonts.assets, asset)
	}
	a.prefs.FontFamily, a.prefs.CodeFontFamily = "Go", "Go Mono"
	if err := vault.Write(root(a), "CLIFont.md", "Body words\n\n```go\nfmt.Println(123)\n```\n"); err != nil {
		t.Fatal(err)
	}
	a.open("CLIFont.md")

	// Export via GUI flow and via headless/CLI buildMarkdownPDFBytes flow;
	// both must register the same configured body/code fonts and produce
	// identical vector PDF output.
	a.exportPDF()
	finishTestPDF(t, a, tt)
	guiBytes, err := os.ReadFile(filepath.Join(root(a), "CLIFont.pdf"))
	if err != nil {
		t.Fatalf("read GUI PDF: %v", err)
	}
	cliBytes, pages, err := a.buildMarkdownPDFBytes(a.doc)
	if err != nil {
		t.Fatalf("buildMarkdownPDFBytes: %v", err)
	}
	if pages < 1 {
		t.Fatalf("expected >= 1 page, got %d", pages)
	}
	if !bytes.Equal(cliBytes, guiBytes) {
		t.Fatalf("CLI PDF (%d bytes) diverged from GUI PDF (%d bytes) when body/code fonts were configured", len(cliBytes), len(guiBytes))
	}
}

func TestImportedLatinOnlyFontUsedInPDF(t *testing.T) {
	a, tt := newTestApp(t)
	asset, err := fontlib.Inspect(goregular.TTF)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.registerFontAsset(asset); err != nil {
		t.Fatal(err)
	}
	a.fonts.assets = append(a.fonts.assets, asset)
	a.prefs.LatinFontFamily = "Go"
	if err := vault.Write(root(a), "LatinFont.md", "Latin body words\n"); err != nil {
		t.Fatal(err)
	}
	a.open("LatinFont.md")
	a.exportPDF()
	job := a.pdfExport
	finishTestPDF(t, a, tt)
	if !job.opts.PDFBodyLatinFont || job.opts.PDFBodyFont || !strings.Contains(job.opts.LatinFontFamily, `"Go"`) || strings.Contains(job.opts.FontFamily, `"Go"`) {
		t.Fatalf("PDF latin font options: %+v", job.opts)
	}
	data, err := os.ReadFile(filepath.Join(root(a), "LatinFont.pdf"))
	if err != nil || !bytes.Contains(data, []byte("/Subtype /Type3")) || !bytes.Contains(data, []byte("/ToUnicode")) {
		t.Fatalf("PDF did not embed selectable latin font outlines: %v", err)
	}
}

func TestExportHTMLPageIsolatesBodyAndLatinFonts(t *testing.T) {
	a, _ := newTestApp(t)
	a.prefs.Font = "kai"
	a.prefs.LatinFontFamily = "Maple Mono NF CN"
	if err := vault.Write(root(a), "Mixed.md", "测试 English 123 正文\n"); err != nil {
		t.Fatal(err)
	}
	a.open("Mixed.md")
	a.exportHTML()
	raw, err := os.ReadFile(filepath.Join(root(a), "Mixed.html"))
	if err != nil {
		t.Fatalf("read exported html: %v", err)
	}
	html := string(raw)
	if !strings.Contains(html, `body { font-family: Kaiti SC,`) ||
		!strings.Contains(html, `.arcmd-latin { font-family: "Maple Mono NF CN", Kaiti SC,`) ||
		!strings.Contains(html, `测试 <span class="arcmd-latin">English 123</span> 正文`) {
		t.Fatalf("exported HTML did not isolate body and Latin fonts:\n%s", html)
	}
}
