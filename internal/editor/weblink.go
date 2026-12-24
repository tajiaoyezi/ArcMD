package editor

import (
	"context"
	"html"
	"net/url"
	"slices"
	"strings"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
	xhtml "golang.org/x/net/html"
)

// LinkMetadata is local to an editor. The network thumbnail URL and pixels
// must never become document content or a dependency of opening a note.
type LinkMetadata struct {
	Title, Summary, Cover   string
	IconURL, DefaultIconURL string
	Bitmap                  *ui.Bitmap
}

// LinkLoader runs only on an explicit view change. Deliver results on the
// window thread and stop work when the caller cancels the context.
type LinkLoader func(context.Context, string, bool, LinkMetadata, func(LinkMetadata))

type linkView int

const (
	viewURL linkView = iota
	viewTitle
	viewCard
)

func webURL(raw string) bool {
	if len(raw) > 16384 || strings.ContainsAny(raw, " \t\r\n<>") {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil && safeLinkURL(raw)
}

func linkHost(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

func readLinkDisplay(n *xhtml.Node, href string) document.LinkDisplay {
	var v document.LinkDisplay
	kind := attr(n, "data-arcmd-link-view")
	if kind == "" || !webURL(href) {
		return v
	}
	switch kind {
	case "card":
		v.Card = true
		v.Summary = attr(n, "data-arcmd-summary")
	case "url":
		v.Label = strings.Join(strings.Fields(attr(n, "data-arcmd-label")), " ")
	}
	return v
}
func webLinkHTML(href string, v document.LinkDisplay, inner string) string {
	attrs := ""
	if v.Card {
		attrs = ` data-arcmd-link-view="card"`
		if v.Summary != "" {
			attrs += ` data-arcmd-summary="` + html.EscapeString(v.Summary) + `"`
		}
	} else if v.Label != "" {
		attrs = ` data-arcmd-link-view="url" data-arcmd-label="` + html.EscapeString(v.Label) + `"`
	}
	return `<a href="` + html.EscapeString(href) + `"` + attrs + ">" + inner + "</a>"
}

func isWebCard(b *document.Block) bool {
	if b == nil || b.Kind != "paragraph" || len(b.Runs) == 0 || !b.Runs[0].Style.Web.Display().Card {
		return false
	}
	dest := b.Runs[0].Style.Link
	for _, r := range b.Runs {
		if !r.Style.Web.Display().Card || r.Style.Link != dest || r.IsImage() {
			return false
		}
	}
	return webURL(dest)
}

type webTarget struct {
	id        string
	from, to  int // UTF-16 offsets relative to this leaf.
	url, text string
	display   document.LinkDisplay
	digest    [16]byte
	mixed     bool
}

func (w webTarget) view() linkView {
	if w.display.Card {
		return viewCard
	}
	if w.text == w.url || w.text == pastedURLLabel(w.url) {
		return viewURL
	}
	return viewTitle
}

// A failed lookup leaves a plain host name on the card, including after
// a Markdown round trip. Do not promote it to a user-supplied title.
func (w webTarget) domainOnlyCard() bool {
	return w.display.Card && !w.mixed && w.display.Summary == "" && w.text == linkHost(w.url)
}

func webTargetAt(l document.Leaf, s linkSpan) webTarget {
	if l.Block == nil || !webURL(s.url) || s.start < l.Start || s.end > l.End || s.start >= s.end {
		return webTarget{}
	}
	w := webTarget{id: l.Block.ID, from: s.start - l.Start, to: s.end - l.Start, url: s.url}
	runs := document.SliceRuns(l.Block.Runs, w.from, w.to)
	if len(runs) == 0 {
		return webTarget{}
	}
	var text strings.Builder
	for _, r := range runs {
		if r.IsImage() || r.Style.Link != s.url {
			return webTarget{}
		}
		text.WriteString(r.Text)
	}
	w.text = text.String()
	w.mixed = len(runs) > 1
	w.digest = document.RunsDigest(runs)
	w.display = runs[0].Style.Web.Display()
	w.display.Card = isWebCard(l.Block)
	return w
}
func (w webTarget) resolve(e *Editor) (document.Leaf, linkSpan, bool) {
	l, ok := e.Engine.LeafByID(w.id)
	if !ok {
		return l, linkSpan{}, false
	}
	s := linkSpan{url: w.url, start: l.Start + w.from, end: l.Start + w.to}
	return l, s, w == webTargetAt(l, s)
}

// Converting a mixed-format label to a different string loses its marks.
// Title and card can share the original runs without flattening the label.
func (w webTarget) preservesMarks(v linkView) bool {
	if !w.mixed {
		return true
	}
	return (w.view() == viewURL) == (v == viewURL)
}

func canCard(l document.Leaf) bool {
	return l.Block != nil && l.Block.Kind == "paragraph" && l.Block.ID == l.Owner && len(l.Block.Comments) == 0
}

type webRequest struct {
	doc    *document.Document
	target webTarget
	view   linkView
	cancel context.CancelFunc
}
type webLinks struct {
	pressedCard webTarget
	hover       linkHover
	pending     *webRequest
	cache       map[string]LinkMetadata
	joins       map[string]webJoin
}

// Only rejoin unchanged neighbours split by this editor instance.
type webJoin struct{ before, after *document.Block }

func (e *Editor) cancelWebRequest() {
	if req := e.web.pending; req != nil {
		req.cancel()
		e.web.pending = nil
		e.ready = false
		e.invalidate()
	}
}

func (e *Editor) switchWebLink(w webTarget, v linkView, load LinkLoader) {
	e.dismissWebHover()
	e.cancelWebRequest()
	l, _, ok := w.resolve(e)
	if !ok || e.ReadOnly || e.Composing() || !w.preservesMarks(v) || v == w.view() || v == viewCard && !canCard(l) {
		return
	}
	meta := e.web.cache[w.url]
	hasTitle := w.display.Label != "" || w.display.Card && !w.domainOnlyCard() || meta.Title != ""
	hasCard := meta.Title != "" && meta.DefaultIconURL == "" && (meta.Cover == "" || meta.Bitmap != nil)
	if load == nil || v == viewURL || v == viewTitle && hasTitle || v == viewCard && hasCard {
		e.applyWebLink(w, v, meta)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	req := &webRequest{e.Doc, w, v, cancel}
	e.web.pending = req
	e.ready = false
	e.invalidate()
	load(ctx, w.url, v == viewCard, meta, func(m LinkMetadata) {
		if e.web.pending != req || ctx.Err() != nil {
			return
		}
		e.cancelWebRequest()
		if _, _, ok := w.resolve(e); !ok || e.Doc != req.doc {
			return
		}
		if m.Title != "" || m.Bitmap != nil {
			if len(e.web.cache) >= 12 {
				for _, old := range e.web.cache {
					if old.Bitmap != nil && old.Bitmap != m.Bitmap {
						old.Bitmap.ReleasePixels()
					}
				}
				e.web.cache = nil
			}
			if e.web.cache == nil {
				e.web.cache = make(map[string]LinkMetadata)
			}
			if prev := e.web.cache[w.url]; prev.Bitmap != nil && prev.Bitmap != m.Bitmap {
				prev.Bitmap.ReleasePixels()
			}
			e.web.cache[w.url] = m
		}
		e.applyWebLink(w, v, m)
	})
}

func (e *Editor) clearWebLinkCache() {
	for _, m := range e.web.cache {
		if m.Bitmap != nil {
			m.Bitmap.ReleasePixels()
		}
	}
	clear(e.web.cache)
	e.web.cache = nil
}

func (e *Editor) applyWebLink(w webTarget, v linkView, m LinkMetadata) {
	l, s, ok := w.resolve(e)
	if !ok || e.ReadOnly || e.Composing() || !w.preservesMarks(v) || v == viewCard && !canCard(l) {
		return
	}
	label := w.text
	var display document.LinkDisplay
	switch v {
	case viewURL:
		label = e.defaultLinkLabel(w.url)
		if w.text != label && w.text != m.Title && !w.domainOnlyCard() {
			display.Label = w.text
		}
	case viewTitle, viewCard:
		if w.view() == viewURL || w.domainOnlyCard() {
			label = w.display.Label
			if label == "" {
				label = m.Title
			}
			if label == "" {
				if v == viewTitle {
					if e.services != nil {
						e.services.Toast(i18n.T("未获取到网页标题，可编辑链接文字"))
					}
					return
				}
				label = linkHost(w.url)
			}
		}
		if v == viewCard {
			display = document.LinkDisplay{Card: true, Summary: m.Summary}
		}
	}
	runs := document.SliceRuns(l.Block.Runs, w.from, w.to)
	if label != w.text {
		runs = []document.Run{{Text: label, Style: runs[0].Style}}
	}
	web := display.WebLink()
	for i := range runs {
		runs[i].Style.Web = web
	}
	// A paste transaction preserves neighbouring marks and shifts comments.
	start, end := s.start, s.end
	before, after := false, false
	if v == viewCard {
		before, after = start > l.Start, end < l.End
		if before {
			runs = append([]document.Run{{Text: "\n"}}, runs...)
		}
		if after {
			runs = append(runs, document.Run{Text: "\n"})
		}
	} else if w.display.Card {
		j := e.web.joins[w.id]
		blocks := *l.Parent
		if j.before != nil && l.Index > 0 && document.SameBlock(j.before, blocks[l.Index-1]) {
			start--
		}
		if j.after != nil && l.Index+1 < len(blocks) && document.SameBlock(j.after, blocks[l.Index+1]) {
			end++
		}
	}
	fragment := document.New()
	fragment.Blocks[0].Runs = runs
	a, z := e.Anchor, e.Caret
	if slices.Contains(e.blocks.ids, w.id) {
		e.clearBlocks()
	}
	e.Engine.Edit(func() {
		e.SetSelection(start, end)
		e.Engine.Paste(fragment)
		dest := start + document.Len(label)
		if before {
			dest++
		}
		if before || after {
			mid := e.Engine.LeafAt(dest)
			blocks := *mid.Parent
			var j webJoin
			if before && mid.Index > 0 {
				j.before = blocks[mid.Index-1].Clone()
			}
			if after && mid.Index+1 < len(blocks) {
				j.after = blocks[mid.Index+1].Clone()
			}
			if e.web.joins == nil || len(e.web.joins) >= 64 {
				e.web.joins = make(map[string]webJoin)
			}
			e.web.joins[mid.Block.ID] = j
		}
		shift := func(pos int) int {
			if pos < start {
				return pos
			}
			if pos > end {
				return pos + document.Len(fragment.Blocks[0].Text()) - (end - start)
			}
			return dest
		}
		e.SetSelection(shift(a), shift(z))
	})
	e.sync()
	e.invalidate()
}
