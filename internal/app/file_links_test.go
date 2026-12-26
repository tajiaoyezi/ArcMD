package app

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/history"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func renameTo(a *App, tt *ui.Tester, rel, name string) {
	a.renameIn(a.state.ActiveSpace(), rel)
	a.newName = name
	a.commitRename()
	settle(tt)
}

// inFile fails unless the document at rel has all of want on the disk.
func inFile(t *testing.T, a *App, rel string, want ...string) {
	t.Helper()
	text, err := vault.Read(root(a), rel)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("%s has no %s:\n%s", rel, w, text)
		}
	}
}

func TestLinksFollowARenamedDocument(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "工作/计划.md", "# 计划\n\n见 [下文](计划.md#目标)。\n\n## 目标\n")
	writePage(t, a, "工作/计划.pdf.md", "# 别的\n")
	writePage(t, a, "索引.md", "# 索引\n\n* [计划](工作/计划.md \"标题\") 和 [目标](工作/%E8%AE%A1%E5%88%92.md#目标)\n* [根](/工作/计划.md)\n* [别的](工作/计划.pdf.md) `[计划](工作/计划.md)`\n\n| 名称 | 说明 |\n| --- | --- |\n| [计划](工作/计划.md) | 表格 |\n")
	writePage(t, a, "工作/周报.md", "# 周报\n\n[计划](./计划.md) [没有](没有.md) [网站](https://example.com/计划.md)\n")
	a.open("工作/周报.md")
	settle(tt)
	a.doc.ed.SetSelection(a.doc.ed.Len(), a.doc.ed.Len())
	a.doc.ed.ReplaceText(nil, " 新写的")
	settle(tt)

	renameTo(a, tt, "工作/计划.md", "明年 计划")
	inFile(t, a, "索引.md", "* [计划](工作/明年%20计划.md \"标题\") 和 [目标](工作/明年%20计划.md#目标)", "[根](/工作/明年%20计划.md)",
		"[别的](工作/计划.pdf.md)", "`[计划](工作/计划.md)`", "| [计划](工作/明年%20计划.md) | 表格 |")
	inFile(t, a, "工作/明年 计划.md", "[下文](明年%20计划.md#目标)")
	if !a.flush() {
		t.Fatal("not saved")
	}
	inFile(t, a, "工作/周报.md", "[计划](明年%20计划.md)", "[没有](没有.md)", "(https://example.com/计划.md)", "新写的")

	// Undo is of what was written, and the link stays with its file.
	a.doc.ed.Engine.Undo()
	settle(tt)
	if !a.flush() {
		t.Fatal("not saved")
	}
	inFile(t, a, "工作/周报.md", "[计划](明年%20计划.md)")
	a.followLink("明年%20计划.md")
	settle(tt)
	if a.doc.rel != "工作/明年 计划.md" {
		t.Errorf("the link opens %s", a.doc.rel)
	}
}

// besideLinks has text around its links that ArcMD has no place for when it
// opens the page. It is all there after the file they lead to got another name.
const besideLinks = "\ufeff# 索引\r\n\r\n" +
	"[计划](计划.md \"2026 年的计划\")，见 <a id=\"目录\"></a><abbr title=\"World Wide Web\">WWW</abbr> 和 <ruby>漢<rt>かん</rt></ruby>。\r\n\r\n" +
	"* [[计划]] 和 [网站](https://example.com \"网站\")\r\n+ [ ] [计划][1]\r\n\r\n" +
	"<table>\r\n<caption>各部门的计划</caption>\r\n<tr><td><a href=\"计划.md\">计划</a></td><td><ul><li>一</li><li>二</li></ul></td></tr>\r\n</table>\r\n\r\n" +
	"[1]: 计划.md '定义'\r\n\r\n最后一段。\r\n"

func TestRenameKeepsWhatStandsBesideLinks(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "计划.md", "# 计划\n")
	writePage(t, a, "索引.md", besideLinks)
	settle(tt)
	renameTo(a, tt, "计划.md", "目标")
	want := strings.NewReplacer("](计划.md", "](目标.md", "\"计划.md\"", "\"目标.md\"", "]: 计划.md", "]: 目标.md", "[[计划]]", "[[目标]]").Replace(besideLinks)
	if got := mustRead(t, root(a), "索引.md"); got != want {
		t.Errorf("索引.md is\n%q\nwant\n%q", got, want)
	}
}

// Text elsewhere in the page can look like the beginning of code or of a tag.
func TestLinksNearOddTextKeepWhatStandsBesideThem(t *testing.T) {
	const beside = "[计划](计划.md \"2026 年的计划\")，见 <a id=\"目录\"></a>这里。\n\n" +
		"<table>\n<caption>各部门的计划</caption>\n<tr><td><a href=\"计划.md\">计划</a></td><td><ul><li>一</li><li>二</li></ul></td></tr>\n</table>\n\n"
	for name, odd := range map[string][2]string{
		"less":     {"当 n<max 时继续。", "> 引用一段。"},
		"math":     {"$$\na<b\n$$", "<!-- 备注 -->"},
		"backtick": {"键盘上的 ` 键。", "再按一次 ` 键。"},
	} {
		t.Run(name, func(t *testing.T) {
			a, tt := newTestApp(t)
			page := func(plan string) string {
				return "# 索引\n\n" + odd[0] + "\n\n" + strings.ReplaceAll(beside, "计划.md", plan) + odd[1] + "\n"
			}
			writePage(t, a, "计划.md", "# 计划\n")
			writePage(t, a, "存档/旧.md", "# 旧\n")
			writePage(t, a, "索引.md", page("计划.md"))
			settle(tt)
			renameTo(a, tt, "计划.md", "目标")
			if got, want := mustRead(t, root(a), "索引.md"), page("目标.md"); got != want {
				t.Errorf("after the rename it is\n%s\nwant\n%s", got, want)
			}
			a.placeEntry("索引.md", "存档", 0)
			settle(tt)
			if got, want := mustRead(t, root(a), "存档/索引.md"), page("../目标.md"); got != want {
				t.Errorf("after the move it is\n%s\nwant\n%s", got, want)
			}
			if err := tt.Click("撤销"); err != nil {
				t.Fatal(err)
			}
			settle(tt)
			if got, want := mustRead(t, root(a), "索引.md"), page("目标.md"); got != want {
				t.Errorf("after the move was undone it is\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestMoveAndBackKeepsWhatStandsBesideLinks(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "计划.md", "# 计划\n")
	writePage(t, a, "存档/旧.md", "# 旧\n")
	settle(tt)
	page := strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(besideLinks, "\ufeff"), "\r\n", "\n"), "[[计划]]", "计划")
	openSource(t, a, tt, "索引.md", "# 索引\n")
	writeInSource(a, tt, page)
	if !a.flush() {
		t.Fatal("not saved")
	}
	a.open("计划.md")
	settle(tt)
	a.placeEntry("索引.md", "存档", 0)
	settle(tt)
	inFile(t, a, "存档/索引.md", "[计划](../计划.md \"2026 年的计划\")", "<caption>各部门的计划</caption>", "<a id=\"目录\">")
	if err := tt.Click("撤销"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if got := mustRead(t, root(a), "索引.md"); got != page {
		t.Errorf("after the move was undone 索引.md is\n%s\nwant\n%s", got, page)
	}
	hist := a.historyRoot(a.state.ActiveSpace())
	versions, err := history.List(hist, "索引.md")
	if err != nil || len(versions) == 0 {
		t.Fatalf("%d versions, %v", len(versions), err)
	}
	if was, err := history.Read(hist, "索引.md", versions[0]); was != page {
		t.Errorf("its last version is\n%s, %v", was, err)
	}
}

// The files are written many at a time, and each is told of that was not.
func TestManyDocumentsFollowARename(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "资料/首页.md", "# 首页\n")
	page := func(i int, name string) string {
		return fmt.Sprintf("# 文档 %d\n\n[首页](../资料/%s.md \"%d\") [[%s]]\n", i, name, i, name)
	}
	for i := range 300 {
		writePage(t, a, fmt.Sprintf("d%d/文档%d.md", i%7, i), page(i, "首页"))
	}
	settle(tt)
	renameTo(a, tt, "资料/首页.md", "主页")
	for i := range 300 {
		if got := mustRead(t, root(a), fmt.Sprintf("d%d/文档%d.md", i%7, i)); got != page(i, "主页") {
			t.Fatalf("文档%d.md is %q", i, got)
		}
	}
}

// Another program moves a database, and ArcMD its records after it.
func TestLinksOfRecordsFollowOnce(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "说明.md", "# 根的说明\n")
	writePage(t, a, "项目/说明.md", "# 项目的说明\n")
	writePage(t, a, "项目/任务.db.md", "---\narcmd_type: database\n---\n\n# 任务\n")
	writePage(t, a, "项目/任务/记录.md", "# 记录\n\n[根](../../说明.md) [项目](../说明.md)\n")
	settle(tt)
	if err := os.Rename(filepath.Join(root(a), "项目", "任务.db.md"), filepath.Join(root(a), "任务.db.md")); err != nil {
		t.Fatal(err)
	}
	a.filesChanged(a.state.ActiveSpace().ID, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "项目/任务.db.md", Path: "任务.db.md"}})
	settle(tt)
	inFile(t, a, "任务/记录.md", "[根](../说明.md) [项目](../项目/说明.md)")
}

func TestLinksFollowRenamedFilesOfOtherKinds(t *testing.T) {
	a, tt := newTestApp(t)
	for _, name := range []string{"手册.pdf", "小说.epub", "网页.html", "画.excalidraw.svg"} {
		if err := os.WriteFile(filepath.Join(root(a), name), []byte("<svg></svg>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writePage(t, a, "任务.db.md", "---\narcmd_type: database\n---\n\n# 任务\n")
	writePage(t, a, "索引.md", "# 索引\n\n[手册](手册.pdf#page=3) [小说](小说.epub#chapter=2) [网页](网页.html) [画](画.excalidraw.svg) [任务](任务.db.md)\n")
	for from, to := range map[string]string{"手册.pdf": "说明", "小说.epub": "故事", "网页.html": "页面", "画.excalidraw.svg": "图", "任务.db.md": "事情"} {
		renameTo(a, tt, from, to)
	}
	inFile(t, a, "索引.md", "[手册](说明.pdf#page=3)", "[小说](故事.epub#chapter=2)", "[网页](页面.html)", "[画](图.excalidraw.svg)", "[任务](事情.db.md)")
}

func TestLinksFollowARenamedFolder(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "资料/甲.md", "# 甲\n\n[乙](乙.md) [丙](../丙.md) [绕](../资料/乙.md)\n")
	writePage(t, a, "资料/乙.md", "# 乙\n")
	if err := os.WriteFile(filepath.Join(root(a), "资料", "包.zip"), []byte("zip"), 0o600); err != nil {
		t.Fatal(err)
	}
	writePage(t, a, "丙.md", "# 丙\n\n[乙](资料/乙.md) [包](资料/包.zip) [夹](资料/)\n")
	renameTo(a, tt, "资料", "素材")
	inFile(t, a, "丙.md", "[乙](素材/乙.md)", "[包](素材/包.zip)")
	inFile(t, a, "素材/甲.md", "[乙](乙.md)", "[丙](../丙.md)", "[绕](")
	text, _ := vault.Read(root(a), "素材/甲.md")
	if strings.Contains(text, "资料") {
		t.Errorf("a link to the old folder is left:\n%s", text)
	}
}

func TestLinksFollowAMovedDocument(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "计划.md", "# 计划\n\n[周报](周报.md) [存档](存档/旧.md) [自己](计划.md#x)\n")
	writePage(t, a, "周报.md", "# 周报\n\n[计划](计划.md)\n")
	writePage(t, a, "存档/旧.md", "# 旧\n\n[计划](../计划.md)\n")
	sp := a.state.ActiveSpace()
	a.open("计划.md")
	settle(tt)
	a.doc.ed.SetSelection(a.doc.ed.Len(), a.doc.ed.Len())
	a.doc.ed.ReplaceText(nil, " 新")
	if !a.flush() {
		t.Fatal("not saved")
	}
	if versions, err := history.List(a.historyRoot(sp), "计划.md"); err != nil || len(versions) == 0 {
		t.Fatalf("setup: versions %v, %v", versions, err)
	}
	a.moveInto("计划.md", "存档")
	settle(tt)
	if !a.flush() {
		t.Fatal("not saved")
	}
	inFile(t, a, "存档/计划.md", "[周报](../周报.md)", "[存档](旧.md)", "[自己](计划.md#x)")
	inFile(t, a, "周报.md", "[计划](存档/计划.md)")
	inFile(t, a, "存档/旧.md", "[计划](计划.md)")
	versions, err := history.List(a.historyRoot(sp), "存档/计划.md")
	if err != nil || len(versions) == 0 {
		t.Fatalf("versions %v, %v", versions, err)
	}
	for _, v := range versions {
		if text, err := history.Read(a.historyRoot(sp), "存档/计划.md", v); err != nil || !strings.Contains(text, "[周报](../周报.md)") {
			t.Errorf("version %v: %v\n%s", v, err, text)
		}
	}

	// A folder that moves with what it links to leaves those links alone.
	a.moveInto("存档", "")
	if err := os.Mkdir(filepath.Join(root(a), "里面"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.refreshTree()
	a.moveInto("存档", "里面")
	settle(tt)
	if !a.flush() {
		t.Fatal("not saved")
	}
	inFile(t, a, "里面/存档/计划.md", "[周报](../../周报.md)", "[存档](旧.md)")
	inFile(t, a, "里面/存档/旧.md", "[计划](计划.md)")
	inFile(t, a, "周报.md", "[计划](里面/存档/计划.md)")
}

func TestLinksOfACopiedDocument(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "计划.md", "# 计划\n\n[周报](周报.md)\n")
	writePage(t, a, "周报.md", "# 周报\n")
	writePage(t, a, "存档/旧.md", "# 旧\n")
	sp := a.state.ActiveSpace()
	to, err := a.copyWithResources(sp, "计划.md", sp, "存档")
	if err != nil {
		t.Fatal(err)
	}
	settle(tt)
	inFile(t, a, to, "[周报](../周报.md)")
	inFile(t, a, "计划.md", "[周报](周报.md)")
}

func TestCopyKeepsWhatStandsBesideLinks(t *testing.T) {
	a, tt := newTestApp(t)
	page := strings.NewReplacer("\ufeff", "", "\r\n", "\n", "[[计划]]", "计划").Replace(besideLinks)
	writePage(t, a, "计划.md", "# 计划\n")
	writePage(t, a, "存档/旧.md", "# 旧\n")
	writePage(t, a, "索引.md", page)
	settle(tt)
	sp := a.state.ActiveSpace()
	a.copyEntries(sp, []string{"索引.md"})
	a.pasteInto(sp, "存档", "")
	settle(tt)
	want := strings.NewReplacer("](计划.md", "](../计划.md", "\"计划.md\"", "\"../计划.md\"", "]: 计划.md", "]: ../计划.md").Replace(page)
	if got := mustRead(t, root(a), "存档/索引.md"); got != want {
		t.Errorf("the copy is\n%s\nwant\n%s", got, want)
	}
	if got := mustRead(t, root(a), "索引.md"); got != page {
		t.Errorf("the original is\n%s", got)
	}
}

// A locked document is not written, and one that is open keeps its text.
func TestLinksOfALockedDocumentStay(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "计划.md", "# 计划\n")
	writePage(t, a, "锁.md", "# 锁\n\n[计划](计划.md)\n")
	a.state.ActiveSpace().SetReadOnly("锁.md", true)
	a.open("锁.md")
	settle(tt)
	renameTo(a, tt, "计划.md", "目标")
	if !a.flush() {
		t.Fatal("not saved")
	}
	inFile(t, a, "锁.md", "[计划](计划.md)")
}

// Links in source that is not read yet follow too.
func TestLinksInSourceFollow(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "计划.md", "# 计划\n")
	d := openSource(t, a, tt, "写.md", "# 写\n")
	a.prefs.NoAutosave = true
	writeInSource(a, tt, "# 写\n\n[计划](计划.md)\n")
	renameTo(a, tt, "计划.md", "目标")
	if want := "# 写\n\n[计划](目标.md)\n"; d.text() != want {
		t.Errorf("source is %q, want %q", d.text(), want)
	}
}

func TestLinksToAttachmentsFollowARename(t *testing.T) {
	a, tt := newTestApp(t)
	sp := a.state.ActiveSpace()
	sp.PerDocAssets = true
	_, data := pngFile(t, "a.png")
	write := func(rel, text string) {
		t.Helper()
		if err := vault.Write(sp.Root, rel, text); err != nil {
			t.Fatal(err)
		}
	}
	const text = "# 计划\n\n[合同](计划.assets/合同.zip) [手册](计划.assets/手册.pdf)\n\n![](计划.assets/图/a.png)\n\n![](计划.assets/b.png)\n"
	write("计划.assets/合同.zip", "zip")
	write("计划.assets/手册.pdf", "pdf")
	write("计划.assets/图/a.png", string(data))
	write("计划.assets/b.png", string(data))
	writePage(t, a, "计划.md", text)
	renameTo(a, tt, "计划.md", "目标")
	inFile(t, a, "目标.md", "[合同](目标.assets/合同.zip)", "[手册](目标.assets/手册.pdf)", "(目标.assets/图/a.png)")

	// The folder of the new name is there, with other files of these names.
	write("终稿.assets/合同.zip", "another")
	write("终稿.assets/图/a.png", "another")
	renameTo(a, tt, "目标.md", "终稿")
	d := a.openDoc(sp, "终稿.md", mustRead(t, sp.Root, "终稿.md"), false)
	urls := append(d.ed.ImageURLs(), d.ed.LinkURLs()...)
	if len(urls) != 4 {
		t.Fatalf("addresses %q", urls)
	}
	for _, url := range urls {
		full, err := d.localImage(url)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(full); err != nil || string(got) == "another" {
			t.Errorf("%s: %q, %v", url, got, err)
		}
		if strings.Contains(url, "目标") {
			t.Errorf("%s is in the old folder", url)
		}
	}
	if _, err := os.Stat(filepath.Join(sp.Root, "目标.assets")); !os.IsNotExist(err) {
		t.Errorf("the old folder is left: %v", err)
	}
	if got := mustRead(t, sp.Root, "终稿.assets/合同.zip"); got != "another" {
		t.Errorf("a file that was there is now %q", got)
	}
}

func mustRead(t *testing.T, root, rel string) string {
	t.Helper()
	text, err := vault.Read(root, rel)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

// The book that a page shows and links to is found from its new folder.
func TestMovedDocumentFindsFilesNextToIt(t *testing.T) {
	a, tt := newTestApp(t)
	if err := os.MkdirAll(filepath.Join(root(a), "甲", "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"甲/手册.pdf", "甲/assets/附件.pdf"} {
		if err := os.WriteFile(filepath.Join(root(a), filepath.FromSlash(name)), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writePage(t, a, "甲/计划.md", "# 计划\n\n[手册](手册.pdf#page=2) [附件](assets/附件.pdf)\n\n![](手册.pdf)\n")
	writePage(t, a, "乙/别的.md", "# 别的\n")
	a.moveInto("甲/计划.md", "乙")
	settle(tt)
	sp := a.state.ActiveSpace()
	d := a.openDoc(sp, "乙/计划.md", mustRead(t, sp.Root, "乙/计划.md"), false)
	for _, url := range append(d.ed.ImageURLs(), d.ed.LinkURLs()...) {
		file, _, _ := strings.Cut(url, "#")
		if full, err := resolveSpaceImage(sp, d.rel, file); err != nil || !regularLinkTarget(full) {
			t.Errorf("%s is not found: %s, %v", url, full, err)
		}
	}
}

// Whatever form a link has, the quick look for the documents that have one
// finds it.
func TestLinksInMarkdownHasThoseOfTheDocument(t *testing.T) {
	for text, want := range map[string]string{
		"[x](a.md)":                             "a.md",
		"[x][1]\n\n[1]: a.md":                   "a.md",
		"[x](<我的 a.md>)":                        "我的 a.md",
		"[多\n行](a.md)":                          "a.md",
		"[x](a.md 't') [y](a.md \"t\")":         "a.md",
		"<a href=\"a&amp;b.md\">x</a>":          "a&b.md",
		"<a href=a.md>x</a>":                    "a.md",
		"[![](p.png)](a.md)":                    "a.md",
		"[x](a_(2).md)和[y](a_(2).md)":           "a_(2).md",
		"[x](a\\(2.md)":                         "a(2.md",
		"[a [b] c](a.md)":                       "a.md",
		"[x](\na.md)":                           "a.md",
		"[^1]\n\n[^1]: [x](a.md)":               "a.md",
		"| [x](a.md) |\n| --- |\n| [y](a.md) |": "a.md",
		"[x](https://a.b/c.md) [y](#z)":         "",
	} {
		found := linksInMarkdown(text)
		n := 0
		editor.ImportMarkdown(text).MapLinks(func(raw string) string {
			if _, local := localLink("", raw); local {
				n++
				if raw != want || !slices.Contains(found, raw) {
					t.Errorf("%q links to %q, found %q", text, raw, found)
				}
			}
			return raw
		})
		if n == 0 != (want == "") {
			t.Errorf("%q has %d links", text, n)
		}
	}
}

// The watcher tells of the moves that ArcMD made itself, too. The links are
// about the new place by then.
func TestLinksOfAMovedFolderFollowOnce(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "目录.md", "# 目录\n")
	writePage(t, a, "归档/目录.md", "# 归档的目录\n")
	writePage(t, a, "归档/素材/甲.md", "# 甲\n\n[目录](../../目录.md) [归档](../目录.md)\n")
	settle(tt)
	id := a.state.ActiveSpace().ID
	a.moveInto("归档/素材", "")
	settle(tt)
	inFile(t, a, "素材/甲.md", "[目录](../目录.md) [归档](../归档/目录.md)")
	a.filesChanged(id, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "归档/素材", Path: "素材"}})
	settle(tt)
	inFile(t, a, "素材/甲.md", "[目录](../目录.md) [归档](../归档/目录.md)")

	// Another program makes the same move later on.
	a.moveInto("素材", "归档")
	settle(tt)
	a.filesChanged(id, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "素材", Path: "归档/素材"}})
	settle(tt)
	if err := os.Rename(filepath.Join(root(a), "归档", "素材"), filepath.Join(root(a), "素材")); err != nil {
		t.Fatal(err)
	}
	a.filesChanged(id, []mygo.FileEvent{{Op: mygo.FileRename, OldPath: "归档/素材", Path: "素材"}})
	settle(tt)
	inFile(t, a, "素材/甲.md", "[目录](../目录.md) [归档](../归档/目录.md)")
}
