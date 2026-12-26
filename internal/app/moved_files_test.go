package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// leadTo fails unless the pictures, PDFs, books and boards in the document at
// rel, and after them its links, are of files with these texts.
func leadTo(t *testing.T, a *App, sp *space.Space, rel string, want ...string) {
	t.Helper()
	text := mustRead(t, sp.Root, rel)
	d := a.openDoc(sp, rel, text, false)
	if d.loadErr != nil {
		t.Fatal(d.loadErr)
	}
	var is []string
	add := func(file string, err error) {
		data, readErr := os.ReadFile(file)
		if err != nil || readErr != nil {
			data = []byte("missing")
		}
		is = append(is, string(data))
	}
	d.ed.Doc.MapImages(func(raw string) string {
		file, _, _ := strings.Cut(raw, "#")
		add(resolveSpaceImage(sp, rel, file))
		return raw
	})
	d.ed.Doc.MapLinks(func(raw string) string {
		file, _ := localLink(rel, raw)
		add(vault.Resolve(sp.Root, file))
		return raw
	})
	if !slices.Equal(is, want) {
		t.Errorf("%s leads to %q, not to %q:\n%s", rel, is, want, text)
	}
}

func isText(t *testing.T, a *App, rel, want string) {
	t.Helper()
	if got := mustRead(t, root(a), rel); got != want {
		t.Errorf("%s is\n%s\nwant\n%s", rel, got, want)
	}
}

func undoMove(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if err := tt.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
}

// showing has a file of each kind that a document can show, and links to some.
const showing = "# 计划\n\n![手册](资料/手册.pdf#page=2 \"第二页\") <a id=\"x\"></a>\n\n![[画.excalidraw.svg|300]]\n\n![[手册.epub#chapter=2]]\n\n" +
	"![图](甲/资料/图.png)\n\n[手册](资料/手册.pdf#page=3) [包](资料/包.zip)\n"

func writeShowing(t *testing.T, a *App) []string {
	t.Helper()
	for rel, text := range map[string]string{
		"甲/计划.md": showing, "甲/资料/手册.pdf": "pdf", "甲/画.excalidraw.svg": "board", "甲/手册.epub": "book", "甲/资料/图.png": "picture", "甲/资料/包.zip": "zip",
		// These have the names of others, and are not what the document shows.
		"乙/资料/手册.pdf": "other", "乙/画.excalidraw.svg": "other", "手册.epub": "other",
	} {
		writePage(t, a, rel, text)
	}
	return []string{"pdf", "board", "book", "picture", "pdf", "zip"}
}

func TestMovedDocumentShowsTheSameFiles(t *testing.T) {
	a, tt := newTestApp(t)
	want := writeShowing(t, a)
	sp := a.state.ActiveSpace()
	settle(tt)
	leadTo(t, a, sp, "甲/计划.md", want...)
	a.placeEntry("甲/计划.md", "乙", 0)
	settle(tt)
	leadTo(t, a, sp, "乙/计划.md", want...)
	inFile(t, a, "乙/计划.md", "![手册](../甲/资料/手册.pdf#page=2 \"第二页\") <a id=\"x\"></a>", "![[../甲/画.excalidraw.svg|300]]", "![[../甲/手册.epub#chapter=2]]")
	if _, err := os.Stat(filepath.Join(sp.Root, "乙", "assets", "手册.pdf")); err == nil {
		t.Error("the PDF was copied within the space")
	}
	undoMove(t, tt)
	leadTo(t, a, sp, "甲/计划.md", want...)
}

func TestDocumentInAnotherSpaceShowsTheSameFiles(t *testing.T) {
	for _, what := range []string{"甲/计划.md", "甲"} {
		t.Run(what, func(t *testing.T) {
			a, tt := newTestApp(t)
			want := writeShowing(t, a)
			sp, other := a.state.ActiveSpace(), a.state.Add("Other", t.TempDir())
			if err := os.Mkdir(filepath.Join(other.Root, "存档"), 0o755); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			there := a.moveGroupAcross(sp.ID, []string{what}, other.ID, "存档")
			settle(tt)
			if len(there) != 1 {
				t.Fatal(tt.Texts())
			}
			rel := there[0]
			if what == "甲" {
				rel += "/计划.md"
			}
			leadTo(t, a, other, rel, want...)
			undoMove(t, tt)
			leadTo(t, a, sp, "甲/计划.md", want...)
		})
	}
}

func TestCopiedDocumentShowsTheSameFiles(t *testing.T) {
	a, tt := newTestApp(t)
	want := writeShowing(t, a)
	sp, other := a.state.ActiveSpace(), a.state.Add("Other", t.TempDir())
	settle(tt)
	a.copyEntries(sp, []string{"甲/计划.md"})
	a.pasteInto(sp, "乙", "")
	settle(tt)
	leadTo(t, a, sp, "乙/计划.md", want...)
	a.copyEntries(sp, []string{"甲/计划.md"})
	a.pasteInto(other, "", "")
	settle(tt)
	leadTo(t, a, other, "计划.md", want...)
	isText(t, a, "甲/计划.md", showing)
}

func TestDocumentsShowFilesOfARenamedFolder(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	for rel, text := range map[string]string{"资料/手册.pdf": "pdf", "资料/图.png": "picture", "资料/画.excalidraw.svg": "board", "资料/书/手册.epub": "book", "资料/包.zip": "zip", "图.png": "other", "乙/旧.md": "# 旧\n"} {
		writePage(t, a, rel, text)
	}
	page := func(folder string) string {
		return "---\ncover: " + folder + "/图.png\n---\n\n# 丙\n\n![手册](" + folder + "/手册.pdf#page=2 \"第二页\") <a id=\"x\"></a>\n\n<img src=\"" + folder + "/图.png\" width=\"300\">\n\n" +
			"![[" + folder + "/画.excalidraw.svg|300]]\n\n![图](图.png) 和 `![图](资料/图.png)`\n\n![书](" + folder + "/书/手册.epub)\n\n[包](" + folder + "/包.zip \"标题\")\n"
	}
	want := []string{"picture", "pdf", "picture", "board", "other", "book", "zip"}
	for _, rel := range []string{"丙.md", "锁.md", "开.md"} {
		writePage(t, a, rel, page("资料"))
	}
	// Its addresses go up, and one is from the root of the space.
	writePage(t, a, "丁/戊.md", "# 戊\n\n![](../资料/图.png)\n\n![](资料/手册.pdf)\n")
	old := editor.ImportMarkdown("# 旧\n\n![](资料/图.png)\n\n![](资料/手册.pdf#page=2)\n")
	old.ImportSource = ""
	text, err := old.Encode()
	if err != nil {
		t.Fatal(err)
	}
	writePage(t, a, "旧.arcmd", text)
	sp.SetReadOnly("锁.md", true)
	a.open("开.md")
	settle(tt)
	a.doc.ed.SetSelection(a.doc.ed.Len(), a.doc.ed.Len())
	a.doc.ed.ReplaceText(nil, " 未存")
	seen := func(from, to string) {
		t.Helper()
		// The watcher tells of it as well.
		a.filesChanged(sp.ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: from, Path: to}})
		settle(tt)
		if !a.flush() {
			t.Fatal("not saved")
		}
		leadTo(t, a, sp, "丙.md", want...)
		isText(t, a, "丙.md", page(to))
		leadTo(t, a, sp, "开.md", want...)
		inFile(t, a, "开.md", "未存", "![手册]("+to+"/手册.pdf#page=2")
		leadTo(t, a, sp, "旧.arcmd", "picture", "pdf")
		isText(t, a, "锁.md", page("资料"))
		isText(t, a, "丁/戊.md", "# 戊\n\n![](../"+to+"/图.png)\n\n![]("+to+"/手册.pdf)\n")
	}
	renameTo(a, tt, "资料", "素材")
	seen("资料", "素材")
	a.placeEntry("素材", "乙", 0)
	settle(tt)
	seen("素材", "乙/素材")
	undoMove(t, tt)
	seen("乙/素材", "素材")
}

// A cover cannot have ../ in its address, so it gets one from the root.
func TestCoverInTheAttachmentFolderFollows(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	sp.AttachmentsDir = "附件"
	writePage(t, a, "附件/图.png", "picture")
	writePage(t, a, "乙/旧.md", "# 旧\n")
	writePage(t, a, "计划.md", "---\ncover: 附件/图.png\n---\n\n# 计划\n\n![](附件/图.png)\n")
	settle(tt)
	a.placeEntry("计划.md", "乙", 0)
	settle(tt)
	leadTo(t, a, sp, "乙/计划.md", "picture", "picture")
	undoMove(t, tt)
	leadTo(t, a, sp, "计划.md", "picture", "picture")
}

// What was typed in the source is not in the document yet.
func TestTypedPicturesFollowARenamedFolder(t *testing.T) {
	a, tt := newTestApp(t)
	a.prefs.NoAutosave = true
	writePage(t, a, "资料/图.png", "picture")
	writePage(t, a, "资料/手册.pdf", "pdf")
	settle(tt)
	d := openSource(t, a, tt, "源码.md", "# 源码\n\n![](资料/图.png)\n")
	typed := "# 源码\n\n![](资料/图.png)\n\n![](资料/手册.pdf#page=2 \"标题\") <a id=\"x\"></a>"
	writeInSource(a, tt, typed)
	renameTo(a, tt, "资料", "素材")
	if got, want := d.text(), strings.ReplaceAll(typed, "资料", "素材"); strings.TrimSpace(got) != want {
		t.Errorf("the source is\n%s\nwant\n%s", got, want)
	}
}

func TestRenamedFileAndOthersOfItsName(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	writePage(t, a, "手册.pdf", "root")
	writePage(t, a, "甲/手册.pdf", "inner")
	inner, outer := "# 甲\n\n![手册](手册.pdf#page=2)\n", "# 索引\n\n![手册](手册.pdf)\n\n![[甲/手册.pdf|300]]\n"
	writePage(t, a, "甲/计划.md", inner)
	writePage(t, a, "甲/根.md", "# 根\n\n![](/手册.pdf)\n")
	writePage(t, a, "索引.md", outer)
	// It is found by no more than its name, wherever it is.
	writePage(t, a, "乙/远/图.pdf", "far")
	writePage(t, a, "丙/x.md", "# x\n\n![[图.pdf#page=2]]\n")
	settle(tt)
	renameTo(a, tt, "手册.pdf", "说明")
	isText(t, a, "甲/计划.md", inner)
	isText(t, a, "甲/根.md", "# 根\n\n![](/说明.pdf)\n")
	isText(t, a, "索引.md", strings.Replace(outer, "(手册.pdf)", "(说明.pdf)", 1))
	leadTo(t, a, sp, "甲/计划.md", "inner")
	leadTo(t, a, sp, "索引.md", "root", "inner")
	renameTo(a, tt, "乙/远/图.pdf", "表")
	isText(t, a, "丙/x.md", "# x\n\n![[表.pdf#page=2]]\n")
	// Now that name alone would be of the other one.
	renameTo(a, tt, "乙/远/表.pdf", "说明")
	leadTo(t, a, sp, "丙/x.md", "far")
}

func TestShownFilesWithOddNamesFollow(t *testing.T) {
	names := []string{"手 册", "C#手册", "100%", "a%20b", "手册(1)", "[手册]", "R&D 'x'"}
	for i, name := range names {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			next := names[(i+1)%len(names)]
			raw := escapeImagePath("资料/" + name + ".pdf")
			writePage(t, a, "资料/"+name+".pdf", "pdf")
			writePage(t, a, "计划.md", "# 计划\n\n![手册](<"+raw+"#page=2> \"标题\") <a id=\"x\"></a>\n\n[手册](<"+raw+"#page=3>)\n")
			settle(tt)
			leadTo(t, a, sp, "计划.md", "pdf", "pdf")
			renameTo(a, tt, "资料/"+name+".pdf", next)
			inFile(t, a, "计划.md", escapeImagePath("资料/"+next+".pdf")+"#page=2", "#page=3", " \"标题\") <a id=\"x\"></a>\n")
			leadTo(t, a, sp, "计划.md", "pdf", "pdf")
		})
	}
	// Other programs that read these do not know of escapes in them.
	a, tt := newTestApp(t)
	writePage(t, a, "手 册.pdf", "pdf")
	writePage(t, a, "计划.md", "# 计划\n\n![[手 册.pdf#page=2|300]]\n")
	settle(tt)
	renameTo(a, tt, "手 册.pdf", "说 明")
	isText(t, a, "计划.md", "# 计划\n\n![[说 明.pdf#page=2|300]]\n")
}

func TestOthersShowAttachmentsOfAMovedDocument(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	sp.PerDocAssets = true
	page := func(title, of string) string {
		of = vault.DocAssetsRel(of)
		return "# " + title + "\n\n![图](" + of + "/图.png \"标题\") <a id=\"x\"></a>\n\n![](" + of + "/手册.pdf#page=2)\n\n[合同](" + of + "/合同.zip) [手册](" + of + "/手册.pdf)\n"
	}
	want := []string{"picture", "pdf", "zip", "pdf"}
	for file, text := range map[string]string{"图.png": "picture", "手册.pdf": "pdf", "合同.zip": "zip"} {
		writePage(t, a, "计划.assets/"+file, text)
	}
	writePage(t, a, "存档/旧.md", "# 旧\n")
	writePage(t, a, "计划.md", page("计划", "计划.md"))
	others := []string{"别的.md", "开.md", "锁.md"}
	for _, rel := range others {
		writePage(t, a, rel, page("别的", "计划.md"))
	}
	sp.SetReadOnly("锁.md", true)
	a.open("开.md")
	settle(tt)
	at := func(rel string) {
		t.Helper()
		if !a.flush() {
			t.Fatal("not saved")
		}
		leadTo(t, a, sp, rel, want...)
		for _, other := range others[:2] {
			leadTo(t, a, sp, other, want...)
			isText(t, a, other, page("别的", rel))
		}
		isText(t, a, "锁.md", page("别的", "计划.md"))
	}
	renameTo(a, tt, "计划.md", "目标")
	at("目标.md")
	a.placeEntry("目标.md", "存档", 0)
	settle(tt)
	at("存档/目标.md")
	undoMove(t, tt)
	at("目标.md")
}

// The folder of the new name has a file already, so one of the two is renamed.
func TestOthersShowAttachmentsThatWereMerged(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	sp.PerDocAssets = true
	writePage(t, a, "计划.assets/图.png", "picture")
	writePage(t, a, "目标.assets/图.png", "taken")
	writePage(t, a, "计划.md", "# 计划\n\n![](计划.assets/图.png)\n")
	writePage(t, a, "别的.md", "# 别的\n\n![](计划.assets/图.png)\n\n![](目标.assets/图.png)\n")
	settle(tt)
	renameTo(a, tt, "计划.md", "目标")
	leadTo(t, a, sp, "目标.md", "picture")
	leadTo(t, a, sp, "别的.md", "picture", "taken")
}

func TestAttachmentsThatOthersUseStayInTheSpace(t *testing.T) {
	a, tt := newTestApp(t)
	sp, other := a.state.ActiveSpace(), a.state.Add("Other", t.TempDir())
	// The path of a space can go through a link, as all of /tmp does on macOS.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(sp.Root, link); err == nil {
		sp.Root = link
	}
	sp.PerDocAssets = true
	writePage(t, a, "计划.assets/图.png", "picture")
	writePage(t, a, "计划.assets/手册.pdf", "pdf")
	writePage(t, a, "计划.md", "# 计划\n\n![](计划.assets/图.png)\n\n![](计划.assets/手册.pdf)\n")
	writePage(t, a, "别的.md", "# 别的\n\n[手册](计划.assets/手册.pdf#page=3)\n")
	settle(tt)
	if there := a.moveGroupAcross(sp.ID, []string{"计划.md"}, other.ID, ""); len(there) != 1 {
		t.Fatal(tt.Texts())
	}
	settle(tt)
	leadTo(t, a, other, "计划.md", "picture", "pdf")
	leadTo(t, a, sp, "别的.md", "pdf")
}

// The attachments of the space are in media, and the picture is elsewhere.
// The file has %20 in its name, as downloads often have.
func TestPictureWithAPercentInItsNameGoesToAnotherSpace(t *testing.T) {
	for name, set := range map[string]func(sp *space.Space){
		"of the document":     func(sp *space.Space) { sp.PerDocAssets = true },
		"in a folder of each": func(sp *space.Space) { sp.DocSubdirAssets = true },
		"in one folder":       func(sp *space.Space) { sp.SetAttachmentsDir("附件") },
		"under another name":  func(sp *space.Space) { sp.SetAssetsDirName("media") },
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp, other := a.state.ActiveSpace(), a.state.Add("Other", t.TempDir())
			sp.PerDocAssets = true
			set(other)
			writePage(t, a, "计划.assets/a%20b.png", "picture")
			writePage(t, a, "计划.md", "# 计划\n\n![](计划.assets/a%2520b.png)\n")
			settle(tt)
			leadTo(t, a, sp, "计划.md", "picture")
			a.moveGroupAcross(sp.ID, []string{"计划.md"}, other.ID, "")
			settle(tt)
			leadTo(t, a, other, "计划.md", "picture")
		})
	}
}

// Another document can name the same picture in every way that Markdown and
// properties allow. The picture stays for it then.
func TestSharedPictureStaysHoweverItIsNamed(t *testing.T) {
	for name, c := range map[string]struct{ doc, other string }{
		"like an entity": {"meetings&notes 1", "![](meetings&notes%201.assets/图.png)\n"},
		"entity":         {"a&b", "![](a&amp;b.assets/图.png)\n"},
		"no entity":      {"a&lt;b c", "![](a\\&lt;b%20c.assets/图.png)\n"},
		"single quotes":  {"What's new", "---\ncover: 'What''s new.assets/图.png'\n---\n\ntext\n"},
		"double quotes":  {"计划", "---\ncover: \"\\u8ba1\\u5212.assets/\\u56fe.png\"\n---\n\ntext\n"},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp, other := a.state.ActiveSpace(), a.state.Add("Other", t.TempDir())
			sp.PerDocAssets, other.PerDocAssets = true, true
			writePage(t, a, c.doc+".assets/图.png", "picture")
			writePage(t, a, c.doc+".md", "![]("+strings.ReplaceAll(escapeImagePath(c.doc), "&", "&amp;")+".assets/图.png)\n")
			writePage(t, a, "别的.md", c.other)
			settle(tt)
			a.moveGroupAcross(sp.ID, []string{c.doc + ".md"}, other.ID, "")
			settle(tt)
			leadTo(t, a, other, c.doc+".md", "picture")
			if mustRead(t, sp.Root, c.doc+".assets/图.png") != "picture" {
				t.Error("the picture of the other document is not what it was")
			}
		})
	}
}

func TestPictureOfAFolderWithASpaceGoesToAnotherSpace(t *testing.T) {
	a, tt := newTestApp(t)
	sp, other := a.state.ActiveSpace(), a.state.Add("Other", t.TempDir())
	if !sp.SetAssetsDirName("media") {
		t.Fatal("no such name")
	}
	writePage(t, a, "我的 图片/图.png", "picture")
	writePage(t, a, "我的 图片/100%25 手册.pdf", "pdf")
	writePage(t, a, "周报.md", "# 周报\n\n![](我的%20图片/图.png)\n\n![](我的%20图片/100%2525%20手册.pdf#page=2)\n")
	settle(tt)
	leadTo(t, a, sp, "周报.md", "picture", "pdf")
	a.moveGroupAcross(sp.ID, []string{"周报.md"}, other.ID, "")
	settle(tt)
	leadTo(t, a, other, "周报.md", "picture", "pdf")
}

func TestWhoUsesTheAttachmentsOfADocument(t *testing.T) {
	const folder = "甲 & 乙.assets"
	for what, c := range map[string]struct {
		rel, text string
		uses      bool
	}{
		"path":               {"别的.md", "# 别的\n\n![](<甲 & 乙.assets/图.png>)\n", true},
		"escaped path":       {"别的.md", "# 别的\n\n![](%E7%94%B2%20%26%20%E4%B9%99.assets/%E5%9B%BE.png)\n", true},
		"markdown escapes":   {"别的.md", "# 别的\n\n![](%E7%94%B2%20\\&%20%E4%B9%99.assets/图.png)\n", true},
		"HTML":               {"别的.md", "# 别的\n\n<img src=\"甲%20&amp;%20乙.assets/图.png\" width=\"30\">\n", true},
		"link":               {"别的.md", "# 别的\n\n[图](甲%20%26%20乙.assets/图.png)\n", true},
		"cover":              {"别的.md", "---\ncover: 甲 & 乙.assets/图.png\n---\n\n# 别的\n", true},
		"JSON":               {"别的.arcmd", `{"format":"arcmd","version":13,"blocks":[{"id":"a","kind":"image","url":"甲%20\u0026%20乙.assets/图.png"}]}`, true},
		"from below":         {"夹/别的.md", "# 别的\n\n![](../甲%20%26%20乙.assets/图.png)\n", true},
		"template":           {".arcmd/templates/别的.md", "# 别的\n\n![](甲%20%26%20乙.assets/图.png)\n", true},
		"another folder":     {"别的.md", "# 别的\n\n![](别的.assets/图.png)\n", false},
		"nothing but a name": {"别的.md", "# 别的\n\n图.png\n", false},
	} {
		t.Run(what, func(t *testing.T) {
			a, tt := newTestApp(t)
			sp := a.state.ActiveSpace()
			writePage(t, a, folder+"/图.png", "picture")
			writePage(t, a, "别的.assets/图.png", "another")
			writePage(t, a, "甲 & 乙.md", "# 甲\n\n![](甲%20%26%20乙.assets/图.png)\n")
			writePage(t, a, c.rel, c.text)
			settle(tt)
			if got := a.hasOtherDocRefsUnderDir(sp, "甲 & 乙.md", filepath.Join(sp.Root, folder)); got != c.uses {
				t.Errorf("used by another document: %v, want %v", got, c.uses)
			}
		})
	}
}

// With a folder for all attachments, the name is enough wherever the file was.
func TestWhoUsesAFolderAmongAllAttachments(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	if !sp.SetAttachmentsDir("附件") {
		t.Fatal("no such folder")
	}
	writePage(t, a, "附件/计划/图.png", "picture")
	writePage(t, a, "计划.md", "# 计划\n\n![](附件/计划/图.png)\n")
	writePage(t, a, "别的.md", "# 别的\n\n![](以前/图.png)\n")
	settle(tt)
	leadTo(t, a, sp, "别的.md", "picture")
	if !a.hasOtherDocRefsUnderDir(sp, "计划.md", filepath.Join(sp.Root, "附件", "计划")) {
		t.Error("nobody uses the picture")
	}
}

// Each document of a selection asks for this, in spaces of thousands.
func TestWhoUsesAttachmentsReadsNoOtherDocuments(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	writePage(t, a, "计划.assets/图.png", "picture")
	long := strings.Repeat("一段**普通**的文字，见 [那里](https://example.com)。\n\n", 200)
	const documents = 20
	for i := range documents {
		of := fmt.Sprintf("别的 %d", i)
		writePage(t, a, of+".assets/图.png", "picture")
		writePage(t, a, of+".md", "# 别的\n\n![](<"+of+".assets/图.png>)\n\n"+long)
	}
	settle(tt)
	allocations := testing.AllocsPerRun(1, func() {
		if a.hasOtherDocRefsUnderDir(sp, "计划.md", filepath.Join(sp.Root, "计划.assets")) {
			t.Error("another document uses the picture")
		}
	})
	if each := allocations / documents; each > 500 {
		t.Errorf("%.0f allocations for each document", each)
	}
}

// The link is the same in all versions of a document, each of them many times.
func TestMovedDocumentLooksForALinkOnce(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	writePage(t, a, "计划.md", "# 计划\n")
	allocations := func(rel, url string) float64 {
		text := "# 长\n\n" + strings.Repeat("见 [那里]("+url+")。\n\n", 100)
		writePage(t, a, rel, text)
		for i := range 10 {
			writePage(t, a, fmt.Sprintf(".arcmd/history/%s/20260101-00%02d00.000.md", rel, i), text)
		}
		settle(tt)
		return testing.AllocsPerRun(1, func() {
			if d, err := a.movingDocument(sp, rel); err != nil || len(d.versions) != 10 {
				t.Fatal(d, err)
			}
		})
	}
	of, without := allocations("甲.md", "计划.md"), allocations("乙.md", "https://example.com")
	if of > without*1.1 {
		t.Errorf("%.0f allocations with links to a document, %.0f without", of, without)
	}
}

func TestVersionsFollowAMovedDocument(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	writePage(t, a, "计划.md", "# 计划\n")
	writePage(t, a, "存档/旧.md", "# 旧\n")
	version := func(i int, link string) string {
		return fmt.Sprintf("# 长\n\n第 %d 版，见 [那里](%s)。\n", i, link)
	}
	writePage(t, a, "长.md", version(100, "计划.md"))
	const versions = 40
	name := func(rel string, i int) string {
		return fmt.Sprintf(".arcmd/history/%s/20260101-00%02d00.000.md", rel, i)
	}
	for i := range versions {
		writePage(t, a, name("长.md", i), version(i, "计划.md"))
	}
	settle(tt)
	a.placeEntry("长.md", "存档", 0)
	settle(tt)
	isText(t, a, "存档/长.md", version(100, "../计划.md"))
	for i := range versions {
		isText(t, a, name("存档/长.md", i), version(i, "../计划.md"))
	}
	leadTo(t, a, sp, "存档/长.md", "# 计划\n")
}

// Whatever form a picture has, the quick look for the documents that show a
// file finds it.
func TestPicturesInMarkdownHasThoseOfTheDocument(t *testing.T) {
	a, _ := newTestApp(t)
	sp := a.state.ActiveSpace()
	texts := map[string]string{
		"![x](a.pdf#page=2 \"t\")":                "a.pdf#page=2",
		"字 ![x](<我的 a.png>) 字":                    "我的 a.png",
		"![x](我的 a.png)":                          "我的 a.png",
		"![x](a_(2).png)":                         "a_(2).png",
		"![[我的 a.pdf#page=2|300]]":                "我的 a.pdf#page=2",
		"![x][1]\n\n[1]: a.png":                   "a.png",
		"[![](a.png)](b.md)":                      "a.png",
		"<img src=\"a&amp;b.png\" width=\"300\">": "a&b.png",
		"<img width=300 src='a.png'>":             "a.png",
		"| ![x](a.png) |\n| --- |\n| 字 |":         "a.png",
		"---\ncover: \"我的 a.png\"\n---\n\n# x":    "我的 a.png",
		"---\nicon: 😀\ncover: a.png\n---\n\n# x":  "a.png",
	}
	var docs []vault.DocStat
	for text := range texts {
		docs = append(docs, vault.DocStat{Doc: vault.Doc{Path: strings.Repeat("x", len(docs)+1) + ".md"}})
		writePage(t, a, docs[len(docs)-1].Path, text+"\n")
	}
	for rel, refs := range a.referencesOf(sp, docs) {
		text := strings.TrimSuffix(mustRead(t, sp.Root, rel), "\n")
		if shows := a.openDoc(sp, rel, text, false).ed.ImageURLs(); !slices.Contains(shows, texts[text]) {
			t.Errorf("%q shows %q", text, shows)
		}
		if !slices.Contains(refs.images, texts[text]) {
			t.Errorf("%q shows %q, found %q", text, texts[text], refs.images)
		}
	}
}
