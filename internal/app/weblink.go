package app

import (
	"bytes"
	"context"
	"errors"
	"image"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/bookdoc"
	"github.com/Ciao1019/ArcMD/internal/clipper"
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/sysproxy"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

// A link can redirect across proxy bypass rules. Resolve the route for
// every hop, keeping the clipper's public-only dialer for direct requests.
type linkTransport struct {
	direct http.RoundTripper
	proxy  func(*http.Request) (*url.URL, error)
}

func (t linkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, err := t.proxy(req)
	if err != nil {
		return nil, err
	}
	if proxy == nil {
		return t.direct.RoundTrip(req)
	}
	// Only the configured proxy may be local. Check the destination before
	// delegating the final lookup to the proxy, as the web clipper does.
	if !publicLink(req.URL) || clipper.ResolvesToBlockedAddress(req.Context(), req.URL.Hostname()) {
		return nil, errors.New("blocked link destination")
	}
	// Bind this request to the selected proxy. A proxy failure must not
	// cause a direct request or leave an idle connection on a stale route.
	tr := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	return tr.RoundTrip(req)
}

func newLinkClient() *http.Client {
	c := clipper.NewSafeImageClient(false)
	c.Transport = linkTransport{direct: c.Transport, proxy: sysproxy.Proxy}
	c.Timeout = 5 * time.Second
	c.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		r.Header.Del("Referer")
		if len(via) > 3 || !publicLink(r.URL) || via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
			return errors.New("blocked link redirect")
		}
		return nil
	}
	return c
}

func publicLink(u *url.URL) bool {
	return u != nil && (u.Scheme == "https" || u.Scheme == "http") && u.User == nil && !clipper.IsBlockedHost(u.Hostname())
}

type linkResource uint8

const (
	linkPage linkResource = iota
	linkCover
	linkFavicon
)

func openLink(ctx context.Context, c *http.Client, raw string, resource linkResource) *http.Response {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil || !publicLink(req.URL) {
		return nil
	}
	req.Header.Set("User-Agent", clipper.BrowserUserAgent)
	req.Header.Set("Accept", "text/html, application/xhtml+xml")
	switch resource {
	case linkCover:
		req.Header.Set("Accept", "image/png,image/jpeg,image/webp,image/gif")
	case linkFavicon:
		req.Header.Set("Accept", "image/png,image/x-icon,image/vnd.microsoft.icon,image/webp,image/jpeg,image/gif")
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil
	}
	return resp
}

func readLinkImage(ctx context.Context, c *http.Client, raw string, resource linkResource) []byte {
	resp := openLink(ctx, c, raw, resource)
	if resp == nil {
		return nil
	}
	defer resp.Body.Close()
	limit := int64(512 << 10)
	if resource == linkCover {
		limit = 2 << 20
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil
	}
	return data
}

func fetchLink(ctx context.Context, c *http.Client, raw string, card bool, info editor.LinkMetadata) (editor.LinkMetadata, image.Image) {
	if info.Title == "" {
		resp := openLink(ctx, c, raw, linkPage)
		if resp == nil {
			return editor.LinkMetadata{}, nil
		}
		mime, _, _ := strings.Cut(resp.Header.Get("Content-Type"), ";")
		if !strings.EqualFold(mime, "text/html") && !strings.EqualFold(mime, "application/xhtml+xml") {
			resp.Body.Close()
			return editor.LinkMetadata{}, nil
		}
		final := resp.Request.URL
		m := bookdoc.ReadPageMetadata(io.LimitReader(resp.Body, 512<<10))
		resp.Body.Close()
		if clipper.IsAccessGate(final.String(), m.Title, 0) {
			return editor.LinkMetadata{}, nil
		}
		info.Title, info.Summary = m.Title, m.Description
		info.Cover = linkAssetURL(final, m.Image)
		info.IconURL = linkAssetURL(final, m.Icon)
		info.DefaultIconURL = linkAssetURL(final, "/favicon.ico")
	}
	if !card || info.Cover == "" || info.Bitmap != nil {
		return info, nil
	}
	data := readLinkImage(ctx, c, info.Cover, linkCover)
	return info, linkRaster(data, 512, 12000000)
}

func linkRaster(data []byte, side, maxPixels int) image.Image {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "webp" && format != "gif") || cfg.Height <= 0 || cfg.Width <= 0 || cfg.Width > maxPixels/cfg.Height {
		return nil
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	if max(cfg.Width, cfg.Height) > side {
		size := max(cfg.Width, cfg.Height)
		thumb := image.NewRGBA(image.Rect(0, 0, max(1, cfg.Width*side/size), max(1, cfg.Height*side/size)))
		draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = thumb
	}
	return img
}

func (a *App) linkLoader(d *document) editor.LinkLoader {
	return func(ctx context.Context, raw string, card bool, cached editor.LinkMetadata, done func(editor.LinkMetadata)) {
		post := a.asyncPost()
		if post == nil {
			done(cached)
			return
		}
		if a.webLinkClient == nil {
			a.webLinkClient = newLinkClient()
		}
		client := a.webLinkClient
		ed := d.activeRichEditor()
		go func() {
			info, img := fetchLink(ctx, client, raw, card, cached)
			if ctx.Err() != nil {
				return
			}
			post(func() {
				if ctx.Err() != nil || !a.isResidentDocument(d) || d.activeRichEditor() != ed {
					return
				}
				if img != nil {
					info.Bitmap = ui.NewBitmap(img)
				}
				if card && info.DefaultIconURL != "" {
					a.loadLinkIcon(d, client, raw, info.IconURL, info.DefaultIconURL, post)
					info.IconURL, info.DefaultIconURL = "", ""
				}
				done(info)
			})
		}()
	}
}
