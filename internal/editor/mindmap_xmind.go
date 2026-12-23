package editor

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/mindmap"
	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// handleNodeKey implements XMind-style keyboard editing and navigation
// shortcuts on a focused mind-map node:
//   - Tab: add child node (only on a node the user picked, see keyNode)
//   - Enter: add sibling node (or child node on the root of the view)
//   - Delete / Backspace: delete non-root branch
//   - Alt+Up / Alt+Down: reorder branch among siblings
//
// Undo and redo are the pane's shortcuts (View), so they work from any node.
func (m *MindMap) handleNodeKey(e *Editor, nodeID string, ev ui.KeyEvent) bool {
	if nodeID == "" {
		return false
	}
	isRoot := nodeID == m.title.ID
	// A focused branch is drawn as its own map: Enter on its root adds a
	// child, as on the document root, because a sibling would land outside
	// the view and look as if nothing happened.
	isViewRoot := isRoot || (m.focusRoot != "" && nodeID == m.focusRoot)
	canEdit := e != nil && !e.ReadOnly

	switch {
	case ev.Mods == 0 && ev.Key == ui.KeyTab && canEdit:
		// Nodes are focusable buttons, so Tab also walks the focus through
		// them. Only a node picked with a click, the arrow keys or a search
		// takes Tab; one merely reached with Tab passes it on.
		if nodeID != m.keyNode {
			return false
		}
		// A refused child still takes the key: the notice says why, and the
		// focus must not jump away from the picked node.
		if m.addChildNode(e, nodeID, "auto") {
			m.refresh()
		}
		return true
	case ev.Mods == 0 && ev.Key == ui.KeyEnter && canEdit:
		if isViewRoot {
			if m.addChildNode(e, nodeID, "auto") {
				m.refresh()
				return true
			}
		} else if m.addSiblingNode(e, nodeID) {
			m.refresh()
			return true
		}
	case ev.Mods == 0 && (ev.Key == ui.KeyDelete || ev.Key == ui.KeyBackspace) && canEdit && !isRoot:
		// The focus moves on to the next node after a delete, so a held key
		// would go on deleting branch after branch.
		if ev.Repeat {
			return true
		}
		_, viewItems, _ := m.viewTree()
		if m.deleteBranch(e, nodeID) {
			nextID := e.Engine.LeafAt(e.Caret).Owner
			if mapped, ok := m.ownerMap[nextID]; ok {
				nextID = mapped
			}
			if !slices.ContainsFunc(viewItems, func(it mindmap.Item) bool { return it.ID == nextID }) {
				// Outside a focused branch, or gone with it: stay on the view's root.
				nextID = m.focusRoot
				if nextID == "" {
					nextID = m.title.ID
				}
			}
			m.selected = nextID
			m.focusID = nextID
			m.keyNode = nextID
			m.refresh()
			return true
		}
	case ev.Mods == ui.Alt && (ev.Key == ui.KeyUp || ev.Key == ui.KeyDown) && canEdit && !isViewRoot:
		dir := -1
		if ev.Key == ui.KeyDown {
			dir = 1
		}
		if m.moveBranch(e, nodeID, dir) {
			m.focusID = nodeID
			m.keyNode = nodeID
			m.refresh()
			return true
		}
	case ev.Mods == 0 && ev.Key == ui.KeyF2 && e != nil && nodeID != "__map_root__":
		e.RevealBlock(nodeID)
		end := e.Engine.LeafAt(e.Caret).End
		e.Engine.SetSelection(end, end)
		e.sync()
		m.refresh()
		return true
	}
	return false
}

// runHistory runs undo or redo from the map. Either can remove the focused
// node, and with it the focus the map's shortcuts depend on.
func (m *MindMap) runHistory(step func()) {
	m.historyFrom = m.focusedNode
	step()
	m.refresh()
}

// refocusAfterHistory keeps the focus on the node that had it before undo or
// redo. Left alone it would stay at the node's old place among its siblings,
// and Delete would remove whichever branch is there now. If the node is gone,
// the caret's node gets the focus, so the next Cmd+Z still reaches the map. It
// runs after sync, once the nodes that are left are known, and reports whether
// the focused node has to be revealed.
func (m *MindMap) refocusAfterHistory(caretOwner string) bool {
	from := m.historyFrom
	m.historyFrom = ""
	if from == "" {
		return false
	}
	root, items, _ := m.viewTree()
	shown := func(id string) bool {
		return id == root.ID || slices.ContainsFunc(items, func(it mindmap.Item) bool { return it.ID == id })
	}
	next := from
	if !shown(next) {
		next = caretOwner
	}
	if !shown(next) {
		next = root.ID
	}
	m.selected, m.focusID, m.keyNode = next, next, next
	return true
}

// OpenSearch opens and focuses the mind-map node search bar.
func (m *MindMap) OpenSearch() {
	m.searchOpen = true
	m.searchFocus = true
	m.refresh()
}

// CloseSearch closes the mind-map node search bar and clears highlights.
func (m *MindMap) CloseSearch() {
	if !m.searchOpen && len(m.searchMatches) == 0 {
		return
	}
	m.searchOpen = false
	m.searchFocus = false
	m.searchMatches = nil
	m.searchIndex = 0
	if m.selected != "" {
		m.focusID = m.selected
		m.keyNode = m.selected
	}
	m.refresh()
}

func (m *MindMap) refreshSearchMatches(e *Editor, viewRoot mindmap.Item, viewItems []mindmap.Item) {
	q := strings.ToLower(strings.TrimSpace(m.searchQuery))
	if !m.searchOpen || q == "" {
		m.searchMatches = nil
		m.searchIndex = 0
		return
	}
	var matches []string
	if mapNodeMatches(e, viewRoot, q) {
		matches = append(matches, viewRoot.ID)
	}
	for _, it := range viewItems {
		if mapNodeMatches(e, it, q) {
			matches = append(matches, it.ID)
		}
	}
	m.searchMatches = matches
	if i := slices.Index(matches, m.selected); i >= 0 {
		// Count from the lit node, also after a click or when the bar opens again.
		m.searchIndex = i
	} else if len(matches) == 0 {
		m.searchIndex = 0
	} else if m.searchIndex >= len(matches) {
		m.searchIndex = 0
	} else if m.searchIndex < 0 {
		m.searchIndex = len(matches) - 1
	}
}

// mapNodeMatches reports whether the node's block contains q, which is
// lower case. Item.Text is only the excerpt the node shows (lists, code,
// formatted text and long paragraphs keep the first 80 characters), so the
// match reads the whole block, the cells of a table and columns included.
// The excerpt still counts, for nodes such as "Image · name" whose label is
// not text of the block.
func mapNodeMatches(e *Editor, it mindmap.Item, q string) bool {
	if strings.Contains(strings.ToLower(it.Text), q) {
		return true
	}
	if e == nil {
		return false
	}
	b := e.blockByID(it.ID)
	return b != nil && strings.Contains(strings.ToLower(blockPlainText(b)), q)
}

func (m *MindMap) searchHighlights() map[string]bool {
	if !m.searchOpen || len(m.searchMatches) == 0 {
		return nil
	}
	out := make(map[string]bool, len(m.searchMatches))
	for _, id := range m.searchMatches {
		out[id] = true
	}
	return out
}

func (m *MindMap) jumpToSearchMatch(e *Editor, viewItems []mindmap.Item) {
	if len(m.searchMatches) == 0 {
		return
	}
	if m.searchIndex < 0 || m.searchIndex >= len(m.searchMatches) {
		m.searchIndex = 0
	}
	target := m.searchMatches[m.searchIndex]
	m.tree.UnfoldAncestors(viewItems, target)
	m.selected = target
	m.locatePending = true
	if e != nil && target != "__map_root__" {
		e.ScrollToBlock(target)
		e.flashBlock(target)
	}
}

func (m *MindMap) stepSearchMatch(e *Editor, viewItems []mindmap.Item, delta int) {
	if len(m.searchMatches) == 0 {
		return
	}
	// From a node that is no match, the first step shows the counted one.
	if m.searchMatches[m.searchIndex] == m.selected {
		m.searchIndex = (m.searchIndex + delta + len(m.searchMatches)) % len(m.searchMatches)
	}
	m.jumpToSearchMatch(e, viewItems)
	m.refresh()
}

// The find bar's place over the map, from the pane's top right corner.
const (
	mapFindInset  = float32(12)
	mapFindHeight = float32(46)
)

func mapFindWidth(paneW float32) float32 {
	return min(340, max(0, paneW-2*mapFindInset))
}

// clearFindBar moves the map down when the find bar covers the node to show.
func (m *MindMap) clearFindBar(v ui.Rect) {
	r := m.tree.Target
	if !m.searchOpen || r.W <= 0 && r.H <= 0 {
		return
	}
	const below = mapFindInset + mapFindHeight + 8
	x, y := m.panX+r.X*m.zoom, m.panY+r.Y*m.zoom
	if y >= below || x+r.W*m.zoom <= v.W-mapFindInset-mapFindWidth(v.W) {
		return
	}
	m.panY += below - y
	// Fitting the map again would put the node back behind the bar.
	m.autoFit, m.fitRequested = false, false
}

// searchOverlay draws the floating node search bar at the top right of the
// mind-map canvas, matching the document find box (find.go) in geometry,
// typography, icons and theme tokens.
func (m *MindMap) searchOverlay(e *Editor, o Options, paneWidth func() float32, revision func() uint64) {
	if !m.searchOpen {
		return
	}
	pg := pageOf(o.Page, o.Theme)
	bar := ui.Row().Key("map-find-bar").Style(
		mygostyle.Position(mygostyle.Absolute),
		mygostyle.Right(mapFindInset),
		mygostyle.Top(mapFindInset),
		mygostyle.Height(mapFindHeight),
		mygostyle.Padding(8),
		mygostyle.Gap(6),
		mygostyle.Radius(8),
		mygostyle.Align(mygostyle.Center),
		mygostyle.Background(pg.Popover),
		mygostyle.BorderWidth(1),
		mygostyle.BorderColor(mygostyle.Palette.Border),
		mygostyle.Shadow(mygostyle.BoxShadow{X: 0, Y: 4, Blur: 16, Spread: 0, Color: mygostyle.Palette.Text.Alpha(.12)}),
	).Style(mygostyle.Dynamic(func() mygostyle.Attr {
		return mygostyle.Width(mapFindWidth(paneWidth()))
	})).Style(mygostyle.Of(
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond, Ease: ui.EaseOut}, Colors: true, Opacity: true, Pose: true}),
		mygostyle.Enter(mygostyle.Opacity(0), mygostyle.Scale(0.98), mygostyle.Y(-3)),
	))

	navBtn := func(key, label string, icon *ui.SVG, disabled bool, onClick func()) {
		b := ui.ButtonBase().Key(key).Style(
			mygostyle.Width(24), mygostyle.Height(24),
			mygostyle.Radius(4),
			mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center),
			mygostyle.Cursor(mygostyle.CursorPointer),
			mygostyle.NoShrink(true),
		).Label(label).Tooltip(label).Disabled(disabled).KeepFocus()
		b.Style(mygostyle.Disabled(mygostyle.Opacity(.35)), mygostyle.Hover(mygostyle.Background(pg.Hover)))
		b.Children(func() {
			ui.Icon(icon).Style(mygostyle.FontSize(16), mygostyle.TextColor(pg.CodeText))
		})
		b.OnClick(onClick)
	}

	bar.Children(func() {
		in := e.textInput(&m.searchQuery).Placeholder(i18n.T("查找节点…"))
		in.Key("map-find-input").Label(i18n.T("查找节点")).Style(mygostyle.FontSize(14), mygostyle.Padding(5, 8), mygostyle.Grow(1), mygostyle.MinWidth(0))
		ui.Effect(func() {
			revision()
			if m.searchFocus {
				m.searchFocus = false
				in.Focus()
				if m.searchQuery != "" {
					in.SetTextSelection(0, math.MaxInt)
				}
			}
		})
		in.OnChange(func() {
			viewRoot, viewItems, _ := m.viewTree()
			m.refreshSearchMatches(e, viewRoot, viewItems)
			m.searchIndex = 0
			m.jumpToSearchMatch(e, viewItems)
			m.refresh()
		})
		in.OnTextKey(func(ev ui.TextKey) bool {
			switch ev.Key {
			case ui.KeyEnter:
				viewRoot, viewItems, _ := m.viewTree()
				m.refreshSearchMatches(e, viewRoot, viewItems)
				if ev.Mods&ui.Shift != 0 {
					m.stepSearchMatch(e, viewItems, -1)
				} else {
					m.stepSearchMatch(e, viewItems, 1)
				}
				return true
			case ui.KeyEscape:
				m.CloseSearch()
				return true
			}
			return false
		})

		count := func() string {
			revision()
			if strings.TrimSpace(m.searchQuery) == "" {
				return ""
			}
			if len(m.searchMatches) == 0 {
				return i18n.T("无结果")
			}
			return fmt.Sprintf("%d/%d", m.searchIndex+1, len(m.searchMatches))
		}
		ui.Text(count).Style(mygostyle.FontSize(12), mygostyle.TextColor(pg.Caption), mygostyle.NoWrap(true), mygostyle.NoShrink(true), mygostyle.MinWidth(44))

		ui.DynamicOn(revision, func(uint64) {
			hasMatches := len(m.searchMatches) > 0
			navBtn("map-find-prev", i18n.T("上一个匹配 (⇧Enter)"), iconArrowUp, !hasMatches, func() {
				_, viewItems, _ := m.viewTree()
				m.stepSearchMatch(e, viewItems, -1)
			})
			navBtn("map-find-next", i18n.T("下一个匹配 (Enter)"), iconArrowDown, !hasMatches, func() {
				_, viewItems, _ := m.viewTree()
				m.stepSearchMatch(e, viewItems, 1)
			})
		})
		navBtn("map-find-close", i18n.T("关闭 (Esc)"), iconClose, false, func() {
			m.CloseSearch()
		})
	})
}
