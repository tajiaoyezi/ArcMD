package editor

import (
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/mindmap"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type mapBreadcrumb struct {
	ID   string
	Text string
}

func (m *MindMap) setFocusRoot(id string) {
	if id == m.title.ID {
		id = ""
	}
	if m.focusRoot == id {
		return
	}
	m.focusRoot = id
	m.layoutRevision++
	m.CenterAndFit()
}

func (m *MindMap) setHeadingsOnly(on bool) {
	if m.headingsOnly == on {
		return
	}
	m.headingsOnly = on
	m.layoutRevision++
	m.CenterAndFit()
}

// viewTree returns the active root, flattened items and breadcrumb trail for
// the current view (either the full map or a focused branch subtree).
func (m *MindMap) viewTree() (mindmap.Item, []mindmap.Item, []mapBreadcrumb) {
	if m.focusRoot == "" || m.focusRoot == m.title.ID {
		return m.title, m.items, nil
	}
	idx := -1
	for i, it := range m.items {
		if it.ID == m.focusRoot {
			idx = i
			break
		}
	}
	if idx < 0 {
		m.focusRoot = ""
		return m.title, m.items, nil
	}

	root := m.items[idx]
	baseDepth := root.Depth
	root.Depth = 0

	var sub []mindmap.Item
	for j := idx + 1; j < len(m.items); j++ {
		if m.items[j].Depth <= baseDepth {
			break
		}
		it := m.items[j]
		it.Depth -= baseDepth + 1
		sub = append(sub, it)
	}

	// Build ancestor chain from the document root down to the focused branch.
	var ancestors []mapBreadcrumb
	wantDepth := baseDepth
	for j := idx - 1; j >= 0 && wantDepth > 0; j-- {
		if m.items[j].Depth < wantDepth {
			ancestors = append(ancestors, mapBreadcrumb{ID: m.items[j].ID, Text: m.items[j].Text})
			wantDepth = m.items[j].Depth
		}
	}
	crumbs := make([]mapBreadcrumb, 0, len(ancestors)+2)
	crumbs = append(crumbs, mapBreadcrumb{ID: "", Text: m.title.Text})
	for i := len(ancestors) - 1; i >= 0; i-- {
		crumbs = append(crumbs, ancestors[i])
	}
	crumbs = append(crumbs, mapBreadcrumb{ID: root.ID, Text: root.Text})
	return root, sub, crumbs
}

// focusBreadcrumbs draws the floating Arc-style breadcrumb bar while focused
// on a branch so the user can step up or return to the full document.
func (m *MindMap) focusBreadcrumbs(t *ui.Theme, crumbs []mapBreadcrumb) {
	bg := t.Background.Alpha(.92)
	bar := ui.Row().Key("map-breadcrumbs").Style(s.Position(s.Absolute), s.Left(10), s.Top(10), s.Height(28), s.Padding(0, 6, 0, 8), s.Gap(2), s.Align(s.Center), s.Background(bg), s.BorderWidth(1), s.BorderColor(t.Border.Alpha(.75)), s.Radius(8), s.Shadow(s.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: t.Text.Alpha(.08)}))
	bar.Children(func() {
		for i, cr := range crumbs {
			if i > 0 {
				ui.Text("›").Style(s.FontSize(11), s.TextColor(t.TextMuted.Alpha(.7)), s.NoWrap(true))
			}
			label := cr.Text
			if rs := []rune(strings.TrimSpace(label)); len(rs) > 18 {
				label = string(rs[:17]) + "…"
			}
			last := i == len(crumbs)-1
			if last {
				ui.Text(label).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(t.Text), s.NoWrap(true))
				continue
			}
			b := ui.ButtonBase().Key("crumb:"+cr.ID).Style(s.Height(22), s.Padding(0, 4, 0, 4), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label(label).Tooltip(cr.Text).KeepFocus()
			b.Style(s.Hover(s.Background(t.Text.Alpha(.06))))
			b.Children(func() {
				ui.Text(label).Style(s.FontSize(11.5), s.TextColor(t.TextMuted), s.NoWrap(true))
			})
			b.OnClick(func() {
				m.setFocusRoot(cr.ID)
				m.refresh()
			})
		}
		exitBtn := ui.ButtonBase().Key("crumb-exit").Style(s.Width(20), s.Height(20)).Style(s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer)).Label(i18n.T("退出聚焦")).Tooltip(i18n.T("退出聚焦 (Esc)")).KeepFocus()
		exitBtn.Style(s.Hover(s.Background(t.Text.Alpha(.08))))
		exitBtn.Children(func() {
			ui.Icon(iconClose).Style(s.FontSize(12), s.TextColor(t.TextMuted))
		})
		exitBtn.OnClick(func() {
			m.setFocusRoot("")
			m.refresh()
		})
	})
}

func blockIndexByID(blocks []*document.Block, id string) int {
	for i, b := range blocks {
		if b.ID == id {
			return i
		}
	}
	return -1
}

// branchSpan returns the contiguous [start, end) range in e.Doc.Blocks that
// belongs to nodeID and all of its descendants in the mind map.
func (m *MindMap) branchSpan(e *Editor, nodeID string) (start, end int, ok bool) {
	if e == nil || e.Doc == nil || len(e.Doc.Blocks) == 0 || nodeID == "" {
		return 0, 0, false
	}
	if nodeID == m.title.ID {
		if nodeID == "__map_root__" {
			return 0, len(e.Doc.Blocks), true
		}
		idx := blockIndexByID(e.Doc.Blocks, nodeID)
		if idx < 0 {
			return 0, 0, false
		}
		return idx, len(e.Doc.Blocks), true
	}
	itemIdx := -1
	for i, it := range m.items {
		if it.ID == nodeID {
			itemIdx = i
			break
		}
	}
	if itemIdx < 0 {
		return 0, 0, false
	}
	start = blockIndexByID(e.Doc.Blocks, nodeID)
	if start < 0 {
		return 0, 0, false
	}
	baseDepth := m.items[itemIdx].Depth
	end = len(e.Doc.Blocks)
	for j := itemIdx + 1; j < len(m.items); j++ {
		if m.items[j].Depth <= baseDepth {
			if next := blockIndexByID(e.Doc.Blocks, m.items[j].ID); next > start {
				end = next
			}
			break
		}
	}
	return start, end, true
}

// nodeHasChildInFullMap reports whether nodeID has at least one child node in
// the full mind map (independent of current fold state).
func (m *MindMap) nodeHasChildInFullMap(nodeID string) bool {
	if nodeID == m.title.ID {
		return len(m.items) > 0
	}
	for i, it := range m.items {
		if it.ID == nodeID {
			return i+1 < len(m.items) && m.items[i+1].Depth > it.Depth
		}
	}
	return false
}

func (m *MindMap) nodeTitle(e *Editor, nodeID string) string {
	if nodeID == m.title.ID {
		return strings.TrimSpace(m.title.Text)
	}
	if e != nil && e.Doc != nil {
		if idx := blockIndexByID(e.Doc.Blocks, nodeID); idx >= 0 {
			if text := strings.TrimSpace(e.Doc.Blocks[idx].Text()); text != "" {
				return text
			}
		}
	}
	for _, it := range m.items {
		if it.ID == nodeID {
			return strings.TrimSpace(it.Text)
		}
	}
	return i18n.T("未命名")
}

// branchMarkdown serializes the document blocks of nodeID's branch to clean
// Markdown. When normalizeHeadings is true (for extracting to a standalone
// note), heading levels are shifted so the branch root starts at H1.
func (m *MindMap) branchMarkdown(e *Editor, nodeID string, normalizeHeadings bool) string {
	start, end, ok := m.branchSpan(e, nodeID)
	if !ok {
		return ""
	}
	clones := make([]*document.Block, 0, end-start)
	headingShift := 0
	if normalizeHeadings && e.Doc.Blocks[start].Kind == "heading" && e.Doc.Blocks[start].Level > 1 {
		headingShift = e.Doc.Blocks[start].Level - 1
	}
	for i := start; i < end; i++ {
		c := e.Doc.Blocks[i].Clone()
		if headingShift > 0 && c.Kind == "heading" {
			c.Level = max(1, c.Level-headingShift)
		}
		clones = append(clones, c)
	}
	return strings.TrimSpace(ExportMarkdown(&document.Document{Blocks: clones}))
}

// branchPlainOutline exports nodeID's subtree as an indented plain-text outline.
func (m *MindMap) branchPlainOutline(nodeID string) string {
	var b strings.Builder
	if nodeID == m.title.ID {
		b.WriteString(strings.TrimSpace(m.title.Text))
		for _, it := range m.items {
			b.WriteByte('\n')
			b.WriteString(strings.Repeat("  ", it.Depth))
			b.WriteString("- ")
			b.WriteString(strings.TrimSpace(strings.ReplaceAll(it.Text, "\n", " ")))
		}
		return b.String()
	}
	idx := -1
	for i, it := range m.items {
		if it.ID == nodeID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ""
	}
	baseDepth := m.items[idx].Depth
	b.WriteString(strings.TrimSpace(strings.ReplaceAll(m.items[idx].Text, "\n", " ")))
	for j := idx + 1; j < len(m.items); j++ {
		if m.items[j].Depth <= baseDepth {
			break
		}
		b.WriteByte('\n')
		b.WriteString(strings.Repeat("  ", m.items[j].Depth-baseDepth-1))
		b.WriteString("- ")
		b.WriteString(strings.TrimSpace(strings.ReplaceAll(m.items[j].Text, "\n", " ")))
	}
	return b.String()
}

// siblingNodeID returns the previous (dir < 0) or next (dir > 0) sibling of
// nodeID at the same depth under the same parent in m.items.
func (m *MindMap) siblingNodeID(nodeID string, dir int) string {
	if nodeID == "" || nodeID == m.title.ID {
		return ""
	}
	idx := -1
	for i, it := range m.items {
		if it.ID == nodeID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return ""
	}
	depth := m.items[idx].Depth
	if dir < 0 {
		for j := idx - 1; j >= 0; j-- {
			if m.items[j].Depth < depth {
				return ""
			}
			if m.items[j].Depth == depth {
				return m.items[j].ID
			}
		}
		return ""
	}
	for j := idx + 1; j < len(m.items); j++ {
		if m.items[j].Depth < depth {
			return ""
		}
		if m.items[j].Depth == depth {
			return m.items[j].ID
		}
	}
	return ""
}

// movedBranchOrder returns the block order after swapping nodeID's branch
// with its previous (dir < 0) or next (dir > 0) sibling, or nil when there is
// no such sibling or the swap would change the level of any node. Siblings in
// the map need not be siblings in the document: an intro paragraph and the
// "## A" after it are both children of "# Root", but moved below A's body the
// paragraph would become A's child.
func (m *MindMap) movedBranchOrder(e *Editor, nodeID string, dir int) []*document.Block {
	if e == nil || e.Doc == nil {
		return nil
	}
	sibID := m.siblingNodeID(nodeID, dir)
	if sibID == "" {
		return nil
	}
	a0, a1, okA := m.branchSpan(e, nodeID)
	b0, b1, okB := m.branchSpan(e, sibID)
	if !okA || !okB {
		return nil
	}
	if dir < 0 {
		a0, a1, b0, b1 = b0, b1, a0, a1
	}
	// [a0, a1) comes first, then whatever lies between, then [b0, b1).
	if a1 > b0 {
		return nil
	}
	blocks := e.Doc.Blocks
	next := make([]*document.Block, 0, len(blocks))
	next = append(next, blocks[:a0]...)
	next = append(next, blocks[b0:b1]...)
	next = append(next, blocks[a1:b0]...)
	next = append(next, blocks[a0:a1]...)
	next = append(next, blocks[b1:]...)
	start := 0
	if e.Doc.HasPageTitle() {
		start = 1
	}
	depths := make(map[string]int, len(blocks))
	walkMapBlocks(blocks, start, m.headingsOnly, m.importHints, m.newNode, func(b *document.Block, depth, _ int, shown bool) {
		if shown {
			depths[b.ID] = depth
		}
	})
	same := true
	walkMapBlocks(next, start, m.headingsOnly, m.importHints, m.newNode, func(b *document.Block, depth, _ int, shown bool) {
		if was, ok := depths[b.ID]; shown != ok || (ok && was != depth) {
			same = false
		}
	})
	if !same {
		return nil
	}
	return next
}

func (m *MindMap) canMoveBranch(e *Editor, nodeID string, dir int) bool {
	return m.movedBranchOrder(e, nodeID, dir) != nil
}

func (m *MindMap) moveBranch(e *Editor, nodeID string, dir int) bool {
	if e == nil || e.ReadOnly {
		return false
	}
	next := m.movedBranchOrder(e, nodeID, dir)
	if next == nil {
		return false
	}
	e.Engine.Edit(func() {
		e.Doc.Blocks = next
		e.Engine.FocusBlock(nodeID)
	})
	e.sync()
	m.selected = nodeID
	m.locatePending = true
	return true
}

// mapMaxIndent is the deepest Block.Indent Document.Validate accepts.
const mapMaxIndent = 12

// canAddChild reports whether nodeID's block can own other blocks. A quote,
// code block, table or picture cannot, so a "child" added to one would land
// beside it.
func (m *MindMap) canAddChild(e *Editor, nodeID string) bool {
	if e == nil || e.ReadOnly {
		return false
	}
	if nodeID == "__map_root__" {
		return true
	}
	b := e.blockByID(nodeID)
	return b != nil && (b.Kind == "heading" || b.Kind == "paragraph" || ownsIndented(b.Kind))
}

// ownsIndented reports whether a block of kind owns the deeper blocks after it.
func ownsIndented(kind string) bool { return isList(kind) || kind == "toggle" }

func (m *MindMap) addChildNode(e *Editor, nodeID, mode string) bool {
	if e == nil || e.ReadOnly {
		return false
	}
	start, end, ok := m.branchSpan(e, nodeID)
	if !ok {
		return false
	}
	var newBlk *document.Block
	promoteParagraph := false
	if nodeID == "__map_root__" {
		if mode == "todo" {
			newBlk = &document.Block{ID: document.NewID(), Kind: "task", Runs: []document.Run{{Text: ""}}}
		} else {
			newBlk = &document.Block{ID: document.NewID(), Kind: "heading", Level: 2, Runs: []document.Run{{Text: ""}}}
		}
	} else {
		parent := e.Doc.Blocks[start]
		if !m.canAddChild(e, nodeID) {
			m.notify(i18n.T("此类内容块不能包含子节点，可按 Enter 添加同级节点"))
			return false
		}
		// A child of a list item, toggle or paragraph sits one indent deeper, and
		// Document.Validate refuses to save past mapMaxIndent. Clamping would
		// quietly add a sibling instead, so refuse and say why.
		if (ownsIndented(parent.Kind) || parent.Kind == "paragraph") && parent.Indent >= mapMaxIndent {
			m.notify(i18n.T("已达到最大缩进层级，无法添加子节点"))
			return false
		}
		switch {
		case mode == "todo":
			indent := 0
			if ownsIndented(parent.Kind) {
				indent = parent.Indent + 1
			} else if parent.Kind == "paragraph" {
				promoteParagraph = true
				indent = parent.Indent + 1
			}
			newBlk = &document.Block{ID: document.NewID(), Kind: "task", Indent: indent, Runs: []document.Run{{Text: ""}}}
		case parent.Kind == "heading":
			if parent.Level < 6 {
				newBlk = &document.Block{ID: document.NewID(), Kind: "heading", Level: parent.Level + 1, Runs: []document.Run{{Text: ""}}}
			} else {
				newBlk = &document.Block{ID: document.NewID(), Kind: "bullet", Runs: []document.Run{{Text: ""}}}
			}
		case isList(parent.Kind):
			newBlk = &document.Block{ID: document.NewID(), Kind: parent.Kind, Indent: parent.Indent + 1, Runs: []document.Run{{Text: ""}}}
		default: // a paragraph or toggle, see canAddChild
			promoteParagraph = parent.Kind == "paragraph"
			newBlk = &document.Block{ID: document.NewID(), Kind: "bullet", Indent: parent.Indent + 1, Runs: []document.Run{{Text: ""}}}
		}
	}
	if m.headingsOnly && newBlk.Kind != "heading" {
		m.headingsOnly = false
	}
	m.tree.SetFolded(nodeID, false)
	e.Engine.Edit(func() {
		blocks := e.Doc.Blocks
		if promoteParagraph && start < len(blocks) && blocks[start].Kind == "paragraph" {
			blocks[start].Kind = "bullet"
		}
		next := make([]*document.Block, 0, len(blocks)+1)
		next = append(next, blocks[:end]...)
		next = append(next, newBlk)
		next = append(next, blocks[end:]...)
		e.Doc.Blocks = next
		e.Engine.FocusBlock(newBlk.ID)
	})
	e.sync()
	m.selected = newBlk.ID
	m.newNode = newBlk.ID
	m.locatePending = true
	e.RevealBlock(newBlk.ID)
	return true
}

func (m *MindMap) addSiblingNode(e *Editor, nodeID string) bool {
	if e == nil || e.ReadOnly || nodeID == "" || nodeID == m.title.ID {
		return false
	}
	start, end, ok := m.branchSpan(e, nodeID)
	if !ok {
		return false
	}
	cur := e.Doc.Blocks[start]
	var newBlk *document.Block
	switch {
	case cur.Kind == "heading":
		newBlk = &document.Block{ID: document.NewID(), Kind: "heading", Level: cur.Level, Runs: []document.Run{{Text: ""}}}
	case isList(cur.Kind):
		newBlk = &document.Block{ID: document.NewID(), Kind: cur.Kind, Indent: cur.Indent, Runs: []document.Run{{Text: ""}}}
	default:
		newBlk = &document.Block{ID: document.NewID(), Kind: "paragraph", Indent: cur.Indent, Runs: []document.Run{{Text: ""}}}
	}
	e.Engine.Edit(func() {
		blocks := e.Doc.Blocks
		next := make([]*document.Block, 0, len(blocks)+1)
		next = append(next, blocks[:end]...)
		next = append(next, newBlk)
		next = append(next, blocks[end:]...)
		e.Doc.Blocks = next
		e.Engine.FocusBlock(newBlk.ID)
	})
	e.sync()
	m.selected = newBlk.ID
	m.newNode = newBlk.ID
	m.locatePending = true
	e.RevealBlock(newBlk.ID)
	return true
}

func (m *MindMap) deleteBranch(e *Editor, nodeID string) bool {
	if e == nil || e.ReadOnly || nodeID == "" || nodeID == m.title.ID {
		return false
	}
	start, end, ok := m.branchSpan(e, nodeID)
	if !ok {
		return false
	}
	e.Engine.Edit(func() {
		blocks := e.Doc.Blocks
		next := make([]*document.Block, 0, max(1, len(blocks)-(end-start)))
		next = append(next, blocks[:start]...)
		next = append(next, blocks[end:]...)
		if len(next) == 0 {
			next = []*document.Block{document.NewBlock("paragraph", "")}
		}
		e.Doc.Blocks = next
		focusIdx := min(start, len(next)-1)
		e.Engine.FocusBlock(next[focusIdx].ID)
	})
	if m.focusRoot == nodeID {
		m.focusRoot = ""
	}
	e.sync()
	m.locatePending = true
	return true
}

func (m *MindMap) deleteOnlyNode(e *Editor, nodeID string) bool {
	if e == nil || e.ReadOnly || nodeID == "" || nodeID == m.title.ID {
		return false
	}
	start, end, ok := m.branchSpan(e, nodeID)
	if !ok {
		return false
	}
	removed := e.Doc.Blocks[start]
	e.Engine.Edit(func() {
		blocks := e.Doc.Blocks
		for i := start + 1; i < end; i++ {
			b := blocks[i]
			switch {
			case removed.Kind == "heading" && b.Kind == "heading" && b.Level > 1:
				b.Level--
			case ownsIndented(removed.Kind) && b.Indent > 0:
				b.Indent--
			}
		}
		next := make([]*document.Block, 0, max(1, len(blocks)-1))
		next = append(next, blocks[:start]...)
		next = append(next, blocks[start+1:]...)
		if len(next) == 0 {
			next = []*document.Block{document.NewBlock("paragraph", "")}
		}
		e.Doc.Blocks = next
		focusIdx := min(start, len(next)-1)
		e.Engine.FocusBlock(next[focusIdx].ID)
	})
	if m.focusRoot == nodeID {
		m.focusRoot = ""
	}
	e.sync()
	m.locatePending = true
	return true
}

func (m *MindMap) extractBranch(e *Editor, nodeID string) bool {
	if e == nil || e.ReadOnly || nodeID == "" || nodeID == m.title.ID || m.actions.ExtractBranch == nil {
		return false
	}
	start, end, ok := m.branchSpan(e, nodeID)
	if !ok {
		return false
	}
	title := m.nodeTitle(e, nodeID)
	md := m.branchMarkdown(e, nodeID, true)
	if md == "" {
		return false
	}
	linkTarget, created := m.actions.ExtractBranch(title, md)
	if !created || strings.TrimSpace(linkTarget) == "" {
		return false
	}
	orig := e.Doc.Blocks[start]
	kind := "paragraph"
	indent := 0
	if isList(orig.Kind) {
		kind = orig.Kind
		indent = orig.Indent
	}
	linkBlk := &document.Block{
		ID:     document.NewID(),
		Kind:   kind,
		Indent: indent,
		Runs:   []document.Run{{Text: "[[" + linkTarget + "]]"}},
	}
	e.Engine.Edit(func() {
		blocks := e.Doc.Blocks
		next := make([]*document.Block, 0, len(blocks)-(end-start)+1)
		next = append(next, blocks[:start]...)
		next = append(next, linkBlk)
		next = append(next, blocks[end:]...)
		e.Doc.Blocks = next
		e.Engine.FocusBlock(linkBlk.ID)
	})
	if m.focusRoot == nodeID {
		m.focusRoot = ""
	}
	e.sync()
	m.selected = linkBlk.ID
	m.locatePending = true
	return true
}

func (m *MindMap) notify(msg string) {
	if m.actions.Notify != nil && msg != "" {
		m.actions.Notify(msg)
	}
}

func (m *MindMap) buildNodeMenu(menu *PopupMenu, e *Editor, nodeID string, viewItems []mindmap.Item) {
	c := ui.Current()
	isRoot := nodeID == m.title.ID
	isFocusedRoot := m.focusRoot != "" && nodeID == m.focusRoot
	hasKids := m.tree.HasChildren(nodeID)
	hasChildInFull := m.nodeHasChildInFullMap(nodeID)
	canEdit := e != nil && !e.ReadOnly
	writeClip := c.WriteClipboard

	if nodeID != "__map_root__" {
		GlassMenuItem(menu, iconPencil, i18n.T("在文档中编辑")).OnClick(func() {
			m.selected = nodeID
			e.RevealBlock(nodeID)
			m.refresh()
		})
	}
	if isFocusedRoot {
		GlassMenuItem(menu, iconClose, i18n.T("退出聚焦")).OnClick(func() {
			m.setFocusRoot("")
			m.refresh()
		})
	} else if !isRoot && hasChildInFull {
		GlassMenuItem(menu, iconMapCenter, i18n.T("聚焦此分支")).OnClick(func() {
			m.setFocusRoot(nodeID)
			m.refresh()
		})
	}
	if hasKids && !isRoot && !isFocusedRoot {
		if m.tree.IsFolded(nodeID) {
			GlassMenuItem(menu, iconChevron, i18n.T("展开子分支")).OnClick(func() {
				m.tree.SetFolded(nodeID, false)
				m.refresh()
			})
		} else {
			GlassMenuItem(menu, iconChevronUp, i18n.T("折叠子分支")).OnClick(func() {
				m.tree.SetFolded(nodeID, true)
				m.refresh()
			})
		}
	}
	if m.tree.HasFoldableDescendant(nodeID) {
		if m.tree.HasFoldedDescendant(viewItems, nodeID) {
			GlassMenuItem(menu, iconMapExpand, i18n.T("展开所有子分支")).OnClick(func() {
				m.tree.FoldSubtree(viewItems, nodeID, false)
				m.refresh()
			})
		} else {
			GlassMenuItem(menu, iconMapCollapse, i18n.T("折叠所有子分支")).OnClick(func() {
				m.tree.FoldSubtree(viewItems, nodeID, true)
				m.refresh()
			})
		}
	}

	if canEdit {
		menu.Separator()
		canChild := m.canAddChild(e, nodeID)
		GlassSubmenuItem(menu, iconPlus, i18n.T("添加"), func(sub *PopupMenu) {
			GlassMenuItem(sub, iconPlus, i18n.T("添加子节点")).Disabled(!canChild).OnClick(func() {
				m.addChildNode(e, nodeID, "auto")
				m.refresh()
			})
			if !isRoot {
				GlassMenuItem(sub, iconPlus, i18n.T("添加同级节点")).OnClick(func() {
					m.addSiblingNode(e, nodeID)
					m.refresh()
				})
			}
			GlassMenuItem(sub, iconTodo, i18n.T("添加子任务")).Disabled(!canChild).OnClick(func() {
				m.addChildNode(e, nodeID, "todo")
				m.refresh()
			})
		})
		if !isRoot {
			canUp := m.canMoveBranch(e, nodeID, -1)
			canDown := m.canMoveBranch(e, nodeID, 1)
			GlassMenuItem(menu, iconArrowUp, i18n.T("上移分支")).Disabled(!canUp).OnClick(func() {
				m.moveBranch(e, nodeID, -1)
				m.refresh()
			})
			GlassMenuItem(menu, iconArrowDown, i18n.T("下移分支")).Disabled(!canDown).OnClick(func() {
				m.moveBranch(e, nodeID, 1)
				m.refresh()
			})
		}
	}

	menu.Separator()
	if canEdit && !isRoot {
		GlassMenuItem(menu, iconScissors, i18n.T("剪切分支")).OnClick(func() {
			if md := m.branchMarkdown(e, nodeID, false); md != "" && writeClip != nil {
				writeClip(md)
			}
			m.deleteBranch(e, nodeID)
			m.refresh()
		})
	}
	GlassSubmenuItem(menu, iconCopy, i18n.T("复制分支为"), func(sub *PopupMenu) {
		GlassMenuItem(sub, iconFileCode, "Markdown").OnClick(func() {
			if md := m.branchMarkdown(e, nodeID, false); md != "" && writeClip != nil {
				writeClip(md)
				m.notify(i18n.T("已复制分支 Markdown"))
			}
		})
		GlassMenuItem(sub, iconOutline, i18n.T("纯文本大纲")).OnClick(func() {
			if txt := m.branchPlainOutline(nodeID); txt != "" && writeClip != nil {
				writeClip(txt)
				m.notify(i18n.T("已复制纯文本大纲"))
			}
		})
		if m.actions.CopyPNG != nil {
			GlassMenuItem(sub, iconImage, i18n.T("PNG 图片")).OnClick(func() {
				m.actions.CopyPNG(nodeID)
			})
		}
	})
	if m.actions.ExportPNG != nil || m.actions.ExportSVG != nil {
		GlassSubmenuItem(menu, iconExternalLink, i18n.T("导出分支为"), func(sub *PopupMenu) {
			if m.actions.ExportPNG != nil {
				GlassMenuItem(sub, iconImage, i18n.T("PNG 图片…")).OnClick(func() {
					m.actions.ExportPNG(nodeID)
				})
			}
			if m.actions.ExportSVG != nil {
				GlassMenuItem(sub, iconFileCode, i18n.T("SVG 矢量图…")).OnClick(func() {
					m.actions.ExportSVG(nodeID)
				})
			}
		})
	}
	if canEdit && !isRoot && m.actions.ExtractBranch != nil {
		GlassMenuItem(menu, iconFileDoc, i18n.T("提取为新文档")).OnClick(func() {
			m.extractBranch(e, nodeID)
			m.refresh()
		})
	}

	if canEdit && !isRoot {
		menu.Separator()
		GlassDangerMenuItem(menu, iconTrash, i18n.T("删除整个分支")).OnClick(func() {
			m.deleteBranch(e, nodeID)
			m.refresh()
		})
		if hasChildInFull {
			GlassDangerMenuItem(menu, iconTrash, i18n.T("仅删除当前节点")).OnClick(func() {
				m.deleteOnlyNode(e, nodeID)
				m.refresh()
			})
		}
	}
}

func (m *MindMap) buildCanvasMenu(menu *PopupMenu, viewItems []mindmap.Item, bothSides bool, setBothSides func(bool)) {
	GlassSubmenuItem(menu, iconOutline, i18n.T("显示层级"), func(sub *PopupMenu) {
		sub.Item(i18n.T("仅显示第 1 层")).OnClick(func() {
			m.tree.ShowDepth(viewItems, 1)
			m.locatePending = true
			m.refresh()
		})
		sub.Item(i18n.T("展开到第 2 层")).OnClick(func() {
			m.tree.ShowDepth(viewItems, 2)
			m.locatePending = true
			m.refresh()
		})
		sub.Item(i18n.T("展开到第 3 层")).OnClick(func() {
			m.tree.ShowDepth(viewItems, 3)
			m.locatePending = true
			m.refresh()
		})
		sub.Separator()
		sub.Item(i18n.T("展开全部")).OnClick(func() {
			m.tree.ShowDepth(viewItems, 0)
			m.locatePending = true
			m.refresh()
		})
	})
	GlassCheckMenuItem(menu, iconHeading1, i18n.T("仅看标题大纲"), m.headingsOnly).OnClick(func() {
		m.setHeadingsOnly(!m.headingsOnly)
		m.refresh()
	})
	if m.focusRoot != "" {
		GlassMenuItem(menu, iconClose, i18n.T("退出聚焦")).OnClick(func() {
			m.setFocusRoot("")
			m.refresh()
		})
	}

	menu.Separator()
	GlassCheckMenuItem(menu, iconMapOneSide, i18n.T("单侧布局"), !bothSides).OnClick(func() {
		if bothSides && setBothSides != nil {
			setBothSides(false)
			m.locatePending = true
			m.refresh()
		}
	})
	GlassCheckMenuItem(menu, iconMapBothSides, i18n.T("双侧布局"), bothSides).OnClick(func() {
		if !bothSides && setBothSides != nil {
			setBothSides(true)
			m.locatePending = true
			m.refresh()
		}
	})
	GlassMenuItem(menu, iconMapCenter, i18n.T("居中并适应画布")).OnClick(func() {
		m.CenterAndFit()
		m.refresh()
	})
	GlassMenuItem(menu, iconFit, i18n.T("重置缩放 (100%)")).OnClick(func() {
		m.autoFit = false
		m.fitRequested = false
		m.zoom = 1
		m.locatePending = true
		m.refresh()
	})

	if m.actions.CopyPNG != nil || m.actions.ExportPNG != nil || m.actions.ExportSVG != nil {
		menu.Separator()
		targetID := m.focusRoot
		GlassSubmenuItem(menu, iconExternalLink, i18n.T("导出导图"), func(sub *PopupMenu) {
			if m.actions.CopyPNG != nil {
				GlassMenuItem(sub, iconCopy, i18n.T("复制为 PNG 图片")).OnClick(func() {
					m.actions.CopyPNG(targetID)
				})
			}
			if m.actions.ExportPNG != nil {
				GlassMenuItem(sub, iconImage, i18n.T("导出 PNG…")).OnClick(func() {
					m.actions.ExportPNG(targetID)
				})
			}
			if m.actions.ExportSVG != nil {
				GlassMenuItem(sub, iconFileCode, i18n.T("导出 SVG…")).OnClick(func() {
					m.actions.ExportSVG(targetID)
				})
			}
		})
	}
}

// exportSubtree resolves the root and items for exporting either the whole map
// (branchID == "") or a single branch subtree.
func (m *MindMap) exportSubtree(e *Editor, o Options, branchID string) (mindmap.Item, []mindmap.Item, string) {
	if m.wrapWidth <= 0 {
		m.wrapWidth = 360
	}
	m.sync(e, o)
	if branchID == "" || branchID == m.title.ID {
		return m.title, m.items, strings.TrimSpace(m.title.Text)
	}
	idx := -1
	for i, it := range m.items {
		if it.ID == branchID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return m.title, m.items, strings.TrimSpace(m.title.Text)
	}
	root := m.items[idx]
	baseDepth := root.Depth
	root.Depth = 0
	var sub []mindmap.Item
	for j := idx + 1; j < len(m.items); j++ {
		if m.items[j].Depth <= baseDepth {
			break
		}
		it := m.items[j]
		it.Depth -= baseDepth + 1
		sub = append(sub, it)
	}
	return root, sub, strings.TrimSpace(root.Text)
}

// ExportSVG renders the whole mind map (branchID == "") or a single branch as
// a standalone vector SVG string.
func (m *MindMap) ExportSVG(e *Editor, o Options, colors []s.Color, bothSides bool, branchID string) (string, string) {
	root, items, name := m.exportSubtree(e, o, branchID)
	svg := mindmap.ExportSVG(&m.tree, root, items, mindmap.Options{
		Colors:    colors,
		MaxWidth:  m.wrapWidth,
		BothSides: bothSides && branchID == "",
	})
	return svg, name
}

// RenderExportView builds a standalone offscreen view for PNG export and
// returns its natural dimensions (including padding).
func (m *MindMap) RenderExportView(e *Editor, o Options, colors []s.Color, bothSides bool, branchID string) (width, height float32, name string) {
	root, items, title := m.exportSubtree(e, o, branchID)
	// Measure every rich node so offscreen export has final sizes on first pass.
	for i := range items {
		if body := m.bodies[items[i].ID]; body != nil && body.needsMeasure(o) {
			body.measure(o)
			items[i].Width, items[i].Height = body.w, body.h
		}
	}
	if body := m.bodies[root.ID]; body != nil && body.needsMeasure(o) {
		body.measure(o)
		root.Width, root.Height = body.w, body.h
	}
	var st mindmap.State
	pad := float32(28)
	t := o.Theme
	bg := t.Background.Mix(t.Text, .016)
	if t.Dark {
		bg = t.Background.Mix(t.Text, .028)
	}
	useBoth := bothSides && branchID == ""
	ui.Box().Key("map-export-root").Style(s.Background(bg), s.Padding(pad)).Children(func() {
		mindmap.View(&st, root, items, mindmap.Options{
			Colors:    colors,
			MaxWidth:  m.wrapWidth,
			BothSides: useBoth,
			Zoom:      1,
		})
	})
	return st.Width + 2*pad, st.Height + 2*pad, title
}
