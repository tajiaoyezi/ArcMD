package editor

import (
	"slices"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
)

func TestAddedToMarksOnlyWhatIsNew(t *testing.T) {
	for _, test := range []struct {
		name, old, new string
		want           []string
	}{
		{"words", "- 十月第三周开始灰度，先覆盖 10% 的用户。\n", "- 十月第四周开始灰度，先覆盖 10% 的用户，只开放给报名的内测用户。\n",
			[]string{"bullet 十月第[+四+]周开始灰度，先覆盖 10% 的用户[+，只开放给报名的内测用户+]。"}},
		{"words taken out", "先发给内测用户，再发给所有人。\n", "先发给内测用户。\n", []string{"paragraph 先发给内测用户。"}},
		{"format", "出现严重问题立即停止。\n", "出现**严重问题**立即停止。\n", []string{"paragraph 出现[~严重问题~]立即停止。 (加粗)"}},
		{"kind", "风险\n", "## 风险\n", []string{"h2 风险 (正文 → 标题 2)"}},
		{"paragraphs", "第一段。\n", "第一段。\n\n第二段，全新的内容。\n", []string{"paragraph 第一段。", "+ paragraph 第二段，全新的内容。"}},
		{"code", "```go\na := 1\nb := 2\n```\n", "```go\na := 1\nb := 3\nc := 4\n```\n",
			[]string{"code", "    a := 1", "  + b := [+3+]", "  + c := 4"}},
		{"cells", "| 任务 | 状态 |\n| --- | --- |\n| 测试 | 未开始 |\n| 发布 | 未开始 |\n", "| 任务 | 状态 |\n| --- | --- |\n| 测试 | 已完成 |\n| 名单 | 进行中 |\n| 发布 | 未开始 |\n",
			[]string{"table", "    | 任务 | 状态", "    | 测试 | [+已完成+]", "  + | 名单 | 进行中", "    | 发布 | 未开始"}},
		{"column of a table", "| 任务 |\n| --- |\n| 测试 |\n", "| 任务 | 状态 |\n| --- | --- |\n| 测试 | 已完成 |\n",
			[]string{"table", "    | 任务 | +状态", "    | 测试 | +已完成"}},
		{"formula", "$$\nR = \\frac{A}{N}\n$$\n", "$$\nR = \\frac{A}{N - D}\n$$\n", []string{"+ math R = \\frac{A}{N - D}"}},
		{"quote", "> 启动快了很多。\n", "> 启动快了很多，希望能一键重试。\n", []string{"quote 启动快了很多[+，希望能一键重试+]。"}},
		{"a list in a quote", "> - 启动快了很多。\n> - 同步失败时看不到原因。\n", "> - 启动快了很多。\n> - 同步失败时看不到原因，也不能重试。\n",
			[]string{"blockquote", "  bullet 启动快了很多。", "  bullet 同步失败时看不到原因[+，也不能重试+]。"}},
		{"a second paragraph in a callout", "> [!NOTE]\n> 启动快了很多。\n", "> [!NOTE]\n> 启动快了很多。\n>\n> 同步失败时看不到原因。\n",
			[]string{"callout", "  paragraph 启动快了很多。", "  + paragraph 同步失败时看不到原因。"}},
		{"one paragraph left in a callout", "> [!NOTE]\n> 启动快了很多。\n>\n> 同步失败时看不到原因。\n", "> [!NOTE]\n> 启动快了很多，希望能一键重试。\n",
			[]string{"callout 启动快了很多[+，希望能一键重试+]。"}},
		{"another color of a callout", "> [!NOTE]\n> 启动快了很多。\n>\n> 同步失败时看不到原因。\n", "> [!TIP]\n> **启动**快了很多。\n>\n> 同步失败时看不到原因。\n",
			[]string{"callout", "  paragraph [~启动~]快了很多。 (高亮块颜色、加粗)", "  paragraph 同步失败时看不到原因。"}},
		{"nothing to compare with", "", "第一段。\n", []string{"+ paragraph 第一段。"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			old, new := ImportMarkdown(test.old), ImportMarkdown(test.new)
			if test.old == "" {
				old.Blocks = nil
			}
			wantCompared(t, &Comparison{Doc: new, Changes: AddedTo(old.Blocks, new.Blocks)}, test.want...)
		})
	}
}

func TestAddedLinesNextToEachOtherAreOneMark(t *testing.T) {
	old, new := ImportMarkdown("```\na\nb\nc\n```\n"), ImportMarkdown("```\na\n1\n2\n3\nb\nc\n4\n```\n")
	var got [][2]int
	for _, m := range AddedTo(old.Blocks, new.Blocks).Blocks {
		got = append(got, [2]int{m.LineStart, m.LineEnd})
	}
	if want := [][2]int{{1, 4}, {6, 7}}; !slices.Equal(got, want) {
		t.Errorf("marks %v, want %v", got, want)
	}
}

// Every mark stands inside the block it marks, and what AddedTo marks is what
// Compare marks as added.
func TestAddedToAgreesWithCompare(t *testing.T) {
	for _, test := range [][2]string{{roadmapOld, roadmapNew}, {roadmapNew, roadmapOld}} {
		old, new := ImportMarkdown(test[0]), ImportMarkdown(test[1])
		added := AddedTo(old.Blocks, new.Blocks)
		texts := map[string]string{}
		var walk func([]*document.Block)
		walk = func(blocks []*document.Block) {
			for _, b := range blocks {
				texts[b.ID] = b.Text()
				walk(b.Children)
			}
		}
		walk(new.Blocks)
		got := map[string]int{}
		for _, sp := range added.Spans {
			text := texts[sp.BlockID]
			if sp.Start < 0 || sp.Start >= sp.End || sp.End > document.Len(text) {
				t.Fatalf("a mark at %d–%d in %q", sp.Start, sp.End, text)
			}
			got[text[document.ByteOffset(text, sp.Start):document.ByteOffset(text, sp.End)]]++
		}
		c := Compare(old, new, CompareOptions{})
		texts = map[string]string{}
		walk(c.Doc.Blocks)
		for _, sp := range c.Changes.Spans {
			if sp.Kind != ChangeAdded {
				continue
			}
			text := texts[sp.BlockID]
			got[text[document.ByteOffset(text, sp.Start):document.ByteOffset(text, sp.End)]]--
		}
		for text, n := range got {
			if n != 0 {
				t.Errorf("%q is marked %+d times more than on a compared page", text, n)
			}
		}
	}
}
