package app

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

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
			for _, v := range [...]mergeVersion{sl.place.old, sl.place.sides[0], sl.place.sides[1]} {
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

func TestMergeTextPageProperties(t *testing.T) {
	base := "---\nicon: 📋\ngoal: 500\n---\n\n# 周报\n\n正文。\n"
	local := strings.Replace(base, "icon: 📋", "icon: 🌲", 1)
	remote := strings.Replace(base, "goal: 500", "goal: 800", 1)
	m := newMergeText(base, local, remote, "")
	for _, p := range m.places {
		if p.part != 0 {
			t.Fatalf("a place outside the YAML: %q", p.sides[0].lines)
		}
		if len(p.sides[0].page) == 0 || len(p.sides[1].page) == 0 {
			t.Fatalf("the place does not say what changed about the page: %+v", p.sides)
		}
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
}

func TestMergeTextOwnWordsStandApart(t *testing.T) {
	base := "第一段。\n\n第二段。\n\n第三段。\n"
	m := newMergeText(base, strings.Replace(base, "第二段", "第二段（本机）", 1), strings.Replace(base, "第二段", "第二段（远端）", 1), "")
	m.write(m.places[0], "自己写的。\n\n- 还有一项")
	if got, want := m.text(), "第一段。\n\n自己写的。\n\n- 还有一项\n\n第三段。\n"; got != want {
		t.Fatalf("merged %q, want %q", got, want)
	}
	// One side deleted the paragraph with the blank line around it.
	m = newMergeText(base, strings.Replace(base, "第二段", "第二段（本机）", 1), "第一段。\n\n第三段。\n", "")
	m.write(m.places[0], "自己写的。")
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

func TestMergeTextCarriesDecisionsOver(t *testing.T) {
	m := newMergeText(mergeMinutesBase, mergeMinutesLocal, mergeMinutesRemote, "")
	m.places[0].choice = chooseRemote
	m.write(m.places[1], "- [ ] 自己写的")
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
	for round := range 300 {
		var blocks []string
		for range 1 + rng.Intn(9) {
			blocks = append(blocks, block())
		}
		base, local, remote := join(blocks), join(change(blocks)), join(change(blocks))
		m := newMergeText(base, local, remote, "")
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
