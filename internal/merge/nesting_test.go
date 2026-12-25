package merge

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func lines(text string) []string { return SplitLines(text) }

// unevenMarks tells what a text begins and does not end, or the other way round.
func unevenMarks(text string) (out []string) {
	var holds []mark
	for _, m := range marksOf(lines(text)) {
		if was := len(holds); !m.open && len(nest(holds, m)) != was-1 {
			out = append(out, "/"+m.kind)
		}
		holds = nest(holds, m)
	}
	for _, m := range holds {
		out = append(out, m.kind)
	}
	return out
}

func TestMarksOf(t *testing.T) {
	text := strings.Join([]string{
		"正文 ```不是代码",           // 0
		"```go",                // 1 opens
		"<details>",            // code
		"~~~",                  // code
		"````",                 // 4 closes, being longer
		"> - ~~~",              // 5 opens in a quote and a list
		">   ```",              // code
		">   ~~~",              // 7 closes
		"1. ```a`b",            // no fence: a backtick follows
		"$$",                   // 9 opens
		"x $$",                 // 10 closes
		"<details open>",       // 11 opens
		"<summary>一</summary>", // the same element
		"",                     //
		"见 <div>",              // text, not an element of its own
		"</DETAILS>",           // 15 closes
		`<div class="arcmd-columns" data-widths="50,50">`, // 16
		"<divider>",                  // another element
		`<div class="arcmd-column">`, // 18
		"</div></div>",               // 19 closes both
		"",
		"<https://example.com> 与 <div>", // 21 a paragraph
		"用 `<div>` 布局",
		"",
		"<u>重点</u>：用 `<div>` 布局", // 24 another one
		"<br>",
		"和 `<details>`",
		"",
		"<a name=\"x\">", // 28 HTML, as it is alone
		"<div></a>",      // 29 opens
		"",
		"<!-- <div> --></div>", // 31 closes
		"用 `<div>` 布局",         // a paragraph again
		"<!--> <!-- 见",         // 33 a whole one and another
		"<div>",
		"",
		"```",
		"--> <details>", // 37 closes, and opens another
		"</details>",
		"<div/>", // 39 opens, for all that HTML knows
	}, "\n")
	var got []string
	for _, m := range marksOf(lines(text)) {
		kind := m.kind
		if !m.open {
			kind = "/" + kind
		}
		got = append(got, strings.TrimSpace(fmt.Sprint(m.line, " ", kind, " ", m.role)))
	}
	want := []string{
		"1 ```", "4 /```", "5 ~~~", "7 /~~~", "9 $$", "10 /$$", "11 details", "15 /details", "16 div arcmd-columns", "18 div arcmd-column", "19 /div", "19 /div",
		"29 div", "31 /div", "33 <!--", "37 /<!--", "37 details", "38 /details", "39 div",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got  %q\nwant %q", got, want)
	}
}

// What holds lines ends where the editor has its end.
func TestMarksInQuotesAndLists(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"a sample of a quote", "```\n> ```\ntext\n```", "0 ``` 3 /```"},
		{"a sample that stands in", "```\n    ```\n   ```", "0 ``` 2 /```"},
		{"in an item", "- a\n  ```\n      ```\n     ```", "1 ``` 3 /```"},
		{"in an item of an item", "1. a\n   - b\n\n     ```\n     x\n     ```", "3 ``` 5 /```"},
		{"with a tab", "- a\n\n\t```\n\tx\n\t```", "2 ``` 4 /```"},
		{"code by its indentation", "a\n\n    ```\n\nb\n    ```\n```", "6 ```"},
		{"to the end of a quote", "> ```\n> x\n\n```", "0 ``` 2 /``` 3 ```"},
		{"to the end of an item", "- ```\n  x\n- b\n\n  ~~~\nc", "0 ``` 2 /``` 4 ~~~ 5 /~~~"},
		{"below a paragraph of a quote", "> a\nb\n> ```\n> x\n> ```", "2 ``` 4 /```"},
		{"a number in a paragraph", "a\n2. ```\nb\n1. ```\n   ```", "3 ``` 4 /```"},
		{"a comment in a quote", "> <!-- a\n\n<div>", "0 <!-- 1 /<!-- 2 div"},
		{"a formula", "$$ x\n$$\n\n$$ x $$\n\n$$x$$ is\n\n> $$\n> - x\n> y $$", "0 $$ 1 /$$ 7 $$ 9 /$$"},
		{"text of a file", "<pre>\n\n```\n</pre>\n```", "0 <pre> 3 /<pre> 4 ```"},
		{"a footnote", "[^1]: a\n\n    ```\n    x\n    ```\n\nb", "2 ``` 4 /```"},
	} {
		var got []string
		for _, m := range marksOf(lines(c.text)) {
			got = append(got, fmt.Sprint(m.line, map[bool]string{true: " ", false: " /"}[m.open], m.kind))
		}
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

// One side adds code about Markdown, whose fences are none of the document. All
// others keep their roles, and what the other one changes is taken.
func TestCodeAboutMarkdown(t *testing.T) {
	base := "# 写法\n\n第一段。\n\n```\nnpm install\n```\n\n第二段。\n\n```\nnpm start\n```\n\n第三段。\n"
	for _, sample := range []string{"> ```\n> code", "    ```\n    code", "- a\n\n      ```"} {
		added := func(text string) string {
			return strings.Replace(text, "第一段。", "```md\n"+sample+"\n```\n\n第一段。", 1)
		}
		for _, change := range [][2]string{{"npm start", "npm run dev"}, {"第二段。\n\n", ""}, {"第二段。", "```\nyarn\n```"}} {
			local, remote := added(base), strings.Replace(base, change[0], change[1], 1)
			for _, sides := range [][2]string{{local, remote}, {remote, local}} {
				s := NewSession(base, sides[0], sides[1])
				s.ApplyNonConflicting()
				if n := s.UnresolvedConflicts(); n != 0 || s.ResultText() != added(remote) {
					t.Errorf("%q beside %q: %d conflicts in\n%s", sample, change, n, s.ResultText())
				}
			}
		}
	}
}

// What one side wrote can end what the other one put around it, or a part of it.
func TestLinesThatEndWhatHoldsThem(t *testing.T) {
	const text = "开头。\n\n第一行\n第二行\n第三行\n第四行\n第五行\n\n结尾。\n"
	const quote = "> 第一行\n> 第二行\n> 第三行\n> 第四行\n> 第五行\n\n结尾。\n"
	const list = "1. 运行：\n   第一行\n   第二行\n   第三行\n   第四行\n   第五行\n2. 完成。\n"
	around := func(text, begin, end string) string {
		first, last := strings.Index(text, "第一行"), strings.Index(text, "第五行")
		head := strings.LastIndex(text[:first], "\n") + 1
		return text[:head] + text[head:first] + begin + "\n" + text[head:last+len("第五行\n")] + text[head:first] + end + "\n" + text[last+len("第五行\n"):]
	}
	for _, c := range []struct {
		name, base, begin, end, line string
		conflicts                    bool
	}{
		{"a tag in an element", text, `<div class="box">`, "</div>", "说明 </div> 之后", true},
		{"a tag in a toggle with empty lines", text, "<details>\n<summary>一</summary>\n", "\n</details>", "说明 </details> 之后", true},
		{"a comment that goes on", text, "<details>", "</details>", "备注 <!-- 草稿", true},
		{"a whole comment", text, "<details>", "</details>", "备注 <!-- 草稿 -->", false},
		{"text in an element", text, `<div class="box">`, "</div>", "第三行，改过", false},
		{"text in code", text, "```", "```", "第三行，改过", false},
		{"a fence in code", text, "```", "```", "   ```", true},
		{"a sample in code", text, "```", "```", "    ```", false},
		{"the end of a formula", text, "$$", "$$", "x $$", true},
		{"text out of a quote", quote, "```", "```", "第三行", true},
		{"another line of a quote", quote, "```", "```", "> 第三行，改过", false},
		{"another item", list, "```", "```", "2. 启动：", true},
		{"another line of an item", list, "```", "```", "   第三行，改过", false},
	} {
		local := around(c.base, c.begin, c.end)
		at := strings.LastIndex(c.base[:strings.Index(c.base, "第三行")], "\n") + 1
		remote := c.base[:at] + c.line + c.base[at+strings.Index(c.base[at:], "\n"):]
		for _, sides := range [][2]string{{local, remote}, {remote, local}} {
			if n := NewSession(c.base, sides[0], sides[1]).UnresolvedConflicts(); n > 0 != c.conflicts {
				t.Errorf("%s: %d conflicts\nlocal:\n%s\nremote:\n%s", c.name, n, sides[0], sides[1])
			}
		}
	}
}

// One side has another language for the code, the other one a paragraph less
// and another line of code. The fence that ends the code of one is not the one
// that begins it on the other, or all text below becomes code.
func TestFencesDoNotSwapRoles(t *testing.T) {
	base := "# 安装\n\n打开终端。\n\n```\nnpm install\n```\n\n装好后重启。\n"
	local := "# 安装\n\n```\nyarn install\n```\n\n装好后重启。\n"
	remote := "# 安装\n\n打开终端。\n\n```bash\npnpm install\n```\n\n装好后重启。\n"
	for _, before := range []string{base, ""} {
		for _, sides := range [][2]string{{local, remote}, {remote, local}} {
			s := NewSession(before, sides[0], sides[1])
			for _, ch := range s.Chunks {
				for side, part := range map[string][]string{"left": ch.LeftLines, "right": ch.RightLines} {
					if ch.Kind == ChunkUnchanged && slices.Contains(part, "```") && !slices.Equal(ch.LeftLines, ch.RightLines) {
						t.Fatalf("a region is alike and is not: %+v (%s)", ch, side)
					}
				}
			}
			parts, nl := Places(before, sides[0], sides[1], testMarkdownBlocks)
			checkPlacesInvariants(t, before, sides[0], sides[1], testMarkdownBlocks, parts, nl)
			for _, first := range []bool{true, false} {
				text := assembleParts(parts, nl, first)
				if uneven := unevenMarks(text); uneven != nil || !strings.HasSuffix(text, "```\n\n装好后重启。\n") {
					t.Fatalf("taking one side everywhere (%v) leaves %q open:\n%s", first, uneven, text)
				}
			}
		}
	}
}

// What one side writes about HTML holds no lines, so that what the other one
// adds elsewhere is a change of its own.
func TestTextAboutHTMLHoldsNothing(t *testing.T) {
	base := "开头。\n\n安装\n\n结尾。\n"
	remote := base + "\n```\nnpm install\n```\n"
	for _, text := range []string{
		"<https://example.com>\n用 `<div>` 布局。", "<!-- 备注 -->\n用 `<div>` 布局。", "<!-- <div> -->", "<!--\n<div>\n\n<details>\n-->",
		"<u>重点</u>：用 `<div>` 布局。", "换行\n<br>\n用 `<div>` 布局。",
	} {
		local := strings.Replace(base, "安装", text, 1)
		for _, sides := range [][2]string{{local, remote}, {remote, local}} {
			s := NewSession(base, sides[0], sides[1])
			if n := s.UnresolvedConflicts(); n != 0 {
				t.Errorf("%q: %d conflicts: %+v", text, n, s.Chunks)
			}
		}
	}
}

// An arrow the other side adds meanwhile ends a comment, and no toggle.
func TestArrowInWhatOneSideWraps(t *testing.T) {
	base := "图：\n\n甲到乙\n\n以上。\n"
	remote := strings.Replace(base, "甲到乙", "甲 --> 乙", 1)
	for local, conflicts := range map[string]bool{
		"<details>\n<summary>图</summary>\n\n" + base + "\n</details>\n": false,
		"<!--\n" + base + "-->\n": true,
	} {
		for _, sides := range [][2]string{{local, remote}, {remote, local}} {
			s := NewSession(base, sides[0], sides[1])
			if n := s.UnresolvedConflicts(); n > 0 != conflicts {
				t.Errorf("%q: %d conflicts: %+v", local, n, s.Chunks)
			}
		}
	}
}

// What one side puts around text is one change, in however many regions.
func TestBothEndsAreTakenTogether(t *testing.T) {
	base := "开头。\n\n安装\n\n先装好依赖。\n\n结尾。\n"
	toggle := "开头。\n\n<details open>\n<summary>安装</summary>\n\n先装好依赖。\n\n</details>\n\n结尾。\n"
	for _, c := range []struct{ name, base, local string }{{"into a toggle", base, toggle}, {"out of a toggle", toggle, base}} {
		remote := strings.Replace(c.base, "结尾。", "结尾，改过。", 1)
		parts, nl := Places(c.base, c.local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, c.base, c.local, remote, testMarkdownBlocks, parts, nl)
		if len(parts) != 1 || len(parts[0].Merged) != 3 {
			t.Fatalf("%s: %+v", c.name, parts)
		}
		ties := []int{parts[0].Merged[0].Tie, parts[0].Merged[1].Tie, parts[0].Merged[2].Tie}
		if ties[0] == 0 || ties[1] != ties[0] || ties[2] != 0 {
			t.Fatalf("%s: tied as %v: %+v", c.name, ties, parts[0].Merged)
		}
	}

	// Each side has an end of it that the other has not.
	quote := strings.Replace(toggle, "<details open>\n<summary>安装</summary>", "<details>\n<summary>怎样安装</summary>", 1)
	parts, nl := Places(base, toggle, quote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, toggle, quote, testMarkdownBlocks, parts, nl)
	for _, first := range []bool{true, false} {
		if uneven := unevenMarks(assembleParts(parts, nl, first)); uneven != nil {
			t.Fatalf("%q in %q", uneven, assembleParts(parts, nl, first))
		}
	}
}

// A conflict about the title of a toggle has all of it. Otherwise both titles
// one after the other would have only one end.
func TestPlacesHaveWholeElements(t *testing.T) {
	base := "开头。\n\n<details>\n<summary>安装</summary>\n\n先装好依赖。\n\n</details>\n\n结尾。\n"
	local, remote := strings.Replace(base, "安装", "安装步骤", 1), strings.Replace(base, "安装", "怎样安装", 1)
	parts, nl := Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)
	if len(parts) != 3 || !parts[1].Conflict {
		t.Fatalf("got %+v", parts)
	}
	if both := unevenMarks(strings.Join(slices.Concat(parts[1].Local, parts[1].Remote), "\n")); both != nil {
		t.Fatalf("%q of %q and %q", both, parts[1].Local, parts[1].Remote)
	}
	// What is only inside stays apart.
	local, remote = strings.Replace(base, "依赖", "依赖和插件", 1), strings.Replace(base, "依赖", "所有依赖", 1)
	parts, nl = Places(base, local, remote, testMarkdownBlocks)
	checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)
	if len(parts) != 3 || !slices.Equal(parts[1].Local, []string{"先装好依赖和插件。"}) {
		t.Fatalf("got %+v", parts)
	}
}

// A row that one side took out below one that both changed is of the conflict
// about the table: nothing else would tell of it.
func TestRowTakenOutBesideAConflict(t *testing.T) {
	base := "| 项目 | 负责人 |\n| --- | --- |\n| 网站 | 林夏 |\n| 海报 | 周远 |\n| 视频 | 陈默 |\n\n以上。\n"
	local := strings.Replace(base, "林夏", "林夏、周远", 1)
	remote := strings.Replace(strings.Replace(base, "林夏", "宋词", 1), "| 视频 | 陈默 |\n", "", 1)
	table := func(text string) []LineRange {
		end := slices.Index(lines(text), "")
		return []LineRange{{From: 0, To: end}, {From: end + 1, To: len(lines(text))}}
	}
	parts, nl := Places(base, local, remote, table)
	checkPlacesInvariants(t, base, local, remote, table, parts, nl)
	if len(parts) != 2 || !parts[0].Conflict || parts[1].Merged != nil || !slices.Equal(parts[0].Before, lines(base)[:5]) {
		t.Fatalf("got %+v", parts)
	}
}

func TestRandomPairsStayWhole(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	word := 0
	para := func() string {
		word++
		return "第" + strings.Repeat("一", word%3+1) + "段 " + string(rune('A'+word%26)) + string(rune('a'+word/26%26))
	}
	wrap := func(s string) string {
		switch rng.Intn(6) {
		case 0:
			return "<details>\n<summary>" + para() + "</summary>\n\n" + s + "\n\n</details>"
		case 1:
			return "<div style=\"text-align:center\">\n\n" + s + "\n\n</div>"
		case 2:
			return "```\n" + s + "\n```"
		case 3:
			return "$$\n" + s + "\n$$"
		case 4:
			return "<!--\n" + s + "\n-->"
		}
		return s
	}
	edit := func(blocks []string) []string {
		out := slices.Clone(blocks)
		for range 1 + rng.Intn(3) {
			i := rng.Intn(len(out))
			switch rng.Intn(4) {
			case 0:
				out[i] = wrap(out[i])
			case 1:
				out[i] = strings.Replace(out[i], "段", "段（改）", 1)
			case 2:
				out = slices.Insert(out, i, wrap(para()))
			case 3:
				if len(out) > 1 {
					out = slices.Delete(out, i, i+1)
				}
			}
		}
		return out
	}
	join := func(blocks []string) string { return strings.Join(blocks, "\n\n") + "\n" }
	for round := range 2000 {
		var blocks []string
		for range 1 + rng.Intn(5) {
			blocks = append(blocks, wrap(para()))
		}
		base, local, remote := join(blocks), join(edit(blocks)), join(edit(blocks))
		if unevenMarks(base) != nil || unevenMarks(local) != nil || unevenMarks(remote) != nil {
			continue // code within code
		}
		if round%4 == 0 {
			base = ""
		}
		parts, nl := Places(base, local, remote, testMarkdownBlocks)
		checkPlacesInvariants(t, base, local, remote, testMarkdownBlocks, parts, nl)
		for _, first := range []bool{true, false} {
			if text := assembleParts(parts, nl, first); unevenMarks(text) != nil {
				t.Fatalf("round %d: %q\nbase:\n%s\nlocal:\n%s\nremote:\n%s\nmerged:\n%s", round, unevenMarks(text), base, local, remote, text)
			}
		}
		// Undoing what is tied leaves no half either.
		undone := map[int][]string{}
		for _, p := range parts {
			for _, c := range p.Merged {
				if c.Tie != 0 {
					undone[c.Tie] = nil
				}
			}
		}
		for tie := range undone {
			var text []string
			for _, p := range parts {
				own := p.Local
				if !p.Conflict {
					own = slices.Clone(p.Lines)
					for i := len(p.Merged) - 1; i >= 0; i-- {
						if p.Merged[i].Tie == tie {
							own = undoOneMerged(own, p.Merged[i])
						}
					}
				}
				text = append(text, own...)
			}
			if uneven := unevenMarks(strings.Join(text, "\n")); uneven != nil {
				t.Fatalf("round %d: %q after undoing a tie\nbase:\n%s\nlocal:\n%s\nremote:\n%s\nmerged:\n%s", round, uneven, base, local, remote, strings.Join(text, "\n"))
			}
		}
	}
}

// Whatever each side writes, and whichever one the conflicts are decided for,
// every line is what it is on the side it comes from: text, code or a tag.
func TestRandomLinesStayWhatTheyAre(t *testing.T) {
	blocks := []string{
		"甲\n乙\n丙", "```\n甲\n乙\n```", "> ```\n> 甲\n> 乙\n> ```", "- 甲\n  ```\n  乙\n  ```\n- 丙", "1. 甲\n   乙\n   丙\n2. 丁",
		"<details>\n\n甲\n\n乙\n\n</details>", "<div>\n甲\n乙\n</div>", "$$\n甲\n乙\n$$", "````md\n```\n甲\n> ```\n````",
	}
	others := []string{"```", "    ```", "  ```", "> ```", "x $$", "$$", "甲 </div> 乙", "甲 <!-- 乙", "-->", "<div>", "</details>", "- 甲", "2. 甲", "> 甲", "  甲", "甲", ""}
	around := [][2]string{{"```", "```"}, {"<div>", "</div>"}, {"<details>", "</details>"}, {"<!--", "-->"}, {"$$", "$$"}, {"<pre>", "</pre>"}, {"  ```", "  ```"}, {"> ```", "> ```"}}
	rng := rand.New(rand.NewSource(11))
	edit := func(lines []string) string {
		out := slices.Clone(lines)
		for range 1 + rng.Intn(3) {
			i := rng.Intn(len(out) + 1)
			j := min(len(out), i+rng.Intn(4))
			if rng.Intn(2) == 0 {
				pair := around[rng.Intn(len(around))]
				out = slices.Insert(slices.Insert(out, j, pair[1]), i, pair[0])
			} else {
				out = slices.Replace(out, i, min(j, i+1), others[rng.Intn(len(others))])
			}
		}
		return JoinLines(out, true)
	}
	for round := range 20000 {
		var base []string
		for range 1 + rng.Intn(3) {
			base = append(base, append(lines(blocks[rng.Intn(len(blocks))]), "")...)
		}
		s := NewSession(JoinLines(base, true), edit(base), edit(base))
		for side := range 2 {
			var read, merged [2]reader // of the sides, and of what comes out
			for _, ch := range s.Chunks {
				sides := [2][]string{ch.LeftLines, ch.RightLines}
				marks := [2][]mark{read[0].read(sides[0]), read[1].read(sides[1])}
				from := side
				if ch.Kind == ChunkLeftOnly || ch.Kind == ChunkRightOnly {
					from = map[ChunkKind]int{ChunkLeftOnly: 0, ChunkRightOnly: 1}[ch.Kind]
				}
				got := merged[side].read(sides[from])
				if !slices.Equal(got, marks[from]) && !(slices.Equal(sides[0], sides[1]) && slices.Equal(got, marks[1-from])) {
					t.Fatalf("round %d: %q has %v and not %v, base %q: %+v", round, sides[from], got, marks[from], base, s.Chunks)
				}
			}
		}
	}
}
