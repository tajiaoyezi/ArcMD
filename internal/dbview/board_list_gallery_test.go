package dbview_test

import (
	"image"
	"image/color"
	"slices"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/database"
	"github.com/Ciao1019/ArcMD/internal/dbview"
	"github.com/Ciao1019/ArcMD/internal/vault"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func makeTestCoverBitmap(w, h int) *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(70 + (x*140)/max(1, w)),
				G: uint8(110 + (y*90)/max(1, h)),
				B: 225,
				A: 255,
			})
		}
	}
	return ui.NewBitmap(img)
}

func makeTesterWithOptions(t *testing.T, st *database.Store, loadImg func(recPath, imgURL string) *ui.Bitmap) (*dbview.State, *ui.Tester, *[]string, *[]*database.Record, *[]string) {
	t.Helper()
	state := dbview.NewState(st)
	var changed []string
	var created []*database.Record
	var opened []string
	now := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)

	opts := dbview.Options{
		Now:       now,
		LoadImage: loadImg,
		OnChanged: func(affected []string) {
			changed = append(changed, affected...)
		},
		OnAfterCreate: func(rec *database.Record) {
			created = append(created, rec)
		},
		OnOpenRecord: func(rec *database.Record, mode string) {
			if rec != nil {
				opened = append(opened, mode+":"+rec.Title)
			}
		},
	}

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(ui.LightTheme())
		ui.Column().Key("host").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			dbview.View(state, opts)
		})
	}, 1160, 740)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	return state, tt, &changed, &created, &opened
}

func dragBetween(tt *ui.Tester, x0, y0, x1, y1 float32) {
	tt.Press(ui.Point{X: x0, Y: y0}, 0)
	tt.MoveTo(ui.Point{X: x0 + 6, Y: y0 + 6})
	tt.Frame()
	steps := 8
	for i := 1; i <= steps; i++ {
		f := float32(i) / float32(steps)
		tt.MoveTo(ui.Point{X: x0 + (x1-x0)*f, Y: y0 + (y1-y0)*f})
		tt.Frame()
	}
	tt.Release(ui.Point{X: x1, Y: y1})
	tt.Frame()
	tt.Frame()
}

func TestBoardRenderDragCrossColumnAndUndo(t *testing.T) {
	st := buildTestStore(t)
	if err := st.AddView(dbview.NewViewConfig(database.ViewBoard, "看板", st.Database()), false); err != nil {
		t.Fatal(err)
	}
	state, tt, changed, _, _ := makeTesterWithOptions(t, st, nil)

	if err := tt.Click("看板"); err != nil {
		t.Fatalf("switch to Board view failed: %v", err)
	}
	tt.Frame()

	for _, want := range []string{"未开始", "进行中", "已完成", "质量验收", "计划开发", "界面设计"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in Board view, texts=%v", want, tt.Texts())
		}
	}

	qaBox, ok := tt.Find("质量验收")
	if !ok {
		t.Fatal("could not find 质量验收 card")
	}
	planBox, ok := tt.Find("计划开发")
	if !ok {
		t.Fatal("could not find 计划开发 card in 进行中 column")
	}

	// Drag 质量验收 (from 未开始) onto 计划开发 (in 进行中).
	dragBetween(tt, qaBox.X+qaBox.W/2, qaBox.Y+qaBox.H/2, planBox.X+planBox.W/2, planBox.Y+planBox.H/2)

	rec := st.RecordByPath("产品路线图/qa.md")
	if rec == nil || rec.Props["prop_status"].Text != "进行中" {
		t.Fatalf("expected qa.md moved to 进行中 after drag-drop, rec=%#v", rec)
	}
	if !slices.Contains(*changed, "产品路线图/qa.md") {
		t.Fatalf("expected OnChanged for qa.md, got %v", *changed)
	}

	// The moved card has the keyboard, and not one that took its place.
	tt.Advance(time.Second)
	tt.Frame()
	for _, e := range tt.AccessAll() {
		if e.Role == ui.RoleListItem && e.Focused != (e.Name == "质量验收") {
			t.Fatalf("after the drag: %q focused=%v", e.Name, e.Focused)
		}
	}
	if state.BoardFocusedCardID != rec.ID {
		t.Fatalf("the board marks %q, not the card that was moved", state.BoardFocusedCardID)
	}

	// Undo with Cmd+Z reverts prop_status back to 未开始 in one step.
	state.Focus()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()

	rec = st.RecordByPath("产品路线图/qa.md")
	if rec == nil || rec.Props["prop_status"].Text != "未开始" {
		t.Fatalf("expected Undo to revert qa.md back to 未开始, got %#v", rec)
	}
}

func TestBoardColumnCreateCollapseAddGroupAndSwimlanes(t *testing.T) {
	st := buildTestStore(t)
	if err := st.AddView(dbview.NewViewConfig(database.ViewBoard, "看板", st.Database()), false); err != nil {
		t.Fatal(err)
	}
	state, tt, _, created, _ := makeTesterWithOptions(t, st, nil)

	if err := tt.Click("看板"); err != nil {
		t.Fatalf("switch to Board view failed: %v", err)
	}
	tt.Frame()

	// 1. Create record inside "进行中" column header "+" button.
	addHdr, ok := tt.AccessNamed("在此分组新建: 进行中")
	if !ok {
		t.Fatalf("missing column header add button, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: addHdr.Bounds.X + addHdr.Bounds.W/2, Y: addHdr.Bounds.Y + addHdr.Bounds.H/2})
	tt.Frame()
	if len(*created) != 1 {
		t.Fatalf("expected 1 record created in 进行中 column, created=%d", len(*created))
	}
	if got := (*created)[0].Props["prop_status"].Text; got != "进行中" {
		t.Fatalf("expected new card status '进行中', got %q", got)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	// 2. Collapse & expand "已完成" column.
	foldBtn, ok := tt.AccessNamed("折叠此列: 已完成")
	if !ok {
		t.Fatalf("missing collapse button for 已完成 column")
	}
	tt.ClickAt(ui.Point{X: foldBtn.Bounds.X + foldBtn.Bounds.W/2, Y: foldBtn.Bounds.Y + foldBtn.Bounds.H/2})
	tt.Frame()
	if !slices.Contains(state.ActiveView().Group.Collapsed, "已完成") {
		t.Fatalf("expected 已完成 in Group.Collapsed, got %v", state.ActiveView().Group.Collapsed)
	}
	expandBtn, ok := tt.AccessNamed("展开此列: 已完成")
	if !ok {
		t.Fatal("missing expand button for collapsed column 已完成")
	}
	tt.ClickAt(ui.Point{X: expandBtn.Bounds.X + expandBtn.Bounds.W/2, Y: expandBtn.Bounds.Y + expandBtn.Bounds.H/2})
	tt.Frame()
	if slices.Contains(state.ActiveView().Group.Collapsed, "已完成") {
		t.Fatalf("expected 已完成 uncollapsed, got %v", state.ActiveView().Group.Collapsed)
	}

	// 3. Add a new group option via "+ 添加分组".
	if err := tt.Click("添加分组"); err != nil {
		t.Fatalf("click 添加分组 failed: %v", err)
	}
	tt.Frame()
	tt.Type("待审核")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	pStatus, _ := st.Database().PropertyByID("prop_status")
	hasOption := false
	for _, opt := range pStatus.Options {
		if opt.Name == "待审核" {
			hasOption = true
		}
	}
	if !hasOption || !tt.HasText("待审核") {
		t.Fatalf("expected new status option 待审核, opts=%v texts=%v", pStatus.Options, tt.Texts())
	}

	// 4. Enable Swimlanes (SubGroup by prop_done) via Layout popover.
	vc := state.ActiveView().Clone()
	vc.Board.SubGroup = &database.GroupConfig{PropertyID: "prop_done"}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("已勾选") || !tt.HasText("未勾选") {
		t.Fatalf("expected swimlane headers 已勾选 / 未勾选, texts=%v", tt.Texts())
	}

	// Drag 质量验收 (status=未开始, done=false) onto 界面设计 (status=已完成, done=true) -> atomic two-prop move!
	qaBox, ok := tt.Find("质量验收")
	if !ok {
		t.Fatal("missing 质量验收 in swimlane")
	}
	designBox, ok := tt.Find("界面设计")
	if !ok {
		t.Fatal("missing 界面设计 in swimlane")
	}
	dragBetween(tt, qaBox.X+qaBox.W/2, qaBox.Y+qaBox.H/2, designBox.X+designBox.W/2, designBox.Y+designBox.H/2)

	rec := st.RecordByPath("产品路线图/qa.md")
	if rec.Props["prop_status"].Text != "已完成" || !rec.Props["prop_done"].Bool {
		t.Fatalf("expected atomic swimlane move to status=已完成, done=true; got status=%q done=%v",
			rec.Props["prop_status"].Text, rec.Props["prop_done"].Bool)
	}

	// Single Cmd+Z undoes BOTH status and checkbox edits at once.
	state.Focus()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	rec = st.RecordByPath("产品路线图/qa.md")
	if rec.Props["prop_status"].Text != "未开始" || rec.Props["prop_done"].Bool {
		t.Fatalf("expected single Cmd+Z to revert both swimlane props, got status=%q done=%v",
			rec.Props["prop_status"].Text, rec.Props["prop_done"].Bool)
	}
}

func TestListViewRenderGroupAndCheckboxIsolation(t *testing.T) {
	st := buildTestStore(t)
	db := st.Database()
	listView := database.ViewConfig{
		ID:         "view_list",
		Name:       "列表",
		Type:       database.ViewList,
		OpenMode:   dbview.OpenSidePeek,
		Properties: slices.Clone(db.Views[0].Properties),
	}
	if err := st.AddView(listView, true); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, opened := makeTesterWithOptions(t, st, nil)

	for _, want := range []string{"计划开发", "界面设计", "质量验收", "进行中", "重要"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in List view, texts=%v", want, tt.Texts())
		}
	}

	// Clicking row checkbox must toggle prop_done WITHOUT opening the record.
	chkInfo, ok := tt.AccessNamed("完成: 计划开发")
	if !ok {
		t.Fatalf("missing checkbox '完成: 计划开发', access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: chkInfo.Bounds.X + chkInfo.Bounds.W/2, Y: chkInfo.Bounds.Y + chkInfo.Bounds.H/2})
	tt.Frame()

	planRec := st.RecordByPath("产品路线图/plan.md")
	if !planRec.Props["prop_done"].Bool {
		t.Fatal("expected checkbox toggle to set prop_done=true")
	}
	if len(*opened) != 0 {
		t.Fatalf("clicking checkbox must NOT fire OnOpenRecord, got %v", *opened)
	}

	// Clicking row title opens record in Side Peek.
	if err := tt.Click("计划开发"); err != nil {
		t.Fatalf("click row title failed: %v", err)
	}
	tt.Frame()
	if len(*opened) != 1 || (*opened)[0] != "side:计划开发" {
		t.Fatalf("expected OnOpenRecord side:计划开发, got %v", *opened)
	}

	// Group List by Status and collapse a group header.
	vc := state.ActiveView().Clone()
	vc.Group = &database.GroupConfig{PropertyID: "prop_status"}
	if err := st.UpdateView(vc); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	hdr, ok := tt.AccessNamed("已完成")
	if !ok {
		t.Fatal("missing List group header 已完成")
	}
	tt.ClickAt(ui.Point{X: hdr.Bounds.X + hdr.Bounds.W/2, Y: hdr.Bounds.Y + hdr.Bounds.H/2})
	tt.Frame()
	if tt.HasText("界面设计") {
		t.Fatalf("expected 已完成 group collapsed hiding 界面设计, texts=%v", tt.Texts())
	}
}

func TestGalleryViewRenderSizesCoverAndLayoutPopover(t *testing.T) {
	st := buildTestStore(t)
	db := st.Database()
	planRec := st.RecordByPath("产品路线图/plan.md")
	planRec.Cover = "assets/hero.png"

	galleryView := database.ViewConfig{
		ID:         "view_gallery",
		Name:       "画廊",
		Type:       database.ViewGallery,
		OpenMode:   dbview.OpenCenterPeek,
		Properties: slices.Clone(db.Views[0].Properties),
		Gallery: &database.GalleryViewConfig{
			CardSize:    "medium",
			CoverSource: "cover",
			ShowIcon:    true,
		},
	}
	if err := st.AddView(galleryView, true); err != nil {
		t.Fatal(err)
	}

	coverBmp := makeTestCoverBitmap(240, 120)
	loadCalls := 0
	state, tt, _, _, opened := makeTesterWithOptions(t, st, func(recPath, imgURL string) *ui.Bitmap {
		if imgURL == "assets/hero.png" {
			loadCalls++
			return coverBmp
		}
		return nil
	})

	if loadCalls == 0 {
		t.Fatal("expected Gallery card to invoke Options.LoadImage for assets/hero.png")
	}
	for _, want := range []string{"计划开发", "界面设计", "质量验收"} {
		if !tt.HasText(want) {
			t.Fatalf("expected %q in Gallery view, texts=%v", want, tt.Texts())
		}
	}

	// Open Layout popover and switch CardSize -> small -> large and preview -> content.
	if err := tt.Click("布局"); err != nil {
		t.Fatalf("open 布局 popover failed: %v", err)
	}
	tt.Frame()
	if !state.LayoutOpen.Peek() {
		t.Fatal("expected LayoutOpen true")
	}
	if err := tt.Click("小"); err != nil {
		t.Fatalf("click 小 size failed: %v", err)
	}
	tt.Frame()
	if got := state.ActiveView().Gallery.CardSize; got != "small" {
		t.Fatalf("CardSize = %q, want small", got)
	}
	if err := tt.Click("大"); err != nil {
		t.Fatalf("click 大 size failed: %v", err)
	}
	tt.Frame()
	if got := state.ActiveView().Gallery.CardSize; got != "large" {
		t.Fatalf("CardSize = %q, want large", got)
	}

	if err := tt.Click("页面封面"); err != nil {
		t.Fatalf("open cover source menu failed: %v", err)
	}
	tt.Frame()
	if err := tt.Click("页面内容"); err != nil {
		t.Fatalf("choose 页面内容 failed: %v", err)
	}
	tt.Frame()
	if got := state.ActiveView().Gallery.CoverSource; got != "content" {
		t.Fatalf("CoverSource = %q, want content", got)
	}
	if !tt.HasText("详细内容。") {
		t.Fatalf("expected page excerpt in content preview mode, texts=%v", tt.Texts())
	}

	// Close popover and click a card to open in Center Peek (configured on this Gallery view).
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("质量验收"); err != nil {
		t.Fatalf("click gallery card failed: %v", err)
	}
	tt.Frame()
	if len(*opened) != 1 || (*opened)[0] != "center:质量验收" {
		t.Fatalf("expected OnOpenRecord center:质量验收, got %v", *opened)
	}
}

func TestDayflowBoardAssigneeFilterPriorityAndKeyboardMove(t *testing.T) {
	root := t.TempDir()
	db := database.NewDefault("研发看板", database.SourceConfig{Type: database.SourceFolder})
	db.Properties = append(db.Properties,
		database.Property{
			ID: "prop_priority", Key: "priority", Name: "优先级", Type: database.PropSelect,
			Options: []database.SelectOption{
				{ID: "p0", Name: "P0 紧急", Color: "red"},
				{ID: "p1", Name: "P1 高", Color: "orange"},
			},
		},
		database.Property{ID: "prop_assignee", Key: "assignee", Name: "负责人", Type: database.PropPerson},
	)
	for i := range db.Views {
		db.Views[i].Properties = append(db.Views[i].Properties,
			database.ViewProperty{PropertyID: "prop_priority", Visible: true},
			database.ViewProperty{PropertyID: "prop_assignee", Visible: true},
		)
	}
	db.Views = append(db.Views, dbview.NewViewConfig(database.ViewBoard, "看板", db))
	rawDB, err := database.EncodeDatabaseMarkdown(db, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "研发看板.db.md", rawDB); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "研发看板/a.md", "---\nstatus: 未开始\npriority: P0 紧急\nassignee:\n  - Alice\ndate: 2026-11-23\n---\n\n# 接口鉴权\n"); err != nil {
		t.Fatal(err)
	}
	if err := vault.Write(root, "研发看板/b.md", "---\nstatus: 进行中\npriority: P1 高\nassignee:\n  - Bob\ndate: 2026-11-28\n---\n\n# 性能优化\n"); err != nil {
		t.Fatal(err)
	}

	st, err := database.Open(root, "研发看板.db.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	if err := tt.Click("看板"); err != nil {
		t.Fatalf("switch to Board failed: %v", err)
	}
	tt.Frame()

	// 1. Overlapping assignee filter avatars & Clear filter.
	aliceBtn, ok := tt.AccessNamed("筛选成员: Alice")
	if !ok {
		t.Fatalf("missing assignee filter Alice, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: aliceBtn.Bounds.X + aliceBtn.Bounds.W/2, Y: aliceBtn.Bounds.Y + aliceBtn.Bounds.H/2})
	tt.Frame()
	if !tt.HasText("接口鉴权") || tt.HasText("性能优化") {
		t.Fatalf("expected only Alice's card visible when filtered, texts=%v", tt.Texts())
	}
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatalf("clear filter failed: %v", err)
	}
	tt.Frame()
	if !tt.HasText("性能优化") {
		t.Fatalf("expected 性能优化 restored after clearing filter, texts=%v", tt.Texts())
	}

	// 2. Focus card 接口鉴权 (status=未开始) and Alt+Right moves to next column (进行中), then Cmd+Z undoes.
	recA := st.RecordByPath("研发看板/a.md")
	if err := tt.Focus(recA.Title); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tt.Key(ui.Alt, ui.KeyRight)
	tt.Frame()
	if got := st.Record(recA.ID).Props["prop_status"].Text; got != "进行中" {
		t.Fatalf("expected Alt+Right move card to 进行中, got %q", got)
	}
	state.Focus()
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if got := st.Record(recA.ID).Props["prop_status"].Text; got != "未开始" {
		t.Fatalf("expected Cmd+Z to undo keyboard card move, got %q", got)
	}

	// 3. Column menu -> Rename column.
	menuBtn, ok := tt.AccessNamed("列菜单: 进行中")
	if !ok {
		t.Fatalf("missing 列菜单: 进行中, access=%v", tt.AccessAll())
	}
	tt.ClickAt(ui.Point{X: menuBtn.Bounds.X + menuBtn.Bounds.W/2, Y: menuBtn.Bounds.Y + menuBtn.Bounds.H/2})
	tt.Frame()
	if err := tt.Click("重命名列"); err != nil {
		t.Fatalf("choose 重命名列 failed: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("研发中")
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := st.RecordByPath("研发看板/b.md").Props["prop_status"].Text; got != "研发中" {
		t.Fatalf("expected column rename to update record status to 研发中, got %q", got)
	}
}

func TestBoardCardCopyTitleContextMenuAndShortcut(t *testing.T) {
	runCase := func(t *testing.T, readOnly bool) {
		t.Helper()
		root := t.TempDir()
		db := database.NewDefault("复制看板", database.SourceConfig{Type: database.SourceFolder})
		boardView := dbview.NewViewConfig(database.ViewBoard, "看板", db)
		db.Views = []database.ViewConfig{boardView}
		db.ActiveView = boardView.ID
		rawDB, err := database.EncodeDatabaseMarkdown(db, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := vault.Write(root, "复制看板.db.md", rawDB); err != nil {
			t.Fatal(err)
		}
		if err := vault.Write(root, "复制看板/a.md", "---\nstatus: 未开始\n---\n\n# 补上 Gerrit 的 build start 消息\n"); err != nil {
			t.Fatal(err)
		}

		st, err := database.Open(root, "复制看板.db.md", nil)
		if err != nil {
			t.Fatal(err)
		}
		emptyRec, err := st.CreateRecord("待填标题", map[string]database.Value{"prop_status": database.TextValue("未开始")}, "")
		if err != nil {
			t.Fatal(err)
		}
		emptyRec.Title = ""

		state := dbview.NewState(st)
		var notices []string
		opts := dbview.Options{
			ReadOnly:     readOnly,
			Now:          time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
			OnOpenRecord: func(rec *database.Record, mode string) {},
			OnNotify: func(msg string) {
				notices = append(notices, msg)
			},
		}
		tt := ui.NewTester(func() {
			c := ui.Current()
			c.SetTheme(ui.LightTheme())
			ui.Column().Key("host").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				dbview.View(state, opts)
			})
		}, 1160, 740)
		tt.SetLocale("zh-Hans")
		tt.Frame()

		recA := st.RecordByPath("复制看板/a.md")
		if recA == nil {
			t.Fatal("missing record 复制看板/a.md")
		}
		cardInfo, ok := tt.AccessByRole(ui.RoleListItem, recA.Title)
		if !ok {
			t.Fatalf("missing board card %q, access=%v", recA.Title, tt.AccessAll())
		}

		// 1. Right-click context menu -> 复制标题.
		tt.SetClipboard("stale-clipboard")
		tt.RightClickAt(ui.Point{X: cardInfo.Bounds.X + cardInfo.Bounds.W/2, Y: cardInfo.Bounds.Y + cardInfo.Bounds.H/2})
		tt.Frame()
		if err := tt.Click("复制标题"); err != nil {
			t.Fatalf("click 复制标题 failed: %v", err)
		}
		tt.Frame()
		if got := tt.Clipboard(); got != recA.Title {
			t.Fatalf("context menu copy got %q, want %q", got, recA.Title)
		}
		if len(notices) != 1 || notices[0] != "已复制标题" {
			t.Fatalf("expected notify 已复制标题, got %v", notices)
		}

		// 2. Focused card Cmd+C copies title.
		tt.SetClipboard("before-shortcut")
		if err := tt.Focus(recA.Title); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyC)
		tt.Frame()
		if got := tt.Clipboard(); got != recA.Title {
			t.Fatalf("Cmd+C copy got %q, want %q", got, recA.Title)
		}
		if len(notices) != 2 || notices[1] != "已复制标题" {
			t.Fatalf("expected second notify 已复制标题, got %v", notices)
		}

		// 3. Inline title editing ignores card-level Cmd+C and preserves editor selection copy.
		if !readOnly {
			tp := st.Database().TitleProperty()
			state.StartEditCell(recA.ID, tp.ID, recA.Title)
			tt.Frame()
			if !tt.Focused(tp.Name) {
				if err := tt.Focus(tp.Name); err != nil {
					t.Fatal(err)
				}
			}
			tt.SetClipboard("during-inline-edit")
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("新标题草稿")
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Key(ui.Cmd, ui.KeyC)
			tt.Frame()
			if len(notices) != 2 {
				t.Fatalf("expected card-level Cmd+C suppressed during inline edit, got notices=%v", notices)
			}
			if got := tt.Clipboard(); got != "新标题草稿" {
				t.Fatalf("expected inline input Cmd+C to copy edited text, got %q", got)
			}
			state.CancelEdit()
			tt.Frame()

			// 3b. Context menu 重命名 starts inline title editing and commits on Enter.
			cardR, ok := tt.Find(recA.Title)
			if !ok {
				t.Fatalf("missing card %q", recA.Title)
			}
			tt.RightClickAt(ui.Point{X: cardR.X + cardR.W/2, Y: cardR.Y + cardR.H/2})
			tt.Frame()
			if err := tt.Click("重命名"); err != nil {
				t.Fatalf("click 重命名 failed: %v", err)
			}
			tt.Frame()
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type("看板改名")
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if got := st.Record(recA.ID).Title; got != "看板改名" {
				t.Fatalf("expected board card renamed to 看板改名, got %q", got)
			}
			// Restore original title for subsequent assertions.
			_, _ = st.SetCell(recA.ID, tp.ID, database.TextValue("卡片 A"))
			tt.Frame()
		}

		// 4. Empty title does not overwrite clipboard or emit notify.
		tt.SetClipboard("keep-clipboard")
		emptyCard, ok := tt.AccessByRole(ui.RoleListItem, "未命名")
		if !ok {
			t.Fatalf("missing empty title card, access=%v", tt.AccessAll())
		}
		// Force empty record title in store without triggering full reload before focusing.
		st.Record(emptyRec.ID).Title = ""
		tt.ClickAt(ui.Point{X: emptyCard.Bounds.X + emptyCard.Bounds.W/2, Y: emptyCard.Bounds.Y + emptyCard.Bounds.H/2})
		tt.Frame()
		tt.Key(ui.Cmd, ui.KeyC)
		tt.Frame()
		if got := tt.Clipboard(); got != "keep-clipboard" {
			t.Fatalf("empty title must not overwrite clipboard, got %q", got)
		}
		if len(notices) != 2 {
			t.Fatalf("empty title must not notify, got %v", notices)
		}
	}

	t.Run("editable", func(t *testing.T) { runCase(t, false) })
	t.Run("readonly", func(t *testing.T) { runCase(t, true) })
}

func TestBoardEmptyGroupColumnShowsLabelNotRenameInput(t *testing.T) {
	st := buildTestStore(t)
	unassigned, err := st.CreateRecord("待归类酒店", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	db := st.Database()
	boardView := dbview.NewViewConfig(database.ViewBoard, "看板", db)
	boardView.Group = &database.GroupConfig{PropertyID: "prop_status", StatusBy: "option"}
	if err := st.AddView(boardView, true); err != nil {
		t.Fatal(err)
	}

	state, tt, _, _, _ := makeTesterWithOptions(t, st, nil)
	// Scroll right enough if needed so the trailing "无状态" column is visible on screen.
	state.BoardScrollX.ScrollTo(600, 0)
	tt.Frame()

	if _, ok := tt.Find("无状态"); !ok {
		t.Fatalf("expected visible empty-status column header '无状态', texts=%v", tt.Texts())
	}
	if _, hasRenameInput := tt.AccessByRole(ui.RoleTextField, "重命名列"); hasRenameInput {
		t.Fatal("empty-status column unexpectedly rendered column rename TextField")
	}
	if tt.HasText("保存") {
		t.Fatalf("empty-status column unexpectedly rendered 保存 button, texts=%v", tt.Texts())
	}
	if _, hasMenu := tt.AccessNamed("列菜单: 无状态"); hasMenu {
		t.Fatal("empty-status column must not expose rename column menu")
	}

	// Clicking the empty-status column header must not enter rename mode or mutate record status.
	if err := tt.Click("无状态"); err != nil {
		t.Fatalf("click 无状态 failed: %v", err)
	}
	tt.Frame()
	if _, hasRenameInput := tt.AccessByRole(ui.RoleTextField, "重命名列"); hasRenameInput {
		t.Fatal("clicking 无状态 entered rename mode")
	}
	if got := st.Record(unassigned.ID).Props["prop_status"].Text; got != "" {
		t.Fatalf("unassigned record status mutated to %q", got)
	}

	// Renaming a real status column still works cleanly.
	state.BoardScrollX.ScrollTo(0, 0)
	tt.Frame()
	state.BoardRenamingColKey.Set("进行中")
	state.BoardRenamingColDraft = "开发中"
	tt.Frame()
	if _, hasRenameInput := tt.AccessByRole(ui.RoleTextField, "重命名列"); !hasRenameInput {
		t.Fatal("expected rename input for real status column 进行中")
	}
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click 保存 for real column rename failed: %v", err)
	}
	tt.Frame()
	if got := st.RecordByPath("产品路线图/plan.md").Props["prop_status"].Text; got != "开发中" {
		t.Fatalf("expected plan.md status renamed to 开发中, got %q", got)
	}
	if got := st.Record(unassigned.ID).Props["prop_status"].Text; got != "" {
		t.Fatalf("renaming real column mutated unassigned record status to %q", got)
	}
}
