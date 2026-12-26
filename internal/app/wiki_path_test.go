package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/search"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

func TestWikiPathNavigation(t *testing.T) {
	a, tt := newTestApp(t)
	for _, rel := range []string{"ArcMD-522/A/周报522.md", "ArcMD-522/B/周报522.md"} {
		writePage(t, a, rel, "# "+rel+"\n\n正文")
	}
	const one = "ArcMD-522/01.md"
	const two = "ArcMD-522/02.md"
	const three = "ArcMD-522/03.md"
	writePage(t, a, one, "# 01\n\n[[周报522]]")
	writePage(t, a, two, "# 02\n\n[[B/周报522#本周|查看 B 组]]")
	writePage(t, a, three, "# 03\n\n[普通链接](B/周报522.md#本周)")
	a.refreshSearch()
	for _, tc := range []struct{ source, folder, want string }{{one, "A", "01"}, {two, "B", "02,03"}, {three, "B", "02,03"}} {
		a.open(tc.source)
		settle(tt)
		ed := a.doc.ed
		leaves := ed.Doc.Leaves()
		at := leaves[len(leaves)-1].Start + 2
		r, _, ok := ed.BoundsForRange(ui.TextInputRange{Start: at, End: at})
		surface, found := tt.Find("文档")
		if !ok || !found {
			t.Fatal("missing link bounds")
		}
		pt := ui.Point{X: surface.X + r.X + 2, Y: surface.Y + r.Y + r.H/2}
		tt.Press(pt, ui.Cmd)
		tt.Release(pt)
		settle(tt)
		if a.doc.rel != "ArcMD-522/"+tc.folder+"/周报522.md" {
			t.Errorf("%s opened %s", tc.source, a.doc.rel)
			continue
		}
		var sources []string
		for _, h := range a.doc.footer.hits {
			sources = append(sources, vault.Title(h.Path))
		}
		if got := strings.Join(sources, ","); got != tc.want {
			t.Errorf("backlinks to %s: %s, want %s", a.doc.rel, got, tc.want)
		}
	}
	a.open(one)
	settle(tt)
	if p := a.previewWikiFor(a.doc, "B/周报522"); p.Missing || !strings.Contains(p.Text, "B/周报522") {
		t.Errorf("preview %+v", p)
	}
	a.openWiki("B/Missing")
	if a.doc.rel != one {
		t.Errorf("missing path navigated to %s", a.doc.rel)
	}
	for _, name := range []string{"B-Missing.md", "B-周报522.md"} {
		if _, err := os.Stat(filepath.Join(root(a), "ArcMD-522", name)); !os.IsNotExist(err) {
			t.Errorf("created %s: %v", name, err)
		}
	}
}

func TestWikiPathCompletion(t *testing.T) {
	a, tt := newTestApp(t)
	for _, rel := range []string{"A/周报522.md", "B/周报522.md"} {
		writePage(t, a, rel, "# "+rel)
	}
	writePage(t, a, "Source.md", "# Source\n\nSee ")
	a.open("Source.md")
	settle(tt)
	caretAtEnd(a, tt)
	tt.Type("[[周报522")
	tt.Frame()
	if !tt.HasText("链接到文档") || !tt.HasText("Personal / A") || !tt.HasText("Personal / B") || tt.HasText("新建文档") {
		t.Errorf("candidates %v", a.wikiSuggest("周报522"))
	}
	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		savePNG(t, filepath.Join(dir, "wiki-duplicates.png"), tt)
	}
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if !strings.Contains(a.doc.ed.Text(), "[[B/周报522]]") {
		t.Errorf("completed: %s", a.doc.ed.Text())
	}
}

func TestWikiPathScopeAndRename(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	other := a.state.Add("Other", t.TempDir())
	if err := vault.Write(other.Root, "B/Report.md", "# Other"); err != nil {
		t.Fatal(err)
	}
	writePage(t, a, "B/Report.md", "# Root")
	writePage(t, a, "Team/B/Report.md", "# Local")
	writePage(t, a, "Team/Source.md", "# Source\n\n[[B/Report#Heading|alias]] [[/B/Report]] [[Report]] "+"`[[B/Report]]`")
	writePage(t, a, "Index.md", "# Index\n\n[[B/Report]] [[/Team/B/Report.md]]")
	a.open("Team/Source.md")
	settle(tt)
	items := a.wikiSuggest("Report")
	if len(items) != 3 {
		t.Fatalf("candidates %+v", items)
	}
	seen := map[place]bool{}
	for _, it := range items {
		target, rel, ok := a.findNamed(it.LinkTarget())
		if !ok {
			t.Fatalf("broken completion %+v", it)
		}
		seen[place{target.ID, rel}] = true
	}
	if len(seen) != 3 || !seen[place{other.ID, "B/Report.md"}] {
		t.Fatalf("destinations %+v", seen)
	}
	for _, tc := range []struct{ target, want string }{{"B/Report", "Team/B/Report.md"}, {"/B/Report", "B/Report.md"}, {"../B/Report.md", "B/Report.md"}, {"Report", "B/Report.md"}} {
		dest, rel, ok := a.findNamed(tc.target)
		if !ok || dest != sp || rel != tc.want {
			t.Errorf("%s -> %s", tc.target, rel)
		}
		if strings.Contains(tc.target, "/") {
			list := a.wikiSuggest(tc.target)
			if len(list) == 0 || list[0].LinkTarget() != tc.target {
				t.Errorf("%s: %+v", tc.target, list)
			}
		}
	}
	a.renameIn(sp, "Team/B/Report.md")
	a.newName = "Renamed"
	a.commitRename()
	settle(tt)
	if got := a.doc.ed.Text(); !strings.Contains(got, "[[B/Renamed#Heading|alias]] [[/B/Report]] [[Report]] [[B/Report]]") {
		t.Errorf("resident after rename: %s", got)
	}
	if got, err := vault.Read(sp.Root, "Index.md"); err != nil || !strings.Contains(got, "[[B/Report]] [[/Team/B/Renamed.md]]") {
		t.Errorf("closed after rename: %s (%v)", got, err)
	}
	a.renameIn(sp, "Team/B")
	a.newName = "Weekly"
	a.commitRename()
	settle(tt)
	if got, err := vault.Read(sp.Root, "Index.md"); err != nil || !strings.Contains(got, "[[B/Report]] [[/Team/Weekly/Renamed.md]]") {
		t.Errorf("closed after folder rename: %s (%v)", got, err)
	}
}

func TestWikiPathFileLinkIndex(t *testing.T) {
	root := t.TempDir()
	const body = "前文 [打开 **周报**](../B/X%20Y.md#本周) [根目录](/B/X%20Y.md)\n\n![图片](/B/X%20Y.md) [外部](https://example.com/B/X%20Y.md)\n\n`[代码](/B/X%20Y.md)`\n\n```\n[code](/B/X%20Y.md)\n```"
	if err := vault.Write(root, "A/Source.md", body); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "B/X Y.md", "# target"); err != nil {
		t.Fatal(err)
	}
	roots := []search.Root{{Space: "s", Path: root}}
	target := search.Live{Space: "s", Path: "B/X Y.md"}
	check := func(ix *search.Index) {
		t.Helper()
		hits := ix.Backlinks("X Y", target, nil)
		if len(hits) != 1 || hits[0].Count != 2 {
			t.Fatalf("hits %+v", hits)
		}
		h := hits[0]
		if h.Snippet[h.Match[0]:h.Match[1]] != "打开 周报" || strings.Contains(h.Snippet, "../B/") {
			t.Fatalf("snippet %+v", h)
		}
	}
	ix := search.Refresh(nil, roots, extractText)
	check(ix)
	cache := filepath.Join(t.TempDir(), "search.bin")
	if err := search.SaveCache(cache, ix); err != nil {
		t.Fatal(err)
	}
	reloaded, err := search.LoadCache(cache)
	if err != nil {
		t.Fatal(err)
	}
	check(reloaded)
	ex, err := extractLargeMarkdownFile(filepath.Join(root, "A/Source.md"))
	if err != nil || len(ex.FileLinks) != 2 {
		t.Fatalf("streamed links %+v (%v)", ex.FileLinks, err)
	}
}

func TestWikiPathUnsavedBacklinks(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "A/Weekly.md", "# A")
	writePage(t, a, "B/Weekly.md", "# B")
	writePage(t, a, "From.md", "# From\n\n[查看](A/Weekly.md)")
	a.open("From.md")
	settle(tt)
	a.refreshSearch()
	d := a.doc
	check := func(folder string) {
		t.Helper()
		ix := a.liveIndex()
		for _, dir := range []string{"A", "B"} {
			hits := ix.Backlinks("Weekly", search.Live{Space: d.space.ID, Path: dir + "/Weekly.md"}, nil)
			if len(hits) != b2i(folder == dir) {
				t.Fatalf("want only %s, %s hits %+v", folder, dir, hits)
			}
		}
	}
	check("A")
	d.ed.SetSelection(d.ed.Len()-2, d.ed.Len())
	d.ed.Engine.SetLink("B/Weekly.md")
	check("B")
	d.source = true
	d.ensureSourceInit()
	d.preview = "# From\n\n[改回 A](A/Weekly.md)"
	check("A")
}

func TestWikiPathControlBacklinks(t *testing.T) {
	cfg := testControlConfig(t)
	mustControl(t, cfg, "space.create", map[string]any{"name": "Reports", "switch": true})
	for _, file := range []struct{ path, body string }{
		{"B/Report.md", "# Root"}, {"Team/B/Report.md", "# Local"},
		{"Team/Source.md", "[[B/Report]]\n\n[view](B/Report.md)\n\n[[/B/Report]]\n\n`[code](B/Report.md)`"},
	} {
		mustControl(t, cfg, "doc.create", map[string]any{"space": "Reports", "path": file.path, "content": file.body})
	}
	for rel, count := range map[string]int{"B/Report.md": 1, "Team/B/Report.md": 2} {
		bl, _ := mustControl(t, cfg, "links.backlinks", map[string]any{"space": "Reports", "path": rel})
		if int(bl["count"].(float64)) != count {
			t.Errorf("%s backlinks %+v", rel, bl)
		}
	}
}
