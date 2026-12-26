package app

import (
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/database"
	model "github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/merge"
)

const (
	mergeMinutesBase = `# 周会纪要

## 本周进展

桌面端完成了三轮回归测试。

## 决定

- 十月第三周开始灰度，先覆盖 10% 的用户。

## 待办

- [ ] 整理灰度名单，周三前发出
- [ ] 更新帮助文档
`
	mergeMinutesLocal = `# 周会纪要

## 本周进展

桌面端完成了四轮回归测试，剩下 5 个问题。

## 决定

- 十月第三周开始灰度，先覆盖 5% 的用户，每两天翻一倍。

## 待办

- [ ] 整理灰度名单，周二前发出
- [ ] 更新帮助文档
`
	mergeMinutesRemote = `# 周会纪要

## 本周进展

桌面端完成了三轮回归测试。

## 决定

- 十月第四周开始灰度，先覆盖 10% 的用户，只开放给报名的内测用户。

## 待办

- [ ] 整理灰度名单，周三前发给周远
- [ ] 更新帮助文档
- [ ] 准备回退说明
`
)

// mergePageLines writes the page of a merge down: its blocks, and what stands
// between them.
func mergePageLines(m *mergeText) []string {
	page := m.page()
	slots := map[string][]string{}
	for _, sl := range page.slots {
		line := "?? "
		if sl.auto != nil {
			line = map[merge.Origin]string{merge.OriginLocal: "local", merge.OriginRemote: "remote", merge.OriginBoth: "both"}[sl.auto.origin]
			if sl.auto.undone {
				line += " undone"
			}
			if !sl.beside && !sl.auto.undone {
				line += " gone"
			}
			line = "(" + line + ")"
		} else {
			line += sl.place.name
			for _, v := range [...]mergeVersion{sl.place.before, sl.place.sides[0], sl.place.sides[1]} {
				line += " | " + blockTexts(v.blocks)
			}
			if b := m.chosen(sl.place); sl.place.choice != chooseNone {
				line += " => " + blockTexts(b)
			}
		}
		slots[sl.before] = append(slots[sl.before], line)
	}
	var out []string
	for _, b := range page.doc.Blocks {
		out = append(out, slots[b.ID]...)
		out = append(out, blockTexts([]*model.Block{b}))
	}
	return append(out, slots[""]...)
}

func blockTexts(blocks []*model.Block) string {
	var out []string
	for _, b := range blocks {
		text := b.Text()
		if b.Kind == "table" {
			var rows []string
			for _, row := range b.Children {
				rows = append(rows, blockTexts(row.Children))
			}
			text = strings.Join(rows, " / ")
		}
		if b.IsQuoteContainer() {
			text = "[" + blockTexts(b.Children) + "]"
		}
		if b.Kind == "numbered" {
			text = fmt.Sprintf("%d. %s", b.Start, text)
		}
		out = append(out, text)
	}
	return strings.Join(out, " ¶ ")
}

func wantMergePage(t *testing.T, m *mergeText, want ...string) {
	t.Helper()
	if got := mergePageLines(m); !slices.Equal(got, want) {
		t.Fatalf("the page:\n%s\n\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestMergeTextPutsBothSidesTogether(t *testing.T) {
	m := newMergeText(mergeMinutesBase, mergeMinutesLocal, mergeMinutesRemote, "")
	wantMergePage(t, m,
		"周会纪要", "本周进展",
		"(local)", "桌面端完成了四轮回归测试，剩下 5 个问题。",
		"决定",
		"?? 决定 | 十月第三周开始灰度，先覆盖 10% 的用户。 | 十月第三周开始灰度，先覆盖 5% 的用户，每两天翻一倍。 | 十月第四周开始灰度，先覆盖 10% 的用户，只开放给报名的内测用户。",
		"待办",
		"?? 待办 | 整理灰度名单，周三前发出 | 整理灰度名单，周二前发出 | 整理灰度名单，周三前发给周远",
		"更新帮助文档",
		"(remote)", "准备回退说明",
	)
	if m.decided() != 0 {
		t.Fatal("a place is decided at the start")
	}
	// This device's text stands in for what was not decided yet.
	if got, want := m.text(), strings.Replace(mergeMinutesLocal, "- [ ] 更新帮助文档\n", "- [ ] 更新帮助文档\n- [ ] 准备回退说明\n", 1); got != want {
		t.Fatalf("undecided text:\n%s\nwant:\n%s", got, want)
	}
	ids := func() (out []string) {
		for _, b := range m.page().doc.Blocks {
			out = append(out, b.ID)
		}
		return out
	}
	before := ids()
	m.places[0].choice, m.places[1].choice = chooseRemote, chooseBoth
	if got := ids(); !slices.Equal(got, before) {
		t.Fatalf("a decision renamed the blocks around it: %q, before %q", got, before)
	}
	for _, want := range []string{"十月第四周开始灰度，先覆盖 10% 的用户，只开放给报名的内测用户。\n", "周二前发出\n- [ ] 整理灰度名单，周三前发给周远\n- [ ] 更新", "四轮回归测试，剩下 5 个问题。\n"} {
		if !strings.Contains(m.text(), want) {
			t.Errorf("%q is missing in the merged text:\n%s", want, m.text())
		}
	}
	if strings.Contains(m.text(), "先覆盖 5%") {
		t.Errorf("the text not chosen is in the merged text:\n%s", m.text())
	}
}

func TestMergeTextTakesBackWhatItTook(t *testing.T) {
	m := newMergeText(mergeMinutesBase, mergeMinutesLocal, mergeMinutesRemote, "")
	before := m.page().doc.Blocks
	m.autos[0].undone, m.autos[1].undone = true, true
	page := mergePageLines(m)
	if !slices.Contains(page, "桌面端完成了三轮回归测试。") || slices.Contains(page, "准备回退说明") {
		t.Fatalf("the changes were not taken back:\n%s", strings.Join(page, "\n"))
	}
	if after := m.page().doc.Blocks; after[2].ID != before[2].ID {
		t.Fatalf("the changed paragraph is another block now: %s, before %s", after[2].ID, before[2].ID)
	}
	if i := slices.Index(page, "桌面端完成了三轮回归测试。"); page[i+1] != "(local undone)" {
		t.Fatalf("nothing says that the change was taken back:\n%s", strings.Join(page, "\n"))
	}
	if page[len(page)-1] != "(remote undone)" {
		t.Fatalf("nothing says that the item was taken back:\n%s", strings.Join(page, "\n"))
	}
	if len(m.page().marks.Spans)+len(m.page().marks.Blocks) != 0 {
		t.Fatal("marks are left for changes that were taken back")
	}
	if strings.Contains(m.text(), "准备回退说明") || !strings.Contains(m.text(), "三轮") {
		t.Fatalf("the merged text still has them:\n%s", m.text())
	}
	m.autos[0].undone, m.autos[1].undone = false, false
	if got := m.page().doc.Blocks; got[2].Text() != before[2].Text() || got[2].ID != before[2].ID {
		t.Fatal("bringing the change back did not give the same page")
	}
}

// samePage fails when the page of a merge shows something else than its text
// says once it is read again.
func samePage(t *testing.T, m *mergeText) {
	t.Helper()
	page := m.page()
	at := map[string][]*model.Block{}
	for _, sl := range page.slots {
		if sl.place != nil {
			at[sl.before] = append(at[sl.before], m.chosen(sl.place)...)
		}
	}
	var shown []*model.Block
	for _, b := range page.doc.Blocks {
		shown = append(append(shown, at[b.ID]...), b)
	}
	shown = filledBlocks(append(shown, at[""]...))
	if saved := filledBlocks(editor.ImportMarkdown(m.text()).Blocks); !alikeBlocks(shown, saved) {
		t.Fatalf("the page shows\n%s\nand the text says\n%s\n%s", blockTexts(shown), blockTexts(saved), m.text())
	}
}

// What stands around other blocks is one change with its beginning and its
// end, and half of it never stays.
func TestMergeTextTakesBackBothEnds(t *testing.T) {
	const plain = "# 说明\n\n安装\n\n先装好依赖。\n\n- 买菜\n\n结尾。\n"
	toggle := strings.Replace(plain, "安装\n\n先装好依赖。", "<details open>\n<summary>安装</summary>\n\n先装好依赖。\n\n</details>", 1)
	colored := strings.Replace(plain, "- 买菜", "<div style=\"background-color:#FFF67A\" data-bg=\"yellow\">\n\n- 买菜\n\n</div>", 1)
	for _, c := range []struct{ name, base, remote string }{
		{"put into a toggle", plain, toggle},
		{"taken out of a toggle", toggle, plain},
		{"a background given", plain, colored},
		{"a background taken away", colored, plain},
	} {
		local := strings.Replace(c.base, "结尾。", "结尾，本机改过。", 1)
		m := newMergeText(c.base, local, c.remote, "")
		if len(m.places) != 0 || len(m.autos) != 2 {
			t.Fatalf("%s: %d places and %d changes, want none and 2", c.name, len(m.places), len(m.autos))
		}
		if got, want := m.text(), strings.Replace(c.remote, "结尾。", "结尾，本机改过。", 1); got != want {
			t.Fatalf("%s: merged %q, want %q", c.name, got, want)
		}
		samePage(t, m)
		m.autos[0].undone = true
		if got := m.text(); got != local {
			t.Fatalf("%s, taken back: %q, want %q", c.name, got, local)
		}
		samePage(t, m)
	}
}

// A blank line is told of when it makes other blocks, and only then.
func TestMergeTextBlankLines(t *testing.T) {
	const base = "甲。\n\n乙。\n\n丙。\n"
	local := strings.Replace(base, "丙。", "丙，改过。", 1)
	m := newMergeText(base, local, "甲。\n乙。\n\n丙。\n", "")
	wantMergePage(t, m, "(remote)", "甲。\n乙。", "(local)", "丙，改过。")
	m.autos[0].undone = true
	wantMergePage(t, m, "甲。", "(remote undone)", "乙。", "(local)", "丙，改过。")
	m = newMergeText("- 甲\n- 乙\n\n丙。\n", "- 甲\n- 乙\n\n丙，改过。\n", "- 甲\n\n- 乙\n\n丙。\n", "")
	wantMergePage(t, m, "甲", "乙", "(local)", "丙，改过。")
}

func TestMergeTextMarksOnlyWhatWasAdded(t *testing.T) {
	m := newMergeText(mergeMinutesBase, mergeMinutesLocal, mergeMinutesRemote, "")
	text := func(blocks []*model.Block, marks editor.Changes) (out []string) {
		for _, b := range blocks {
			for _, sp := range marks.Spans {
				if sp.BlockID == b.ID {
					s := b.Text()
					out = append(out, s[model.ByteOffset(s, sp.Start):model.ByteOffset(s, sp.End)])
				}
			}
		}
		return out
	}
	page := m.page()
	if got, want := text(page.doc.Blocks, page.marks), []string{"四", "，剩下 5 个问题"}; !slices.Equal(got, want) {
		t.Errorf("marked on the page: %q, want %q", got, want)
	}
	if len(page.marks.Blocks) != 1 || page.marks.Blocks[0].Kind != editor.ChangeAdded {
		t.Errorf("the added item is not marked: %+v", page.marks.Blocks)
	}
	p := m.places[0]
	if got, want := text(p.sides[0].blocks, p.sides[0].marks), []string{"5", "，每两天翻一倍"}; !slices.Equal(got, want) {
		t.Errorf("marked on this device's side: %q, want %q", got, want)
	}
	if got, want := text(p.sides[1].blocks, p.sides[1].marks), []string{"四", "，只开放给报名的内测用户"}; !slices.Equal(got, want) {
		t.Errorf("marked on the other side: %q, want %q", got, want)
	}
}

func TestMergeTextDeletedOnOneSide(t *testing.T) {
	base := "# 路线图\n\n## 风险\n\n安装包签名还没有通过审核。\n\n## 其他\n\n没有。\n"
	local := strings.Replace(base, "审核。", "审核，上线前预留三天处理。", 1)
	remote := strings.Replace(base, "安装包签名还没有通过审核。\n\n", "", 1)
	m := newMergeText(base, local, remote, "")
	if len(m.places) != 1 || !m.places[0].sides[1].gone() || m.places[0].sides[0].gone() || m.places[0].name != "风险" {
		t.Fatalf("places: %+v", m.places)
	}
	m.places[0].choice = chooseRemote
	if got := m.text(); got != remote {
		t.Fatalf("merged:\n%q\nwant:\n%q", got, remote)
	}
	m.places[0].choice = chooseLocal
	if got := m.text(); got != local {
		t.Fatalf("merged:\n%q\nwant:\n%q", got, local)
	}
}

func TestMergeTextOneSideTookOutParagraphs(t *testing.T) {
	base := "# 路线图\n\n第一段。\n\n第二段。\n\n第三段。\n\n第四段。\n"
	local := strings.Replace(base, "第二段。\n\n", "", 1)
	remote := strings.Replace(base, "第四段。", "第四段，改过了。", 1)
	m := newMergeText(base, local, remote, "")
	wantMergePage(t, m, "路线图", "第一段。", "(local gone)", "第三段。", "(remote)", "第四段，改过了。")
	m.autos[0].undone = true
	wantMergePage(t, m, "路线图", "第一段。", "第二段。", "(local undone)", "第三段。", "(remote)", "第四段，改过了。")
	if got, want := m.text(), remote; got != want {
		t.Fatalf("merged:\n%q\nwant:\n%q", got, want)
	}
}

func TestMergeTextOneSideTookOutLinesOfABlock(t *testing.T) {
	base := "# 数据\n\n| 任务 | 状态 |\n| --- | --- |\n| 甲 | 开始 |\n| 乙 | 开始 |\n\n结尾。\n"
	local := strings.Replace(base, "| 乙 | 开始 |\n", "", 1)
	remote := strings.Replace(base, "结尾。", "结尾，改过。", 1)
	m := newMergeText(base, local, remote, "")
	wantMergePage(t, m, "数据", "(local)", "任务 ¶ 状态 / 甲 ¶ 开始", "(remote)", "结尾，改过。")
	m.autos[0].undone = true
	wantMergePage(t, m, "数据", "任务 ¶ 状态 / 甲 ¶ 开始 / 乙 ¶ 开始", "(local undone)", "(remote)", "结尾，改过。")
}

func TestMergeTextTablesAndCodeStayWhole(t *testing.T) {
	base := "```go\na := 1\nb := 2\nc := 3\n```\n\n| 任务 | 状态 |\n| --- | --- |\n| 甲 | 开始 |\n| 丙 | 开始 |\n| 乙 | 开始 |\n"
	local := strings.NewReplacer("a := 1", "a := 10", "甲 | 开始", "甲 | 完成").Replace(base)
	remote := strings.NewReplacer("a := 1", "a := 100", "c := 3", "c := 30", "甲 | 开始", "甲 | 暂停", "乙 | 开始", "乙 | 完成").Replace(base)
	m := newMergeText(base, local, remote, "")
	if len(m.places) != 2 {
		t.Fatalf("%d places, want 2", len(m.places))
	}
	for i, want := range []string{"code", "table"} {
		for k, v := range m.places[i].sides {
			if len(v.blocks) != 1 || v.blocks[0].Kind != want {
				t.Fatalf("place %d side %d: %s", i, k, blockTexts(v.blocks))
			}
		}
	}
	// What only one side changed is in both cards.
	if got := m.places[0].sides[0].blocks[0].Text(); got != "a := 10\nb := 2\nc := 30" {
		t.Errorf("this device's code: %q", got)
	}
	if got := blockTexts(m.places[1].sides[0].blocks); got != "任务 ¶ 状态 / 甲 ¶ 完成 / 丙 ¶ 开始 / 乙 ¶ 完成" {
		t.Errorf("this device's table: %q", got)
	}
}

func TestMergeTextNumbersGoOn(t *testing.T) {
	base := "1. 甲\n2. 乙\n3. 丙\n"
	local := "1. 甲\n2. 乙，本机\n3. 丙\n"
	remote := "1. 甲\n2. 乙，远端\n3. 丙\n"
	m := newMergeText(base, local, remote, "")
	wantMergePage(t, m, "1. 甲", "??  | 2. 乙 | 2. 乙，本机 | 2. 乙，远端", "3. 丙")
	m.places[0].choice = chooseBoth
	if page := mergePageLines(m); page[2] != "4. 丙" {
		t.Fatalf("the numbers after two kept items: %q", page)
	}
}

func TestMergeTextFirstSync(t *testing.T) {
	m := newMergeText("", mergeMinutesLocal, mergeMinutesRemote, "")
	if len(m.places) == 0 {
		t.Fatal("no places")
	}
	for _, p := range m.places {
		if len(p.old.blocks) != 0 {
			t.Fatalf("an old version of %q: %q", p.name, blockTexts(p.old.blocks))
		}
	}
	for _, p := range m.places {
		p.choice = chooseRemote
	}
	if got := m.text(); got != mergeMinutesRemote {
		t.Fatalf("the other side everywhere:\n%s\nwant:\n%s", got, mergeMinutesRemote)
	}
}

// Another program may have put a mark at the beginning of the file.
func TestMergeTextOfAByteOrderMark(t *testing.T) {
	const page = "---\nicon: 🌲\nowner: 林夏\n---\n\n"
	for _, base := range []string{"", "\ufeff" + page + mergeMinutesBase} {
		texts, _ := mergeTexts("周会纪要.md", [3]string{base, page + mergeMinutesLocal, "\ufeff" + page + mergeMinutesRemote})
		m := newMergeText(texts[0], texts[1], texts[2], "")
		for _, p := range m.places {
			p.choice = chooseRemote
		}
		if got := m.text(); strings.Count(got, "owner: 林夏") != 1 || !strings.HasPrefix(got, page) || slices.ContainsFunc(m.places, func(p *mergePlace) bool { return p.page }) {
			t.Errorf("with a base of %d bytes: %q", len(base), got)
		}
	}
}

// The other side has no YAML any more, and both changed the title below it.
func TestMergeTextWithoutItsProperties(t *testing.T) {
	const page = "---\nicon: 🌲\nowner: 林夏\n---\n\n"
	base := page + "# 周会纪要\n\n结尾。\n"
	m := newMergeText(base, strings.Replace(base, "纪要", "纪要，本机", 1), "# 周会纪要，云端\n\n结尾。\n", "")
	if len(m.places) != 1 || len(m.autos) != 1 {
		t.Fatalf("%d places, %d changes", len(m.places), len(m.autos))
	}
	var gone []string
	for _, row := range m.autos[0].page {
		gone = append(gone, row.Name+": "+row.New)
	}
	if want := []string{"页面图标: 无", "owner: 无"}; !slices.Equal(gone, want) {
		t.Errorf("the page tells of %q, want %q", gone, want)
	}
	m.places[0].choice = chooseLocal
	samePage(t, m)
	if got := m.text(); strings.TrimLeft(got, "\n") != "# 周会纪要，本机\n\n结尾。\n" {
		t.Errorf("got %q", got)
	}
	m.autos[0].undone = true
	samePage(t, m)
	if got := m.text(); got != strings.Replace(base, "纪要", "纪要，本机", 1) {
		t.Errorf("with the YAML it is %q", got)
	}
}

func TestMergeTextPageProperties(t *testing.T) {
	base := "---\nicon: 📋\ngoal: 500\n---\n\n# 周报\n\n正文。\n"
	local := strings.Replace(base, "icon: 📋", "icon: 🌲", 1)
	remote := strings.Replace(base, "goal: 500", "goal: 800", 1)
	m := newMergeText(base, local, remote, "")
	if len(m.places) != 0 || len(m.autos) != 2 || m.text() != strings.Replace(local, "goal: 500", "goal: 800", 1) {
		t.Fatalf("each side changed another property, and the user is asked: %d places in\n%s", len(m.places), m.text())
	}
	if rows := m.autos[1].page; len(rows) != 1 || rows[0].Name != "字数目标" || rows[0].New != "800 字" {
		t.Fatalf("got %+v", rows)
	}

	remote = strings.Replace(base, "正文。", "正文改过。", 1)
	m = newMergeText(base, local, remote, "")
	if len(m.places) != 0 || len(m.autos) != 2 || len(m.autos[0].page) != 1 || m.autos[0].page[0].New != "🌲" {
		t.Fatalf("places %d, changes %+v", len(m.places), m.autos)
	}
	m.autos[0].undone = true
	if got := m.text(); !strings.Contains(got, "📋") || strings.Contains(got, "🌲") {
		t.Fatalf("the icon was not taken back:\n%s", got)
	}

	// Text that went from the top of a page is no property of it.
	m = newMergeText("开头。\n\n正文。\n\n结尾。\n", "开头。\n\n正文。\n\n结尾改过。\n", "正文。\n\n结尾。\n", "")
	if len(m.places) != 0 || len(m.autos) != 2 || m.autos[0].page != nil {
		t.Fatalf("places %d, changes %+v", len(m.places), m.autos)
	}
}

// A place in the YAML is a single property, with its value on both sides. The
// title below it stays one.
func TestMergeTextProperties(t *testing.T) {
	rows := func(v mergeVersion) string {
		var out []string
		for _, row := range v.page {
			out = append(out, row.Name+"="+strings.ReplaceAll(row.New, "\n", "/"))
		}
		return strings.Join(out, " ")
	}
	of := func(yaml, title string) string {
		if yaml != "" {
			yaml = "---\n" + yaml + "\n---\n\n"
		}
		return yaml + "# " + title + "\n\n正文。\n"
	}
	m := newMergeText(of("icon: 📋\nowner: 林夏\nstatus: 进行中\ntags:\n  - 甲", "任务"),
		of("icon: 🌲\nowner: 周远\nstatus: 未开始\ntags:\n  - 甲\n  - 乙", "任务一"),
		of("icon: 🎉\nowner: 林夏\nstatus: 已完成\ntags:\n  - 甲\n  - 丙", "任务二"), "")
	var got []string
	for _, p := range m.places {
		got = append(got, p.name+": "+rows(p.old)+" | "+rows(p.sides[0])+" | "+rows(p.sides[1]))
	}
	want := []string{
		"页面图标: 页面图标=📋 | 页面图标=🌲 | 页面图标=🎉",
		"status: status=进行中 | status=未开始 | status=已完成",
		"tags: tags=- 甲 | tags=- 甲/- 乙 | tags=- 甲/- 丙",
		"任务一:  |  | ",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if m.places[2].page != true || m.places[3].page {
		t.Fatal("only what stands in the YAML is about the page")
	}
	m.places[0].choice, m.places[1].choice, m.places[2].choice, m.places[3].choice = chooseLocal, chooseRemote, chooseLocal, chooseRemote
	if got, want := m.text(), of("icon: 🌲\nowner: 周远\nstatus: 已完成\ntags:\n  - 甲\n  - 乙", "任务二"); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if doc := m.page().doc; doc.Icon != "🌲" || !strings.Contains(doc.Frontmatter, "已完成") {
		t.Fatalf("the page has %q %q", doc.Icon, doc.Frontmatter)
	}

	// One deleted it, and one side has no YAML at all.
	m = newMergeText(of("a: 1\nb: 1", "T"), of("a: 1", "T"), of("a: 1\nb: 2", "T"), "")
	if len(m.places) != 1 || !m.places[0].sides[0].gone() || rows(m.places[0].sides[1]) != "b=2" {
		t.Fatalf("got %+v", m.places)
	}
	m = newMergeText(of("a: 1\nb: 1", "T"), of("", "T"), of("a: 1\nb: 2", "T"), "")
	if len(m.places) != 1 || m.places[0].name != "元数据" || rows(m.places[0].old) != "a=1 b=1" || rows(m.places[0].sides[1]) != "a=1 b=2" {
		t.Fatalf("got %+v", m.places)
	}
	// They say the same in other words.
	m = newMergeText(of("a: 1", "T"), of("a:  1", "T"), of("a:   1", "T"), "")
	if len(m.places) != 1 || rows(m.places[0].sides[0]) != "元数据=a:  1" {
		t.Fatalf("got %+v", m.places)
	}
}

func TestMergeTextOwnWordsStandApart(t *testing.T) {
	base := "第一段。\n\n第二段。\n\n第三段。\n"
	m := newMergeText(base, strings.Replace(base, "第二段", "第二段（本机）", 1), strings.Replace(base, "第二段", "第二段（远端）", 1), "")
	m.write(m.places[0], editor.ImportMarkdown("自己写的。\n\n- 还有一项"))
	if got, want := m.text(), "第一段。\n\n自己写的。\n\n- 还有一项\n\n第三段。\n"; got != want {
		t.Fatalf("merged %q, want %q", got, want)
	}
	// One side deleted the paragraph with the blank line around it.
	m = newMergeText(base, strings.Replace(base, "第二段", "第二段（本机）", 1), "第一段。\n\n第三段。\n", "")
	m.write(m.places[0], editor.ImportMarkdown("自己写的。"))
	doc := editor.ImportMarkdown(m.text())
	if got := blockTexts(doc.Blocks); got != "第一段。 ¶ 自己写的。 ¶ 第三段。" {
		t.Fatalf("the written text ran into its neighbours: %q in %q", got, m.text())
	}
	// Two paragraphs that touch a paragraph on both sides stay two.
	m = newMergeText("甲。\n", "甲，本机。\n", "甲，远端。\n", "")
	m.places[0].choice = chooseBoth
	if got := blockTexts(editor.ImportMarkdown(m.text()).Blocks); got != "甲，本机。 ¶ 甲，远端。" {
		t.Fatalf("both texts: %q", got)
	}
}

// Both texts one after the other are read as they stand on the page.
func TestMergeTextKeepsBoth(t *testing.T) {
	for _, c := range []struct{ name, base, local, remote, want string }{
		{"a step below a paragraph",
			"1. 打开终端\n", "1. 打开终端\n\n装好后重启。\n", "1. 打开终端\n2. 输入命令\n",
			"1. 打开终端\n\n装好后重启。\n\n2. 输入命令\n"},
		{"items stay below their own",
			"- 甲\n  - 乙\n\n说明。\n", "- 甲\n\n说明。\n", "- 甲\n  - 乙\n",
			"- 甲\n  - 乙\n\n说明。\n"},
		{"more of an item follows",
			"买牛奶。\n\n  要低脂的。\n", "- 买牛奶\n\n  要低脂的。\n", "今天之内买好。\n\n  要低脂的。\n",
			"今天之内买好。\n- 买牛奶\n\n  要低脂的。\n"},
		{"one blank line between them",
			"甲。\n\n乙。\n\n丙。\n\n丁。\n", "丙。\n\n甲。\n\n丁。\n", "甲。\n\n乙。\n\n丁。\n",
			"丙。\n\n甲。\n\n乙。\n\n丁。\n"},
		{"two titles of a toggle",
			"<details>\n<summary>安装</summary>\n\n先装依赖。\n\n</details>\n\n结尾。\n",
			"<details>\n<summary>安装步骤</summary>\n\n先装依赖。\n\n</details>\n\n结尾。\n",
			"<details>\n<summary>怎样安装</summary>\n\n先装依赖。\n\n</details>\n\n结尾。\n",
			"<details>\n<summary>安装步骤</summary>\n\n先装依赖。\n\n</details>\n\n<details>\n<summary>怎样安装</summary>\n\n先装依赖。\n\n</details>\n\n结尾。\n"},
		{"two colors of a callout",
			"> [!NOTE]\n>\n> 先备份。\n\n结尾。\n", "> [!TIP]\n>\n> 先备份。\n\n结尾。\n", "> [!WARNING]\n>\n> 先备份。\n\n结尾。\n",
			"> [!TIP]\n>\n> 先备份。\n\n> [!WARNING]\n>\n> 先备份。\n\n结尾。\n"},
	} {
		m := newMergeText(c.base, c.local, c.remote, "")
		if len(m.places) != 1 {
			t.Fatalf("%s: %d places", c.name, len(m.places))
		}
		m.places[0].choice = chooseBoth
		if got := m.text(); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		samePage(t, m)
	}
}

// Own words stand as deep in a list as what they replace, however far its
// lines are indented, and leave what is around them where it is.
func TestMergeTextOwnWordsInAList(t *testing.T) {
	for _, base := range []string{
		"- 甲\n  - 乙\n  - 丙\n- 丁\n",
		"- 甲\n    - 乙\n    - 丙\n- 丁\n",
		"- 甲\n\t- 乙\n\t- 丙\n- 丁\n",
		"1. 甲\n   1. 乙\n   2. 丙\n2. 丁\n",
		"- [ ] 甲\n  - [ ] 乙\n    - [ ] 丙\n- [ ] 丁\n",
		"- 甲\n  - 子\n    - 乙\n    - 丙\n- 丁\n",
	} {
		m := newMergeText(base, strings.Replace(base, "乙", "乙，本机", 1), strings.Replace(base, "乙", "乙，远端", 1), "")
		if len(m.places) != 1 || len(m.places[0].sides[0].blocks) != 1 {
			t.Fatalf("%q: places %+v", base, m.places)
		}
		own := model.New()
		own.Blocks = []*model.Block{m.places[0].sides[0].blocks[0].Clone()}
		own.Blocks[0].Runs = []model.Run{{Text: "自己写的"}}
		m.write(m.places[0], own)
		if got, want := m.text(), strings.Replace(base, "乙", "自己写的", 1); got != want {
			t.Errorf("merged %q, want %q", got, want)
		}
		samePage(t, m)
	}
}

// Where a link leads does not show on a page. The lines themselves stand in
// for it, so that there is something to choose from.
func TestMergeTextLinesThatDoNotShow(t *testing.T) {
	const base = "# 链接\n\n见 [官网]。\n\n[官网]: https://a.example/old\n\n结尾。\n"
	mine, theirs := strings.Replace(base, "old", "mine", 1), strings.Replace(base, "old", "theirs", 1)
	m := newMergeText(base, mine, theirs, "")
	if len(m.places) != 1 {
		t.Fatalf("%d places", len(m.places))
	}
	p := m.places[0]
	for k, want := range []string{"[官网]: https://a.example/mine", "[官网]: https://a.example/theirs"} {
		if got := p.sides[k].blocks; len(got) != 1 || got[0].Kind != "code" || got[0].Text() != want {
			t.Fatalf("side %d shows %q, want %q", k, blockTexts(got), want)
		}
	}
	if p.name != "链接" {
		t.Errorf("it is below %q", p.name)
	}
	p.choice = chooseRemote
	if got := m.text(); got != theirs {
		t.Fatalf("merged %q, want %q", got, theirs)
	}
	own := model.New()
	own.Blocks = []*model.Block{model.NewBlock("code", "[官网]: https://a.example/own")}
	m.write(p, own)
	if got, want := m.text(), strings.Replace(base, "old", "own", 1); got != want {
		t.Fatalf("with own words %q, want %q", got, want)
	}
}

func TestMergeTextOfAFileThatIsNoDocument(t *testing.T) {
	base := "{\n  \"a\": 1,\n  \"b\": 2\n}\n"
	m := newMergeText(base, strings.Replace(base, "1", "10", 1), strings.Replace(base, "1", "100", 1), "json")
	if len(m.places) != 1 {
		t.Fatalf("%d places", len(m.places))
	}
	p := m.places[0]
	if len(p.sides[0].blocks) != 1 || p.sides[0].blocks[0].Kind != "code" || p.sides[0].blocks[0].Text() != `  "a": 10,` {
		t.Fatalf("this device's side: %+v", p.sides[0].blocks)
	}
	p.choice = chooseRemote
	if got, want := m.text(), strings.Replace(base, "1", "100", 1); got != want {
		t.Fatalf("merged %q, want %q", got, want)
	}
}

// Every line keeps the number it has in the file as it is decided so far.
func TestMergeTextNumbersLines(t *testing.T) {
	base := "a\nb\nc\nd\ne\n"
	m := newMergeText(base, "a\nB1\nB2\nc\nd\nE\n", "a\nb3\nc\nd\ne3\n", "a.txt")
	if len(m.places) != 2 {
		t.Fatalf("%d places", len(m.places))
	}
	numbers := func() string {
		page := m.page()
		var out []string
		for _, b := range page.doc.Blocks {
			out = append(out, fmt.Sprint(page.marks.CodeNumbers[b.ID]))
		}
		for _, p := range m.places {
			out = append(out, fmt.Sprintf("%d/%d", p.sides[0].first, p.sides[1].first))
		}
		return strings.Join(out, " ")
	}
	if got, want := numbers(), "[1] [4 5] 2/2 6/6"; got != want {
		t.Fatalf("numbers %s, want %s", got, want)
	}
	m.places[0].choice = chooseRemote
	if got, want := numbers(), "[1] [3 4] 2/2 5/5"; got != want {
		t.Fatalf("with one line there: %s, want %s", got, want)
	}
	m.places[0].choice = chooseBoth
	if got, want := numbers(), "[1] [5 6] 2/4 7/7"; got != want {
		t.Fatalf("with both: %s, want %s", got, want)
	}
}

// The lines around a place are those of the file, whatever it is called.
func TestMergeTextOfFilesNamedLikeDrawings(t *testing.T) {
	for _, name := range []string{"mermaid", "Excalidraw", "whiteboard", "a.txt"} {
		m := newMergeText("a\nb\n", "a\nB\n", "a\nbb\n", name)
		b := m.page().doc.Blocks[0]
		if drawn := []string{"mermaid", "excalidraw", "whiteboard"}; slices.Contains(drawn, strings.ToLower(b.Language)) || !strings.HasSuffix(b.Language, name) {
			t.Errorf("%s shows as %q", name, b.Language)
		}
	}
}

// What only one side changed about a block is in every version of it, but was
// not there before.
func TestMergeTextKnowsWhatWasThereBefore(t *testing.T) {
	const base = "> [!NOTE]\n> 先覆盖 5% 的用户。\n>\n> 出现严重问题时立即停止。\n>\n> - 每周五汇总一次反馈\n"
	m := newMergeText(base,
		strings.Replace(base, "5%", "10%", 1)+"> - 每天看一次崩溃率\n",
		strings.NewReplacer("5%", "20%", "停止", "停止，先回退").Replace(base), "")
	if len(m.places) != 1 {
		t.Fatalf("%d places", len(m.places))
	}
	p := m.places[0]
	if got, want := plainText(p.before), "先覆盖 5% 的用户。\n出现严重问题时立即停止。\n每周五汇总一次反馈"; got != want {
		t.Fatalf("before:\n%s\nwant:\n%s", got, want)
	}
	if got, want := plainText(p.sides[0]), "先覆盖 10% 的用户。\n出现严重问题时立即停止，先回退。\n每周五汇总一次反馈\n每天看一次崩溃率"; got != want {
		t.Fatalf("this device:\n%s\nwant:\n%s", got, want)
	}
	if n := len(p.sides[0].marks.Spans) + len(p.sides[0].marks.Blocks); n != 1 {
		t.Fatalf("%d marks on this device's version, want one on 10", n)
	}
}

func TestMergeTextCarriesDecisionsOver(t *testing.T) {
	m := newMergeText(mergeMinutesBase, mergeMinutesLocal, mergeMinutesRemote, "")
	m.places[0].choice = chooseRemote
	m.write(m.places[1], editor.ImportMarkdown("- [ ] 自己写的"))
	m.autos[0].undone = true
	again := newMergeText(mergeMinutesBase, strings.Replace(mergeMinutesLocal, "周二前", "周一前", 1), mergeMinutesRemote, "")
	again.carry(m)
	if again.places[0].choice != chooseRemote || again.places[1].choice != chooseNone || !again.autos[0].undone {
		t.Fatalf("carried over: %v %v %v", again.places[0].choice, again.places[1].choice, again.autos[0].undone)
	}
	same := newMergeText(mergeMinutesBase, mergeMinutesLocal, mergeMinutesRemote, "")
	same.carry(m)
	if same.text() != m.text() {
		t.Fatalf("the same texts read again:\n%s\nwant:\n%s", same.text(), m.text())
	}
}

// Places that say the same are told apart by their number. Once there are more
// or fewer of them nobody knows which is which, so they are asked about again.
func TestMergeTextCarriesNothingToAnotherPlace(t *testing.T) {
	const base = "# 早\n\n吃药。\n\n# 中\n\n吃药。\n\n# 晚\n\n吃药。\n"
	mine, theirs := strings.ReplaceAll(base, "吃药。", "吃药，本机。"), strings.ReplaceAll(base, "吃药。", "吃药，远端。")
	m := newMergeText(base, mine, theirs, "")
	if len(m.places) != 3 {
		t.Fatalf("%d places, want 3", len(m.places))
	}
	m.places[1].choice = chooseRemote
	choices := func(m *mergeText) (out []mergeChoice) {
		for _, p := range m.places {
			out = append(out, p.choice)
		}
		return out
	}
	again := newMergeText(base, mine, theirs, "")
	again.carry(m)
	if got := choices(again); !slices.Equal(got, []mergeChoice{chooseNone, chooseRemote, chooseNone}) {
		t.Fatalf("the same texts read again have %v", got)
	}
	// The first of them was changed back here.
	again = newMergeText(base, strings.Replace(mine, "吃药，本机。", "吃药。", 1), theirs, "")
	again.carry(m)
	if got := choices(again); !slices.Equal(got, []mergeChoice{chooseNone, chooseNone}) {
		t.Fatalf("with one place less they have %v", got)
	}
}

// Whatever two sides do to a text: taking one side everywhere, and what it
// alone changed, gives a text with every line of it, and the page shows it all.
func TestMergeTextRandomDocuments(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	kinds := []func(string) string{
		func(s string) string { return s },
		func(s string) string { return "## " + s },
		func(s string) string { return "- " + s },
		func(s string) string { return "1. " + s },
		func(s string) string { return "> " + s },
		func(s string) string { return "> [!NOTE]\n> " + s + "\n>\n> - 第二条 " + s },
		func(s string) string { return "```\n" + s + "\n第二行 " + s + "\n```" },
		func(s string) string { return "| 甲 | 乙 |\n| --- | --- |\n| " + s + " | 1 |" },
	}
	next := 0
	block := func() string {
		next++
		return kinds[rng.Intn(len(kinds))](fmt.Sprintf("第%d句，内容不同", next))
	}
	change := func(blocks []string) []string {
		out := slices.Clone(blocks)
		for range rng.Intn(5) {
			at := rng.Intn(len(out) + 1)
			switch {
			case at == len(out) || rng.Intn(3) == 0:
				out = slices.Insert(out, at, block())
			case rng.Intn(3) == 0 && len(out) > 1:
				out = slices.Delete(out, at, at+1)
			default:
				out[at] = strings.Replace(out[at], "内容", fmt.Sprintf("内容%d", rng.Intn(1000)), 1)
			}
		}
		return out
	}
	join := func(blocks []string) string { return strings.Join(blocks, "\n\n") + "\n" }
	// Some have YAML at the top, with a property that stands there or not.
	head := func(props []int) string {
		if props == nil {
			return ""
		}
		out := "---\n"
		for i, v := range props {
			if v > 0 {
				out += []string{"icon: 🌲", "goal: ", "状态: ", "tags:\n  - 甲"}[i] + []string{"", fmt.Sprint(v), fmt.Sprint(v), strings.Repeat("\n  - 乙", v)}[i] + "\n"
			}
		}
		return out + "---\n\n"
	}
	props := func(was []int) []int {
		out := slices.Clone(was)
		for i := range out {
			if rng.Intn(3) == 0 {
				out[i] = rng.Intn(4)
			}
		}
		if rng.Intn(12) == 0 {
			return nil
		}
		return out
	}
	for round := range 300 {
		var blocks []string
		for range 1 + rng.Intn(9) {
			blocks = append(blocks, block())
		}
		base, local, remote := join(blocks), join(change(blocks)), join(change(blocks))
		if round%3 == 0 {
			was := props(make([]int, 4))
			base, local, remote = head(was)+base, head(props(was))+local, head(props(was))+remote
		}
		m := newMergeText(base, local, remote, "")
		for _, p := range m.places {
			if p.page && (len(p.sides[0].page) == 0 || len(p.sides[1].page) == 0 || p.name == "") {
				t.Fatalf("round %d: a place does not say what it is about: %+v", round, p)
			}
		}
		for side, choice := range map[int]mergeChoice{0: chooseLocal, 1: chooseRemote} {
			for _, p := range m.places {
				p.choice = choice
			}
			for _, a := range m.autos {
				a.undone = a.origin != merge.OriginLocal && side == 0 || a.origin != merge.OriginRemote && side == 1
			}
			page := m.page()
			ids := map[string]bool{}
			for _, b := range page.doc.Blocks {
				if ids[b.ID] {
					t.Fatalf("round %d: two blocks are called %s", round, b.ID)
				}
				ids[b.ID] = true
			}
			// The page and the text say the same.
			var shown []string
			at := map[string][]string{}
			for _, sl := range page.slots {
				if sl.place != nil {
					at[sl.before] = append(at[sl.before], blockTexts(m.chosen(sl.place)))
				}
			}
			for _, b := range page.doc.Blocks {
				shown = append(append(shown, at[b.ID]...), blockTexts([]*model.Block{b}))
			}
			shown = slices.DeleteFunc(append(shown, at[""]...), func(s string) bool { return s == "" })
			saved := editor.ImportMarkdown(m.text())
			if page.doc.Frontmatter != saved.Frontmatter || page.doc.Icon != saved.Icon || page.doc.Goal != saved.Goal {
				t.Fatalf("round %d, side %d: the page has %q, the text %q", round, side, page.doc.Frontmatter, saved.Frontmatter)
			}
			if want := editor.ImportMarkdown([]string{local, remote}[side]); saved.Frontmatter != want.Frontmatter || saved.Icon != want.Icon || saved.Goal != want.Goal {
				t.Fatalf("round %d, side %d: the text has %q, and the side %q", round, side, saved.Frontmatter, want.Frontmatter)
			}
			for i, n := range model.ListNumbers(saved.Blocks) {
				if saved.Blocks[i].Kind == "numbered" {
					saved.Blocks[i].Start = n
				}
			}
			var want []string
			for _, b := range saved.Blocks {
				if text := blockTexts([]*model.Block{b}); text != "" {
					want = append(want, text)
				}
			}
			strip := func(s []string) string { return strings.ReplaceAll(strings.Join(s, " ¶ "), " ¶  ¶ ", " ¶ ") }
			if strip(shown) != strip(want) {
				t.Fatalf("round %d, side %d\nbase:\n%s\nlocal:\n%s\nremote:\n%s\nthe page shows\n%s\nthe text has\n%s", round, side, base, local, remote, strip(shown), strip(want))
			}
		}
	}
}

// Whatever the user decides about each place, a database is one afterwards,
// with nothing in it twice, and all of one side is what that side has.
func TestMergeTextOfDatabases(t *testing.T) {
	records := func(text string) map[string]string {
		t.Helper()
		db, err := database.DecodeDatabaseMarkdown(text)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, r := range db.InlineRows {
			out[r.ID] = r.Title + " " + r.Props["prop_owner"].Text
		}
		return out
	}
	rng := rand.New(rand.NewSource(5))
	asked := 0
	for round := range 600 {
		base := database.NewDefault("任务", database.SourceConfig{Type: database.SourceInline})
		base.Views = append(base.Views, database.ViewConfig{ID: "view_list", Name: "清单", Type: database.ViewList})
		for i := range 1 + rng.Intn(4) {
			row := &database.Record{ID: fmt.Sprint("r", i), Title: "写周报", Props: map[string]database.Value{"prop_status": database.TextValue("未开始"), "prop_owner": database.TextValue("林夏")}}
			base.InlineRows = append(base.InlineRows, row)
			base.Views[0].ManualOrder = append(base.Views[0].ManualOrder, row.ID)
		}
		edit := func(k int) *database.Database {
			db := base.Clone()
			for i := range 1 + rng.Intn(4) {
				name := fmt.Sprint("改", k, i)
				switch n, at := rng.Intn(9), rng.Intn(len(db.InlineRows)+1); {
				case n == 0:
					db.InlineRows = slices.Insert(db.InlineRows, at, &database.Record{ID: "n" + name, Title: "写周报", Props: map[string]database.Value{"prop_status": database.TextValue("未开始")}})
					db.Views[0].ManualOrder = append(db.Views[0].ManualOrder, "n"+name)
				case n == 1 && len(db.Views) > 1:
					db.Views = db.Views[:1]
				case n == 2 && len(db.Views) > 1:
					db.Views[1].Name, db.ActiveView = name, "view_list"
				case n == 3:
					db.Title = name
				case n == 4:
					db.Properties[1+rng.Intn(3)].Name = name
				case n == 5:
					column := "c" + name
					db.Properties = append(db.Properties, database.Property{ID: column, Key: column, Name: name, Type: database.PropText})
					for v := range db.Views {
						db.Views[v].Properties = append(db.Views[v].Properties, database.ViewProperty{PropertyID: column, Visible: v == 0})
					}
					for _, r := range db.InlineRows {
						r.Props[column] = database.TextValue(name)
					}
				case at == len(db.InlineRows):
					slices.Reverse(db.Views[0].ManualOrder)
				case n == 6:
					db.InlineRows = slices.Delete(db.InlineRows, at, at+1)
				case n == 7:
					db.InlineRows[at].Title = name
				default:
					db.InlineRows[at].Props["prop_owner"] = database.TextValue(name)
				}
			}
			if v, _ := db.ViewByID(db.ActiveView); v == nil {
				db.ActiveView = "view_table"
			}
			return db
		}
		var texts [3]string
		for k, db := range []*database.Database{base, edit(0), edit(1)} {
			text, err := database.EncodeDatabaseMarkdown(db, nil)
			if err != nil {
				t.Fatal(err)
			}
			texts[k] = text
		}
		if round%3 == 0 {
			texts[0] = ""
		}
		merged, ok := mergeTexts("任务.db.md", texts)
		if !ok {
			t.Fatalf("round %d: the versions do not fit", round)
		}
		m := newMergeText(merged[0], merged[1], merged[2], "任务.db.md")
		if texts[0] == "" {
			// Nothing is taken from a side without a question, and there is
			// one for each record that only one of them has.
			all := [2]map[string]string{records(texts[1]), records(texts[2])}
			for k := range all {
				for id := range all[k] {
					if _, both := all[1-k][id]; !both && len(all[1-k]) > 0 && !slices.ContainsFunc(m.places, func(p *mergePlace) bool {
						lines := strings.Join(p.sides[k].lines, "\n")
						return p.sides[1-k].gone() && strings.HasPrefix(lines, "    {\n      \"id\": \""+id+`"`) && strings.Count(lines, "\n    }") == 1
					}) {
						t.Fatalf("round %d: nothing asks about %s of side %d", round, id, k)
					}
				}
				for _, p := range m.places {
					p.choice = chooseLocal + mergeChoice(k)
				}
				if got := records(m.text()); !maps.Equal(got, all[k]) || len(m.autos) > 0 {
					t.Fatalf("round %d: all of side %d is %v, want %v (%d taken)", round, k, got, all[k], len(m.autos))
				}
			}
		}
		for try := range 6 {
			for _, p := range m.places {
				p.choice = chooseLocal + mergeChoice(rng.Intn(2))
				if try < 2 {
					p.choice = chooseLocal + mergeChoice(try)
				}
				asked++
			}
			text := m.text()
			if want := database.MergedText(merged[1+try%2], merged[1], merged[2]); try < 2 && text != want {
				t.Fatalf("round %d: all of side %d is\n%s\nwant\n%s", round, try, text, want)
			}
			db, err := database.DecodeDatabaseMarkdown(text)
			if err != nil {
				t.Fatalf("round %d: %v\n%s", round, err, text)
			}
			seen := map[string]bool{}
			for _, r := range db.InlineRows {
				if seen[r.ID] {
					t.Fatalf("round %d: %s is there twice\n%s", round, r.ID, text)
				}
				seen[r.ID] = true
				for id := range r.Props {
					if column, _ := db.PropertyByID(id); column == nil && id != "prop_owner" {
						t.Fatalf("round %d: %s has a value for %s, which is not there\n%s", round, r.ID, id, text)
					}
				}
			}
			for _, v := range db.Views {
				for _, p := range v.Properties {
					if column, _ := db.PropertyByID(p.PropertyID); column == nil {
						t.Fatalf("round %d: %s has the column %s, which is not there\n%s", round, v.ID, p.PropertyID, text)
					}
				}
			}
		}
	}
	if asked == 0 {
		t.Fatal("setup: no conflict came up")
	}
}

// A place in a database goes by the record, the column or the view it is about.
func TestMergePlacesOfADatabase(t *testing.T) {
	version := func(edit func(*database.Database)) string {
		db := database.NewDefault("任务", database.SourceConfig{Type: database.SourceInline})
		db.ID = "db"
		for _, name := range []string{"写周报", "订会议室"} {
			db.InlineRows = append(db.InlineRows, &database.Record{ID: "r" + name, Title: name, Props: map[string]database.Value{"prop_status": database.TextValue("未开始")}})
		}
		edit(db)
		text, err := database.EncodeDatabaseMarkdown(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	local := version(func(db *database.Database) {
		db.Title = "本周任务"
		db.InlineRows[0].Props["prop_status"] = database.TextValue("进行中")
		db.Properties[1].Width, db.Properties[2].Name = 300, "标记"
	})
	remote := version(func(db *database.Database) {
		db.Title = "任务清单"
		db.InlineRows[0].Props["prop_status"] = database.TextValue("已完成")
		db.Properties[2].Name = "分类"
		for _, name := range []string{"买咖啡", "发布说明"} {
			db.InlineRows = append(db.InlineRows, &database.Record{ID: "r" + name, Title: name})
		}
	})
	texts, _ := mergeTexts("任务.db.md", [3]string{"", local, remote})
	m := newMergeText(texts[0], texts[1], texts[2], "任务.db.md")
	var names []string
	for _, p := range m.places {
		names = append(names, p.name)
	}
	if want := []string{"", "标记", "写周报", "买咖啡", "发布说明"}; !slices.Equal(names, want) {
		t.Fatalf("got %q, want %q", names, want)
	}
	if n := len(slices.DeleteFunc(slices.Clone(m.places), func(p *mergePlace) bool { return !p.sides[0].gone() })); n != 2 {
		t.Fatalf("%d are not on this device", n)
	}
}

// A change far away from a place can make it another one, or none at all, when
// the texts are only put together again. What was decided stays.
func TestMergeReadAgainKeepsWhatWasDecided(t *testing.T) {
	const (
		head, more = "# 发布计划\n\n", "别的程序加的一段。\n\n"
		rest, last = "第一段。\n\n第二段。\n\n第三段。\n\n", "十月第三周开始灰度。\n"
		mine, them = "本机加的一段。\n\n", "云端加的一段。\n\n"
		changed    = "十月第四周开始灰度。\n\n先给内部用户。\n"
	)
	for _, c := range []struct{ name, base, local, remote string }{
		{"both added a paragraph", head + rest + last, head + rest + mine + last, head + rest + them + last},
		{"one added a paragraph over what the other one made two of", head + rest + last, head + rest + mine + last, head + rest + changed},
		{"the other way round", head + rest + last, head + rest + changed, head + rest + them + last},
		{"without a text before", "", head + rest + mine + last, head + rest + them + last},
	} {
		for side := 1; side <= 2; side++ {
			m := newMergeText(c.base, c.local, c.remote, "")
			if len(m.places) != 1 {
				t.Fatalf("setup: %s: %d places", c.name, len(m.places))
			}
			m.write(m.places[0], editor.ImportMarkdown("自己写的一段。"))
			want := m.text()
			texts := m.texts
			for _, step := range []struct{ from, to string }{{head, head + more}, {"第二段。", "第二段又改了。"}, {more, ""}} {
				texts[side] = strings.Replace(texts[side], step.from, step.to, 1)
				if c.base != "" || side == 1 { // or it is a new question, with the text of this device until then
					want = strings.Replace(want, step.from, step.to, 1)
				}
				next := m.again(texts)
				own := 0
				for _, p := range next.places {
					if p.choice == chooseOwn {
						own++
					}
				}
				if len(next.lost) > 0 || own != 1 || len(next.places) != 1 && c.base != "" || next.text() != want {
					t.Fatalf("%s, side %d, %q: %d lost, %d places, got %q\nwant %q", c.name, side, step.to, len(next.lost), len(next.places), next.text(), want)
				}
				m = next.mergeText
			}
		}
	}
}

// Without a version both began with, every difference is a question, and
// nothing is told of what stood there before.
func TestMergeTextWithoutACommonVersion(t *testing.T) {
	const code = "```go\nfunc main() {\n\trun()\n%s}\n```\n"
	local := "---\nicon: 🌱\nowner: 林夏\n---\n\n# 例会\n\n每周一开。\n\n只有本机写的一段。\n\n" + fmt.Sprintf(code, "\tstop()\n")
	remote := "---\nicon: 🌱\n---\n\n# 例会\n\n每周一开。\n\n" + fmt.Sprintf(code, "") + "\n只有云端写的一段。\n"
	m := newMergeText("", local, remote, "")
	if len(m.places) != 4 || len(m.autos) > 0 {
		t.Fatalf("%d places, %d taken without a question", len(m.places), len(m.autos))
	}
	for i, p := range m.places {
		if len(p.old.lines)+len(p.before.lines) > 0 {
			t.Errorf("place %d tells of %q, %q", i, p.old.lines, p.before.lines)
		}
	}
	for k, want := range []string{local, remote} {
		for _, p := range m.places {
			p.choice = chooseLocal + mergeChoice(k)
		}
		if got := m.text(); got != want {
			t.Errorf("all of side %d is %q, want %q", k, got, want)
		}
	}
}

// The same for a change that was merged without asking, and taken back.
func TestMergeReadAgainKeepsWhatWasUndone(t *testing.T) {
	const head, rest, last = "# 发布计划\n\n", "第一段。\n\n第二段。\n\n第三段。\n\n", "十月第三周开始灰度。\n"
	m := newMergeText(head+rest+last, head+rest+"本机加的一段。\n\n"+last, head+rest+last+"\n云端加的一段。\n", "")
	if len(m.autos) != 2 {
		t.Fatalf("setup: %d changes", len(m.autos))
	}
	m.autos[0].undone = true
	texts := m.texts
	texts[1] = strings.Replace(texts[1], head, head+"别的程序加的一段。\n\n", 1)
	next := m.again(texts)
	if want := head + "别的程序加的一段。\n\n" + rest + last + "\n云端加的一段。\n"; next.redone != 0 || next.text() != want {
		t.Fatalf("%d taken again, got %q\nwant %q", next.redone, next.text(), want)
	}
	texts[1] = strings.Replace(texts[1], "本机加的一段。", "本机加的一段，又改过。", 1)
	if next = m.again(texts); next.redone != 1 || !strings.Contains(next.text(), "又改过") {
		t.Fatalf("%d taken again, got %q", next.redone, next.text())
	}
}

// What the user wrote for a text that is another one by now is there to use.
func TestMergeReadAgainOffersTheTextOfTheUser(t *testing.T) {
	const head, tail = "# 发布计划\n\n第一段。\n\n", "\n\n第二段。\n\n第三段。\n\n第四段。\n"
	base, local, remote := head+"十月第三周开始灰度。"+tail, head+"十月第三周开始灰度，先给 5% 的用户。"+tail, head+"十月第四周开始灰度。"+tail
	m := newMergeText(base, local, remote, "")
	m.places[0].draft = editor.FromOwnedDocument(editor.ImportMarkdown("自己写的一段。"))
	m.write(m.places[0], m.places[0].draft.Committed())

	next := m.again([3]string{base, local, head + "十一月第一周开始灰度。" + tail})
	if len(next.lost) != 1 || len(next.places) != 1 || next.places[0].choice != chooseNone || next.places[0].draft != m.places[0].draft || next.now[m.places[0]] != next.places[0] {
		t.Fatalf("lost %d, places %d", len(next.lost), len(next.places))
	}
	// Now the other side is as it was before, and there is nothing to ask.
	next = m.again([3]string{base, local, base})
	if len(next.lost) != 1 || len(next.places) != 0 || next.now[m.places[0]] != nil || !m.places[0].wantsOwn() {
		t.Fatalf("lost %d, places %d", len(next.lost), len(next.places))
	}
}
