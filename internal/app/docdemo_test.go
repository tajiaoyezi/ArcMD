package app

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
)

// The documents of the design of the pages that show changes, each as it was
// committed and as it is.

const docDemoKinds = "内容示例.md"

var docDemoMinutesOld = `# 周会纪要

## 本周进展

桌面端完成了两轮回归测试，剩下 12 个问题。周四前把安装包发给内测用户，收集启动速度和同步稳定性的反馈。

## 决定

- 十月第三周开始灰度，先覆盖 10% 的用户。
- 灰度期间暂停其他功能发布。

## 下周安排

- 周一：冻结功能，只收修复。
- 周二：走一遍升级和回退。
- 周三：确认灰度名单。
- 周四：发内测安装包。
- 周五：看崩溃率和反馈数量。

## 待办

- [ ] 补充升级失败时的回退步骤
`

var docDemoMinutesNew = strings.NewReplacer(
	"完成了两轮回归测试，剩下 12 个问题。", "完成了四轮回归测试，剩下 5 个问题，都不影响上线。",
	"灰度期间暂停其他功能发布。", "每天下午五点在群里同步一次数据。",
	"回退步骤\n", "回退步骤\n- [ ] 整理灰度名单，周三前发出\n",
).Replace(docDemoMinutesOld)

var docDemoRoadmapOld = `# Q4 产品路线图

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

var docDemoRoadmapNew = strings.NewReplacer(
	"先覆盖 5% 的用户", "先覆盖 10% 的用户", "再放大。", "再放大到一半，一周后对所有人开放。",
	"- 每周五汇总一次反馈。", "- 每天看一次崩溃率和反馈数量。\n- 超过 0.5% 就暂停，先修好问题再继续。",
).Replace(docDemoRoadmapOld)

var docDemoCheck = `# 发布清单

- [ ] 安装包签名和公证
- [ ] 更新日志和官网下载页
- [ ] 给内测用户发通知
`

var docDemoDraft = `# 旧版路线图草稿

先做桌面端的编辑和空间管理，移动端放到明年。云端同步只支持坚果云，其他服务等收到反馈后再考虑。

这份草稿已经被「Q4 产品路线图」代替。
`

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

![首页旧版截图](assets/首页截图.png)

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
	"首页旧版截图](assets/首页截图.png", "首页新版截图](assets/首页截图-新.png",
	"{N}", "{N - D}", "--> B[发布]", "--> C[灰度] --> B[发布]",
	"### 风险", "## 风险", "出现严重问题立即停止。", "**出现严重问题立即停止**。",
	"超过 1% 就暂停。", "超过 0.5% 就暂停，并在群里说明原因。",
	"看到原因。", "看到原因，也希望能一键重试，不用每次都去设置页里找。",
).Replace(docDemoKindsOld)

const docDemoTasks = "任务.db.md"

// docDemoTables writes a database into the space at root as ArcMD does, and
// returns its file with one record more, and another one begun.
func docDemoTables(t *testing.T, root string) (changed string) {
	t.Helper()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	db := database.NewDefault("任务", database.SourceConfig{Type: database.SourceFolder})
	owner := database.Property{ID: "prop_owner", Key: "owner", Name: "负责人", Type: database.PropText, Width: 120}
	db.Properties = []database.Property{db.Properties[0], owner, db.Properties[1]}
	db.Views[0].Properties = nil
	for _, p := range db.Properties {
		db.Views[0].Properties = append(db.Views[0].Properties, database.ViewProperty{PropertyID: p.ID, Visible: true, Width: p.Width})
	}
	store := database.NewStore(root, docDemoTasks, db)
	add := func(name, owner, status string) {
		_, err := store.CreateRecord(name, map[string]database.Value{"prop_owner": database.TextValue(owner), "prop_status": database.TextValue(status)}, "")
		must(err)
	}
	add("发布清单", "林夏", "已完成")
	add("内测名单", "周远", "已完成")
	add("回归测试", "林夏", "已完成")
	add("灰度名单", "林夏", "未开始")
	add("官网文案", "周远", "未开始")
	text, err := store.EncodeMarkdown(time.Now())
	must(err)
	writeGitTestDoc(t, root, docDemoTasks, text)
	_, err = store.SetCell("任务/灰度名单.md", "prop_status", database.TextValue("进行中"))
	must(err)
	add("发布说明", "周远", "未开始")
	changed, err = store.EncodeMarkdown(time.Now())
	must(err)
	must(os.Remove(filepath.Join(root, "任务", "发布说明.md")))
	return changed
}

// docDemoPicture is a picture of hills by day or in the evening.
func docDemoPicture(t *testing.T, evening bool) []byte {
	t.Helper()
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
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// newDocDemo is a gitDemo with the documents above, committed and changed.
func newDocDemo(t *testing.T) *gitDemo {
	t.Helper()
	d := newGitSpace(t)
	d.start("documents", func() {
		d.makeHistory()
		d.write(gitDemoMinutes, docDemoMinutesOld)
		d.write(gitDemoRoadmap, docDemoRoadmapOld)
		d.write(gitDemoOld, docDemoDraft)
		d.write(docDemoKinds, docDemoKindsOld)
		tasks := docDemoTables(t, d.root)
		d.write("assets/首页截图.png", string(docDemoPicture(t, false)))
		d.write(gitDemoPicture, string(docDemoPicture(t, false)))
		d.commit("准备十月的文档", "", "林夏", time.Date(2026, 10, 14, 15, 0, 0, 0, time.Local))
		d.write(gitDemoRoadmap, docDemoRoadmapNew)
		d.commit("放大灰度范围", "", "周远", time.Date(2026, 10, 14, 15, 12, 0, 0, time.Local))

		d.write(gitDemoMinutes, docDemoMinutesNew)
		d.write(gitDemoCheck, docDemoCheck)
		d.must(os.Remove(filepath.Join(d.root, gitDemoOld)))
		d.write(docDemoKinds, docDemoKindsNew)
		d.write(docDemoTasks, tasks)
		d.write("assets/首页截图-新.png", string(docDemoPicture(t, true)))
		d.write(gitDemoPicture, string(docDemoPicture(t, true)))
	})
	d.show()
	return d
}
