package editor

import (
	"fmt"
	"maps"
	"math/rand"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/whiteboard"
	"github.com/egoist/mygo/ui"
)

// comparedLines writes a comparison down, one line for each block or slot:
// what was taken out as [-…-], what was put in as [+…+], text with another
// format as [~…~], and a block that came or went whole after + or -.
func comparedLines(c *Comparison) []string {
	whole := make(map[string]string)
	for _, b := range c.Changes.Blocks {
		if b.Target == ChangeBlockWhole {
			whole[b.BlockID] = map[ChangeKind]string{ChangeAdded: "+ ", ChangeRemoved: "- "}[b.Kind]
		}
	}
	slots := make(map[string][]string)
	for _, sl := range c.Slots {
		line := ""
		switch {
		case sl.Lines:
			line = fmt.Sprintf("⋯ %d lines", sl.Hidden)
		case sl.Hidden > 0:
			line = fmt.Sprintf("⋯ %d", sl.Hidden)
		case sl.Page != nil:
			for _, p := range sl.Page {
				line += "{" + p.Name + ": " + p.Old + " → " + p.New + "}"
			}
		case sl.Old != nil:
			line = "pair " + firstOf(sl.Old.URL, sl.Old.Text()) + " | " + firstOf(sl.New.URL, sl.New.Text())
			if sl.Caption != nil {
				line += " | " + markedText(sl.Caption, sl.CaptionSpans)
			}
		default:
			line = "note " + sl.Note
		}
		slots[sl.Before] = append(slots[sl.Before], line)
	}
	var out []string
	var walk func(b *document.Block, indent string)
	walk = func(b *document.Block, indent string) {
		out = append(out, slots[b.ID]...)
		name := b.Kind
		if b.Kind == "heading" {
			name = "h" + strconv.Itoa(b.Level)
		}
		line := indent + whole[b.ID] + name
		if b.Kind == "numbered" {
			line += " " + strconv.Itoa(b.Start) + "."
		}
		switch {
		case b.Kind == "code":
			out = append(out, line)
			for i, text := range strings.Split(markedText(b, c.Changes.Spans), "\n") {
				sign := " "
				for _, m := range c.Changes.Blocks {
					if m.BlockID == b.ID && m.Target == ChangeCodeLines && i >= m.LineStart && i < m.LineEnd {
						sign = map[ChangeKind]string{ChangeAdded: "+", ChangeRemoved: "-"}[m.Kind]
					}
				}
				number := ""
				if n := c.Changes.CodeNumbers[b.ID]; n != nil {
					number = strconv.Itoa(n[i])
				}
				out = append(out, indent+"  "+number+sign+" "+text)
			}
		case b.Kind == "table":
			out = append(out, line)
			for r, row := range b.Children {
				text := " "
				for _, m := range c.Changes.Blocks {
					if m.BlockID == b.ID && m.Target == ChangeTableRow && m.Row == r {
						text = map[ChangeKind]string{ChangeAdded: "+", ChangeRemoved: "-"}[m.Kind]
					}
				}
				for i, cell := range row.Children {
					part := markedText(cell, c.Changes.Spans)
					for _, m := range c.Changes.Blocks {
						if m.BlockID == b.ID && m.Target == ChangeTableCell && m.Row == r && m.Col == i {
							part = map[ChangeKind]string{ChangeAdded: "+", ChangeRemoved: "-"}[m.Kind] + part
						}
					}
					if note := c.Changes.Notes[cell.ID]; note != "" {
						part += " (" + note + ")"
					}
					text += " | " + part
				}
				out = append(out, indent+"  "+text)
			}
		case len(b.Children) > 0:
			out = append(out, line)
			for _, child := range b.Children {
				walk(child, indent+"  ")
			}
		default:
			line += " " + markedText(b, c.Changes.Spans)
			if note := c.Changes.Notes[b.ID]; note != "" {
				line += " (" + note + ")"
			}
			out = append(out, line)
		}
	}
	for _, b := range c.Doc.Blocks {
		walk(b, "")
	}
	return append(out, slots[""]...)
}

func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func markedText(b *document.Block, spans []ChangeSpan) string {
	text := b.Text()
	var own []ChangeSpan
	for _, sp := range spans {
		if sp.BlockID == b.ID {
			own = append(own, sp)
		}
	}
	slices.SortFunc(own, func(a, b ChangeSpan) int { return a.Start - b.Start })
	var out strings.Builder
	at := 0
	for _, sp := range own {
		from, to := document.ByteOffset(text, sp.Start), document.ByteOffset(text, sp.End)
		sign := map[ChangeKind]string{ChangeAdded: "+", ChangeRemoved: "-", ChangeFormat: "~"}[sp.Kind]
		out.WriteString(text[at:from] + "[" + sign + text[from:to] + sign + "]")
		at = to
	}
	return out.String() + text[at:]
}

func compareMarkdown(old, new string) *Comparison {
	return Compare(ImportMarkdown(old), ImportMarkdown(new), CompareOptions{})
}

func wantCompared(t *testing.T, c *Comparison, want ...string) {
	t.Helper()
	got := comparedLines(c)
	if !slices.Equal(got, want) {
		t.Fatalf("compared page:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const roadmapOld = `# Q4 产品路线图

十月到十二月的安排，每周一更新。

## 灰度安排

先覆盖 5% 的用户，两天没有严重问题再放大。出现严重问题时立即停止，先回退到上一个版本。

- 每周五汇总一次反馈。

## 上线安排

10 月上线桌面版，先开放给内测用户。

## 十一月

移动端开始内测，先支持查看和搜索。

## 十二月

插件市场上线，先放云端同步和图床上传。

## 风险

安装包签名还没有通过审核。
`

const roadmapNew = `# Q4 产品路线图

十月到十二月的安排，每周一更新。

## 灰度安排

先覆盖 10% 的用户，两天没有严重问题再放大到一半，一周后对所有人开放。出现严重问题时立即停止，先回退到上一个版本。

- 每天看一次崩溃率和反馈数量。
- 超过 0.5% 就暂停，先修好问题再继续。

## 上线安排

10 月上线桌面版，先开放给内测用户。

## 十一月

移动端开始内测，先支持查看和搜索。

## 十二月

插件市场上线，先放云端同步和图床上传。

## 风险

安装包签名还没有通过审核。
`

func TestCompareShowsBothVersionsInOnePage(t *testing.T) {
	c := compareMarkdown(roadmapOld, roadmapNew)
	wantCompared(t, c,
		"h1 Q4 产品路线图",
		"paragraph 十月到十二月的安排，每周一更新。",
		"h2 灰度安排",
		"paragraph 先覆盖 [-5-][+10+]% 的用户，两天没有严重问题再放大[+到一半，一周后对所有人开放+]。出现严重问题时立即停止，先回退到上一个版本。",
		"- bullet 每周五汇总一次反馈。",
		"+ bullet 每天看一次崩溃率和反馈数量。",
		"+ bullet 超过 0.5% 就暂停，先修好问题再继续。",
		"⋯ 8",
	)
	if len(c.Places) != 2 {
		t.Fatalf("places = %d, want the changed paragraph and the list", len(c.Places))
	}
	if got := c.Places[1].Blocks; len(got) != 3 {
		t.Fatalf("the three list items are one place, got %v", got)
	}
}

func TestCompareOpensUnchangedParagraphs(t *testing.T) {
	old, new := ImportMarkdown(roadmapOld), ImportMarkdown(roadmapNew)
	closed := Compare(old, new, CompareOptions{})
	key := closed.Slots[len(closed.Slots)-1].Key
	open := Compare(old, new, CompareOptions{Open: map[string]bool{key: true}})
	for _, s := range open.Slots {
		if s.Hidden > 0 {
			t.Fatalf("still folded: %+v", s)
		}
	}
	if got, want := len(open.Doc.Blocks), len(closed.Doc.Blocks)+8; got != want {
		t.Fatalf("blocks = %d, want %d", got, want)
	}
	if !reflect.DeepEqual(open.Places, closed.Places) {
		t.Fatalf("opening a row changed the places: %v, %v", open.Places, closed.Places)
	}
	for i, b := range closed.Doc.Blocks {
		if open.Doc.Blocks[i].ID != b.ID {
			t.Fatalf("block %d got another ID: %q, %q", i, open.Doc.Blocks[i].ID, b.ID)
		}
	}
	// The same page without comparing the two again.
	if again := closed.With(CompareOptions{Open: map[string]bool{key: true}}); !slices.Equal(comparedLines(again), comparedLines(open)) || !reflect.DeepEqual(again.Places, open.Places) {
		t.Fatalf("another page: %q", comparedLines(again))
	}
	if again := open.With(CompareOptions{}); !slices.Equal(comparedLines(again), comparedLines(closed)) {
		t.Fatalf("another page: %q", comparedLines(again))
	}
	if gone := Compare(old, nil, CompareOptions{}); len(gone.With(CompareOptions{}).Doc.Blocks) != len(old.Blocks) {
		t.Fatal("a version of its own is another page")
	}
}

func TestCompareKeepsHeadingAndParagraphBeforeAChange(t *testing.T) {
	old := "# 标题\n\n第一段。\n\n第二段。\n\n第三段。\n\n第四段。\n\n## 安排\n\n先做这个。\n\n再做那个。\n\n最后收尾。\n\n## 其他\n\n一。\n\n二。\n\n三。\n"
	new := strings.Replace(old, "最后收尾。", "最后收尾，周五交付。", 1)
	wantCompared(t, compareMarkdown(old, new),
		"h1 标题",
		"⋯ 4",
		"h2 安排",
		"paragraph 先做这个。",
		"paragraph 再做那个。",
		"paragraph 最后收尾[+，周五交付+]。",
		"⋯ 4",
	)
}

func TestCompareSingleVersions(t *testing.T) {
	doc := ImportMarkdown("# 新的\n\n正文。\n")
	added := Compare(nil, doc, CompareOptions{})
	if b := added.Changes.Blocks; len(b) != 1 || b[0].BlockID != "" || b[0].Kind != ChangeAdded || b[0].LeftBar != ChangeBarAdded {
		t.Fatalf("a new document is marked %+v", b)
	}
	if len(added.Places) != 0 || len(added.Slots) != 0 || len(added.Doc.Blocks) != 2 {
		t.Fatalf("a new document has nothing to step through: %+v", added)
	}
	removed := Compare(doc, nil, CompareOptions{})
	if b := removed.Changes.Blocks; len(b) != 1 || b[0].Kind != ChangeRemoved || b[0].LeftBar != ChangeBarRemoved {
		t.Fatalf("a deleted document is marked %+v", b)
	}
	if doc.Blocks[0].ID == added.Doc.Blocks[0].ID {
		t.Fatal("the page shares its blocks with the document")
	}
	if got := Compare(nil, nil, CompareOptions{}); len(got.Doc.Blocks) != 1 {
		t.Fatalf("no version at all: %+v", got.Doc.Blocks)
	}
}

func TestCompareUnchangedShowsWholePage(t *testing.T) {
	c := compareMarkdown(roadmapOld, roadmapOld)
	if len(c.Slots) != 0 || len(c.Places) != 0 {
		t.Fatalf("slots %v places %v", c.Slots, c.Places)
	}
	if len(c.Doc.Blocks) != len(ImportMarkdown(roadmapOld).Blocks) {
		t.Fatal("part of the page is missing")
	}
}

func TestCompareText(t *testing.T) {
	const england, scotland = "\U0001F3F4\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "\U0001F3F4\U000E0067\U000E0062\U000E0073\U000E0063\U000E0074\U000E007F"
	for _, tc := range []struct{ name, old, new, want string }{
		{"words", "The quick brown fox jumps.", "The quick red fox jumps.", "The quick [-brown-][+red+] fox jumps."},
		{"numbers whole", "内测用户 260 人，每周活跃 174 人。", "内测用户 320 人，每周活跃 211 人。", "内测用户 [-260-][+320+] 人，每周活跃 [-174-][+211+] 人。"},
		{"added", "包签名还没有通过审核。", "包签名还没有通过审核，上线前预留三天处理。", "包签名还没有通过审核[+，上线前预留三天处理+]。"},
		{"removed", "先做一半，再做另一半。", "先做一半。", "先做一半[-，再做另一半-]。"},
		{"emoji", "进度 👩‍💻 正常，继续观察", "进度 👨‍💻 正常，继续观察", "进度 [-👩‍💻-][+👨‍💻+] 正常，继续观察"},
		{"skin tone", "很好 👍🏻 继续观察", "很好 👍🏿 继续观察", "很好 [-👍🏻-][+👍🏿+] 继续观察"},
		{"flags", "地区 🇨🇳 已经开放", "地区 🇨🇦 已经开放", "地区 [-🇨🇳-][+🇨🇦+] 已经开放"},
		{"flags of parts of a country", "地区 " + england + " 已经开放", "地区 " + scotland + " 已经开放", "地区 [-" + england + "-][+" + scotland + "+] 已经开放"},
		{"formula whole", "设 $a+b$ 是总数，其余不变", "设 $a+c$ 是总数，其余不变", "设 [-$a+b$-] [+$a+c$+] 是总数，其余不变"},
		{"link whole", "详见 [[路线图]]，每周一更新", "详见 [[发布清单]]，每周一更新", "详见 [-[[路线图]]-] [+[[发布清单]]+]，每周一更新"},
		{"footnote whole", "数据来自后台[^1]，每周更新\n\n[^1]: 一", "数据来自后台[^2]，每周更新\n\n[^2]: 一", ""},
		{"no crumbs", "甲乙丙丁，的，戊己庚辛，后面都一样不改动", "子丑寅卯，的，辰巳午未，后面都一样不改动", "[-甲乙丙丁，的，戊己庚辛-][+子丑寅卯，的，辰巳午未+]，后面都一样不改动"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := comparedLines(compareMarkdown(tc.old, tc.new))
			if tc.want == "" {
				if !strings.Contains(got[0], "[-[^1]-] [+[^2]+]") {
					t.Fatalf("got %q", got)
				}
				return
			}
			if got[0] != "paragraph "+tc.want {
				t.Fatalf("got  %q\nwant %q", got[0], "paragraph "+tc.want)
			}
		})
	}
}

func TestCompareReplacesTextWithLittleInCommon(t *testing.T) {
	wantCompared(t, compareMarkdown("今天的天气非常好，适合出门。", "服务器迁移计划推迟到下周。"),
		"- paragraph 今天的天气非常好，适合出门。",
		"+ paragraph 服务器迁移计划推迟到下周。",
	)
}

func TestCompareNamesFormatChanges(t *testing.T) {
	wantCompared(t, compareMarkdown("### 风险\n\n灰度范围先定为 10%，出现严重问题立即停止。", "## 风险\n\n灰度范围先定为 10%，**出现严重问题立即停止**。"),
		"h2 风险 (标题 3 → 标题 2)",
		"paragraph 灰度范围先定为 10%，[~出现严重问题立即停止~]。 (加粗)",
	)
	wantCompared(t, compareMarkdown("- [ ] 写发布说明", "- [x] 写发布说明"), "task 写发布说明 (已勾选)")
	wantCompared(t, compareMarkdown("- [x] 写发布说明", "- [ ] 写发布说明"), "task 写发布说明 (取消勾选)")
	wantCompared(t, compareMarkdown("详见[文档](https://a.example)。", "详见[文档](https://b.example)。"), "paragraph 详见[~文档~]。 (链接地址)")
	wantCompared(t, compareMarkdown("**重点**和其他内容。", "重点和其他内容。"), "paragraph [~重点~]和其他内容。 (取消加粗)")
	wantCompared(t, compareMarkdown("写在正文里。", "- 写在正文里。"), "bullet 写在正文里。 (正文 → 无序列表)")
	wantCompared(t, compareMarkdown("> [!NOTE]\n> 每天看一次。", "> [!WARNING]\n> 每天看一次。"), "callout 每天看一次。 (高亮块颜色)")
}

func TestCompareSaysWhatChanged(t *testing.T) {
	text := func(kind, text string) *document.Block { return document.NewBlock(kind, text) }
	para := text("paragraph", "一段普通的文字，写了几个字。")
	picture := text("image", "说明")
	picture.URL = "assets/a.png"
	code := text("code", "a := 1")
	code.Language = "go"
	item := text("numbered", "第一项")
	item.Start = 1
	inline := para.Clone()
	inline.Runs = append(inline.Runs, document.InlineImageRun(document.InlineImage{URL: "a.png"}, document.Style{}), document.Run{Text: "后面"})
	table := document.Table(3, 2)
	for r, row := range table.Children {
		for i, cell := range row.Children {
			cell.Runs = []document.Run{{Text: fmt.Sprintf("格%d-%d", r, i)}}
		}
	}
	columns := func(first *document.Block) *document.Block {
		b := document.Columns()
		b.Children[0].Children, b.Children[1].Children = []*document.Block{first}, []*document.Block{para}
		return b
	}
	quote := func(last *document.Block) *document.Block {
		return &document.Block{ID: "q", Kind: "blockquote", Children: []*document.Block{para, last}}
	}
	link := text("paragraph", "见 ")
	link.Runs = append(link.Runs, document.Run{Text: "https://example.com/guide", Style: document.Style{
		Link: "https://example.com/guide", Web: document.LinkDisplay{Label: "入门指南"}.WebLink(),
	}})
	diagram := text("code", "graph LR\nA --> B")
	diagram.Language = "mermaid"
	database := ImportMarkdown(FormatDatabaseEmbed(DatabaseEmbedSpec{Target: "任务.db.md"}, "| 名称 |\n| --- |\n| 清单 |")).Blocks[0]
	type sayCase struct {
		name string
		old  *document.Block
		edit func(b *document.Block)
		want string
	}
	cases := []sayCase{
		{"start of a list", item, func(b *document.Block) { b.Start = 5 }, "起始编号"},
		{"size of a picture in a text", inline, func(b *document.Block) { b.Runs[1].Image.Width = 90 }, "图片大小"},
		{"caption of a picture in a text", inline, func(b *document.Block) { b.Runs[1].Image.Alt = "新的" }, "图片说明"},
		{"height of a row", table, func(b *document.Block) { b.Children[1].RowHeight = 90 }, "行高"},
		{"merged cells", table, func(b *document.Block) {
			b.Children[1].Children[0].ColSpan = 2
			b.Children[1].Children[1].Runs = nil
		}, "合并的单元格"},
		{"looks and text of a table", table, func(b *document.Block) {
			b.Widths = []float32{.3, .7}
			b.Children[1].Children[0].Background = "yellow"
			b.Children[2].Children[1].Runs = []document.Run{{Text: "格改了"}}
		}, "列宽、背景颜色"},
		{"widths of columns", columns(para), func(b *document.Block) { b.Widths = []float32{.3, .7} }, "列宽"},
		{"picture in a column", columns(picture), func(b *document.Block) { b.Children[0].Children[0].ImageWidth = 200 }, "图片大小"},
		{"code in a column", columns(code), func(b *document.Block) { b.Children[0].Children[0].Language = "rust" }, "Go → Rust"},
		{"picture in a quote", quote(picture), func(b *document.Block) { b.Children[1].Align = "right" }, "对齐方式"},
		{"formula in a quote", quote(text("math", "a+b")), func(b *document.Block) { b.Children[1].Indent = 1 }, "增加缩进"},
		{"another column", columns(para), func(b *document.Block) {
			b.Children = append(b.Children, &document.Block{ID: "c", Kind: "column", Children: []*document.Block{text("paragraph", "")}})
		}, "2 栏 → 3 栏"},
		{"language and place of code", code, func(b *document.Block) { b.Language, b.Indent = "rust", 1 }, "Go → Rust、增加缩进"},
		{"label of a link that shows its address", link, func(b *document.Block) {
			b.Runs[1].Style.Web = document.LinkDisplay{Label: "新手指南"}.WebLink()
		}, "链接文字"},
	}
	// Moved into a list item or a toggle, a block may look the same.
	for name, b := range map[string]*document.Block{
		"text": para, "code": code, "table": table, "picture": picture, "columns": columns(para), "quote": quote(para),
		"formula": text("math", "a+b"), "diagram": diagram, "HTML": text("raw", "<div>x</div>"), "database": database,
	} {
		cases = append(cases, sayCase{name + " further in", b, func(b *document.Block) { b.Indent = 1 }, "增加缩进"})
	}
	for _, tc := range cases {
		old, new := document.New(), document.New()
		old.Blocks, new.Blocks = []*document.Block{tc.old.Clone()}, []*document.Block{tc.old.Clone()}
		tc.edit(new.Blocks[0])
		c := Compare(old, new, CompareOptions{})
		var got []string
		for id, note := range c.Changes.Notes {
			if i := slices.IndexFunc(c.Doc.Blocks, func(b *document.Block) bool { return b.ID == id }); i < 0 || !literalBlock(c.Doc.Blocks[i].Kind) {
				got = append(got, note) // those have no place for it
			}
		}
		for _, s := range c.Slots {
			got = append(got, s.Note)
		}
		if !slices.Equal(got, []string{tc.want}) || len(c.Places) != 1 {
			t.Errorf("%s: %q in %d places, want %q", tc.name, got, len(c.Places), tc.want)
		}
	}
}

func TestCompareNumberedListsKeepTheirNumbers(t *testing.T) {
	wantCompared(t, compareMarkdown("1. 安装桌面版\n2. 登录旧账号\n3. 打开设置页\n", "1. 安装桌面版\n2. 打开设置页\n3. 开启自动备份功能\n"),
		"numbered 1. 安装桌面版",
		"- numbered 2. 登录旧账号",
		"numbered 2. 打开设置页",
		"+ numbered 3. 开启自动备份功能",
	)
}

func TestCompareNumbersAnItemAfterOneThatIsGone(t *testing.T) {
	e := openCompared("1. 甲\n2. 乙\n3. 丙和丁一起\n4. 戊\n", "1. 甲\n2. 丙和丁\n3. 戊\n")
	if got, want := numbered(e), []string{"1. 甲", "2. 乙", "2. 丙和丁一起", "3. 戊"}; !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// However long a document is, what changed in all of it does not show as gone
// and new.
func TestCompareManyChangedBlocks(t *testing.T) {
	var a, b, x, y strings.Builder
	x.WriteString("| 项目 | 状态 |\n| --- | --- |\n")
	y.WriteString("| 项目 | 状态 |\n| --- | --- |\n")
	const n = 700
	for i := range n {
		fmt.Fprintf(&a, "第 %d 条反馈已经转给研发，处理以后关闭这条记录。\n\n", i)
		fmt.Fprintf(&b, "第 %d 条反馈已转给研发，处理以后关闭这条记录。\n\n", i)
		fmt.Fprintf(&x, "| 第 %d 条反馈 | 已经转给研发 |\n", i)
		fmt.Fprintf(&y, "| 第 %d 条反馈 | 已转给研发 |\n", i)
	}
	c := compareMarkdown(a.String(), b.String())
	if len(c.Places) != n || len(c.Doc.Blocks) != n {
		t.Errorf("%d changed paragraphs: %d places, %d blocks", n, len(c.Places), len(c.Doc.Blocks))
	}
	c = compareMarkdown(x.String(), y.String())
	if len(c.Doc.Blocks[0].Children) != n+1 || len(c.Changes.Blocks) != 0 {
		t.Errorf("%d changed rows: %d rows, marks %v", n, len(c.Doc.Blocks[0].Children), c.Changes.Blocks)
	}
}

func TestBestPairsLeavesOutWhatDoesNotFit(t *testing.T) {
	// The likeliest pairs are the wrong ones.
	like := [][]float32{{.5, .9, 0}, {0, .5, .9}, {0, 0, .5}}
	asked := 0
	got := bestPairs(3, 3, func(i, j int) float32 { return like[i][j] }, func(i, j int) (bool, int) {
		asked++
		return i == j, 1
	})
	if want := [][2]int{{0, 0}, {1, 1}, {2, 2}}; !slices.Equal(got, want) || asked != 5 {
		t.Fatalf("got %v after %d questions, want %v", got, asked, want)
	}
	// It gives up at some point, without a pair that does not fit.
	asked = 0
	got = bestPairs(50, 50, func(i, j int) float32 { return 1 }, func(i, j int) (bool, int) {
		asked++
		return i == j && i < 10, 3_000_000
	})
	if asked > 100 || slices.ContainsFunc(got, func(p [2]int) bool { return p[0] != p[1] }) {
		t.Fatalf("got %v after %d questions", got, asked)
	}
}

func TestCompareTables(t *testing.T) {
	old := "| 任务 | 负责人 | 状态 | 截止 |\n| --- | --- | --- | --- |\n| 回归测试 | 林夏 | 进行中 | 12 月 18 日 |\n| 旧版安装包 | 周远 | 未开始 | 12 月 20 日 |\n| 写发布说明 | 周远 | 未开始 | 12 月 26 日 |\n"
	new := "| 任务 | 负责人 | 状态 | 截止 |\n| --- | --- | --- | --- |\n| 回归测试 | 林夏 | 已完成 | 12 月 18 日 |\n| 整理灰度名单 | 林夏 | 未开始 | 12 月 24 日 |\n| 写发布说明 | 周远 | 未开始 | 12 月 26 日 |\n"
	c := compareMarkdown(old, new)
	wantCompared(t, c,
		"table",
		"    | 任务 | 负责人 | 状态 | 截止",
		"    | 回归测试 | 林夏 | [-进行中-][+已完成+] | 12 月 18 日",
		"  - | 旧版安装包 | 周远 | 未开始 | 12 月 20 日",
		"  + | 整理灰度名单 | 林夏 | 未开始 | 12 月 24 日",
		"    | 写发布说明 | 周远 | 未开始 | 12 月 26 日",
	)
	if len(c.Places) != 1 {
		t.Fatalf("a table is one place, got %d", len(c.Places))
	}
	wantCompared(t, compareMarkdown("| 任务 | 状态 |\n| --- | --- |\n| 甲 | 好 |\n", "| 任务 | 负责人 | 状态 |\n| --- | --- | --- |\n| 甲 | 林夏 | 好 |\n"),
		"table",
		"    | 任务 | +负责人 | 状态",
		"    | 甲 | +林夏 | 好",
	)
	wantCompared(t, compareMarkdown("| 任务 | 负责人 | 状态 |\n| --- | --- | --- |\n| 甲 | 林夏 | 好 |\n", "| 任务 | 状态 |\n| --- | --- |\n| 甲 | 好 |\n"),
		"table",
		"    | 任务 | -负责人 | 状态",
		"    | 甲 | -林夏 | 好",
	)
	wantCompared(t, compareMarkdown("| 任务 | 人 |\n| --- | --- |\n| 甲 | 林夏 |\n", "| 任务 | 负责人 |\n| --- | --- |\n| 甲 | 林夏 |\n"),
		"table",
		"    | 任务 | [+负责+]人",
		"    | 甲 | 林夏",
	)
	// Without a header, columns are the same by what is in them.
	bare := func(text string) *document.Document {
		doc := ImportMarkdown(text)
		doc.Blocks[0].NoHeader = true
		return doc
	}
	wantCompared(t, Compare(bare("| 苹果 | 三个 |\n| --- | --- |\n| 香蕉 | 五根 |\n"), bare("| 甲 | 苹果 | 三个 |\n| --- | --- | --- |\n| 乙 | 香蕉 | 五根 |\n"), CompareOptions{}),
		"table",
		"    | +甲 | 苹果 | 三个",
		"    | +乙 | 香蕉 | 五根",
	)
	wantCompared(t, Compare(bare("| 苹果 | 三个 |\n| --- | --- |\n| 香蕉 | 五根 |\n"), bare("| 苹果 | 没有 |\n| --- | --- |\n| 香蕉 | 很多 |\n"), CompareOptions{}),
		"table",
		"    | 苹果 | [-三个-][+没有+]",
		"    | 香蕉 | [-五根-][+很多+]",
	)
}

func TestCompareMergedCells(t *testing.T) {
	table := func(rows int, text string) *document.Document {
		tbl := document.Table(rows, 2)
		for r, row := range tbl.Children {
			for i, cell := range row.Children {
				cell.Runs = []document.Run{{Text: fmt.Sprintf("格 %d %d", r, i)}}
			}
		}
		tbl.Children[1].Children[0].ColSpan = 2
		tbl.Children[1].Children[0].Runs = []document.Run{{Text: text}}
		tbl.Children[1].Children[1].Runs = nil
		doc := document.New()
		doc.Blocks = []*document.Block{tbl}
		return doc
	}
	c := Compare(table(3, "合并的一格"), table(3, "合并的两格"), CompareOptions{})
	if len(c.Doc.Blocks) != 1 || len(c.Changes.Spans) != 2 {
		t.Fatalf("same shape: %v", comparedLines(c))
	}
	c = Compare(table(3, "合并的一格"), table(4, "合并的一格"), CompareOptions{})
	if len(c.Doc.Blocks) != 2 || len(c.Changes.Blocks) != 2 || c.Changes.Blocks[0].Kind != ChangeRemoved || c.Changes.Blocks[1].Kind != ChangeAdded {
		t.Fatalf("another shape shows both tables whole: %v", comparedLines(c))
	}
	// What was in the cells that are one now shows there, also when it went.
	apart := table(3, "左格")
	cells := apart.Blocks[0].Children[1].Children
	cells[0].ColSpan, cells[1].Runs = 0, []document.Run{{Text: "右格"}}
	for text, want := range map[string]string{
		"左格\n右格": "左格\n右格",
		"左格":     "左格[-\n右格-]",
	} {
		wantCompared(t, Compare(apart, table(3, text), CompareOptions{}),
			"table", "    | 格 0 0 | 格 0 1", "    | "+want+" | ", "    | 格 2 0 | 格 2 1", "note 合并的单元格")
	}
}

func TestCompareCode(t *testing.T) {
	c := compareMarkdown("```json\n{\n  \"channel\": \"beta\",\n  \"rollout\": 5,\n}\n```\n", "```json\n{\n  \"channel\": \"beta\",\n  \"rollout\": 10,\n  \"notify\": true,\n}\n```\n")
	wantCompared(t, c,
		"code",
		"  1  {",
		"  2    \"channel\": \"beta\",",
		"  3-   \"rollout\": [-5-],",
		"  3+   \"rollout\": [+10+],",
		"  4+   \"notify\": true,",
		"  5  }",
	)
	c = compareMarkdown("```go\nfunc a() {}\n```\n", "```rust\nfunc a() {}\n```\n")
	wantCompared(t, c, "code", "  1  func a() {}", "note Go → Rust")
	if p := c.Places; len(p) != 1 || len(p[0].Blocks) != 1 || len(p[0].Slots) != 1 {
		t.Fatalf("the note belongs to the place: %+v", p)
	}
	// An empty block has no line that could go when its first ones come.
	const empty, full = "```go\n```\n", "```go\na\nb\n```\n"
	wantCompared(t, compareMarkdown(empty, full), "code", "  1+ a", "  2+ b")
	wantCompared(t, compareMarkdown(full, empty), "code", "  1- a", "  2- b")
	wantCompared(t, compareMarkdown(empty, "```rust\n```\n"), "code", "  1  ", "note Go → Rust")
	long := make([]string, 120)
	for i := range long {
		long[i] = "line " + strconv.Itoa(i+1)
	}
	old := "```\n" + strings.Join(long, "\n") + "\n```\n"
	long[59] = "line sixty"
	wantCompared(t, compareMarkdown(old, "```\n"+strings.Join(long, "\n")+"\n```\n"),
		"code", "  0  ⋯", "  57  line 57", "  58  line 58", "  59  line 59", "  60- line [-60-]", "  60+ line [+sixty+]", "  61  line 61", "  62  line 62", "  63  line 63", "  0  ⋯")
	// All of them show when none has changed, for there is no other way to see
	// them.
	for name, change := range map[string]func(b *document.Block){
		"Go → Rust": func(b *document.Block) { b.Language = "rust" },
		"增加缩进":      func(b *document.Block) { b.Indent++ },
	} {
		before, after := document.New(), document.New()
		before.Blocks[0] = document.NewBlock("code", strings.Join(long[:longCode+1], "\n"))
		before.Blocks[0].Language = "go"
		after.Blocks[0] = before.Blocks[0].Clone()
		change(after.Blocks[0])
		want := []string{"code"}
		for i, line := range long[:longCode+1] {
			want = append(want, fmt.Sprintf("  %d  %s", i+1, line))
		}
		wantCompared(t, Compare(before, after, CompareOptions{}), append(want, "note "+name)...)
	}
}

func TestComparePairs(t *testing.T) {
	c := compareMarkdown("前。\n\n![首页旧版截图](a.png)\n\n后。", "前。\n\n![首页新版截图](b.png)\n\n后。")
	wantCompared(t, c, "paragraph 前。", "pair a.png | b.png | 首页[-旧-][+新+]版截图", "paragraph 后。")
	if p := c.Places; len(p) != 1 || len(p[0].Slots) != 1 || len(p[0].Blocks) != 0 {
		t.Fatalf("places %+v", p)
	}
	wantCompared(t, compareMarkdown("![首页截图](a.png)", "![新的首页截图](a.png)"), "image [+新的+]首页截图")
	wantCompared(t, compareMarkdown("$$\nR = \\frac{A}{N}\n$$\n", "$$\nR = \\frac{A}{N-D}\n$$\n"), `pair R = \frac{A}{N} | R = \frac{A}{N-D}`, "paragraph ")
	wantCompared(t, compareMarkdown("```mermaid\ngraph LR\nA --> B\n```\n", "```mermaid\ngraph LR\nA --> C --> B\n```\n"), "pair graph LR\nA --> B | graph LR\nA --> C --> B", "paragraph ")
}

func TestCompareEmbeds(t *testing.T) {
	board := func(kind whiteboard.ElementKind) string {
		s := whiteboard.NewScene()
		s.Elements = append(s.Elements, whiteboard.NewElement(kind, 20, 20, 120, 60))
		src, err := s.Encode()
		if err != nil {
			t.Fatal(err)
		}
		return src
	}
	database := func(target, view string, height float32, rows string) string {
		return FormatDatabaseEmbed(DatabaseEmbedSpec{Target: target, ViewID: view, Height: height}, "| 名称 |\n| --- |\n"+rows)
	}
	card := func(title string) string {
		return `<a href="https://example.com/guide" data-arcmd-link-view="card" data-arcmd-summary="从安装到第一篇文档">` + title + "</a>"
	}
	tasks := database("任务.db.md", "table", 380, "| 清单 |")
	for _, c := range []struct {
		name, old, new string
		note           string // of the one that shows for both; else both show whole
	}{
		{"whiteboard in the text", "```excalidraw\n" + board("rectangle") + "\n```", "```excalidraw\n" + board("ellipse") + "\n```", ""},
		{"part of a note", "![[说明#安装]]", "![[说明#升级]]", ""},
		{"card of a web page", card("入门指南，2026 年的版本"), card("入门指南，2027 年的版本"), ""},
		{"card of a web page that was a link", "[入门指南](https://example.com/guide)", card("入门指南"), ""},
		{"another database", tasks, database("项目.db.md", "table", 380, "| 清单 |"), ""},
		{"view and height", tasks, database("任务.db.md", "board", 520, "| 清单 |"), "视图、高度"},
		{"only the table for other programs", tasks, database("任务.db.md", "table", 380, "| 清单 |\n| 名单 |"), "快照"},
	} {
		t.Run(c.name, func(t *testing.T) {
			old, new := ImportMarkdown("前。\n\n"+c.old+"\n\n后。\n"), ImportMarkdown("前。\n\n"+c.new+"\n\n后。\n")
			got := Compare(old, new, CompareOptions{})
			if len(got.Changes.Spans) != 0 || len(got.Places) != 1 {
				t.Fatalf("%d marks in the text, %d places", len(got.Changes.Spans), len(got.Places))
			}
			same := func(id string, want *document.Block) {
				t.Helper()
				i := slices.IndexFunc(got.Doc.Blocks, func(b *document.Block) bool { return b.ID == id })
				if i < 0 || blockKey(got.Doc.Blocks[i]) != blockKey(want) {
					t.Fatalf("%s is not as it was: %q", id, comparedLines(got))
				}
			}
			same("n1", new.Blocks[1])
			if c.note != "" {
				if len(got.Doc.Blocks) != 3 || len(got.Changes.Blocks) != 0 || len(got.Slots) != 1 || got.Slots[0].Note != c.note {
					t.Fatalf("%d blocks, marked %+v, slots %+v", len(got.Doc.Blocks), got.Changes.Blocks, got.Slots)
				}
				return
			}
			same("o1", old.Blocks[1])
			if want := []ChangeBlock{{BlockID: "o1", Kind: ChangeRemoved}, {BlockID: "n1", Kind: ChangeAdded}}; !slices.Equal(got.Changes.Blocks, want) {
				t.Fatalf("marked %+v", got.Changes.Blocks)
			}
		})
	}
}

func TestComparePageProperties(t *testing.T) {
	old, new := ImportMarkdown("# 周会纪要\n\n正文。\n"), ImportMarkdown("# 周会纪要\n\n正文。\n")
	old.Icon, new.Icon = "🌱", "🚀"
	old.Cover, new.Cover = "gradient:dawn", "gradient:sea"
	old.Goal, new.Goal = 1000, 2000
	c := Compare(old, new, CompareOptions{})
	wantCompared(t, c, "{页面图标: 🌱 → 🚀}{封面: 晨光 → 海}{字数目标: 1000 字 → 2000 字}", "h1 周会纪要", "paragraph 正文。")
	if len(c.Places) != 1 || c.Doc.Icon != "🚀" || c.Doc.Cover != "gradient:sea" {
		t.Fatalf("places %v, icon %q, cover %q", c.Places, c.Doc.Icon, c.Doc.Cover)
	}
	new = ImportMarkdown("# 周会纪要\n\n正文。\n")
	old = ImportMarkdown("# 周会纪要\n\n正文。\n")
	new.Cover = "assets/a.png"
	wantCompared(t, Compare(old, new, CompareOptions{}), "{封面: 无 → a.png}", "h1 周会纪要", "paragraph 正文。")
	old.Cover, new.CoverY = "assets/a.png", .25
	wantCompared(t, Compare(old, new, CompareOptions{}), "{封面位置: 0% → 25%}", "h1 周会纪要", "paragraph 正文。")
	new.Cover = "图片/a.png"
	wantCompared(t, Compare(old, new, CompareOptions{}), "{封面: assets/a.png → 图片/a.png}", "h1 周会纪要", "paragraph 正文。")
}

func TestCompareFrontmatter(t *testing.T) {
	c := compareMarkdown("---\nauthor: 林夏\nstatus: draft\n---\n\n# 标题\n", "---\nauthor: 林夏\nstatus: done\n---\n\n# 标题\n")
	wantCompared(t, c, "code", "  1  author: 林夏", "  2- status: [-draft-]", "  2+ status: [+done+]", "h1 标题")
	if c.Doc.Frontmatter != "" || len(c.Places) != 1 {
		t.Fatalf("frontmatter %q, places %v", c.Doc.Frontmatter, c.Places)
	}
	e := FromDocument(c.Doc)
	e.layout(Options{Width: 900, Theme: ui.LightTheme()})
	if size := e.rows[len(e.rows)-1].size; size != 34 {
		t.Fatalf("the title below the YAML is %v high", size)
	}
	// Without properties there was no line that could go, not even an empty one.
	const with, without = "---\nauthor: 林夏\nstatus: draft\n---\n\n# 标题\n", "# 标题\n"
	wantCompared(t, compareMarkdown(without, with), "code", "  1+ author: 林夏", "  2+ status: draft", "h1 标题")
	wantCompared(t, compareMarkdown(with, without), "code", "  1- author: 林夏", "  2- status: draft", "h1 标题")
	c = compareMarkdown("---\nauthor: 林夏\n---\n\n# 标题\n\n甲\n", "---\nauthor: 林夏\n---\n\n# 标题\n\n乙\n")
	if c.Doc.Frontmatter == "" {
		t.Fatal("unchanged properties are gone")
	}
}

func TestCompareContainers(t *testing.T) {
	columns := func(left, right string) string {
		return "<div class=\"arcmd-columns\">\n<div class=\"arcmd-column\">\n\n" + left + "\n\n</div>\n<div class=\"arcmd-column\">\n\n" + right + "\n\n</div>\n</div>\n"
	}
	c := compareMarkdown(columns("左边第一段。\n\n左边第二段。", "右边不动。"), columns("左边第一段，改过。", "右边不动。\n\n右边新加的一段。"))
	wantCompared(t, c,
		"columns",
		"  column",
		"    paragraph 左边第一段[+，改过+]。",
		"    - paragraph 左边第二段。",
		"  column",
		"    paragraph 右边不动。",
		"    + paragraph 右边新加的一段。",
	)
	if len(c.Places) != 1 {
		t.Fatalf("places %v", c.Places)
	}
}

// A quote or callout of one paragraph is that paragraph, and one of several
// has them inside. Those are still two versions of one block.
func TestCompareQuotesOfSeveralParagraphs(t *testing.T) {
	two := "> 先覆盖 5% 的用户。\n>\n> 出现严重问题时立即停止。\n"
	wantCompared(t, compareMarkdown(two, strings.Replace(two, "5%", "10%", 1)),
		"blockquote",
		"  paragraph 先覆盖 [-5-][+10+]% 的用户。",
		"  paragraph 出现严重问题时立即停止。",
	)
	wantCompared(t, compareMarkdown("> 先覆盖 5% 的用户。\n", two),
		"blockquote",
		"  paragraph 先覆盖 5% 的用户。",
		"  + paragraph 出现严重问题时立即停止。",
	)
	wantCompared(t, compareMarkdown(two, "> 先覆盖 5% 的用户。\n"),
		"blockquote",
		"  paragraph 先覆盖 5% 的用户。",
		"  - paragraph 出现严重问题时立即停止。",
	)
	note := "> [!NOTE]\n> 先覆盖 5% 的用户。\n>\n> - 每天看一次崩溃率\n"
	wantCompared(t, compareMarkdown(note, strings.Replace(note, "NOTE", "WARNING", 1)),
		"callout",
		"  paragraph 先覆盖 5% 的用户。",
		"  bullet 每天看一次崩溃率",
		"note 高亮块颜色",
	)
	c := compareMarkdown("> [!NOTE]\n> 先覆盖 5% 的用户。\n", note)
	wantCompared(t, c,
		"callout",
		"  paragraph 先覆盖 5% 的用户。",
		"  + bullet 每天看一次崩溃率",
	)
	if len(c.Places) != 1 {
		t.Fatalf("places %v", c.Places)
	}
	wantCompared(t, compareMarkdown(two, "> [!NOTE]\n"+two),
		"callout",
		"  paragraph 先覆盖 5% 的用户。",
		"  paragraph 出现严重问题时立即停止。",
		"note 引用 → 高亮块",
	)
}

// Code, tables and callouts have a color of their own, which hides the one of
// the quote around them.
func TestCompareWholeQuotesMarkWhatIsInThem(t *testing.T) {
	quote := "> 第一段。\n>\n> ```go\n> a := 1\n> ```\n>\n> | 任务 |\n> | --- |\n> | 测试 |\n>\n> > [!TIP]\n> > 里面的高亮块\n>\n> > 里面的引用\n> >\n> > ```\n> > b\n> > ```\n"
	page := func(sign string) []string {
		return []string{
			"paragraph 不变。",
			sign + "blockquote",
			"  paragraph 第一段。",
			"  " + sign + "code",
			"      a := 1",
			"  " + sign + "table",
			"      | 任务",
			"      | 测试",
			"  " + sign + "callout 里面的高亮块",
			"  blockquote",
			"    paragraph 里面的引用",
			"    " + sign + "code",
			"        b",
		}
	}
	without, with := "不变。\n", "不变。\n\n"+quote
	wantCompared(t, compareMarkdown(without, with), page("+ ")...)
	wantCompared(t, compareMarkdown(with, without), page("- ")...)
	new := ImportMarkdown(with)
	wantCompared(t, &Comparison{Doc: new, Changes: AddedTo(ImportMarkdown(without).Blocks, new.Blocks)}, page("+ ")...)
}

func TestCompareNestedItemsKeepTheirParents(t *testing.T) {
	old := "- 桌面端\n  - 编辑器\n  - 资料库\n  - 命令栏\n  - 白板\n- 移动端\n"
	new := strings.Replace(old, "白板", "白板和数据库", 1)
	wantCompared(t, compareMarkdown(old, new),
		"bullet 桌面端",
		"bullet 编辑器",
		"bullet 资料库",
		"bullet 命令栏",
		"bullet 白板[+和数据库+]",
		"bullet 移动端",
	)
	old = "- 桌面端\n  - 甲\n  - 乙\n  - 丙\n  - 丁\n  - 戊\n  - 白板\n"
	new = strings.Replace(old, "白板", "白板和数据库", 1)
	wantCompared(t, compareMarkdown(old, new), "bullet 桌面端", "⋯ 4", "bullet 戊", "bullet 白板[+和数据库+]")
}

// Blank lines that came or went are no change: they neither fold the text
// around them nor count as part of what is folded.
func TestCompareBlankLines(t *testing.T) {
	page := func(blankAfter int, last string) *document.Document {
		d := document.New()
		d.Blocks = nil
		for i := range 12 {
			d.Blocks = append(d.Blocks, document.NewBlock("paragraph", fmt.Sprintf("第%d段", i)))
			if i == blankAfter {
				d.Blocks = append(d.Blocks, document.NewBlock("paragraph", ""))
			}
		}
		d.Blocks = append(d.Blocks, document.NewBlock("paragraph", last))
		return d
	}
	for name, at := range map[string][2]int{"added": {-1, 5}, "removed": {5, -1}, "moved": {2, 8}} {
		c := Compare(page(at[0], "末尾"), page(at[1], "末尾"), CompareOptions{})
		if len(c.Slots) != 0 || len(c.Places) != 0 {
			t.Errorf("a blank line %s: %q, places %v", name, comparedLines(c), c.Places)
		}
	}
	// The stretch above the change begins with the line that went.
	old, new := page(-1, "末尾"), page(-1, "末尾改过")
	old.Blocks = slices.Insert(old.Blocks, 0, document.NewBlock("paragraph", ""))
	c := Compare(old, new, CompareOptions{})
	wantCompared(t, c, "⋯ 11", "paragraph 第11段", "paragraph 末尾[+改过+]")
	open := c.With(CompareOptions{Open: map[string]bool{c.Slots[0].Key: true}})
	if len(open.Slots) != 0 || len(open.Doc.Blocks) != 13 {
		t.Fatalf("opened: %q", comparedLines(open))
	}
	// Two stretches are two rows, whatever they begin with.
	old, new = page(-1, "末尾"), page(-1, "末尾")
	new.Blocks[5] = document.NewBlock("paragraph", "第5段改过")
	old.Blocks = slices.Insert(old.Blocks, 7, document.NewBlock("paragraph", ""))
	old.Blocks = slices.Insert(old.Blocks, 0, document.NewBlock("paragraph", ""))
	c = Compare(old, new, CompareOptions{})
	wantCompared(t, c, "⋯ 4", "paragraph 第4段", "paragraph 第5段[+改过+]", "paragraph 第6段", "⋯ 6")
	if c.Slots[0].Key == c.Slots[1].Key {
		t.Fatalf("both rows are %q", c.Slots[0].Key)
	}
}

func TestCompareLines(t *testing.T) {
	old := "一\n二\n三\n四\n五\n六\n七\n八\n九\n"
	new := "一\n二\n三\n四\n五\n六改\n七\n八\n九\n"
	c := CompareLines(old, new, "任务.db.md", CompareOptions{})
	wantCompared(t, c, "⋯ 4 lines", "code", "  5  五", "  6- 六", "  6+ 六[+改+]", "  7  七", "  8  八", "  9  九")
	if c.Doc.Blocks[0].Language != "任务.db.md" {
		t.Fatalf("the card is headed %q", c.Doc.Blocks[0].Language)
	}
	open := CompareLines(old, new, "任务.db.md", CompareOptions{Open: map[string]bool{c.Slots[0].Key: true}})
	if got := comparedLines(open)[1]; got != "  1  一" {
		t.Fatalf("opened %q", got)
	}
	if again := c.With(CompareOptions{Open: map[string]bool{c.Slots[0].Key: true}}); !slices.Equal(comparedLines(again), comparedLines(open)) {
		t.Fatalf("another page: %q", comparedLines(again))
	}
	if len(c.Places) != 1 || !slices.Equal(c.Places[0].Blocks, open.Places[0].Blocks) && len(open.Places) != 1 {
		t.Fatalf("places %v, %v", c.Places, open.Places)
	}
}

// A plain file can have the name of a language that is drawn in documents.
func TestCompareLinesOfFilesNamedLikeDrawings(t *testing.T) {
	for _, name := range []string{"mermaid", "Mermaid", "excalidraw", "WHITEBOARD"} {
		c := CompareLines("a\nb\n", "a\nc\n", name, CompareOptions{})
		wantCompared(t, c, "code", "  1  a", "  2- b", "  2+ c")
		if b := c.Doc.Blocks[0]; !isNormalCodeBlock(b) || !strings.HasSuffix(b.Language, name) {
			t.Errorf("%s shows as %q", name, b.Language)
		}
	}
}

// TestCompareRandomDocuments checks what must hold for any two versions: each
// of them can be read off the page again, whatever changed.
func TestCompareRandomDocuments(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	words := []string{"甲", "乙", "丙", "测试", "发布", "beta", "10%", "，", "。", " ", "👍🏻", "$x$", "[[文档]]", "\n"}
	kinds := []string{"paragraph", "heading", "bullet", "numbered", "task", "quote", "callout", "code", "toggle"}
	block := func() *document.Block {
		var text strings.Builder
		for range rng.Intn(9) {
			text.WriteString(words[rng.Intn(len(words))])
		}
		b := document.NewBlock(kinds[rng.Intn(len(kinds))], text.String())
		if b.Kind == "heading" {
			b.Level = 1 + rng.Intn(3)
		}
		if rng.Intn(4) == 0 && len(b.Runs) > 0 {
			b.Runs[0].Style.Bold = true
		}
		return b
	}
	// Some quotes and callouts have several paragraphs.
	single := block
	group := func() *document.Block {
		b := &document.Block{ID: document.NewID(), Kind: []string{"blockquote", "callout"}[rng.Intn(2)]}
		for range 1 + rng.Intn(3) {
			child := single()
			child.Kind = []string{"paragraph", "bullet"}[rng.Intn(2)]
			b.Children = append(b.Children, child)
		}
		return b
	}
	block = func() *document.Block {
		if rng.Intn(5) == 0 {
			return group()
		}
		return single()
	}
	for round := range 400 {
		old := document.New()
		old.Blocks = nil
		for range 1 + rng.Intn(12) {
			old.Blocks = append(old.Blocks, block())
		}
		new := old.Clone()
		for range rng.Intn(6) {
			at := rng.Intn(len(new.Blocks) + 1)
			switch {
			case rng.Intn(3) == 0 || at == len(new.Blocks):
				new.Blocks = slices.Insert(new.Blocks, at, block())
			case rng.Intn(2) == 0 && len(new.Blocks) > 1:
				new.Blocks = slices.Delete(new.Blocks, at, at+1)
			default:
				b := new.Blocks[at]
				if n := len(b.Children); n > 0 {
					switch i := rng.Intn(n); {
					case rng.Intn(3) == 0:
						b.Children = slices.Insert(b.Children, i, group().Children[0])
						continue
					case rng.Intn(3) == 0 && n > 1:
						b.Children = slices.Delete(b.Children, i, i+1)
						if n == 2 {
							b.Kind = map[string]string{"blockquote": "quote", "callout": "callout"}[b.Kind]
							b.Runs, b.Children = b.Children[0].Runs, nil
						}
						continue
					default:
						b = b.Children[i]
					}
				}
				b.Runs = append(b.Runs, document.Run{Text: words[rng.Intn(len(words))]})
			}
		}
		all := map[string]bool{}
		for {
			c := Compare(old, new, CompareOptions{Open: all})
			folded := false
			for _, s := range c.Slots {
				if s.Hidden > 0 {
					all[s.Key], folded = true, true
				}
			}
			if folded {
				continue
			}
			checkSide(t, round, c, old, ChangeRemoved, ChangeAdded)
			checkSide(t, round, c, new, ChangeAdded, ChangeRemoved)
			break
		}
	}
}

// checkSide reads the text of one version off a compared page: everything but
// what only the other one has.
func checkSide(t *testing.T, round int, c *Comparison, doc *document.Document, _, other ChangeKind) {
	t.Helper()
	gone := make(map[string]bool)
	for _, b := range c.Changes.Blocks {
		if b.Target == ChangeBlockWhole && b.Kind == other {
			gone[b.BlockID] = true
		}
	}
	var flat func(blocks []*document.Block) []*document.Block
	flat = func(blocks []*document.Block) (out []*document.Block) {
		for _, b := range blocks {
			if len(b.Children) > 0 && !gone[b.ID] {
				out = append(out, flat(b.Children)...)
			} else {
				out = append(out, b)
			}
		}
		return out
	}
	var got []string
	for _, b := range flat(c.Doc.Blocks) {
		if gone[b.ID] {
			continue
		}
		text := b.Text()
		if b.Kind == "code" {
			var keep []string
			for i, line := range strings.Split(text, "\n") {
				skip := false
				for _, m := range c.Changes.Blocks {
					skip = skip || m.BlockID == b.ID && m.Target == ChangeCodeLines && m.Kind == other && i >= m.LineStart && i < m.LineEnd
				}
				if !skip {
					keep = append(keep, line)
				}
			}
			got = append(got, strings.Join(keep, "\n"))
			continue
		}
		var out strings.Builder
		at := 0
		for _, sp := range c.Changes.Spans {
			if sp.BlockID != b.ID || sp.Kind != other {
				continue
			}
			from, to := document.ByteOffset(text, sp.Start), document.ByteOffset(text, sp.End)
			out.WriteString(text[at:from])
			at = to
		}
		out.WriteString(text[at:])
		got = append(got, out.String())
	}
	clean := func(s string) string { return strings.Join(strings.Fields(s), "") }
	var a, b strings.Builder
	for _, s := range got {
		a.WriteString(clean(s))
	}
	gone = nil
	for _, block := range flat(doc.Blocks) {
		b.WriteString(clean(block.Text()))
	}
	if a.String() != b.String() {
		t.Fatalf("round %d: the page reads\n%q\nwant\n%q\npage:\n%s", round, a.String(), b.String(), strings.Join(comparedLines(c), "\n"))
	}
}

func TestAlignLongInputs(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	a := make([]int, 9000)
	for i := range a {
		a[i] = rng.Intn(1 << 30)
	}
	b := slices.Clone(a)
	b = slices.Delete(b, 100, 200)
	b = slices.Insert(b, 4000, 1, 2, 3)
	b[8000] = 5
	pairs := align(a, b)
	if want := len(a) - 100 - 1; len(pairs) != want {
		t.Fatalf("pairs = %d, want %d", len(pairs), want)
	}
	for i, p := range pairs {
		if a[p[0]] != b[p[1]] || i > 0 && (p[0] <= pairs[i-1][0] || p[1] <= pairs[i-1][1]) {
			t.Fatalf("pair %d = %v", i, p)
		}
	}
	// Nothing to divide them by: still no wrong pairs.
	for i := range a {
		a[i] = i % 7
	}
	b = make([]int, 9000)
	for i := range b {
		b[i] = i % 5
	}
	for _, p := range align(a, b) {
		if a[p[0]] != b[p[1]] {
			t.Fatalf("pair %v", p)
		}
	}
}

// The YAML of the page stands above its title, which is no heading to list all
// the same.
func TestOutlineOfAComparedPageWithYAML(t *testing.T) {
	const old, now = "---\ntags: a\n---\n\n# 标题\n\n正文\n", "---\ntags: b\n---\n\n# 标题\n\n正文\n"
	for _, more := range []string{"", "\n## 小节\n"} {
		c := compareMarkdown(old+more, now+more)
		if c.Doc.Blocks[0].ID != comparedYAML {
			t.Fatalf("setup: the page begins with %q", c.Doc.Blocks[0].ID)
		}
		if e := FromDocument(c.Doc); e.hasHeadings() != (more != "") {
			t.Errorf("with %q more, there are headings to list: %v", more, e.hasHeadings())
		}
	}
}

// Only a number that a reader sees change is a change of a list.
func TestCompareNumbersOfAList(t *testing.T) {
	const list = "1. One\n2. Two\n3. Three\n"
	for _, c := range []struct {
		name, old, new string
		places         int
		notes          []string
	}{
		{"a paragraph between", list, "1. One\n\nBetween.\n\n2. Two\n3. Three\n", 1, nil},
		{"no paragraph between any more", "1. One\n\nBetween.\n\n2. Two\n3. Three\n", list, 1, nil},
		{"an item and a paragraph more", list, "1. One\n2. More\n\nBetween.\n\n3. Two\n4. Three\n", 1, nil},
		{"the list above is gone", "1. One\n\nBetween.\n\n2. Two\n", "Between.\n\n1. Two\n", 1, nil},
		{"begins at another number", "3. One\n4. Two\n", "5. One\n6. Two\n", 1, []string{"起始编号"}},
		{"begins anew", "1. One\n\nBetween.\n\n2. Two\n", "1. One\n\nBetween.\n\n1. Two\n", 1, []string{"起始编号"}},
		{"in a quote", "> 1. One\n> 2. Two\n", "> 1. One\n>\n> Between.\n>\n> 2. Two\n", 1, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := Compare(ImportMarkdown(c.old), ImportMarkdown(c.new), CompareOptions{})
			notes := slices.Collect(maps.Values(got.Changes.Notes))
			if len(got.Places) != c.places || !slices.Equal(notes, c.notes) {
				t.Fatalf("%d places with the notes %q", len(got.Places), notes)
			}
		})
	}
}
