package merge

import (
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// merged is what a merge makes, or "" where somebody has to decide.
func merged(base, local, remote string) string {
	s := NewSession(base, local, remote)
	s.ApplyNonConflicting()
	if s.UnresolvedConflicts() > 0 {
		return ""
	}
	return s.ResultText()
}

// bothWays merges the two sides, and the other way round, and checks the result.
func bothWays(t *testing.T, base, a, b, want string) {
	t.Helper()
	for _, sides := range [][2]string{{a, b}, {b, a}} {
		if got := merged(base, sides[0], sides[1]); got != want {
			t.Errorf("merge of\n%s\nand\n%s\nis\n%s\nwant\n%s", sides[0], sides[1], got, want)
		}
	}
}

// A section that was copied from another one has the same lines. What the other
// side changed in the first of them is not changed in the copy.
func TestChangesStayInTheSectionThatWasCopied(t *testing.T) {
	t.Run("text", func(t *testing.T) {
		base := "# 会议\n\n地点：302\n\n## 第一次\n\n参加：周远、林晓。\n\n结论：待定。\n"
		copied := "# 会议\n\n地点：405\n\n## 第一次\n\n参加：周远、林晓。\n\n结论：待定。\n\n## 第二次\n\n参加：周远、林晓。\n\n结论：待定。\n"
		bothWays(t, base, copied, strings.Replace(base, "302", "303", 1), "") // both changed the place
		bothWays(t, base, copied, strings.Replace(base, "林晓", "陈一", 1), strings.Replace(copied, "林晓", "陈一", 1))
	})
	const tasks = "- [ ] 写周报\n- [ ] 回邮件\n- [ ] 跑步\n"
	for name, titles := range map[string][2]string{"headings": {"## 周一\n\n", "## 周二\n\n"}, "bold lines": {"**周一**\n\n", "**周二**\n\n"}, "names": {"周一：\n\n", "周二：\n\n"}} {
		base := "# 工作日志\n\n" + titles[0] + tasks
		copied := "# 十一月工作日志\n\n" + titles[0] + tasks + "\n" + titles[1] + tasks
		for change, lines := range map[string][3]string{
			"checked": {"- [ ] 写周报\n", "- [x] 写周报\n"},
			"deleted": {"- [ ] 回邮件\n", ""},
			"added":   {"- [ ] 回邮件\n", "- [ ] 回邮件\n- [ ] 买菜\n"},
			// Right above the copy, which is the same place.
			"changed at the end": {"- [ ] 跑步\n", "- [ ] 跑步 5 公里\n", "asked"},
			"added at the end":   {"- [ ] 跑步\n", "- [ ] 跑步\n- [ ] 买菜\n", "asked"},
		} {
			t.Run(name+", "+change, func(t *testing.T) {
				want := strings.Replace(copied, lines[0], lines[1], 1)
				if lines[2] != "" {
					want = ""
				}
				bothWays(t, base, copied, strings.Replace(base, lines[0], lines[1], 1), want)
			})
		}
	}
}

// What both sides do in one place is asked about whatever else they changed
// above it or below it.
func TestOnePlaceIsAskedAboutWhateverIsAroundIt(t *testing.T) {
	const above, below = "早上开会。\n\n下午写代码。\n\n", "\n\n收尾的话。\n\n最后一段。\n"
	for name, c := range map[string][3]string{
		"a paragraph and a section":            {"## 一月\n\n发布。\n\n## 三月", "## 一月\n\n发布。\n\n晚上跑步。\n\n## 三月", "## 一月\n\n发布。\n\n## 二月\n\n出差。\n\n## 三月"},
		"section deleted, more written in it":  {"## 一月\n\n发布。\n\n## 二月\n\n整理名单。\n\n## 三月", "## 一月\n\n发布。\n\n## 三月", "## 一月\n\n发布。\n\n## 二月\n\n整理名单。\n\n发给周远。\n\n## 三月"},
		"section deleted, item added":          {"## 一月\n\n- 发布\n\n## 二月\n\n- 整理名单\n\n## 三月", "## 一月\n\n- 发布\n\n## 三月", "## 一月\n\n- 发布\n\n## 二月\n\n- 整理名单\n- 发给周远\n\n## 三月"},
		"item with text deleted, more written": {"1. 安装\n2. 配置\n\n   改 config。\n\n## 三月", "1. 安装\n\n## 三月", "1. 安装\n2. 配置\n\n   改 config。\n\n   再重启。\n\n## 三月"},
		"two paragraphs":                       {"甲。\n\n乙。", "甲。\n\n本机写的。\n\n乙。", "甲。\n\n远端写的。\n\n乙。"},
	} {
		for around := range 16 {
			side := func(k int, body string) string {
				a, b := above, below
				if k > 0 && around>>(2*(k-1))&1 == 1 {
					a = strings.Replace(a, "早上开会", "早上开"+[]string{"", "评审", "启动"}[k]+"会", 1)
				}
				if k > 0 && around>>(2*(k-1))&2 == 2 {
					b = strings.Replace(b, "最后一段", "最后"+[]string{"", "第一", "第二"}[k]+"段", 1)
				}
				return a + body + b
			}
			at := false
			for _, ch := range NewSession(side(0, c[0]), side(1, c[1]), side(2, c[2])).Chunks {
				all := strings.Join(slices.Concat(ch.LeftLines, ch.RightLines), "\n")
				at = at || ch.Kind == ChunkConflict && !strings.Contains(all, "早上开") && !strings.Contains(all, "最后")
			}
			if !at {
				t.Errorf("%s, with changes around it (%04b): nobody is asked", name, around)
			}
		}
	}
}

// What one side wrote into an item that the other side deleted would belong to
// the item above it, or be code.
func TestTextOfADeletedItemIsAskedAbout(t *testing.T) {
	base := "1. 安装\n2. 配置\n\n   改 config。\n\n## 其他\n"
	bothWays(t, base, "1. 安装\n\n## 其他\n", strings.Replace(base, "config。\n", "config。\n\n   再重启。\n", 1), "")
	base = "- 甲\n- 乙\n  - 丙\n    - 丁\n\n      丁的说明。\n\n后记\n"
	bothWays(t, base, "- 甲\n\n后记\n", strings.Replace(base, "说明。\n", "说明。\n\n      再补一句。\n", 1), "")
	// An item that is still there keeps what the other side wrote into it.
	base = "1. 安装\n2. 配置\n\n   改 config。\n3. 运行\n"
	more := strings.Replace(base, "config。\n", "config。\n\n   再重启。\n", 1)
	bothWays(t, base, strings.Replace(base, "1. 安装", "1. 下载并安装", 1), more, strings.Replace(more, "1. 安装", "1. 下载并安装", 1))
}

// Many items like that take no longer than others.
func TestTextOfManyDeletedItems(t *testing.T) {
	var base, without, more strings.Builder
	for i := range 4000 {
		item := fmt.Sprintf("- item %d\n\n  what it is about, %d\n\n", i, i)
		base.WriteString(item)
		more.WriteString(item)
		if i%8 == 4 {
			fmt.Fprintf(&more, "  and more about %d\n\n", i)
		} else {
			without.WriteString(item)
		}
	}
	start := time.Now()
	s := NewSession(base.String(), without.String(), more.String())
	if n := s.UnresolvedConflicts(); n != 500 {
		t.Errorf("%d questions", n)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("it took %v", took)
	}
}

// A line that both sides moved, each to another place, would be there twice.
func TestWhatBothSidesMovedIsAskedAbout(t *testing.T) {
	list := func(today, tomorrow, others string) string {
		return "## 今天\n\n- 写周报\n" + today + "- 回邮件\n\n## 明天\n\n- 买菜\n" + tomorrow + "- 看牙医\n\n## 已委托\n\n- 设计稿\n" + others + "- 报销\n"
	}
	const item = "- 订会议室\n"
	bothWays(t, list(item, "", ""), list("", item, ""), list("", "", item), "")
	bothWays(t, list(item, "", ""), list("", item, ""), list("", item, ""), list("", item, "")) // to the same place
	bothWays(t, list(item, "", ""), list("", item, ""), list(item, "", ""), list("", item, "")) // only one of them
}

// Sections whose lines other sections have too, in which each side changes,
// adds, deletes and copies something: what is done to a section stays in it.
func TestSectionsAtRandom(t *testing.T) {
	type sec struct {
		name  string
		items []string
	}
	write := func(secs []sec, loose bool) string {
		b := "# 日志\n\n"
		for _, s := range secs {
			b += "## " + s.name + "\n\n"
			for i, it := range s.items {
				b += it + "\n"
				if last := i == len(s.items)-1; loose || last || !strings.HasPrefix(it, "- ") || !strings.HasPrefix(s.items[i+1], "- ") {
					b += "\n"
				}
			}
		}
		return strings.TrimRight(b, "\n") + "\n"
	}
	read := func(text string) map[string]map[string]int {
		out := map[string]map[string]int{}
		for _, part := range strings.Split("\n"+text, "\n## ")[1:] {
			name, body, _ := strings.Cut(part, "\n")
			if out[name] == nil {
				out[name] = map[string]int{}
			}
			for _, l := range strings.Split(body, "\n") {
				if strings.TrimSpace(l) != "" {
					out[name][l]++
				}
			}
		}
		return out
	}
	words := []string{"- [ ] 跑步", "- [ ] 读书", "- [ ] 写周报", "- [ ] 回邮件", "无", "同上。", "今天没有进展。", "```\nmake test\n```", "$$\nE = mc^2\n$$", "| 项 | 值 |\n| --- | --- |\n| 体重 | 60 |", "> [!NOTE]\n> 待补充", "- 早饭：粥", "- 早饭：面"}
	fails, clean := 0, 0
	for seed := range int64(6000) {
		rng := rand.New(rand.NewSource(seed))
		n := 0
		section := func() sec {
			n++
			s := sec{name: fmt.Sprintf("第%d天", n)}
			for _, i := range rng.Perm(len(words))[:1+rng.Intn(4)] {
				s.items = append(s.items, words[i])
			}
			return s
		}
		var base []sec
		for range 2 + rng.Intn(4) {
			base = append(base, section())
		}
		edit := func(who string) (out []sec, renamed bool) {
			for _, s := range base {
				out = append(out, sec{s.name, slices.Clone(s.items)})
			}
			added, deleted := false, false
			for range 1 + rng.Intn(3) {
				k := rng.Intn(len(out))
				s := &out[k]
				switch rng.Intn(6) {
				case 0, 1:
					if len(s.items) > 0 {
						i := rng.Intn(len(s.items))
						text := strings.TrimLeft(s.items[i], "`$|>- [!NOTE]\n")
						s.items[i] = strings.TrimSuffix(s.items[i], text) + who + strconv.Itoa(rng.Intn(100)) + text
					}
				case 2:
					if len(s.items) > 1 {
						i := rng.Intn(len(s.items))
						s.items = slices.Delete(s.items, i, i+1)
					}
				case 3:
					if v := words[rng.Intn(len(words))]; !slices.Contains(s.items, v) {
						s.items = slices.Insert(s.items, rng.Intn(len(s.items)+1), v)
					}
				case 4:
					if len(out) > 1 {
						out, deleted = slices.Delete(out, k, k+1), true
					}
				case 5:
					c := section()
					if rng.Intn(2) == 0 {
						c.items = slices.Clone(s.items)
					}
					out, added = slices.Insert(out, k+1, c), true
				}
			}
			return out, added && deleted // or as good as that
		}
		local, renamed := edit("L")
		remote, too := edit("R")
		if renamed || too {
			continue
		}
		loose := rng.Intn(2) == 0
		texts := [3]string{write(base, loose), write(local, loose), write(remote, loose)}
		text := merged(texts[0], texts[1], texts[2])
		if text == "" {
			continue
		}
		clean++
		was, l, r, got := read(texts[0]), read(texts[1]), read(texts[2]), read(text)
		wrong := ""
		for _, side := range []map[string]map[string]int{l, r} {
			for name := range side {
				kept := l[name] != nil && r[name] != nil
				if (was[name] == nil || kept) && got[name] == nil {
					wrong = "without " + name
				}
			}
		}
		for name, lines := range got {
			for _, of := range []map[string]int{was[name], l[name], r[name], lines} {
				for line := range of {
					want := l[name][line] + r[name][line] - was[name][line]
					if one := l[name][line]; one == r[name][line] && lines[line] == one {
						want = one
					}
					if lines[line] != want {
						wrong = fmt.Sprintf("%s has %q %d times, not %d", name, line, lines[line], want)
					}
				}
			}
		}
		if wrong != "" {
			if fails++; fails < 4 {
				t.Logf("seed %d: %s\n--- base\n%s--- local\n%s--- remote\n%s--- merged\n%s", seed, wrong, texts[0], texts[1], texts[2], text)
			}
		}
	}
	// A few of them could be read either way: a line that one side deleted, and
	// put into another section of the same lines.
	if clean < 2000 || fails*500 > clean {
		t.Errorf("%d of %d merges have something in the wrong section", fails, clean)
	}
}

// A section took the place of another one. Lines that it shares with the one
// above, and with the one that is gone, do not make it either of them.
func TestSectionInThePlaceOfAnotherOne(t *testing.T) {
	const who = "参加：周远、林晓。\n\n"
	old := "## 十一月八日\n\n" + who + "讨论了灰度范围，先给内部用户，再给一成的外部用户。客服那边准备好常见问题。\n\n"
	written := "## 十一月十五日\n\n" + who + "测试机不够，陈一去借两台，周五以前要还回去。下次改到二楼开。\n\n"
	text := func(section, room string) string {
		return "# 周会\n\n## 十一月一日\n\n" + who + "结论：下周发布。\n\n" + section + "## 附录\n\n地点：" + room + "\n"
	}
	bothWays(t, text(old, "302"), text(written, "302"), text(old, "303"), text(written, "303"))
}

// A title is put into a section, and the other side changes what comes below it.
// It is no copy of the first half that a paragraph there is worded like one here.
func TestTitleInsideASection(t *testing.T) {
	text := func(title, last string) string {
		return "## 常见问题\n\n问：怎样登录？\n\n答：点右上角。\n\n" + title + "问：怎样退出？\n\n答：点头像。\n\n" + last + "\n"
	}
	bothWays(t, text("", "其他问题发邮件。"), text("## 退出\n\n", "其他问题发邮件。"), text("", "其他问题打电话。"), text("## 退出\n\n", "其他问题打电话。"))
	bothWays(t, text("", "其他问题发邮件。"), text("## 退出\n\n", "其他问题发邮件。"), strings.Replace(text("", "其他问题发邮件。"), "怎样退出？", "怎样退出系统？", 1),
		strings.Replace(text("## 退出\n\n", "其他问题发邮件。"), "怎样退出？", "怎样退出系统？", 1))
}

// A title in the middle of a long text was compared with every paragraph, which
// took more than four seconds.
func TestTitleInALongText(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	var paragraphs []string
	for range 3000 {
		var b strings.Builder
		for range 60 {
			b.WriteRune(rune(0x4e00 + rng.Intn(3000)))
		}
		paragraphs = append(paragraphs, b.String())
	}
	text := func(title, end string) string {
		return strings.Join(paragraphs[:1500], "\n\n") + "\n\n" + title + strings.Join(paragraphs[1500:], "\n\n") + end + "\n"
	}
	start := time.Now()
	if got := merged(text("", ""), text("## 第二章\n\n", ""), text("", "改。")); got != text("## 第二章\n\n", "改。") {
		t.Error("the merge is not both changes")
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("it took %v", took)
	}
}

// What one side writes below a paragraph does not come under what the other side
// writes there, unless the user says so.
func TestAddedTextStaysBelowWhatItFollowed(t *testing.T) {
	for name, c := range map[string][3]string{
		"a title in the place of the paragraph": {
			"## 甲节\n\n甲一。\n\n甲二。\n\n## 丙节\n\n丙一。\n",
			"## 甲节\n\n甲一。\n\n甲二。\n\n甲三新写的。\n\n## 丙节\n\n丙一。\n",
			"## 甲节\n\n甲一。\n\n## 乙节\n\n乙一写在这里。\n\n## 丙节\n\n丙一。\n",
		},
		"only a title": {
			"## 甲节\n\n甲一。\n\n甲二。\n\n## 丙节\n\n丙一。\n",
			"## 甲节\n\n甲一。\n\n甲二。\n\n甲三新写的。\n\n## 丙节\n\n丙一。\n",
			"## 甲节\n\n甲一。\n\n## 乙节\n\n## 丙节\n\n丙一。\n",
		},
		"a new item below the item": {
			"- 甲说的事情\n\n- 乙说的事情\n",
			"- 甲说的事情\n\n  甲的说明。\n\n- 乙说的事情\n",
			"- 甲说的事情改了\n\n- 新加的一项\n\n- 乙说的事情\n",
		},
		"a new item above one that goes into the item": {
			"- 开会\n\n- 证书过期\n\n- 准备问题\n",
			"- 开会改了\n\n- 新加的一项\n\n- 证书过期\n\n- 准备问题\n",
			"- 开会\n\n  - 准备问题\n",
		},
		"the item goes into the one above": {
			"- 讨论范围\n- 证书过期\n\n结尾。\n",
			"- 讨论范围改了\n  - 证书过期\n\n结尾。\n",
			"- 讨论范围\n- 证书过期\n\n  找周远要新的。\n\n结尾。\n",
		},
		"another item in the place of the item": {
			"- 周远去问供应商\n\n- 排序不对\n",
			"- 周远去问供应商\n\n  - 先问价格\n\n- 排序不对\n",
			"- 首页图片重画\n\n- 排序不对\n",
		},
	} {
		t.Run(name, func(t *testing.T) { bothWays(t, c[0], c[1], c[2], "") })
	}
	// The item is still the same one.
	bothWays(t, "- 周远去问供应商\n\n- 排序不对\n", "- 周远去问供应商\n\n  - 先问价格\n\n- 排序不对\n", "- 林晓去问供应商\n\n- 排序不对\n", "- 林晓去问供应商\n\n  - 先问价格\n\n- 排序不对\n")
}
