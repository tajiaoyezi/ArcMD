package app

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/sysproxy"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type webLinkTransport func(*http.Request) *http.Response

func (f webLinkTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp := f(r)
	resp.Request = r
	return resp, nil
}
func TestWebLinkMetadata(t *testing.T) {
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1024, 240))); err != nil {
		t.Fatal(err)
	}
	c := newLinkClient()
	calls := 0
	c.Transport = webLinkTransport(func(r *http.Request) *http.Response {
		calls++
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" || r.Header.Get("Authorization") != "" {
			t.Fatal("sent credentials")
		}
		resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody}
		switch r.URL.Path {
		case "/start", "/blocked":
			resp.StatusCode = 302
			resp.Header.Set("Location", "https://example.org/docs/page")
			if r.URL.Path == "/blocked" {
				resp.Header.Set("Location", "http://127.0.0.1/protected")
			}
		case "/docs/page":
			resp.Header.Set("Content-Type", "text/html; charset=utf-8")
			resp.Body = io.NopCloser(strings.NewReader(`<title>Fallback</title><meta property="og:title" content="Arc &amp; Zen"><meta name="description" content=" Editor "><meta property="og:image" content="./cover.png">`))
		case "/docs/cover.png":
			resp.Body = io.NopCloser(bytes.NewReader(img.Bytes()))
		default:
			t.Fatal(r.URL)
		}
		return resp
	})
	const raw = "https://example.org/start?token=a+b#example"
	info, bitmap := fetchLink(t.Context(), c, raw, false, editor.LinkMetadata{})
	if info.Title != "Arc & Zen" || info.Summary != "Editor" || info.Cover != "https://example.org/docs/cover.png" || bitmap != nil || calls != 2 {
		t.Fatal(info, calls)
	}
	_, bitmap = fetchLink(t.Context(), c, raw, true, info)
	if calls != 3 || bitmap == nil || bitmap.Bounds().Dx() != 512 {
		t.Fatal(calls, bitmap == nil)
	}
	for _, raw := range []string{"https://example.org/blocked", "http://localhost/test", "http://[::1]/", "http://192.168.0.1", "file:///tmp/path", "https://user:passwd@example.org/"} {
		if m, _ := fetchLink(context.Background(), c, raw, true, editor.LinkMetadata{}); m.Title != "" {
			t.Fatal(raw)
		}
	}
	if calls != 4 {
		t.Fatal(calls)
	}
}

func TestWebLinkInDocument(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Web.md", "")
	a.open("Web.md")
	settle(tt)
	ed := a.doc.ed
	ed.Focus()
	tt.Frame()
	raw := "https://example.org/docs?title=%E4%B8%AD&value=a+b#read"
	tt.SetClipboard(raw)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	if !tt.HasText("显示为") {
		t.Fatalf("menu missing after paste %q", ed.Text())
	}
	tt.Click("卡片视图")
	settle(tt)
	if !ed.Doc.Blocks[0].Runs[0].Style.Web.Display().Card {
		t.Fatal(ed.Text())
	}
	b, ok := tt.Find("文档")
	if !ok {
		t.Fatal("no surface")
	}
	box, _, ok := ed.BoundsForRange(ui.TextInputRange{})
	if !ok {
		t.Fatal("no caret rect")
	}
	tt.MoveTo(ui.Point{X: b.X + box.X + 40, Y: b.Y + box.Y + 46})
	tt.Advance(450 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("卡片视图") {
		t.Fatal("card toolbar missing", b, box)
	}
	tt.SetClipboard("")
	tt.Click("复制链接地址")
	if tt.Clipboard() != raw || !tt.HasText("已复制链接地址") {
		t.Fatal("copy", tt.Clipboard())
	}
	tt.Click("切换链接视图")
	tt.Click("链接视图")
	settle(tt)
	run := ed.Doc.Blocks[0].Runs[0]
	if run.Style.Web.Display().Card || run.Style.Link != raw {
		t.Fatalf("wrong view %+v", run)
	}
}

func TestWebLinkViewsSnapshot(t *testing.T) {
	dir := snapshotDir(t, "set ARCMD_SNAPSHOT for web link views")
	a, tt := newTestApp(t)
	const raw = "https://github.com/Ciao1019/ArcMD/issues/479"
	writePage(t, a, "链接视图.md", "# 链接的三种显示方式\n\n["+raw+"]("+raw+")\n\n[ArcMD · 网页链接的显示方式]("+raw+")\n\n"+`<a href="`+raw+`" data-arcmd-link-view="card" data-arcmd-summary="粘贴网址后，可以保留地址、显示网页标题，或将它嵌入文档作为卡片。">ArcMD · 网页链接的显示方式与编辑操作</a>`)
	a.open("链接视图.md")
	for _, name := range []string{"light", "dark", "narrow"} {
		tt.MoveTo(ui.Point{X: 10, Y: 10})
		tt.SetDark(name == "dark")
		if name == "narrow" {
			tt.Resize(630, 600)
		} else {
			tt.Resize(1040, 625)
		}
		settle(tt)
		ed := a.doc.ed
		leaves := ed.Doc.Leaves()
		last := leaves[len(leaves)-1]
		b, _ := tt.Find("文档")
		box, _, ok := ed.BoundsForRange(ui.TextInputRange{Start: last.Start, End: last.Start})
		if !ok || box.H < 100 {
			t.Fatal("missing card", box)
		}
		tt.MoveTo(ui.Point{X: b.X + box.X + 50, Y: b.Y + box.Y + 55})
		tt.Advance(450 * time.Millisecond)
		tt.Frame()
		if !tt.HasText("卡片视图") {
			t.Fatal("hover", name, b, box)
		}
		if name == "dark" {
			tt.Click("切换链接视图")
			settle(tt)
		}
		savePNG(t, filepath.Join(dir, "web-link-"+name+".png"), tt)
		tt.Key(0, ui.KeyEscape)
		tt.ClickAt(ui.Point{X: b.X + box.X, Y: b.Y + box.Y + box.H + 50})
	}
}

func TestWebLinkContextPaste(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Web.md", "")
	a.open("Web.md")
	settle(tt)
	ed := a.doc.ed
	ed.Focus()
	tt.Frame()
	raw := "https://example.org/path?query=1&lang=zh"
	tt.SetClipboard(raw)
	b, _ := tt.Find("文档")
	box, _, _ := ed.BoundsForRange(ui.TextInputRange{})
	tt.RightClickAt(ui.Point{X: b.X + box.X + 4, Y: b.Y + box.Y + 8})
	settle(tt)
	tt.Click("粘贴")
	settle(tt)
	if !tt.HasText("显示为") || ed.Text() != raw {
		t.Fatal("no paste menu", ed.Text())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Type("。")
	if ed.Text() != raw+"。" {
		t.Fatal("focus not returned", ed.Text())
	}
}

func TestWebLinkAsyncTitle(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Web.md", "")
	a.open("Web.md")
	settle(tt)
	ed := a.doc.ed
	ed.Focus()
	tt.Frame()
	a.webLinkClient = newLinkClient()
	a.webLinkClient.Transport = webLinkTransport(func(r *http.Request) *http.Response {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<title>网页标题</title>"))}
	})
	done := make(chan func(), 8)
	a.search.async = true
	a.runAsync = func(f func()) { done <- f }
	defer func() { a.search.async = false; a.runAsync = nil }()
	const raw = "https://example.org/page"
	tt.SetClipboard(raw)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Click("标题视图")
	if ed.Text() != raw {
		t.Fatal("document changed while loading", ed.Text())
	}
	timeout := time.After(5 * time.Second)
	for ed.Text() == raw {
		select {
		case fn := <-done:
			fn()
		case <-timeout:
			t.Fatal("title update did not arrive")
		}
	}
	if ed.Text() != "网页标题" || ed.Doc.Blocks[0].Runs[0].Style.Link != raw {
		t.Fatal(ed.Text())
	}
}

func TestWebLinkHoverCursor(t *testing.T) {
	a, tt := newTestApp(t)
	const raw = "https://example.org/"
	writePage(t, a, "Web.md", "["+raw+"]("+raw+")\n\n[示例标题]("+raw+") 后面的普通文字\n\n"+`<a href="`+raw+`" data-arcmd-link-view="card" data-arcmd-summary="网页摘要">示例标题</a>`)
	a.open("Web.md")
	tt.SetDark(true)
	settle(tt)
	ed := a.doc.ed
	surface, ok := tt.Find("文档")
	if !ok {
		t.Fatal("missing editor")
	}
	leaves := ed.Doc.Leaves()
	if len(leaves) != 3 {
		t.Fatal(ed.Text())
	}
	bounds := func(at int) ui.Rect {
		r, _, ok := ed.BoundsForRange(ui.TextInputRange{Start: at, End: at})
		if !ok {
			t.Fatal("missing bounds", at)
		}
		r.X += surface.X
		r.Y += surface.Y
		return r
	}
	check := func(name string, x, y float32, want s.CursorShape) {
		t.Helper()
		tt.MoveTo(ui.Point{X: x, Y: y})
		tt.Frame()
		if got := tt.Cursor(); got != want {
			t.Errorf("%s cursor = %v, want %v", name, got, want)
		}
	}
	for i, name := range []string{"URL", "title"} {
		r := bounds(leaves[i].Start)
		check(name, r.X+10, r.Y+r.H/2, s.CursorPointer)
	}
	card := bounds(leaves[2].Start)
	check("address", card.X+30, card.Y+21, s.CursorPointer)
	check("card title", card.X+30, card.Y+54, s.CursorPointer)
	check("summary", card.X+30, card.Y+87, s.CursorPointer)
	check("card padding", card.X+card.W-10, card.Y+card.H-10, s.CursorPointer)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.Cursor() != s.CursorPointer || !tt.HasText("卡片视图") {
		t.Error("card lost pointer when toolbar appeared")
	}
	text := bounds(leaves[1].End - 2)
	check("surrounding text", text.X+1, text.Y+text.H/2, s.CursorText)
}

func TestWebLinkClickOpensOriginalURL(t *testing.T) {
	const raw = "https://example.org/page?query=%E4%B8%AD&next=A+B#part"
	a, tt := newTestApp(t)
	var opened []string
	a.openExternal = func(url string) { opened = append(opened, url) }
	writePage(t, a, "Web.md", "["+raw+"]("+raw+")\n\n[网页标题]("+raw+")\n\n"+`<a href="https://example.org/page?query=%E4%B8%AD&amp;next=A+B#part" data-arcmd-link-view="card" data-arcmd-summary="网页摘要">网页标题</a>`)
	a.open("Web.md")
	settle(tt)
	ed := a.doc.ed
	v := ed.Version()
	b, _ := tt.Find("文档")
	point := func(i int, y float32) ui.Point {
		pos := ed.Doc.Leaves()[i].Start
		r, _, _ := ed.BoundsForRange(ui.TextInputRange{Start: pos, End: pos})
		return ui.Point{X: b.X + r.X + 30, Y: b.Y + r.Y + y}
	}
	check := func(name string) {
		t.Helper()
		tt.Frame()
		if len(opened) != 1 || opened[0] != raw || tt.HasText("链接地址") || ed.Version() != v {
			t.Fatalf("%s opened %q, version %d, texts %q", name, opened, ed.Version(), tt.Texts())
		}
		opened = nil
	}
	for i, name := range []string{"link", "title", "card"} {
		y := float32(11)
		if i == 2 {
			y = 55
		}
		pt := point(i, y)
		tt.MoveTo(pt)
		tt.Advance(450 * time.Millisecond)
		tt.Frame()
		if _, ok := tt.Find(raw); !ok || len(opened) != 0 {
			t.Fatalf("hover %s: %q, opened %q", name, tt.Texts(), opened)
		}
		tt.ClickAt(pt)
		check(name)
	}
	pt := point(2, 88)
	tt.Press(pt, 0)
	tt.MoveTo(ui.Point{X: pt.X + 50, Y: pt.Y})
	tt.Release(pt)
	if len(opened) > 0 {
		t.Fatal("card drag opened", opened)
	}
	tt.MoveTo(point(1, 11))
	tt.Advance(450 * time.Millisecond)
	tt.Frame()
	if err := tt.Click(raw); err != nil {
		t.Fatal(err)
	}
	check("toolbar address")
	ed.SetReadOnly(true)
	a.modelChanged()
	settle(tt)
	tt.ClickAt(point(1, 11))
	check("read-only title")
}

func TestWebLinkSiteIcon(t *testing.T) {
	a, tt := newTestApp(t)
	writePage(t, a, "Web.md", "")
	a.open("Web.md")
	tt.SetDark(true)
	settle(tt)
	ed := a.doc.ed
	ed.Focus()
	tt.Frame()
	const raw = "https://example.org/docs/article?key=private#top"
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	// Leave a transparent strip on the left so an added backing is visible.
	for y := 0; y < 32; y++ {
		for x := 10; x < 32; x++ {
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+3] = 255, 255
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	requests := make(chan string, 12)
	a.webLinkClient = newLinkClient()
	a.webLinkClient.Transport = webLinkTransport(func(r *http.Request) *http.Response {
		requests <- r.URL.Path
		resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: http.NoBody}
		switch r.URL.Path {
		case "/docs/article":
			resp.Body = io.NopCloser(strings.NewReader(`<title>网页标题</title><link rel="icon" href="site.png"><meta name="description" content="网页摘要">`))
		case "/docs/site.png":
			resp.Body = io.NopCloser(bytes.NewReader(buf.Bytes()))
		default:
			resp.StatusCode = 404
		}
		return resp
	})
	done := make(chan func(), 16)
	a.search.async = true
	a.runAsync = func(fn func()) { done <- fn }
	defer func() { a.search.async = false; a.runAsync = nil }()
	tt.SetClipboard(raw)
	tt.Key(ui.Cmd, ui.KeyV)
	if err := tt.Click("标题视图"); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(5 * time.Second)
	wait := func(condition func() bool) {
		t.Helper()
		for !condition() {
			select {
			case fn := <-done:
				fn()
				tt.Frame()
			case <-timeout:
				t.Fatal("waiting for link result", ed.Text())
			}
		}
	}
	wait(func() bool { return ed.Text() == "网页标题" })
	if len(requests) != 1 || <-requests != "/docs/article" {
		t.Fatal("title view fetched extra assets")
	}
	b, _ := tt.Find("文档")
	r, _, _ := ed.BoundsForRange(ui.TextInputRange{})
	tt.MoveTo(ui.Point{X: b.X + r.X + 14, Y: b.Y + r.Y + 10})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("切换链接视图"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("卡片视图"); err != nil {
		t.Fatal(err)
	}
	path := a.linkIconPath(raw)
	wait(func() bool { return a.doc.imgCache[path].resource.Bitmap != nil })
	if len(requests) != 1 || <-requests != "/docs/site.png" {
		t.Fatal("did not use the declared relative icon")
	}
	if strings.Contains(path, "private") || strings.Contains(editor.ExportMarkdown(ed.Doc), "site.png") {
		t.Fatal("icon URL leaked into note or cache filename")
	}
	tt.Frame()
	r, _, _ = ed.BoundsForRange(ui.TextInputRange{})
	frame := tt.Image()
	x, y := int(b.X+r.X+16), int(b.Y+r.Y+21)
	at := frame.RGBAAt(x+8, y)
	if at.R < 220 || at.G > 40 || at.B > 40 {
		t.Fatalf("missing icon to the left of the URL: %v", at)
	}
	if frame.RGBAAt(x+2, y) != frame.RGBAAt(x-4, y) {
		t.Fatal("transparent favicon pixels should show the card background")
	}
	a.search.async = false
	a.runAsync = nil
	delete(a.doc.imgCache, path)
	if a.cachedLinkIcon(a.doc)(raw) == nil || len(requests) != 0 {
		t.Fatal("could not reopen the icon offline")
	}
}

func TestWebLinkSiteIconFallback(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	c := newLinkClient()
	calls := 0
	c.Transport = webLinkTransport(func(r *http.Request) *http.Response {
		calls++
		if r.URL.Path == "/favicon.ico" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(buf.Bytes()))}
		}
		return &http.Response{StatusCode: 404, Body: http.NoBody}
	})
	const root = "https://example.org/favicon.ico"
	if img := fetchLinkIcon(t.Context(), c, "https://example.org/missing.png", root); img != nil || calls != 1 {
		t.Fatal("retried unavailable site icon", calls)
	}
	if img := fetchLinkIcon(t.Context(), c, "", root); img == nil || calls != 2 {
		t.Fatal("favicon fallback", calls)
	}
	if img := fetchLinkIcon(t.Context(), c, "http://localhost/favicon.ico", "http://127.0.0.1/favicon.ico"); img != nil || calls != 2 {
		t.Fatal("private address requested")
	}
	if img := fetchLinkIcon(t.Context(), c, "", "https://example.org/missing"); img != nil {
		t.Fatal("unexpected placeholder")
	}
}

// Simulate a page with a complete head followed by an interrupted body.
type interruptedLinkBody struct{ read bool }

func (b *interruptedLinkBody) Read([]byte) (int, error) {
	b.read = true
	return 0, io.ErrUnexpectedEOF
}

func TestWebLinkStopsAfterHead(t *testing.T) {
	c := newLinkClient()
	body := &interruptedLinkBody{}
	c.Transport = webLinkTransport(func(r *http.Request) *http.Response {
		head := `<head><script>let end = "</head>"</script><title>ArcMD</title><meta name="description" content="Editor"><meta property="og:image" content="/preview.png"><link rel="icon" href="/icon.png"></head>`
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(io.MultiReader(strings.NewReader(head), body))}
	})
	info, _ := fetchLink(t.Context(), c, "https://example.org/project", false, editor.LinkMetadata{})
	if body.read || info.Title != "ArcMD" || info.Summary != "Editor" || info.Cover != "https://example.org/preview.png" || info.IconURL != "https://example.org/icon.png" {
		t.Fatal(body.read, info)
	}
}

type linkTimeoutTransport struct{ calls int }

func (tr *linkTimeoutTransport) RoundTrip(*http.Request) (*http.Response, error) {
	tr.calls++
	return nil, context.DeadlineExceeded
}

func TestWebLinkTimeoutDoesNotRetry(t *testing.T) {
	const raw = "https://example.org/project"
	c := newLinkClient()
	tr := &linkTimeoutTransport{}
	c.Transport = tr
	m, img := fetchLink(t.Context(), c, raw, true, editor.LinkMetadata{})
	if tr.calls != 1 || m.Title != "" || img != nil {
		t.Fatal(tr.calls, m)
	}
	readLinkImage(t.Context(), c, raw, linkCover)
	if tr.calls != 2 {
		t.Fatal("retried cover", tr.calls)
	}
}

func TestWebLinkSystemProxy(t *testing.T) {
	const site = "http://192.0.2.1"
	const bypass = "http://192.0.2.2"
	var calls atomic.Int32
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method == http.MethodConnect {
			http.Error(w, "unavailable", http.StatusBadGateway)
			return
		}
		if !r.URL.IsAbs() || r.URL.Host != "192.0.2.1" {
			t.Errorf("unexpected proxy target %s", r.URL)
		}
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<title>ArcMD</title><meta property="og:image" content="/cover.png"><link rel="icon" href="/icon.png"></head>`)
		case "/cover.png", "/icon.png":
			w.Write(img.Bytes())
		case "/redirect":
			http.Redirect(w, r, bypass+"/page", http.StatusFound)
		case "/blocked":
			http.Redirect(w, r, "http://127.0.0.1/private", http.StatusFound)
		default:
			t.Errorf("unexpected proxy request %s", r.URL)
		}
	}))
	defer proxy.Close()
	resolve := (sysproxy.Config{HTTPProxy: proxy.URL, HTTPSProxy: proxy.URL, NoProxy: "192.0.2.2"}).ProxyFunc()
	c := newLinkClient()
	direct := 0
	c.Transport = linkTransport{
		proxy: func(r *http.Request) (*url.URL, error) { return resolve(r.URL) },
		direct: webLinkTransport(func(r *http.Request) *http.Response {
			direct++
			if r.URL.String() != bypass+"/page" {
				t.Fatal("unexpected direct request", r.URL)
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<title>Direct</title>"))}
		}),
	}
	ctx := t.Context()
	m, cover := fetchLink(ctx, c, site+"/page", true, editor.LinkMetadata{})
	if m.Title != "ArcMD" || cover == nil || fetchLinkIcon(ctx, c, m.IconURL, m.DefaultIconURL) == nil || calls.Load() != 3 {
		t.Fatal("card resources", m, calls.Load())
	}
	m, _ = fetchLink(ctx, c, site+"/redirect", false, editor.LinkMetadata{})
	if m.Title != "Direct" || direct != 1 || calls.Load() != 4 {
		t.Fatal("proxy bypass after redirect", m, direct, calls.Load())
	}
	for _, raw := range []string{site + "/blocked", "https://192.0.2.1/page"} {
		before := calls.Load()
		if resp := openLink(ctx, c, raw, linkPage); resp != nil || calls.Load() != before+1 || direct != 1 {
			t.Fatal("unexpected retry or fallback", raw, direct, calls.Load())
		}
	}
}

func TestWebLinkNoPageMetadata(t *testing.T) {
	c := newLinkClient()
	calls := 0
	c.Transport = webLinkTransport(func(r *http.Request) *http.Response {
		calls++
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader(`<html><head><script src="/page.js"></script></head><body></body></html>`))}
	})
	info, img := fetchLink(t.Context(), c, "https://example.org/path", true, editor.LinkMetadata{})
	if calls != 1 || info.Title != "" || info.Summary != "" || img != nil || info.DefaultIconURL != "https://example.org/favicon.ico" {
		t.Fatal("expected an icon-only fallback", info, calls)
	}
}
