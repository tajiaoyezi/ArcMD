package dbview_test

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/uitest"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestGlassMenuDatabaseColumnGapDangerAndBoardColors(t *testing.T) {
	st := buildTestStore(t)
	if err := st.AddView(dbview.NewViewConfig(database.ViewBoard, "看板", st.Database()), false); err != nil {
		t.Fatal(err)
	}
	_, tt, _, _, _ := makeTesterWithOptions(t, st, nil)

	// 1. Table view: right-click "状态" column header -> hover "修改属性类型" submenu -> verify ~4 DIP gap.
	colR, ok := tt.Find("状态")
	if !ok {
		t.Fatalf("missing 状态 column header; texts=%q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: colR.X + colR.W/2, Y: colR.Y + colR.H/2})
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	typeR, ok := tt.Find("修改属性类型")
	if !ok {
		t.Fatalf("missing 修改属性类型 in column menu; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: typeR.X + typeR.W/2, Y: typeR.Y + typeR.H/2})
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	numR, ok := tt.Find("数字")
	if !ok {
		t.Fatalf("hovering 修改属性类型 did not open property type submenu; texts=%q", tt.Texts())
	}
	mainRight := typeR.X + typeR.W + 7
	subLeft := numR.X - 7
	if gap := subLeft - mainRight; gap < 2.5 || gap > 5.5 {
		t.Fatalf("db column submenu gap = %.2f DIP (mainRight=%.1f subLeft=%.1f); want ~4 DIP", gap, mainRight, subLeft)
	}

	// Hover "删除属性" -> verify red capsule fill.
	delR, ok := tt.Find("删除属性")
	if !ok {
		t.Fatal("missing 删除属性 in column menu")
	}
	tt.MoveTo(ui.Point{X: delR.X + delR.W/2, Y: delR.Y + delR.H/2})
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	img := tt.Image()
	redCount := 0
	for y := int(delR.Y) + 4; y < int(delR.Y+delR.H)-4; y++ {
		for x := int(delR.X) + 4; x < int(delR.X+delR.W)-4; x++ {
			c := img.RGBAAt(x, y)
			if c.R >= 180 && c.G <= 85 && c.B <= 85 {
				redCount++
			}
		}
	}
	if redCount < 24 {
		t.Fatalf("hovered 删除属性 did not render crisp red capsule (redPixels=%d)", redCount)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 2. Board view: open column menu -> hover "更改颜色" -> verify localized Chinese color names (NOT raw keys).
	if err := tt.Click("看板"); err != nil {
		t.Fatalf("switch to 看板: %v", err)
	}
	tt.Frame()
	if hdrR, ok := tt.Find("未开始"); ok {
		tt.MoveTo(ui.Point{X: hdrR.X + hdrR.W/2, Y: hdrR.Y + hdrR.H/2})
		tt.Advance(200 * time.Millisecond)
		tt.Frame()
	}
	if err := tt.Click("列菜单: 未开始"); err != nil {
		t.Fatalf("open kanban column menu: %v", err)
	}
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	chgR, ok := tt.Find("更改颜色")
	if !ok {
		t.Fatalf("missing 更改颜色 in kanban column menu; texts=%q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: chgR.X + chgR.W/2, Y: chgR.Y + chgR.H/2})
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"默认", "灰色", "红色", "蓝色"} {
		if !tt.HasText(want) {
			t.Fatalf("kanban color submenu missing localized %q; texts=%q", want, tt.Texts())
		}
	}
	for _, raw := range []string{"default", "gray", "brown", "orange"} {
		if tt.HasText(raw) {
			t.Fatalf("kanban color submenu still shows untranslated raw key %q; texts=%q", raw, tt.Texts())
		}
	}

	if dir := os.Getenv("ARCMD_SNAPSHOT"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, "glass-menu-kanban-color-light.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGlassMenuDatabaseSlidingPillReduceMotion(t *testing.T) {
	st := buildTestStore(t)
	_, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()

	colR, ok := tt.Find("状态")
	if !ok {
		t.Fatalf("missing 状态 column header; texts=%q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: colR.X + colR.W/2, Y: colR.Y + colR.H/2})
	tt.Frame()

	delR, ok := tt.Find("删除属性")
	if !ok {
		t.Fatal("missing 删除属性 in column menu")
	}
	// Under ReduceMotion, hovering 删除属性 snaps immediately to red without advancing time.
	tt.MoveTo(ui.Point{X: delR.X + delR.W/2, Y: delR.Y + delR.H/2})
	tt.Frame()
	img := tt.Image()
	redCount := 0
	for y := int(delR.Y) + 4; y < int(delR.Y+delR.H)-4; y++ {
		for x := int(delR.X) + 4; x < int(delR.X+delR.W)-4; x++ {
			c := img.RGBAAt(x, y)
			if c.R >= 180 && c.G <= 85 && c.B <= 85 {
				redCount++
			}
		}
	}
	if redCount < 24 {
		t.Fatalf("ReduceMotion hovered 删除属性 should snap immediately to red capsule (redPixels=%d)", redCount)
	}
}

func TestGlassMenuDatabaseOpaqueUnderReduceTransparency(t *testing.T) {
	st := buildTestStore(t)
	_, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	tt.SetPreferences(ui.Preferences{ReduceTransparency: true, ReduceMotion: true})
	tt.Frame()

	colR, ok := tt.Find("状态")
	if !ok {
		t.Fatalf("missing 状态 column header; texts=%q", tt.Texts())
	}
	tt.RightClickAt(ui.Point{X: colR.X + colR.W/2, Y: colR.Y + colR.H/2})
	tt.Frame()

	row1, ok := tt.Find("修改属性类型")
	if !ok {
		t.Fatalf("missing 修改属性类型 in column menu; texts=%q", tt.Texts())
	}
	// Sample pixels across the 2px gap directly below the first menu row,
	// which overlaps table borders/cells behind the panel: under
	// ReduceTransparency, the menu background must be solid opaque white.
	img := tt.Image()
	gapY := int(row1.Y + row1.H + 1)
	for x := int(row1.X) + 8; x < int(row1.X+row1.W)-8; x += 6 {
		px := img.RGBAAt(x, gapY)
		if px.R != 255 || px.G != 255 || px.B != 255 || px.A != 255 {
			t.Fatalf("dbview column menu leaked underlying table at (%d,%d): rgba(%d,%d,%d,%d), want opaque white",
				x, gapY, px.R, px.G, px.B, px.A)
		}
	}
}

// The menu of types highlights its rows in gray like the menu of a column, not
// in the color of the theme.
func TestNewPropertyTypeMenuIsGray(t *testing.T) {
	for name, theme := range map[string]func() *ui.Theme{"light": ui.LightTheme, "dark": ui.DarkTheme} {
		t.Run(name, func(t *testing.T) {
			store := buildTestStore(t)
			rec := store.RecordByPath("产品路线图/plan.md")
			tt := ui.NewTester(func() {
				ui.Current().SetTheme(theme())
				dbview.PagePropertiesView(store, rec.ID, nil, dbview.Options{})
			}, 560, 800)
			tt.SetLocale("zh-Hans")
			tt.Frame()
			for _, label := range []string{"添加属性", "属性类型"} {
				if err := tt.Click(label); err != nil {
					t.Fatal(err)
				}
				tt.Advance(300 * time.Millisecond)
			}
			r, ok := tt.Find("邮箱")
			if !ok {
				t.Fatalf("no menu of types in %q", tt.Texts())
			}
			before := tt.Image()
			at := r.Center()
			tt.MoveTo(at)
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
			img, changed := tt.Image(), 0
			for y := int(r.Y); y < int(r.Y+r.H); y++ {
				// The half without the text, whose edges have colors on Windows.
				for x := int(at.X); x < int(r.X+r.W); x++ {
					c := img.RGBAAt(x, y)
					if c != before.RGBAAt(x, y) {
						changed++
					}
					if low, high := min(c.R, c.G, c.B), max(c.R, c.G, c.B); high-low > 30 {
						t.Fatalf("the row under the pointer is %v at %d, %d", c, x, y)
					}
				}
			}
			if changed < 100 {
				t.Fatalf("nothing is highlighted: %d pixels changed", changed)
			}
			if err := uitest.ChooseMenuItem(tt, "邮箱"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(300 * time.Millisecond)
			if err := tt.Click("创建"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			db := store.Database()
			if p := db.Properties[len(db.Properties)-1]; p.Type != database.PropEmail {
				t.Fatalf("made a property of the type %s", p.Type)
			}
		})
	}
}

// So do the menu of a record, that of a view with what opens from it, and those
// of the buttons in a popover. What deletes something turns red.
func TestDatabaseMenusAreGray(t *testing.T) {
	const red = "red"
	for name, theme := range map[string]func() *ui.Theme{"light": ui.LightTheme, "dark": ui.DarkTheme} {
		t.Run(name, func(t *testing.T) {
			store := buildTestStore(t)
			if err := store.AddView(dbview.NewViewConfig(database.ViewBoard, "看板", store.Database()), false); err != nil {
				t.Fatal(err)
			}
			state := dbview.NewState(store)
			tt := ui.NewTester(func() {
				ui.Current().SetTheme(theme())
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { dbview.View(state, dbview.Options{}) })
			}, 1160, 740)
			tt.SetLocale("zh-Hans")
			tt.Frame()
			at := func(label string) ui.Rect {
				t.Helper()
				r, ok := tt.Find(label)
				if !ok {
					t.Fatalf("no %q in %q", label, tt.Texts())
				}
				return r
			}
			hover := func(label, want string) {
				t.Helper()
				r := at(label)
				before := tt.Image()
				tt.MoveTo(r.Center())
				tt.Advance(400 * time.Millisecond)
				tt.Frame()
				img, changed := tt.Image(), 0
				// The end of the row, where there is no text.
				for y := int(r.Y) + 6; y < int(r.Y+r.H)-6; y++ {
					for x := int(r.X+r.W) - 5; x < int(r.X+r.W)-1; x++ {
						c := img.RGBAAt(x, y)
						if c != before.RGBAAt(x, y) {
							changed++
						}
						if colored := max(c.R, c.G, c.B)-min(c.R, c.G, c.B) > 30; colored != (want == red) || colored && c.R < 180 {
							t.Fatalf("%s is %v under the pointer", label, c)
						}
					}
				}
				if changed < 40 {
					t.Fatalf("%s is not highlighted: %d pixels changed", label, changed)
				}
			}

			tt.RightClickAt(at("界面设计").Center())
			tt.Advance(300 * time.Millisecond)
			hover("复制标题", "")
			hover("删除行", red)
			tt.Key(0, ui.KeyEscape)
			tt.Advance(300 * time.Millisecond)

			tt.RightClickAt(at("看板").Center())
			tt.Advance(300 * time.Millisecond)
			hover("默认打开方式", "")
			hover("居中弹窗", "")
			tt.Key(0, ui.KeyEscape)
			tt.Key(0, ui.KeyEscape)
			tt.Advance(300 * time.Millisecond)

			for _, label := range []string{"分组", "不分组"} {
				if err := tt.Click(label); err != nil {
					t.Fatalf("%v in %q", err, tt.Texts())
				}
				tt.Advance(300 * time.Millisecond)
			}
			hover("状态", "")
		})
	}
}

// The menu of types is worked with the keys alone as well.
func TestNewPropertyTypeMenuWithTheKeyboard(t *testing.T) {
	store := buildTestStore(t)
	rec := store.RecordByPath("产品路线图/plan.md")
	tt := ui.NewTester(func() {
		dbview.PagePropertiesView(store, rec.ID, nil, dbview.Options{})
	}, 560, 800)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	if err := tt.Click("添加属性"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	for _, key := range []ui.Key{ui.KeyTab, ui.KeyEnter, ui.KeyDown, ui.KeyEnter, ui.KeyTab, ui.KeyTab, ui.KeyEnter} {
		tt.Key(0, key)
		tt.Advance(300 * time.Millisecond)
	}
	db := store.Database()
	if p := db.Properties[len(db.Properties)-1]; p.Type != database.PropNumber || p.ID == "prop_owner" {
		t.Fatalf("the keys made %+v", p)
	}
}
