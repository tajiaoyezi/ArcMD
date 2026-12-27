package app

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/merge"
)

// columnDemo is a table of tasks with a column of who does them. mine and
// theirs change it here and on another device, and then it is pulled.
func columnDemo(t *testing.T, source database.SourceType, mine, theirs func(*database.Store) error) *gitDemo {
	t.Helper()
	d := newGitDemo(t)
	db := database.NewDefault("任务", database.SourceConfig{Type: source})
	db.Properties = append(db.Properties, database.Property{ID: "prop_owner", Key: "owner", Name: "负责人", Type: database.PropText})
	db.Views[0].Properties = append(db.Views[0].Properties, database.ViewProperty{PropertyID: "prop_owner", Visible: true})
	store := database.NewStore(d.root, docDemoTasks, db)
	for _, name := range []string{"回归测试", "灰度名单", "官网文案", "发布说明", "定价说明", "用户访谈", "周报"} {
		_, err := store.CreateRecord(name, nil, "")
		d.must(err)
	}
	text, err := store.EncodeMarkdown(time.Now())
	d.must(err)
	d.write(docDemoTasks, text)
	d.commit("建一张任务表", "", "林夏", d.now)
	d.push()
	other := t.TempDir()
	d.must(cloneInto(d.bare, other))
	editTasks(t, other, theirs)
	gitCommitAt(t, other, "改任务表", "", "周远", d.now)
	d.must(pushFrom(other))
	editTasks(t, d.root, mine)
	d.commit("改任务表", "", "林夏", d.now)
	d.show()
	d.a.gitPull()
	settleGit(d.tt)
	return d
}

func dropOwners(store *database.Store) error {
	_, err := store.DeleteProperty("prop_owner")
	return err
}

// giveOwners writes who does the first of the tasks.
func giveOwners(owners ...string) func(*database.Store) error {
	return func(store *database.Store) error {
		for i, name := range []string{"回归测试", "灰度名单", "官网文案", "发布说明", "定价说明", "用户访谈", "周报"}[:len(owners)] {
			for _, r := range store.Records() {
				if r.Title != name {
					continue
				}
				if _, err := store.SetCell(r.ID, "prop_owner", database.TextValue(owners[i])); err != nil {
					return err
				}
				if err := store.FlushRecord(r.ID); err != nil {
					return err
				}
			}
		}
		return nil
	}
}

// saysOf is what the side k of the only place of the merge says.
func (d *gitDemo) saysOf(k int) string {
	d.t.Helper()
	m := d.merge()
	if len(m.places) != 1 {
		d.t.Fatalf("%d places", len(m.places))
	}
	return plainText(m.places[0].sides[k])
}

// A column that one side deleted and the other one filled in is asked about in
// words: what the column is, and what was written in it. The file gets the
// lines it got before.
func TestMergeOfADeletedColumn(t *testing.T) {
	for _, source := range []database.SourceType{database.SourceInline, database.SourceFolder} {
		for _, here := range []bool{true, false} {
			for _, side := range []mergeChoice{chooseLocal, chooseRemote} {
				for _, all := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s, deleted here %v, side %d, all at once %v", source, here, side, all), func(t *testing.T) {
						mine, theirs, has := dropOwners, giveOwners("林夏", "周远"), chooseRemote
						gone, press := "本机已经没有这一段", [2]string{"删掉这段", "采用远端"}
						if !here {
							mine, theirs, has = theirs, mine, chooseLocal
							gone, press = "远端已经没有这一段", [2]string{"采用本机", "删掉这段"}
						}
						d := columnDemo(t, source, mine, theirs)
						d.a.gitResolve(docDemoTasks)
						settleMerge(d.tt)
						m, k := d.merge(), int(side-chooseLocal)
						d.has("还有 1 处需要你决定", "改动之前负责人 · 文本", gone, press[0], press[1])
						d.lacks("自己改", "两段都保留")
						if got := d.saysOf(int(has - chooseLocal)); got != "负责人 · 文本\n回归测试：林夏\n灰度名单：周远" {
							t.Fatalf("the side that has it says %q", got)
						}

						sides := m.mergeText.texts
						want := database.MergedText(sides[side], sides[1], sides[2])
						if all {
							m.chooseRest(k)
							settleMerge(d.tt)
						} else {
							d.tap(press[k])
							d.tap("重新选择")
							if m.places[0].choice != chooseNone {
								t.Fatal("the choice stayed")
							}
							d.tap(press[k])
						}
						if got := m.text(); m.places[0].choice != side || got != want {
							t.Fatalf("chose %v, got\n%s\nwant\n%s", m.places[0].choice, got, want)
						}
						d.tap("完成合并")
						settleGit(d.tt)
						text := d.read(docDemoTasks)
						db, err := database.DecodeDatabaseMarkdown(text)
						d.must(err)
						p, _ := db.PropertyByID("prop_owner")
						if (p != nil) != (side == has) || p != nil && p.Width != 0 {
							t.Fatalf("the file has the column %+v", p)
						}
						if source == database.SourceInline && strings.Contains(text, "林夏") != (side == has) {
							t.Fatalf("the values went another way:\n%s", text)
						}
					})
				}
			}
		}
	}
}

// More values than fit are counted, and it is all said in the language of the
// app.
func TestMergeOfADeletedColumnWithManyValues(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	for language, want := range map[string]string{
		"zh-Hans": "负责人 · 文本\n回归测试：一\n灰度名单：二\n官网文案：三\n发布说明：四\n定价说明：五\n还有 2 条",
		"zh-Hant": "负责人 · 文字\n回归测试：一\n灰度名单：二\n官网文案：三\n发布说明：四\n定价说明：五\n還有 2 筆",
		"en":      "负责人 · Text\n回归测试: 一\n灰度名单: 二\n官网文案: 三\n发布说明: 四\n定价说明: 五\n2 more",
	} {
		i18n.SetLanguage("zh-Hans")
		d := columnDemo(t, database.SourceInline, dropOwners, giveOwners("一", "二", "三", "四", "五", "六", "七"))
		i18n.SetLanguage(language)
		d.a.gitResolve(docDemoTasks)
		settleMerge(d.tt)
		if got := d.saysOf(1); got != want {
			t.Errorf("%s: got %q, want %q", language, got, want)
		}
	}
}

// When each side deleted a column that the other one filled in, and the two
// stood next to each other, each of them is asked about: both can be kept.
func TestMergeOfAColumnDeletedOnEachSide(t *testing.T) {
	for _, source := range []database.SourceType{database.SourceInline, database.SourceFolder} {
		for _, keep := range [][2]bool{{true, true}, {true, false}, {false, true}, {false, false}} {
			t.Run(fmt.Sprintf("%s, %v", source, keep), func(t *testing.T) {
				d := columnDemo(t, source, func(store *database.Store) error {
					for _, r := range store.Records() {
						if r.Title == "灰度名单" {
							if _, err := store.SetCell(r.ID, "prop_date", database.DateRangeValue("2026-11-20", "", false)); err != nil {
								return err
							}
							if err := store.FlushRecord(r.ID); err != nil {
								return err
							}
						}
					}
					return dropOwners(store)
				}, func(store *database.Store) error {
					if err := giveOwners("林夏", "周远")(store); err != nil {
						return err
					}
					_, err := store.DeleteProperty("prop_date")
					return err
				})
				d.a.gitResolve(docDemoTasks)
				settleMerge(d.tt)
				m := d.merge()
				d.has("还有 2 处需要你决定", "改动之前日期 · 日期", "改动之前负责人 · 文本")
				d.lacks("自己改", "prop_")
				if len(m.places) != 2 {
					t.Fatalf("%d places", len(m.places))
				}
				if date, owner := plainText(m.places[0].sides[0]), plainText(m.places[1].sides[1]); date != "日期 · 日期\n灰度名单：2026-11-20" || owner != "负责人 · 文本\n回归测试：林夏\n灰度名单：周远" {
					t.Fatalf("says %q and %q", date, owner)
				}
				for i, kept := range keep {
					side := chooseRemote
					if kept == (i == 0) {
						side = chooseLocal
					}
					m.choose(m.places[i], side)
					settleMerge(d.tt)
				}
				d.tap("完成合并")
				settleGit(d.tt)
				store, err := database.Open(d.root, docDemoTasks, nil)
				d.must(err)
				for i, id := range []string{"prop_date", "prop_owner"} {
					p, _ := store.Database().PropertyByID(id)
					if (p != nil) != keep[i] {
						t.Fatalf("the file has the column %s: %v", id, p)
					}
				}
				for _, r := range store.Records() {
					if r.Title != "灰度名单" {
						continue
					}
					if got := r.Props["prop_date"].Date.Start; keep[0] && got != "2026-11-20" {
						t.Fatalf("the date is %q", got)
					}
					if got := r.Props["prop_owner"].Text; keep[1] && got != "周远" {
						t.Fatalf("the owner is %q", got)
					}
				}
			})
		}
	}
}

// A view, a column and an option that both sides gave another name are asked
// about by these names, and not by the lines of the file they stand in.
func TestMergeOfANameInADatabase(t *testing.T) {
	t.Cleanup(func() { i18n.SetLanguage("zh-Hans") })
	view := func(name string) func(*database.Store) error {
		return func(store *database.Store) error {
			v := store.Database().Views[0].Clone()
			v.Name = name
			return store.UpdateView(v)
		}
	}
	column := func(change func(*database.Property)) func(*database.Store) error {
		return func(store *database.Store) error {
			p, _ := store.Database().PropertyByID("prop_status")
			q := p.Clone()
			change(&q)
			_, err := store.UpdateProperty(q)
			return err
		}
	}
	named := func(name string) func(*database.Store) error {
		return column(func(p *database.Property) { p.Name = name })
	}
	option := func(name string) func(*database.Store) error {
		return column(func(p *database.Property) { p.Options[0].Name = name })
	}
	for _, c := range []struct {
		name, was, here, there string
		mine, theirs           func(*database.Store) error
		is                     func(*database.Database) string
	}{
		{"view", "视图名称：表格视图", "视图名称：冲刺 \"看板\"", "视图名称：迭代表", view("冲刺 \"看板\""), view("迭代表"),
			func(db *database.Database) string { return "视图名称：" + db.Views[0].Name }},
		{"column", "属性名称：状态", "属性名称：进度", "属性名称：阶段", named("进度"), named("阶段"),
			func(db *database.Database) string {
				p, _ := db.PropertyByID("prop_status")
				return "属性名称：" + p.Name
			}},
		{"option", "选项名称：未开始", "选项名称：待办", "选项名称：排队中", option("待办"), option("排队中"),
			func(db *database.Database) string {
				p, _ := db.PropertyByID("prop_status")
				return "选项名称：" + p.Options[0].Name
			}},
	} {
		for k, press := range []string{"采用本机", "采用远端"} {
			t.Run(c.name+" "+press, func(t *testing.T) {
				d := columnDemo(t, database.SourceFolder, c.mine, c.theirs)
				d.a.gitResolve(docDemoTasks)
				settleMerge(d.tt)
				want := [2]string{c.here, c.there}
				d.has("还有 1 处需要你决定", "改动之前"+c.was, press)
				d.lacks("自己改", "两段都保留", `"name"`)
				if got := [2]string{d.saysOf(0), d.saysOf(1)}; got != want {
					t.Fatalf("the sides say %q", got)
				}
				d.tap(press)
				d.tap("完成合并")
				settleGit(d.tt)
				db, err := database.DecodeDatabaseMarkdown(d.read(docDemoTasks))
				d.must(err)
				if got := c.is(db); got != want[k] {
					t.Fatalf("the file has %q, want %q", got, want[k])
				}
			})
		}
	}

	d := columnDemo(t, database.SourceFolder, view("Sprint"), view("Board"))
	i18n.SetLanguage("en")
	d.a.gitResolve(docDemoTasks)
	settleMerge(d.tt)
	if got := d.saysOf(0); got != "View name: Sprint" {
		t.Fatalf("in English it says %q", got)
	}
}

// What else changed about the column, a neighbor of it that went as well, and a
// text nothing is known of from before are told of alike.
func TestMergeTextOfDeletedColumns(t *testing.T) {
	version := func(edit func(*database.Database)) string {
		db := database.NewDefault("任务", database.SourceConfig{Type: database.SourceInline})
		db.ID = "db"
		for _, name := range []string{"负责人", "已审", "备注"} {
			p := database.Property{ID: "column-" + name, Key: name, Name: name, Type: database.PropText}
			if name == "已审" {
				p.Type = database.PropCheckbox
			}
			db.Properties = append(db.Properties, p)
			db.Views[0].Properties = append(db.Views[0].Properties, database.ViewProperty{PropertyID: p.ID, Visible: true})
		}
		db.InlineRows = []*database.Record{
			{ID: "1", Title: "写周报", Props: map[string]database.Value{"column-负责人": database.TextValue("林夏")}},
			{ID: "2", Props: map[string]database.Value{"column-备注": database.TextValue("两天\n内")}},
		}
		if edit != nil {
			edit(db)
		}
		text, err := database.EncodeDatabaseMarkdown(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		return text
	}
	drop := func(names ...string) func(*database.Database) {
		return func(db *database.Database) {
			for _, name := range names {
				id := "column-" + name
				db.Properties = slices.DeleteFunc(db.Properties, func(p database.Property) bool { return p.ID == id })
				db.Views[0].Properties = slices.DeleteFunc(db.Views[0].Properties, func(p database.ViewProperty) bool { return p.PropertyID == id })
				for _, r := range db.InlineRows {
					delete(r.Props, id)
				}
			}
		}
	}
	fill := func(db *database.Database) {
		db.InlineRows[0].Props["column-负责人"] = database.EmptyValue()
		db.InlineRows[1].Props["column-负责人"] = database.TextValue("周远")
		db.InlineRows[1].Props["column-已审"] = database.BoolValue(true)
		db.Properties[len(db.Properties)-3].Name = "经办人"
	}
	check := func(db *database.Database) { db.InlineRows[0].Props["column-已审"] = database.BoolValue(true) }
	both := func(edits ...func(*database.Database)) func(*database.Database) {
		return func(db *database.Database) {
			for _, edit := range edits {
				edit(db)
			}
		}
	}
	const owner = "经办人 · 文本\n写周报：（空）\n未命名：周远"
	for name, c := range map[string]struct {
		texts [3]string
		want  []string // of each place: before, here and there
	}{
		"another name, and a value taken out": {[3]string{version(nil), version(drop("负责人")), version(fill)}, []string{"负责人 · 文本|" + "|" + owner}},
		"two next to each other":              {[3]string{version(nil), version(fill), version(drop("负责人", "已审"))}, []string{"负责人 · 文本\n已审 · 复选框|" + owner + "\n已审 · 复选框\n未命名：已勾选|"}},
		"one on each side":                    {[3]string{version(nil), version(both(fill, drop("已审"))), version(both(check, drop("负责人")))}, []string{"负责人 · 文本|" + owner + "|", "已审 · 复选框||已审 · 复选框\n写周报：已勾选"}},
		"nothing known of before":             {[3]string{"", version(nil), version(drop("负责人", "备注"))}, []string{"|负责人 · 文本\n写周报：林夏|", "|备注 · 文本\n未命名：两天 内|"}},
	} {
		t.Run(name, func(t *testing.T) {
			texts, ok := mergeTexts(docDemoTasks, c.texts)
			if !ok {
				t.Fatal("setup: they do not go together")
			}
			m := newMergeText(texts[0], texts[1], texts[2], docDemoTasks)
			plain := newMergeText(texts[0], texts[1], texts[2], docDemoTasks)
			m.tellColumns(database.DeletedColumns(c.texts[0], c.texts[1], c.texts[2]))
			var got []string
			for i, p := range m.places {
				if !p.inWords {
					continue
				}
				got = append(got, strings.Join([]string{strings.Join(plainLines(p.old.blocks), "\n"), strings.Join(plainLines(p.sides[0].blocks), "\n"), strings.Join(plainLines(p.sides[1].blocks), "\n")}, "|"))
				if p.key != plain.places[i].key {
					t.Error("it is another place now")
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
			for _, side := range []mergeChoice{chooseLocal, chooseRemote} {
				for i := range m.places {
					m.places[i].choice, plain.places[i].choice = side, side
				}
				if m.text() != plain.text() {
					t.Errorf("side %d gives another text", side)
				}
				if texts[0] == "" {
					continue
				}
				var lines []string
				parts, newline := merge.Places(texts[0], texts[1], texts[2], nil)
				for _, part := range parts {
					lines = slices.Concat(lines, part.Lines, [][]string{part.Local, part.Remote}[side-chooseLocal])
				}
				if m.text() != database.MergedText(merge.JoinLines(lines, newline), texts[1], texts[2]) {
					t.Errorf("side %d is not what that side has", side)
				}
			}
		})
	}
}
