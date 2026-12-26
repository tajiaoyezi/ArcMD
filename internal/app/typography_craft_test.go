package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/prefs"
)

func TestTypographySettingsControlsAndStyleConfig(t *testing.T) {
	a, tt := newTestApp(t)
	tt.Resize(1680, 900)
	settle(tt)

	// Default is lossless visual autospace + smart wrap on + narrow column = 640 at 16px.
	if a.prefs.EffectiveAutoSpaceMode() != prefs.AutoSpaceVisual || !a.prefs.SmartWrap() || a.prefs.ParagraphIndent {
		t.Fatalf("unexpected initial typography prefs: %+v", a.prefs)
	}

	a.setPageWidth("narrow")
	a.prefs.FontSize = 20
	a.savePrefs()
	settle(tt)
	if got := a.doc.ed.BodyWidth(); got != 800 {
		t.Fatalf("20px narrow column BodyWidth = %v; want 800 (40ic)", got)
	}
	a.prefs.FontSize = 16
	a.savePrefs()
	settle(tt)
	if got := a.doc.ed.BodyWidth(); got != 640 {
		t.Fatalf("16px narrow column BodyWidth = %v; want 640 (40ic)", got)
	}

	// Interact with Settings -> Editor controls via ui.Tester.
	a.openSettings(tabGeneral)
	tt.Frame()
	scrollSettingsTo(t, tt, "中英文之间自动留白")
	if err := tt.Click("写入空格"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.prefs.EffectiveAutoSpaceMode() != prefs.AutoSpaceInsert || !a.prefs.InsertsAutoSpace() {
		t.Fatalf("expected insert autospace mode, got %q", a.prefs.EffectiveAutoSpaceMode())
	}
	if err := tt.Click("不留白"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.prefs.EffectiveAutoSpaceMode() != prefs.AutoSpaceOff {
		t.Fatalf("expected off autospace mode, got %q", a.prefs.EffectiveAutoSpaceMode())
	}
	if err := tt.Click("视觉留白"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.prefs.EffectiveAutoSpaceMode() != prefs.AutoSpaceVisual || !a.prefs.VisualAutoSpace() {
		t.Fatalf("expected visual autospace mode, got %q", a.prefs.EffectiveAutoSpaceMode())
	}

	scrollSettingsTo(t, tt, "正文首行缩进")
	if err := tt.Click("正文首行缩进"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.prefs.ParagraphIndent {
		t.Fatal("expected ParagraphIndent toggled on")
	}
	if err := tt.Click("智能断行优化"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.prefs.NoSmartWrap {
		t.Fatal("expected NoSmartWrap toggled on")
	}
	a.settingsOpen = false
	tt.Frame()

	// Verify style.json typography tokens flow into pageStyleWith.
	stylePath := filepath.Join(a.cfg.ConfigDir, prefs.StyleFileName)
	if err := os.WriteFile(stylePath, []byte(`{
		"bodyWeight": 450,
		"latinWeight": 400,
		"letterSpacing": -0.011,
		"headingLetterSpacing": -0.025,
		"latinScale": 1.06,
		"inlineCodeScale": 0.85
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	a.reloadStyleConfigAction()
	tt.Frame()
	pg := a.pageStyleFor(a.doc, false)
	if pg.BodyWeight != 450 || pg.LatinWeight != 400 || pg.LetterSpacing != -0.011 || pg.HeadingLetterSpacing != -0.025 || pg.LatinScale != 1.06 || pg.InlineCodeScale != 0.85 {
		t.Fatalf("style.json typography tokens did not propagate to Page: %+v", pg)
	}
}

func TestTypographyCraftSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render typography craft snapshots")
	a, tt := newTestApp(t)
	tt.Resize(1480, 880)
	settle(tt)

	a.prefs.LatinFontFamily = "Georgia"
	a.setPageWidth("narrow")
	a.savePrefs()
	a.doc.ed = editor.New(
		"<h1 align=\"center\">排版本身就是结构。</h1>\n\n" +
			"<p align=\"justify\">二十年后的今天，AI 已经能在浏览器里渲染三维场景，但数字产品里大部分信息还是靠文字传递。已导出3个PNG文件，在宽屏上配合 `tabular-nums` 与 40 字阅读版心，不用修改1行Markdown原文，也能获得舒适的中英混排呼吸感与均匀的两端对齐灰度。</p>\n\n" +
			"## 视觉层级与数据对齐\n\n" +
			"| 排版参数 | 推荐取值 | 灰度表现 |\n" +
			"| --- | --- | --- |\n" +
			"| 正文字号 | 16 px | 40 字版心 (640 px) |\n" +
			"| 可变字重 | 450 | 介于 Regular 与 Medium |\n" +
			"| 传输体积 | 128.40 KB | 等宽数字纵向对齐 |\n",
	)
	a.setOutline(false)
	settle(tt)
	savePNG(t, filepath.Join(dir, "typography-craft-doc.png"), tt)

	a.openSettings(tabGeneral)
	settle(tt)
	scrollSettingsTo(t, tt, "中英文之间自动留白")
	tt.Frame()
	savePNG(t, filepath.Join(dir, "typography-craft-settings.png"), tt)
}
