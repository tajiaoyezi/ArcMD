package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/png"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
	"github.com/Ciao1019/ArcMD/internal/imagecodec"
	"github.com/egoist/mygo/ui"
)

// Resolve relative resources against the final page, never against the note.
func linkAssetURL(page *url.URL, ref string) string {
	if ref == "" || len(ref) > 8192 {
		return ""
	}
	u, err := page.Parse(ref)
	if err != nil || !publicLink(u) || page.Scheme == "https" && u.Scheme != "https" {
		return ""
	}
	return u.String()
}

// A redirected short link or a multi-tenant host can have a different icon
// for each page. Keep the key private and separate from synced attachments.
func (a *App) linkIconPath(raw string) string {
	if a.cfg.ConfigDir == "" {
		return ""
	}
	page, _, _ := strings.Cut(raw, "#")
	key := sha256.Sum256([]byte(page))
	return filepath.Join(a.cfg.ConfigDir, "cache", "link-icons", hex.EncodeToString(key[:])+".png")
}

func (a *App) cachedLinkIcon(d *document) func(string) *ui.Bitmap {
	return func(raw string) *ui.Bitmap {
		path := a.linkIconPath(raw)
		if path == "" {
			return nil
		}
		return d.imageResourceFrom(path, path, a.asyncPost()).Bitmap
	}
}

// An explicit card conversion may fetch its favicon. Ordinary layout only
// consults cachedLinkIcon, so reading a note never contacts any website.
func (a *App) loadLinkIcon(d *document, c *http.Client, raw, declared, fallback string, post func(func())) {
	path := a.linkIconPath(raw)
	if path == "" || fallback == "" {
		return
	}
	go func() {
		if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) < 7*24*time.Hour {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		img := fetchLinkIcon(ctx, c, declared, fallback)
		if img == nil || d.closed.Load() {
			return
		}
		var buf bytes.Buffer
		if png.Encode(&buf, img) != nil || os.MkdirAll(filepath.Dir(path), 0755) != nil || fsutil.WriteFileAtomic(path, buf.Bytes(), 0600) != nil {
			return
		}
		post(func() {
			if d.closed.Load() || !a.isResidentDocument(d) {
				return
			}
			d.seedImageCache(path, path, img)
			d.invalidateImage(path)
		})
	}()
}

func fetchLinkIcon(ctx context.Context, c *http.Client, declared, fallback string) image.Image {
	if declared == "" {
		declared = fallback
	}
	if declared == "" || ctx.Err() != nil {
		return nil
	}
	data := readLinkImage(ctx, c, declared, linkFavicon)
	if img := imagecodec.DecodeIcon(data); img != nil {
		return img
	}
	return linkRaster(data, 64, 1024*1024)
}
