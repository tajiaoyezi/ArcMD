package app

import (
	"fmt"
	"io"
	"math"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/tex"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/Ciao1019/ArcMD/internal/wiki"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	qaWideTableMinCols = 5
	qaWideTableColMinW = float32(104)
	qaMathCacheMax     = 256
	qaImageCacheMax    = 64
	qaImageMaxBytes    = 25 * 1024 * 1024
	qaImageFailTTL     = 3 * time.Second
	qaImageRecheckTTL  = 2 * time.Second
	qaImageWorkers     = 4
	qaImageQueueCap    = 128
)

type qaMathKey struct {
	src  string
	size int // quantized to 0.1px
}

type qaMathEntry struct {
	box tex.Box
	err error
}

var (
	qaMathCacheMu sync.Mutex
	qaMathCache   = map[qaMathKey]qaMathEntry{}

	qaImageCacheMu    sync.Mutex
	qaImageCache      = map[string]qaImageCacheEntry{}
	qaImageLRU        []string
	qaImageInflight   = map[qaImageRequest][]func(qaImageCacheEntry){}
	qaImageWorkerOnce sync.Once
	qaImageWorkCh     = make(chan qaImageJob, qaImageQueueCap)
)

type qaImageRequest struct {
	key        string
	generation uint64
}

type qaImageJob struct {
	qaImageRequest
	spaceRoot string
	cands     []string
}

type qaDetailsState struct {
	userSet bool
	open    bool
}

type qaImageCacheEntry struct {
	generation uint64
	absPath    string
	modTime    int64
	size       int64
	bmp        *ui.Bitmap
	w, h       int
	ok         bool
	checkedAt  time.Time
}

// qaFadeBlock wraps block-level rich cards (code, math, alert, details) with a
// frame-driven reactive opacity so newly arrived non-tail blocks always animate
// cleanly to full opacity (1.0) instead of freezing at their initial alpha.
func qaFadeBlock(fade *qaFade, body func()) {
	c := ui.Current()
	if fade == nil || fade.blockBirth.IsZero() {
		ui.Column().Children(body)
		return
	}
	now := ui.NewSignal(c.Now())
	if qaFadeAlpha(now.Peek(), fade.blockBirth) < 1 {
		ui.OnFrame(func(f ui.Frame) bool {
			now.Set(f.Now)
			return qaFadeAlpha(f.Now, fade.blockBirth) < 1
		})
	}
	ui.Column().Style(style.Opacity(func() float32 {
		return qaFadeAlpha(now.Get(), fade.blockBirth)
	})).Children(body)
}

func qaLayoutMath(src string, size float32) (tex.Box, error) {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return tex.Box{}, fmt.Errorf("empty math")
	}
	q := int(math.Round(float64(size) * 10))
	key := qaMathKey{src: trimmed, size: q}
	qaMathCacheMu.Lock()
	if ent, ok := qaMathCache[key]; ok {
		qaMathCacheMu.Unlock()
		return ent.box, ent.err
	}
	qaMathCacheMu.Unlock()

	box, err := editor.LayoutMath(trimmed, float32(q)/10, 0)
	qaMathCacheMu.Lock()
	if len(qaMathCache) >= qaMathCacheMax {
		clear(qaMathCache)
	}
	qaMathCache[key] = qaMathEntry{box: box, err: err}
	qaMathCacheMu.Unlock()
	return box, err
}

// qaInlineMathBox renders an inline TeX equation inside ui.RichText aligned to
// the surrounding text baseline using ArcMD's native internal/tex renderer.
// Fade alpha is evaluated dynamically during paint and repainted on animation
// frames so streaming inline equations always settle to full opacity.
func qaInlineMathBox(key any, src string, fontSize float32, ink style.Color, fade *qaFade, start int, now *ui.Signal[time.Time]) bool {
	if fontSize <= 0 {
		fontSize = 14
	}
	box, err := qaLayoutMath(src, fontSize*1.08)
	if err != nil || box.W <= 0 || box.Ascent+box.Descent <= 0 {
		return false
	}
	padX := float32(2)
	padY := float32(1)
	w := box.W + 2*padX
	h := max(fontSize, box.Ascent+box.Descent+2*padY)
	shift := -(box.Descent + padY)

	el := ui.Box().Key(key).Style(
		style.Width(w),
		style.Height(h),
		style.BaselineShift(shift),
	).Role(ui.RoleImage).Label(src).Tooltip(src)

	if now != nil {
		ui.Effect(func() {
			now.Get()
			el.Repaint()
		})
	}

	el.Draw(func(p *ui.Painter, r ui.Rect) {
		t := p.Theme()
		alpha := float32(1)
		if fade != nil {
			at := p.Now()
			if fade.active(at) {
				alpha = fade.alpha(at, start)
			}
		}
		drawInk := t.Resolve(ink)
		if alpha < 1 {
			drawInk = qaFadeInk(drawInk, alpha)
		}
		errInk := t.Danger
		if alpha < 1 {
			errInk = qaFadeInk(errInk, alpha)
		}
		// Anchor baseline to the bottom edge so short formulas (h == fontSize)
		// still match BaselineShift(-(box.Descent + padY)) instead of floating.
		baselineY := r.Y + r.H - padY - box.Descent
		editor.PaintMathScaled(p, box, r.X+padX, baselineY, 1, drawInk, errInk)
	})
	return true
}

// qaMathBlockView renders a standalone display TeX block with horizontal scroll
// for wide equations and a hover Copy TeX button.
func (a *App) qaMathBlockView(turn *qaTurn, b *qaBlock) {
	src := strings.TrimSpace(b.text)
	render := func(streamingOpen bool) {
		c := ui.Current()
		t := c.Theme()
		pg := qaCodePage(t)
		if streamingOpen || src == "" {
			qaMathFallbackCard(src, pg, a.qaReadingStyle().scale)
			return
		}
		mathBlockFontSize := 16.5 * a.qaReadingStyle().scale
		box, err := qaLayoutMath(src, mathBlockFontSize)
		if err != nil || box.W <= 0 || box.Ascent+box.Descent <= 0 {
			qaMathFallbackCard(src, pg, a.qaReadingStyle().scale)
			return
		}

		state := qaCodeStateFor(b)
		hover := ui.NewSignal(false)
		changed := ui.NewSignal(0)
		refresh := func() { changed.Set(changed.Peek() + 1) }

		card := ui.Box().Key("math-card").Style(
			style.Radius(10),
			style.Background(style.Palette.Text.Alpha(0.035)),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border.Alpha(0.32)),
			style.Padding(12, 12, 12, 12),
			style.Overflow(style.Clip),
		)
		card.OnHover(hover.Set)
		card.Children(func() {
			padX := float32(8)
			padY := float32(4)
			canvasW := box.W + 2*padX
			canvasH := max(26, box.Ascent+box.Descent+2*padY)

			ui.ScrollView().Key("math-scroll").Style(
				style.Direction(style.Horizontal),
				style.Overflow(style.ScrollX),
			).Children(func() {
				inner := ui.Row().Key("math-center").Style(
					style.MinWidth(style.Percent(100)),
					style.Justify(style.Center),
					style.Align(style.Center),
				)
				inner.Children(func() {
					canvas := ui.Box().Key("math-canvas").Style(
						style.Width(canvasW),
						style.Height(canvasH),
						style.NoShrink(true),
					).Role(ui.RoleImage).Label(src)
					canvas.Draw(func(p *ui.Painter, r ui.Rect) {
						curTheme := p.Theme()
						topPad := (r.H - (box.Ascent + box.Descent)) / 2
						editor.PaintMathScaled(p, box, r.X+padX, r.Y+topPad+box.Ascent, 1, curTheme.Text, curTheme.Danger)
					})
				})
			})

			ui.DynamicOn(func() struct {
				hovered bool
				tick    int
			} {
				return struct {
					hovered bool
					tick    int
				}{hover.Get(), changed.Get()}
			}, func(st struct {
				hovered bool
				tick    int
			}) {
				const copyFeedbackDur = 1500 * time.Millisecond
				wait := state.copiedAt.Add(copyFeedbackDur).Sub(c.Now())
				copied := !state.copiedAt.IsZero() && wait > 0
				if copied {
					ui.OnCleanup(c.After(wait, refresh))
				}
				if !st.hovered && !copied {
					return
				}
				copyBtn := ui.Row().Key("math-copy").Style(
					style.Position(style.Absolute),
					style.Top(6),
					style.Right(6),
					style.Radius(6),
					style.Padding(3, 7),
					style.Gap(4),
					style.Align(style.Center),
					style.Cursor(style.CursorPointer),
				).Focusable().Role(ui.RoleButton).Label(i18n.T("复制公式")).Tooltip(i18n.T("复制 LaTeX 公式"))
				if copied {
					copyBtn.Style(style.Background(pg.CodeCard.CopiedFill))
					copyBtn.Children(func() {
						ui.Icon(iconCheck).Style(style.FontSize(11.5), style.TextColor(pg.CodeCard.CopiedInk))
						ui.Text(i18n.T("已复制")).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(pg.CodeCard.CopiedInk), style.NoWrap(true))
					})
				} else {
					copyBtn.Style(style.Background(pg.CodeCard.PillFill), style.Hover(style.Background(pg.CodeCard.PillHover)))
					copyBtn.Children(func() {
						ui.Icon(iconCopy).Style(style.FontSize(11.5), style.TextColor(pg.CodeCard.HeaderInk))
						ui.Text("TeX").Style(style.FontSize(11), style.FontWeight(500), style.TextColor(pg.CodeCard.HeaderInk), style.NoWrap(true))
					})
				}
				copyBtn.OnClick(func() {
					c.WriteClipboard(src)
					state.copiedAt = c.Now()
					refresh()
				})
			})
		})
	}
	if b.open && turn != nil {
		ui.DynamicOn(func() bool {
			a.watchModel()
			return turn.running || turn.revealing || turn.view.streaming
		}, render)
		return
	}
	render(false)
}

func qaMathFallbackCard(src string, pg editor.Page, scale float32) {
	ui.Box().Key("math-fallback").Style(
		style.Radius(10),
		style.Background(pg.CodeFill),
		style.BorderWidth(1),
		style.BorderColor(pg.CodeBorder),
		style.Padding(10, 12),
	).Children(func() {
		ui.Text(src).Style(style.Font("monospace"), style.FontSize(12.5*scale), style.LineHeight(1.55), style.TextColor(style.Palette.TextMuted)).Selectable()
	})
}

func (a *App) qaAlertPalette(alert parser.Alert) (title string, icon *ui.SVG, fill, border, accent style.Color) {
	t := ui.Current().Theme()
	pg := pageStyle(t.Dark)
	if a != nil {
		pg = a.pageStyle(t.Dark)
	}
	colorKey := ""
	switch alert {
	case parser.AlertTip:
		title, icon, colorKey = i18n.T("提示"), iconLightbulb, "green"
	case parser.AlertImportant:
		title, icon, colorKey = i18n.T("重要"), iconSparkles, "purple"
	case parser.AlertWarning:
		title, icon, colorKey = i18n.T("警告"), iconAlert, "yellow"
	case parser.AlertCaution:
		title, icon, colorKey = i18n.T("谨慎"), iconAlert, "red"
	default:
		title, icon, colorKey = i18n.T("注意"), iconSparkles, ""
	}
	co := pg.Callouts[colorKey]
	if co.Fill.A == 0 {
		co = pg.Callouts[""]
	}
	fill = co.Fill
	border = co.Border
	accent = co.Icon
	if fill.A == 0 {
		fill = t.Accent.Alpha(0.08)
	}
	if border.A == 0 {
		border = t.Accent.Alpha(0.32)
	}
	if accent.A == 0 {
		accent = t.Accent
	}
	return title, icon, fill, border, accent
}

func (a *App) qaAlertBlockView(spaceID string, s *qaSession, turn *qaTurn, b *qaBlock) {
	title, icon, fill, border, accent := a.qaAlertPalette(b.alert)
	ui.Row().Key("qa-alert").Style(
		style.Radius(10),
		style.Background(fill),
		style.BorderWidth(1),
		style.BorderColor(border),
		style.Overflow(style.Clip),
	).Children(func() {
		ui.Box().Style(style.Width(3.5), style.AlignSelf(style.Stretch), style.Background(accent), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Padding(9, 12), style.Gap(5)).Children(func() {
			ui.Row().Key("alert-head").Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				ui.Icon(icon).Style(style.FontSize(13), style.TextColor(accent), style.NoShrink(true))
				ui.Text(title).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(accent), style.NoWrap(true))
			})
			for i := range b.children {
				child := &b.children[i]
				ui.Column().Key(i).Children(func() {
					a.qaAnswerBlock(spaceID, s, turn, child)
				})
			}
		})
	})
}

func (a *App) qaDetailsBlockView(spaceID string, s *qaSession, turn *qaTurn, b *qaBlock) {
	// Keep user toggles with the same retained block across streaming updates.
	state := &qaDetailsState{}
	if b.fade != nil {
		state = &b.fade.details
	}
	summaryText := strings.TrimSpace(b.summary)
	if summaryText == "" {
		summaryText = i18n.T("展开详情")
	}
	changed := ui.NewSignal(0)
	isOpenNow := func() bool {
		if state.userSet {
			return state.open
		}
		if b.detailsOpen {
			return true
		}
		return b.open && turn != nil && (turn.running || turn.revealing || turn.view.streaming)
	}

	ui.Column().Key("qa-details").Style(
		style.Radius(10),
		style.Background(style.Palette.Text.Alpha(0.03)),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border.Alpha(0.38)),
		style.Overflow(style.Clip),
	).Children(func() {
		ui.DynamicOn(func() bool {
			changed.Get()
			if !state.userSet && b.open && turn != nil {
				a.watchModel()
			}
			return isOpenNow()
		}, func(isOpen bool) {
			head := ui.Row().Key("details-head").Style(
				style.Padding(8, 11),
				style.Gap(7),
				style.Align(style.Center),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.04))),
			).Focusable().Role(ui.RoleButton).Label(summaryText)
			head.Children(func() {
				chev := iconChevronRight
				if isOpen {
					chev = iconChevronDown
				}
				ui.Icon(chev).Style(style.FontSize(13), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
				ui.Text(summaryText).Style(style.FontSize(13.5*a.qaReadingStyle().scale), style.FontWeight(500), style.TextColor(style.Palette.Text), style.Shrink(1), style.MinWidth(0))
			})
			head.OnClick(func() {
				state.userSet = true
				state.open = !isOpen
				changed.Set(changed.Peek() + 1)
			})

			if isOpen && len(b.children) > 0 {
				ui.Box().Style(style.Height(1), style.Background(style.Palette.Border.Alpha(0.28)))
				ui.Column().Key("details-body").Style(style.Padding(9, 12), style.Gap(6)).Children(func() {
					for i := range b.children {
						child := &b.children[i]
						ui.Column().Key(i).Children(func() {
							a.qaAnswerBlock(spaceID, s, turn, child)
						})
					}
				})
			}
		})
	})
}

func (a *App) qaFootnoteDefView(spaceID string, s *qaSession, turn *qaTurn, b *qaBlock) {
	ui.Row().Key("qa-footnote").Style(style.Gap(8), style.Align(style.Start), style.Padding(2, 0)).Children(func() {
		ui.Box().Style(
			style.Padding(1, 5),
			style.Radius(5),
			style.Background(style.Palette.Text.Alpha(0.06)),
			style.NoShrink(true),
		).Children(func() {
			ui.Text(b.label).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.NoWrap(true))
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			for i := range b.children {
				child := &b.children[i]
				ui.Column().Key(i).Children(func() {
					a.qaAnswerBlock(spaceID, s, turn, child)
				})
			}
		})
	})
}

func (a *App) qaWideTableView(spaceID string, s *qaSession, turn *qaTurn, b *qaBlock) {
	maxCols := 0
	for i := range b.children {
		if n := len(b.children[i].cells); n > maxCols {
			maxCols = n
		}
	}
	if maxCols == 0 {
		return
	}
	colWidth := qaWideTableColMinW * max(1, a.qaReadingStyle().scale)
	tableMinW := float32(maxCols) * colWidth
	scroller := ui.ScrollView().Key("qa-wide-table").Style(
		style.Direction(style.Horizontal),
		style.Overflow(style.ScrollX),
		style.Radius(8),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Border.Alpha(0.45)),
	)
	scroller.Children(func() {
		ui.Column().Style(style.Width(func() float32 {
			return max(tableMinW, scroller.Size().Get().Width-2)
		})).Children(func() {
			for ri := range b.children {
				rowBlk := &b.children[ri]
				row := ui.Row().Key(ri)
				if ri > 0 {
					row.Style(style.BorderWidth(1), style.BorderColor(style.Palette.Border.Alpha(0.35)))
				}
				if rowBlk.header {
					row.Style(style.Background(style.Palette.Text.Alpha(0.04))).Style(style.FontWeight(style.Weight(600)))
				}
				index := 0
				row.Children(func() {
					for ci, cell := range rowBlk.cells {
						box := ui.Box().Key(ci).Style(
							style.Width(colWidth),
							style.Grow(1),
							style.MinWidth(colWidth),
							style.Padding(qaTableCellPad),
							style.Overflow(style.Clip),
						)
						box.Children(func() {
							cellWidth := func() float32 { return max(0, box.Size().Get().Width-2*qaTableCellPad) }
							e := a.qaMarkdownText("cell", spaceID, s, turn, cell.runs, rowBlk.fade, &index, style.Palette.Text, 14, cellWidth)
							switch cell.align {
							case parser.AlignCenter:
								e.Style(style.TextAlign(style.Center))
							case parser.AlignRight:
								e.Style(style.TextAlign(style.End))
							}
						})
					}
				})
			}
		})
	})
}

// qaSpaceCandidateRels returns ordered space-relative candidate paths for a
// Markdown link or image target. Relative paths ("./", "../", or unrooted paths)
// are resolved relative to the open document's folder in spaceID first, then
// relative to the space root. Explicit root-prefixed paths ("/...") check the
// space root directly. Every candidate is later validated with vault.Resolve.
func (a *App) qaSpaceCandidateRels(spaceID, rawTarget string) []string {
	trimmed := strings.TrimSpace(rawTarget)
	if trimmed == "" {
		return nil
	}
	if qaBlockedLinkScheme(trimmed) || qaWebLink(trimmed) {
		return nil
	}
	if i := strings.IndexAny(trimmed, "?#"); i >= 0 {
		trimmed = strings.TrimSpace(trimmed[:i])
	}
	if unesc, err := url.PathUnescape(trimmed); err == nil {
		trimmed = unesc
	}
	trimmed = strings.ReplaceAll(trimmed, "\\", "/")
	if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.ContainsRune(trimmed, '\x00') || filepath.VolumeName(trimmed) != "" {
		return nil
	}

	explicitRoot := strings.HasPrefix(trimmed, "/")

	var cands []string
	addCand := func(rel string) {
		clean := path.Clean(strings.TrimLeft(rel, "/"))
		if clean == "" || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
			return
		}
		if !slices.Contains(cands, clean) {
			cands = append(cands, clean)
		}
	}

	if !explicitRoot && a != nil && a.doc != nil && a.doc.space != nil && a.doc.space.ID == spaceID && a.doc.rel != "" {
		docDir := path.Dir(a.doc.rel)
		if docDir != "." && docDir != "/" && docDir != "" {
			addCand(path.Join(docDir, trimmed))
		}
	}
	addCand(trimmed)
	return cands
}

// qaResolveSpaceFile follows the same folder and external collection
// boundaries as the document opener and only accepts regular files.
func (a *App) qaResolveSpaceFile(spaceID, rawTarget string, documentOnly bool) (rel, absPath string, ok bool) {
	if a == nil || a.state == nil {
		return "", "", false
	}
	sp := a.state.Get(spaceID)
	if sp == nil || sp.Root == "" {
		return "", "", false
	}
	cands := a.qaSpaceCandidateRels(spaceID, rawTarget)
	for _, baseRel := range cands {
		variants := []string{baseRel}
		if documentOnly && path.Ext(baseRel) == "" {
			variants = append(variants, baseRel+".md")
		}
		for _, v := range variants {
			if documentOnly && !vault.IsDocument(v) {
				continue
			}
			full, err := resolveFile(sp, v)
			if err != nil {
				continue
			}
			info, err := os.Stat(full)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			return v, full, true
		}
	}
	return "", "", false
}

func (a *App) qaResolveSpaceImage(spaceID, rawURL string) (string, bool) {
	_, absPath, ok := a.qaResolveSpaceFile(spaceID, rawURL, false)
	return absPath, ok
}

func qaStartImageWorkers() {
	qaImageWorkerOnce.Do(func() {
		for range qaImageWorkers {
			go func() {
				for job := range qaImageWorkCh {
					ent := qaDecodeImageJob(job)
					ent.generation = job.generation
					qaImageStoreCached(job.key, ent)

					qaImageCacheMu.Lock()
					callbacks := qaImageInflight[job.qaImageRequest]
					delete(qaImageInflight, job.qaImageRequest)
					qaImageCacheMu.Unlock()
					for _, cb := range callbacks {
						cb(ent)
					}
				}
			}()
		}
	})
}

func qaDecodeImageJob(job qaImageJob) qaImageCacheEntry {
	now := time.Now()
	var resolved, relative string
	var info os.FileInfo
	for _, cand := range job.cands {
		full, err := vault.Resolve(job.spaceRoot, cand)
		if err != nil {
			continue
		}
		st, err := os.Stat(full)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		resolved, relative, info = full, cand, st
		break
	}
	if resolved == "" || info == nil || info.Size() <= 0 || info.Size() > qaImageMaxBytes {
		return qaImageCacheEntry{checkedAt: now}
	}
	mod := info.ModTime().UnixNano()
	sz := info.Size()

	// Fast-path: if cached entry already holds the exact same file version, reuse bitmap.
	if prev, ok := qaImageLookupCached(job.key); ok && prev.ok && prev.absPath == resolved && prev.modTime == mod && prev.size == sz {
		prev.checkedAt = now
		return prev
	}

	// Recheck containment when opening the file and cap the read even if
	// the file changed between the directory lookup and the worker read.
	file, err := os.OpenInRoot(job.spaceRoot, filepath.FromSlash(relative))
	if err != nil {
		return qaImageCacheEntry{absPath: resolved, checkedAt: now}
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, qaImageMaxBytes+1))
	if err != nil || len(data) > qaImageMaxBytes {
		return qaImageCacheEntry{absPath: resolved, checkedAt: now}
	}
	bmp, err := editor.DecodeThumbnail(data, 640)
	if err != nil || bmp == nil {
		return qaImageCacheEntry{absPath: resolved, modTime: mod, size: sz, checkedAt: now}
	}
	w, h := bmp.Size()
	if w <= 0 || h <= 0 {
		return qaImageCacheEntry{absPath: resolved, modTime: mod, size: sz, checkedAt: now}
	}
	return qaImageCacheEntry{
		absPath:   resolved,
		modTime:   mod,
		size:      sz,
		bmp:       bmp,
		w:         w,
		h:         h,
		ok:        true,
		checkedAt: now,
	}
}

func qaImageTouchLRU(key string) {
	if idx := slices.Index(qaImageLRU, key); idx >= 0 && idx < len(qaImageLRU)-1 {
		qaImageLRU = append(qaImageLRU[:idx], qaImageLRU[idx+1:]...)
		qaImageLRU = append(qaImageLRU, key)
	}
}

func qaImageLookupCached(key string) (qaImageCacheEntry, bool) {
	qaImageCacheMu.Lock()
	defer qaImageCacheMu.Unlock()
	ent, ok := qaImageCache[key]
	if !ok {
		return qaImageCacheEntry{}, false
	}
	qaImageTouchLRU(key)
	return ent, true
}

func qaImageStoreCached(key string, ent qaImageCacheEntry) {
	qaImageCacheMu.Lock()
	defer qaImageCacheMu.Unlock()
	if prev, exists := qaImageCache[key]; exists {
		if ent.generation < prev.generation || (ent.generation == prev.generation && prev.checkedAt.After(ent.checkedAt)) {
			return
		}
		qaImageTouchLRU(key)
	} else {
		if len(qaImageLRU) >= qaImageCacheMax {
			evict := qaImageLRU[0]
			qaImageLRU = qaImageLRU[1:]
			delete(qaImageCache, evict)
		}
		qaImageLRU = append(qaImageLRU, key)
	}
	qaImageCache[key] = ent
}

func qaRequestImageAsync(job qaImageJob, notify func(qaImageCacheEntry)) bool {
	qaStartImageWorkers()
	qaImageCacheMu.Lock()
	defer qaImageCacheMu.Unlock()
	id := job.qaImageRequest
	if cbs, busy := qaImageInflight[id]; busy {
		qaImageInflight[id] = append(cbs, notify)
		return true
	}
	select {
	case qaImageWorkCh <- job:
		qaImageInflight[id] = []func(qaImageCacheEntry){notify}
		return true
	default:
		return false
	}
}

func (a *App) qaInlineImageView(key any, spaceID, rawURL, alt string, pending bool) {
	label := strings.TrimSpace(alt)
	if label == "" {
		label = path.Base(strings.TrimSpace(rawURL))
	}
	if label == "" || label == "." || label == "/" {
		label = i18n.T("图片")
	}

	renderFallback := func() {
		pill := ui.Row().Style(
			style.Padding(1, 6),
			style.Gap(4),
			style.Radius(5),
			style.Align(style.Center),
			style.Background(style.Palette.Text.Alpha(0.06)),
			style.BaselineShift(-3),
		).Role(ui.RoleImage).Label(label).Tooltip(rawURL)
		pill.Children(func() {
			ui.Icon(iconImage).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			ui.Text(label).Style(style.FontSize(12), style.TextColor(style.Palette.TextMuted), style.NoWrap(true))
		})
	}

	if pending || a == nil || a.state == nil {
		ui.Box().Key(key).Children(renderFallback)
		return
	}

	// Relative images follow the same document folder as links. File events
	// invalidate both hits and misses, even inside the cache TTL.
	type imageSource struct {
		root, dir  string
		generation uint64
	}
	c := ui.Current()
	ui.Box().Key(key).Children(func() {
		ui.DynamicOn(func() imageSource {
			a.watchModel()
			src := imageSource{generation: a.imgRefGen}
			// External spaces list individual documents. Their root contains
			// private metadata, never an attachment directory.
			if sp := a.state.Get(spaceID); sp != nil && !sp.IsExternal() {
				src.root = sp.Root
				if a.doc != nil && a.doc.space == sp {
					src.dir = path.Dir(a.doc.rel)
				}
			}
			return src
		}, func(src imageSource) {
			cands := a.qaSpaceCandidateRels(spaceID, rawURL)
			if src.root == "" || len(cands) == 0 {
				renderFallback()
				return
			}
			cacheKey := src.root + "\x00" + strings.Join(cands, "\x00")
			ent, hit := qaImageLookupCached(cacheKey)
			result := ui.NewSignal(ent)
			ttl := qaImageRecheckTTL
			if !ent.ok {
				ttl = qaImageFailTTL
			}
			if !hit || ent.generation != src.generation || time.Since(ent.checkedAt) >= ttl {
				job := qaImageJob{qaImageRequest{cacheKey, src.generation}, src.root, cands}
				// Only update this mounted image. A global refresh can make
				// evicted images continuously displace each other from the LRU.
				var request func()
				var cancel func()
				disposed := false
				request = func() {
					if disposed {
						return
					}
					if !qaRequestImageAsync(job, func(entry qaImageCacheEntry) {
						c.Post(func() {
							if !disposed {
								result.Set(entry)
							}
						})
					}) {
						cancel = c.After(100*time.Millisecond, request)
					}
				}
				request()
				ui.OnCleanup(func() {
					disposed = true
					if cancel != nil {
						cancel()
					}
				})
			}
			ui.DynamicOn(result.Get, func(ent qaImageCacheEntry) {
				if !ent.ok || ent.bmp == nil || ent.w <= 0 || ent.h <= 0 {
					renderFallback()
					return
				}
				maxW, maxH := float32(280), float32(180)
				scale := min(float32(1), maxW/float32(ent.w), maxH/float32(ent.h))
				dw := max(24, float32(ent.w)*scale)
				dh := max(24, float32(ent.h)*scale)
				imgBox := ui.Box().Key("img").Style(
					style.Width(dw),
					style.Height(dh),
					style.Radius(8),
					style.BorderWidth(1),
					style.BorderColor(style.Palette.Border.Alpha(0.35)),
					style.Overflow(style.Clip),
				).Role(ui.RoleImage).Label(label).Tooltip(label)
				imgBox.Draw(func(p *ui.Painter, r ui.Rect) {
					p.Image(ent.bmp, r, ui.Contain)
				})
			})
		})
	})
}

func (a *App) findNamedInSpace(spaceID, name string) (string, bool) {
	if a == nil || a.state == nil || strings.TrimSpace(name) == "" {
		return "", false
	}
	sp := a.state.Get(spaceID)
	if sp == nil {
		return "", false
	}
	var nodes []*vault.Node
	if active := a.state.ActiveSpace(); active != nil && active.ID == sp.ID {
		nodes = a.tree
	} else {
		nodes, _ = a.treeOf(sp)
	}
	var matches []string
	visitDocNodes(nodes, func(n *vault.Node) bool {
		if wiki.Same(n.Title(), name) {
			matches = append(matches, n.Path)
		}
		return true
	})
	if len(matches) == 0 {
		return "", false
	}
	slices.Sort(matches)
	return matches[0], true
}

func (a *App) openQAWikiLink(spaceID, target string) bool {
	if a == nil || a.state == nil {
		return false
	}
	clean := strings.TrimSpace(target)
	if clean == "" {
		return false
	}
	if hash := strings.IndexByte(clean, '#'); hash >= 0 {
		clean = strings.TrimSpace(clean[:hash])
	}
	if clean == "" {
		return false
	}
	if sp, rel, ok := a.findNamedFrom(spaceID, clean); ok {
		return a.openAnywhere(sp.ID, rel)
	}
	a.notify(i18n.T("找不到文档：%s"), clean)
	return false
}

func (a *App) openQALink(spaceID, rawURL string) bool {
	if a == nil || a.state == nil {
		return false
	}
	target := strings.TrimSpace(rawURL)
	if target == "" || qaBlockedLinkScheme(target) {
		return false
	}
	if rel, _, ok := a.qaResolveSpaceFile(spaceID, target, true); ok {
		return a.openAnywhere(spaceID, rel)
	}

	// Fallback: match by document title strictly within the active space
	// (never jump across spaces for relative Markdown links).
	clean := target
	if i := strings.IndexAny(clean, "?#"); i >= 0 {
		clean = strings.TrimSpace(clean[:i])
	}
	if clean == "" {
		return false
	}
	if unesc, err := url.PathUnescape(clean); err == nil {
		clean = unesc
	}
	clean = strings.ReplaceAll(clean, "\\", "/")
	title := vault.Title(clean)
	if title != "" && !strings.HasPrefix(clean, "//") && !strings.Contains(clean, "..") && filepath.VolumeName(clean) == "" && (path.Ext(clean) == "" || vault.IsDocument(clean)) {
		if rel, ok := a.findNamedInSpace(spaceID, title); ok {
			return a.openAnywhere(spaceID, rel)
		}
	}
	a.notify(i18n.T("找不到引用的文档：%s"), rawURL)
	return false
}
