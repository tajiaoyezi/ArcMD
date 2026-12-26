// Command devicetest builds ArcMD from this checkout and opens it with
// settings, spaces, a Git remote and a cloud of its own, all in one folder on
// this computer, to try things by hand on a real machine.
//
//	go run ./tools/devicetest          build, make the test data if there is none, open
//	go run ./tools/devicetest -reset   put the test data back as it was first
//
// It ends when ArcMD ends.
package main

import (
	"context"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"net"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/plugin"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"golang.org/x/net/webdav"
)

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

type copyOf struct{ root string }

func (c copyOf) path(rel string) string { return filepath.Join(c.root, filepath.FromSlash(rel)) }

func (c copyOf) write(rel, text string) {
	must(os.MkdirAll(filepath.Dir(c.path(rel)), 0o755))
	must(os.WriteFile(c.path(rel), []byte(text), 0o644))
}

func (c copyOf) read(rel string) string {
	b, err := os.ReadFile(c.path(rel))
	must(err)
	return string(b)
}

func (c copyOf) swap(rel, old, new string) {
	text := c.read(rel)
	if !strings.Contains(text, old) {
		log.Fatalf("%s has no %q", rel, old)
	}
	c.write(rel, strings.Replace(text, old, new, 1))
}

func (c copyOf) add(rel, text string) { c.write(rel, c.read(rel)+text) }

func (c copyOf) commit(title, body, who, mail string, when time.Time) {
	repo, err := git.PlainOpen(c.root)
	must(err)
	wt, err := repo.Worktree()
	must(err)
	must(wt.AddWithOptions(&git.AddOptions{All: true}))
	if body != "" {
		title += "\n\n" + body
	}
	sig := &object.Signature{Name: who, Email: mail, When: when}
	_, err = wt.Commit(title, &git.CommitOptions{Author: sig, Committer: sig})
	must(err)
}

// picture draws a window with bars, in a color of its own.
func (c copyOf) picture(rel string, from, to color.RGBA, bars int) {
	const w, h = 1200, 720
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	mix := func(a, b uint8, t float64) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t) }
	for y := range h {
		for x := range w {
			t := (float64(x)/w + float64(y)/h) / 2
			img.Set(x, y, color.RGBA{mix(from.R, to.R, t), mix(from.G, to.G, t), mix(from.B, to.B, t), 255})
		}
	}
	box := func(x0, y0, x1, y1 int, c color.RGBA) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				img.Set(x, y, c)
			}
		}
	}
	box(180, 110, 1020, 610, color.RGBA{255, 255, 255, 255})
	box(180, 110, 400, 610, color.RGBA{238, 241, 246, 255})
	for i := range bars {
		box(440, 170+i*62, 440+520-i*70, 170+i*62+26, color.RGBA{mix(from.R, 255, .55), mix(from.G, 255, .55), mix(from.B, 255, .55), 255})
	}
	must(os.MkdirAll(filepath.Dir(c.path(rel)), 0o755))
	f, err := os.Create(c.path(rel))
	must(err)
	must(png.Encode(f, img))
	must(f.Close())
}

const (
	minutes = "日记/周会纪要.md"
	ideas   = "日记/灵感.md"
	reading = "日记/阅读笔记.md"
	roadmap = "Q4 产品路线图.md"
	check   = "发布清单.md"
	draft   = "旧版路线图草稿.md"
	shot    = "assets/首页截图.png"
	tasks   = "任务.db.md"
)

var docDemoKindsOld = `---
icon: 🌱
cover: gradient:dawn
goal: 1000
---

# 内容示例

| 任务 | 负责人 | 状态 | 截止 |
| --- | --- | --- | --- |
| 回归测试 | 林夏 | 进行中 | 12 月 18 日 |
| 旧版安装包 | 周远 | 未开始 | 12 月 20 日 |
| 写发布说明 | 周远 | 未开始 | 12 月 26 日 |

` + "```json" + `
{
  "channel": "beta",
  "rollout": 5,
}
` + "```" + `

![首页旧版截图](assets/首页-旧版.png)

$$
R = \frac{A}{N}
$$

` + "```mermaid" + `
flowchart LR
  A[测试] --> B[发布]
` + "```" + `

### 风险

灰度范围先定为 10%，出现严重问题立即停止。

> [!WARNING]
> 灰度期间每天看一次崩溃率，超过 1% 就暂停。

> 用户说启动快了很多，希望同步失败时能看到原因。
`

var docDemoKindsNew = strings.NewReplacer(
	"icon: 🌱", "icon: 🚀", "gradient:dawn", "gradient:sea", "goal: 1000", "goal: 2000",
	"进行中", "已完成",
	"| 旧版安装包 | 周远 | 未开始 | 12 月 20 日 |", "| 整理灰度名单 | 林夏 | 未开始 | 12 月 24 日 |",
	"\"rollout\": 5,", "\"rollout\": 10,\n  \"notify\": true,",
	"首页旧版截图](assets/首页-旧版.png", "首页新版截图](assets/首页-新版.png",
	"{N}", "{N - D}", "--> B[发布]", "--> C[灰度] --> B[发布]",
	"### 风险", "## 风险", "出现严重问题立即停止。", "**出现严重问题立即停止**。",
	"超过 1% 就暂停。", "超过 0.5% 就暂停，并在群里说明原因。",
	"看到原因。", "看到原因，也希望能一键重试，不用每次都去设置页里找。",
).Replace(docDemoKindsOld)

// A page of what is easy to draw or to type wrongly.
var showing = strings.NewReplacer("~~~", "```", "@", "`").Replace(`# 显示和输入

行内公式 $a^2+b^2=c^2$ 和文字在同一条线上，$\frac{1}{2}$ 也是，前后都有字。

中文English混排123数字，**粗体**、*斜体*、~~删除~~、@代码@，还有一个[链接](https://example.com)。

~~~go
func main() {
	if ok {
		fmt.Println("缩进是两个 tab")
	}
}
~~~

$$
\int_0^1 x^2\,dx = \frac{1}{3}
$$

- [ ] 第一件事
  - [ ] 里面的一件
- [x] 做完的事

| 左 | 中 | 右 |
| :-- | :-: | --: |
| 一 | 二 | 3 |
| 很长很长很长的一格文字，会换行 | 五 | 6 |

~~~mermaid
sequenceDiagram
  本机->>远端: 推送
  远端-->>本机: 完成
~~~
`)

// taskList is a database whose records are documents in the folder next to it,
// written by ArcMD's own store.
type taskList struct {
	c     copyOf
	store *database.Store
}

const (
	todo  = "未开始"
	doing = "进行中"
	done  = "已完成"
)

func newTaskList(c copyOf) taskList {
	db := database.NewDefault("任务", database.SourceConfig{Type: database.SourceFolder})
	title, status := db.Properties[0], db.Properties[1]
	title.Name = "任务"
	who := database.Property{ID: "prop_owner", Key: "owner", Name: "负责人", Type: database.PropSelect, Width: 120, Options: []database.SelectOption{
		{ID: "o_lin", Name: "林夏", Color: "blue"}, {ID: "o_zhou", Name: "周远", Color: "green"},
	}}
	db.Properties = []database.Property{title, who, status}
	for i := range db.Views {
		var shown []database.ViewProperty
		for _, p := range db.Properties {
			shown = append(shown, database.ViewProperty{PropertyID: p.ID, Visible: true, Width: p.Width})
		}
		db.Views[i].Properties = shown
	}
	return taskList{c, database.NewStore(c.root, tasks, db)}
}

func (l taskList) add(title, who, status string) *database.Record {
	rec, err := l.store.CreateRecord(title, map[string]database.Value{"prop_owner": database.TextValue(who), "prop_status": database.TextValue(status)}, "")
	must(err)
	return rec
}

// save writes the database's own file.
func (l taskList) save() {
	text, err := l.store.EncodeMarkdown(time.Now())
	must(err)
	l.c.write(tasks, text)
}

// hills draws hills by day or in the evening.
func (c copyOf) hills(rel string, evening bool) {
	sky, far, near := color.RGBA{0xC9, 0xD9, 0xE6, 255}, color.RGBA{0x8F, 0xA9, 0xBC, 255}, color.RGBA{0x6A, 0x87, 0x99, 255}
	sun, at := color.RGBA{0xF3, 0xE3, 0xB8, 255}, image.Pt(280, 180)
	if evening {
		sky, far, near = color.RGBA{0xF6, 0xC9, 0xA4, 255}, color.RGBA{0xB0, 0x6F, 0x7C, 255}, color.RGBA{0x5E, 0x47, 0x68, 255}
		sun, at = color.RGBA{0xFF, 0xF1, 0xD6, 255}, image.Pt(720, 252)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1000, 600))
	ridge := func(x int, tops ...int) int {
		step := 1000 / (len(tops) - 1)
		i := min(x/step, len(tops)-2)
		return tops[i] + (tops[i+1]-tops[i])*(x-i*step)/step
	}
	for x := range 1000 {
		for y := range 600 {
			c := sky
			if d := image.Pt(x, y).Sub(at); d.X*d.X+d.Y*d.Y < 68*68 {
				c = sun
			}
			if y > ridge(x, 450, 270, 420, 228, 330, 432) {
				c = far
			}
			if y > ridge(x, 504, 420, 492, 470, 456) {
				c = near
			}
			img.SetRGBA(x, y, c)
		}
	}
	must(os.MkdirAll(filepath.Dir(c.path(rel)), 0o755))
	f, err := os.Create(c.path(rel))
	must(err)
	must(png.Encode(f, img))
	must(f.Close())
}

// A document that this device and the cloud both changed since the last sync.
const (
	club    = "读书会安排.md"
	clubWas = "# 读书会安排\n\n每月第一个周六下午三点，在楼下的咖啡馆。\n\n## 这个月\n\n一起读《写作这回事》，每人带一段想讨论的文字。\n\n## 下个月\n\n还没有定。\n"
)

// seed makes the test data in dir: a space with a history, an empty repository
// as its remote, a second copy from which someone else has pushed, and a cloud
// that changed since the last sync.
func seed(dir, plugins string) {
	bare, other := filepath.Join(dir, "远端仓库.git"), copyOf{filepath.Join(dir, "另一台电脑")}
	me := copyOf{filepath.Join(dir, "home", "spaces", "工作笔记")}
	now := time.Now()
	at := func(ago, hour, minute int) time.Time {
		return time.Date(now.Year(), now.Month(), now.Day()-ago, hour, minute, 0, 0, time.Local)
	}
	// A time of today that has passed.
	early := func(back time.Duration) time.Time { return now.Add(-back) }

	must(os.MkdirAll(me.root, 0o755))
	repo, err := git.PlainInitWithOptions(me.root, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}})
	must(err)
	_, err = git.PlainInitWithOptions(bare, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.NewBranchReferenceName("main")}, Bare: true})
	must(err)
	_, err = repo.CreateRemote(&config.RemoteConfig{Name: "origin", URLs: []string{bare}})
	must(err)
	must(spacegit.EnsureGitignore(me.root))
	must(spacegit.SetAuthor(me.root, "林夏", "linxia@example.com"))
	mine := func(title, body string, when time.Time) { me.commit(title, body, "林夏", "linxia@example.com", when) }
	theirs := func(c copyOf, title, body string, when time.Time) {
		c.commit(title, body, "周远", "zhouyuan@example.com", when)
	}

	me.write("欢迎.md", "# 欢迎\n\n这个空间用来试版本控制。\n\n工具栏上的分支图标打开面板，面板可以放在右边或者下边。\n")
	me.write(ideas, "# 灵感\n\n- 封面用一张清晨的照片。\n- 把常见问题写成一页。\n")
	me.write(draft, "# 旧版路线图草稿\n\n先做移动端，再做桌面端。\n\n每个月发一个版本。\n")
	me.write(reading, "# 阅读笔记\n\n## 写作\n\n先写结论，再写原因。\n")
	mine("初始提交", "", at(8, 9, 30))
	me.write(roadmap, "# Q4 产品路线图\n\n## 目标\n\n桌面版在十月上线。\n\n## 灰度\n\n先覆盖一小部分用户。\n\n## 风险\n\n还没有列出来。\n")
	mine("新建 Q4 产品路线图", "", at(7, 16, 5))
	me.picture(shot, color.RGBA{120, 178, 204, 255}, color.RGBA{74, 120, 158, 255}, 4)
	me.write("首页.md", "# 首页\n\n![首页截图](assets/首页截图.png)\n\n新版首页在这里对照。\n")
	theirs(me, "放一张首页截图", "", at(4, 10, 20))
	list := newTaskList(me)
	for _, name := range []string{"下载页", "内测名单", "回归测试"} {
		list.add(name, map[bool]string{true: "周远", false: "林夏"}[name == "内测名单"], done)
	}
	guests := list.add("灰度名单", "林夏", todo)
	for _, name := range []string{"官网文案", "视频脚本"} {
		list.add(name, "周远", todo)
	}
	list.add("定价说明", "林夏", todo)
	list.save()
	theirs(me, "建一张任务表", "", at(4, 14, 5))
	me.write(minutes, "# 周会纪要\n\n## 本周进展\n\n桌面端完成了两轮回归测试，剩下 12 个问题。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。\n\n## 决定\n\n- 十月第三周开始灰度，先覆盖 10% 的用户。\n- 灰度期间暂停其他功能发布。\n\n## 待办\n\n- [ ] 补充升级失败时的回退步骤\n")
	me.add(ideas, "- 再试一种封面。\n")
	me.write("内容示例.md", docDemoKindsOld)
	me.hills("assets/首页-旧版.png", false)
	mine("第二周周会纪要", "", at(4, 17, 48))

	must(spacegit.CreateBranch(me.root, "checkpoint-2"))
	me.swap(minutes, "## 本周进展\n", "## 决定在前\n\n先说决定，再说进展。\n\n## 本周进展\n")
	mine("把决定放到最前面", "", at(2, 10, 5))
	me.swap(minutes, "先说决定，再说进展。", "决定写在最前面，一眼就能看到。")
	mine("试一种更短的开头", "", at(2, 10, 32))
	_, err = spacegit.SwitchBranch(me.root, "main")
	must(err)

	me.swap(roadmap, "先覆盖一小部分用户。", "先覆盖 10% 的用户，每天看一次崩溃率。\n\n超过 0.5% 就暂停。")
	theirs(me, "更新灰度范围", "和 @林夏 确认过：先开放 10%，两天没有严重问题再放大。", at(1, 15, 12))
	_, err = spacegit.Push(context.Background(), me.root, spacegit.RemoteConfig{Name: "origin"})
	must(err)

	// Someone else goes on from here, and pushes.
	_, err = git.PlainClone(other.root, false, &git.CloneOptions{URL: bare})
	must(err)
	must(spacegit.SetAuthor(other.root, "周远", "zhouyuan@example.com"))
	other.add("欢迎.md", "\n灰度期间怎么回退：先停下新版本，再发旧版本。\n")
	theirs(other, "写下灰度期间怎么回退", "", early(150*time.Minute))
	other.add(reading, "\n## 两条想法\n\n标题要能单独读懂。\n\n例子比定义更容易记住。\n")
	theirs(other, "补充两条想法", "", early(80*time.Minute))
	other.swap(minutes, "十月第三周开始灰度，先覆盖 10% 的用户。", "十月第四周开始灰度，只开放给报名的内测用户。")
	other.add(minutes, "- [ ] 整理灰度名单，发给周远\n")
	other.picture(shot, color.RGBA{233, 150, 122, 255}, color.RGBA{196, 92, 104, 255}, 5)
	theirs(other, "调整灰度时间，换一张截图", "", early(50*time.Minute))
	_, err = spacegit.Push(context.Background(), other.root, spacegit.RemoteConfig{Name: "origin"})
	must(err)

	me.swap(roadmap, "还没有列出来。", "安装包签名还没有通过审核，上线前预留三天处理。")
	mine("补充风险和签名进度", "", at(1, 16, 40))
	me.add(roadmap, "\n## 上线安排\n\n官网、更新日志和下载页当天一起发布。\n")
	mine("整理上线安排", "", at(1, 18, 5))
	me.picture(shot, color.RGBA{126, 196, 158, 255}, color.RGBA{54, 122, 108, 255}, 6)
	mine("换成新版首页截图", "", at(1, 18, 20))

	conf := filepath.Join(dir, "home", "config")
	must(os.MkdirAll(conf, 0o755))
	st := &space.State{Version: space.CurrentVersion}
	sp := st.Add("工作笔记", me.root)
	sp.SetIcon("🌱", "")
	theme := space.NewTheme(0)
	theme.Colors, theme.Appearance = []string{"#6CBAD9"}, space.AppearanceAuto
	sp.SetTheme(theme)
	sp.LastOpen = minutes
	// A space without Git, to turn it on in.
	plain := copyOf{filepath.Join(dir, "home", "spaces", "读书笔记")}
	plain.write("书单.md", "# 书单\n\n- [x] 写作这回事\n- [ ] 设计中的设计\n- [ ] 思考，快与慢\n")
	plain.write("摘录/写作.md", "# 写作\n\n> 先写结论，再写原因。\n\n短句子更容易读懂。\n")
	books := st.Add("读书笔记", plain.root)
	books.SetIcon("📚", "")
	theme = space.NewTheme(1)
	theme.Colors, theme.Appearance = []string{"#E0A86B"}, space.AppearanceAuto
	books.SetTheme(theme)
	books.LastOpen = club
	plain.write(club, clubWas)
	// A space the sync does not take.
	trips := copyOf{filepath.Join(dir, "home", "spaces", "旅行计划")}
	trips.write("清单.md", "# 清单\n\n- [ ] 订酒店\n- [ ] 查签证\n")
	away := st.Add("旅行计划", trips.root)
	away.SetIcon("🧭", "")
	theme = space.NewTheme(2)
	theme.Colors, theme.Appearance = []string{"#8FB88A"}, space.AppearanceAuto
	away.SetTheme(theme)
	away.LastOpen = "清单.md"

	// Documents that point at each other and at a picture, to move and rename.
	files := copyOf{filepath.Join(dir, "home", "spaces", "整理文件")}
	files.hills("assets/山.png", false)
	files.write("目录.md", "# 目录\n\n- [[甲]]\n- [[乙|第二篇]]\n- [普通链接](资料/甲.md)\n\n![山](assets/山.png)\n")
	files.write("资料/甲.md", "# 甲\n\n回到 [[目录]]，再看 [[乙]]。\n\n![山](../assets/山.png)\n")
	files.write("资料/乙.md", "# 乙\n\n[甲](甲.md) 在同一个文件夹里。 #整理\n")
	files.write("显示和输入.md", showing)
	tidy := st.Add("整理文件", files.root)
	tidy.SetIcon("🗂️", "")
	theme = space.NewTheme(3)
	theme.Colors, theme.Appearance = []string{"#9C8FD6"}, space.AppearanceAuto
	tidy.SetTheme(theme)
	tidy.LastOpen = "目录.md"

	cloud := newCloud(dir, conf, plugins, sp, books)
	serve(dir)
	cloud.sync()
	cloud.wasSynced(early(155 * time.Minute))

	// Not committed yet.
	me.swap(minutes, "完成了两轮回归测试，剩下 12 个问题。", "完成了四轮回归测试，剩下 5 个问题，都不影响上线。")
	me.swap(minutes, "- 十月第三周开始灰度，先覆盖 10% 的用户。\n- 灰度期间暂停其他功能发布。", "- 十月第三周开始灰度，先覆盖 5% 的用户。\n- 每天下午五点在群里同步一次数据。")
	me.add(minutes, "- [ ] 整理灰度名单，周三前发出\n")
	me.add(ideas, "- 周末去看展。\n- 把封面画完。\n")
	me.write("内容示例.md", docDemoKindsNew)
	_, err = list.store.SetCell(guests.ID, "prop_status", database.TextValue(doing))
	must(err)
	must(list.store.FlushRecord(guests.ID))
	list.add("发布说明", "周远", todo)
	list.save()
	me.hills("assets/首页-新版.png", true)
	must(os.Remove(me.path(draft)))
	me.write(check, "# 发布清单\n\n- [ ] 安装包签名\n- [ ] 更新日志\n- [ ] 下载页\n- [ ] 官网公告\n")
	for rel, back := range map[string]time.Duration{
		minutes: 10 * time.Minute, "内容示例.md": 25 * time.Minute, "assets/首页-新版.png": 26 * time.Minute,
		tasks: 40 * time.Minute, "任务/灰度名单.md": 41 * time.Minute, "任务/发布说明.md": 42 * time.Minute,
		ideas: 3 * time.Hour, check: 5 * time.Hour,
	} {
		when := early(back)
		must(os.Chtimes(me.path(rel), when, when))
	}

	// Changed here and by another device since: in two places both, in others
	// only one of them.
	me.swap(roadmap, "官网、更新日志和下载页当天一起发布。", "10 月 20 日上线桌面版，官网、更新日志和下载页当天一起发布。")
	me.swap(roadmap, "上线前预留三天处理。", "上线前预留三天处理，由林夏跟进。")
	far := cloud.of(sp)
	far.swap(roadmap, "官网、更新日志和下载页当天一起发布。", "10 月 25 日上线桌面版，下载页提前一天更新。")
	far.swap(roadmap, "上线前预留三天处理。", "周五前会有结果。")
	far.swap(roadmap, "桌面版在十月上线。", "桌面版在十月上线，日活到一万二。")
	far.add(reading, "\n## 从手机上记的\n\n读完一章就写三句话。\n")
	must(os.Chtimes(me.path(roadmap), early(18*time.Minute), early(18*time.Minute)))
	plain.write(club, strings.NewReplacer("周六下午三点", "周日下午三点", "还没有定。", "先投票，再决定读哪一本。").Replace(clubWas))
	cloud.of(books).write(club, strings.NewReplacer("周六下午三点，在楼下的咖啡馆", "周六上午十点，在图书馆", "想讨论的文字。", "想讨论的文字，提前两天发到群里。").Replace(clubWas))
	plain.add("书单.md", "- [ ] 你当像鸟飞往你的山\n")
	plain.write("摘录/阅读.md", "# 阅读\n\n> 读得慢一点，记得牢一点。\n")
	for rel, back := range map[string]time.Duration{club: 40 * time.Minute, "书单.md": 70 * time.Minute, "摘录/阅读.md": 65 * time.Minute} {
		must(os.Chtimes(plain.path(rel), early(back), early(back)))
	}
	must(st.SetActive(sp.ID))
	must(space.NewStore(filepath.Join(conf, "spaces.json")).Save(st))
	store := prefs.Store{Path: filepath.Join(conf, "prefs.json")}
	p, err := store.Load() // none yet are the defaults
	must(err)
	p.TourSeen = true
	p.CloseBehavior = prefs.CloseBehaviorQuit // closing the window ends the trial and its server
	must(store.Save(p))
}

// cloud is the real plugin with a server on this machine: a folder.
type cloud struct {
	dir, conf string
	spaces    []*space.Space
	plugin    *plugin.Installed
}

const (
	pluginID = "dev.arcmd.cloud-sync"
	address  = "127.0.0.1:47625"
	gitHost  = "127.0.0.1:47626"
	market   = "https://github.com/Ciao1019/arcmd-plugins/releases/download/catalog/index.json"
)

// installed is the sync plugin in a folder of plugins, or nil.
func installed(dir string) *plugin.Installed {
	all, _, err := plugin.NewManager(dir).Scan()
	must(err)
	for _, p := range all {
		if p.Manifest.ID == pluginID {
			return p
		}
	}
	return nil
}

// fetchPlugin keeps the sync plugin of the market in dir.
func fetchPlugin(dir string) {
	if installed(dir) != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	index, err := plugin.FetchIndex(ctx, http.DefaultClient, market)
	must(err)
	for _, l := range index.Plugins {
		if l.ID == pluginID {
			_, err = plugin.NewManager(dir).Install(ctx, http.DefaultClient, l)
			must(err)
			return
		}
	}
	log.Fatal("the market has no sync plugin")
}

var serving bool

// serve makes the cloud's folder a WebDAV server and the remote repository a
// Git server with a login, which only this computer reaches.
func serve(dir string) {
	if serving {
		return
	}
	serving = true
	at := func(address string, h http.Handler) {
		l, err := net.Listen("tcp", address)
		must(err)
		go func() { log.Println(http.Serve(l, rough(dir, h))) }()
	}
	at(address, &webdav.Handler{Prefix: "/dav", FileSystem: webdav.Dir(filepath.Join(dir, "云端")), LockSystem: webdav.NewMemLS()})
	at(gitHost, gitServer(filepath.Join(dir, "远端仓库.git")))
}

// rough answers like a bad connection: as many seconds late as the file 慢速
// in dir says, and not at all while there is a file 断开.
func rough(dir string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if text, err := os.ReadFile(filepath.Join(dir, "慢速")); err == nil {
			late, _ := strconv.Atoi(strings.TrimSpace(string(text)))
			select {
			case <-time.After(time.Duration(late) * time.Second):
			case <-r.Context().Done():
				return
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "断开")); err == nil {
			panic(http.ErrAbortHandler)
		}
		next.ServeHTTP(w, r)
	})
}

// gitServer is Git's own server for repo, at /notes.git. The login is made up
// and opens nothing else.
func gitServer(repo string) http.Handler {
	at, err := exec.Command("git", "--exec-path").Output()
	must(err)
	program := filepath.Join(strings.TrimSpace(string(at)), "git-http-backend")
	if runtime.GOOS == "windows" {
		program += ".exe"
	}
	serve := &cgi.Handler{Path: program, Root: "/notes.git", Env: []string{"GIT_PROJECT_ROOT=" + repo, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=linxia"}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if user, token, _ := r.BasicAuth(); user != "linxia" || token != "test-token" {
			w.Header().Set("WWW-Authenticate", `Basic realm="notes"`)
			http.Error(w, "log in first", http.StatusUnauthorized)
			return
		}
		serve.ServeHTTP(w, r)
	})
}

func newCloud(dir, conf, plugins string, spaces ...*space.Space) *cloud {
	c := &cloud{dir: filepath.Join(dir, "云端"), conf: conf, spaces: spaces}
	must(os.MkdirAll(c.dir, 0o755))
	must(os.CopyFS(filepath.Join(conf, "plugins"), os.DirFS(plugins)))
	c.plugin = installed(filepath.Join(conf, "plugins"))
	var ids []any
	for _, sp := range spaces {
		ids = append(ids, sp.ID)
	}
	must(c.settings().Save(c.plugin.Manifest, map[string]any{
		"provider": "webdav", "webdavURL": "http://" + address + "/dav/", "webdavUsername": "linxia", "webdavRoot": "ArcMD",
		"spaces": ids, "autoSync": false, "syncOnSave": false,
	}))
	return c
}

func (c *cloud) settings() *plugin.ConfigStore {
	return &plugin.ConfigStore{Dir: filepath.Join(c.conf, "plugins-data")}
}

// of is the folder of a space as another device would see it.
func (c *cloud) of(sp *space.Space) copyOf { return copyOf{filepath.Join(c.dir, "ArcMD", sp.Name)} }

func (c *cloud) sync() {
	host, err := plugin.NewWASMHost(context.Background(), plugin.HostConfig{
		DataDir: filepath.Join(c.conf, "plugins-data"), Config: c.settings(), Secrets: prefs.Secrets{Dir: filepath.Join(c.conf, "credentials")},
		Spaces: plugin.SpaceServiceFromContext,
	})
	must(err)
	defer host.Close()
	runs, err := host.Start(context.Background(), c.plugin)
	must(err)
	var folders []plugin.SpaceSnapshot
	for _, sp := range c.spaces {
		folders = append(folders, plugin.SpaceSnapshot{ID: sp.ID, Name: sp.Name, Root: sp.Root})
	}
	service := plugin.NewFolderSpaces(folders, nil, func(_, _, root, rel string) error { return os.Remove(filepath.Join(root, rel)) })
	resp, err := runs.Invoke(plugin.WithSpaceService(context.Background(), service), plugin.Request{Command: "sync-now"})
	must(err)
	fmt.Println(resp.Toast)
}

// wasSynced sets the time of the last sync.
func (c *cloud) wasSynced(at time.Time) {
	files, err := filepath.Glob(filepath.Join(c.conf, "plugins-data", pluginID, "state", "baseline_*"))
	must(err)
	if len(files) != len(c.spaces) {
		log.Fatalf("%d spaces were synced", len(files))
	}
	for _, f := range files {
		must(os.Chtimes(f, at, at))
	}
}

const appName = "ArcMD Test"

// build makes the test app from this checkout and returns its program. On
// macOS it is an app of its own, apart from an ArcMD that is installed.
func build(dir string) string {
	exe := filepath.Join(dir, "ArcMD Test.exe")
	flags := "-s -w -H=windowsgui"
	if runtime.GOOS != "windows" {
		exe, flags = filepath.Join(dir, "arcmd-test"), "-s -w"
	}
	bundle := filepath.Join(dir, appName+".app")
	if runtime.GOOS == "darwin" {
		contents := filepath.Join(bundle, "Contents")
		exe = filepath.Join(contents, "MacOS", appName)
		must(os.MkdirAll(filepath.Join(contents, "Resources"), 0o755))
		icon, err := os.ReadFile("resources/icon.icns")
		must(err)
		must(os.WriteFile(filepath.Join(contents, "Resources", "icon.icns"), icon, 0o644))
		must(os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(infoPlist), 0o644))
	}
	run := func(name string, args ...string) {
		cmd := exec.Command(name, args...)
		cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		must(cmd.Run())
	}
	run("go", "build", "-trimpath", "-ldflags", flags, "-o", exe, "./cmd/arcmd")
	if runtime.GOOS == "darwin" {
		run("codesign", "--force", "--sign", "-", bundle)
	}
	return exe
}

const infoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleName</key><string>` + appName + `</string>
	<key>CFBundleDisplayName</key><string>` + appName + `</string>
	<key>CFBundleIdentifier</key><string>com.cizai.arcmd.devicetest</string>
	<key>CFBundleExecutable</key><string>` + appName + `</string>
	<key>CFBundleIconFile</key><string>icon.icns</string>
	<key>CFBundlePackageType</key><string>APPL</string>
	<key>CFBundleInfoDictionaryVersion</key><string>6.0</string>
	<key>CFBundleVersion</key><string>0.0.1</string>
	<key>CFBundleShortVersionString</key><string>0.0.1</string>
	<key>CFBundleDevelopmentRegion</key><string>zh-Hans</string>
	<key>CFBundleLocalizations</key><array><string>zh-Hans</string><string>zh-Hant</string><string>en</string></array>
	<key>NSPrincipalClass</key><string>NSApplication</string>
	<key>NSHighResolutionCapable</key><true/>
	<key>NSSupportsAutomaticGraphicsSwitching</key><true/>
</dict>
</plist>
`

func main() {
	home, err := os.UserHomeDir()
	must(err)
	at := flag.String("dir", filepath.Join(home, "arcmd-device-test"), "the folder of the test app and its data")
	reset := flag.Bool("reset", false, "put the test data back as it was first")
	flag.Parse()
	dir, err := filepath.Abs(*at)
	must(err)
	// The mark tells a folder this command made from any other, and is empty
	// until the folder is finished.
	data, mark := filepath.Join(dir, "data"), filepath.Join(dir, "data", "made-by-devicetest")
	must(os.MkdirAll(filepath.Join(dir, "run"), 0o700))
	exe := build(dir)
	fmt.Println("built", exe)
	state, err := os.ReadFile(mark)
	if entries, _ := os.ReadDir(data); err != nil && len(entries) > 0 {
		log.Fatalf("%s holds files that are not this command's", data)
	}
	if *reset || len(state) == 0 {
		must(os.RemoveAll(data))
		fetchPlugin(filepath.Join(dir, "plugins"))
		must(os.MkdirAll(data, 0o755))
		must(os.WriteFile(mark, nil, 0o644))
		seed(data, filepath.Join(dir, "plugins"))
		must(os.WriteFile(mark, []byte("done\n"), 0o644))
		fmt.Println("made", data)
	}
	serve(data)
	app := exec.Command(exe)
	app.Env = append(os.Environ(), "ARCMD_HOME="+filepath.Join(data, "home"))
	if runtime.GOOS == "windows" {
		// Another ArcMD that is open would take the window otherwise.
		app.Env = append(app.Env, "XDG_RUNTIME_DIR="+filepath.Join(dir, "run"))
	}
	app.Stdout, app.Stderr = os.Stdout, os.Stderr
	fmt.Println("open; close ArcMD to end")
	must(app.Run())
}
