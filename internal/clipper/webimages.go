package clipper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"syscall"
	"time"
)

const (
	maxWebClipImages      = 60
	maxTotalClipImgBytes  = 100 << 20
	webClipImageTimeout   = 20 * time.Second
	webClipImgConcurrency = 4
	// BrowserUserAgent mimics a desktop browser so image CDNs honor hotlinks.
	BrowserUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/144.0.0.0 Safari/537.36"
)

var errBlockedImageAddress = errors.New("clipper: image address points to local or private network")

// NewSafeImageClient returns an HTTP client for downloading remote clip images.
// Unless allowPrivate is true (used in local httptest tests), dial Control
// rejects private/loopback IPs after DNS resolution to block DNS rebinding.
func NewSafeImageClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	dial := dialer.DialContext
	if !allowPrivate {
		dialer.Control = refusePrivateDial
		dial = func(ctx context.Context, network, address string) (net.Conn, error) {
			// Control sees only the resolved address, not whether the URL had it.
			if ap, err := netip.ParseAddrPort(address); err == nil && IsBlockedIP(ap.Addr()) {
				return nil, errBlockedImageAddress
			}
			return dialer.DialContext(ctx, network, address)
		}
	}
	transport := &http.Transport{
		DialContext:           dial,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxIdleConnsPerHost:   webClipImgConcurrency,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   webClipImageTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("clipper: too many image redirects")
			}
			return nil
		},
	}
}

func refusePrivateDial(_, address string, _ syscall.RawConn) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || isBlockedAnswer(ip) {
		return errBlockedImageAddress
	}
	return nil
}

// DownloadImages concurrently fetches up to maxWebClipImages remote images,
// validates their magic bytes (PNG/JPEG/GIF/WebP/AVIF; rejecting SVG/HTML),
// enforces per-file (10 MiB) and total (100 MiB) byte caps, and invokes save
// for each valid image. Individual failures are skipped so the note still saves
// with the original remote URL.
func DownloadImages(
	ctx context.Context,
	client *http.Client,
	referer string,
	urls []string,
	save func(idx int, imgURL string, data []byte, ext string) (string, error),
) (replacements map[string]string, saved int, failed int) {
	if len(urls) == 0 || save == nil {
		return nil, 0, 0
	}
	if client == nil {
		client = NewSafeImageClient(false)
	}
	if len(urls) > maxWebClipImages {
		urls = urls[:maxWebClipImages]
	}

	type result struct {
		url   string
		local string
		err   error
	}
	results := make([]result, len(urls))
	slots := make(chan struct{}, webClipImgConcurrency)
	var (
		wg    sync.WaitGroup
		mu    sync.Mutex
		total int64
	)

	for i, rawURL := range urls {
		wg.Add(1)
		go func(idx int, imgURL string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()

			res := result{url: imgURL}
			data, ext, err := fetchClipImage(ctx, client, imgURL, referer)
			if err == nil {
				mu.Lock()
				if total+int64(len(data)) > maxTotalClipImgBytes {
					err = errors.New("clipper: total image bytes exceed 100 MiB")
				} else {
					total += int64(len(data))
				}
				mu.Unlock()
			}
			if err == nil {
				local, saveErr := save(idx, imgURL, data, ext)
				if saveErr != nil {
					err = saveErr
				} else {
					res.local = local
				}
			}
			res.err = err
			results[idx] = res
		}(i, rawURL)
	}
	wg.Wait()

	replacements = make(map[string]string, len(results))
	for _, r := range results {
		if r.err == nil && r.local != "" {
			replacements[r.url] = r.local
			saved++
		} else {
			failed++
		}
	}
	return replacements, saved, failed
}

func fetchClipImage(ctx context.Context, client *http.Client, imgURL, referer string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imgURL, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("User-Agent", BrowserUserAgent)
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif,*/*;q=0.5")
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("clipper: image HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, MaxAssetBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > MaxAssetBytes {
		return nil, "", errors.New("clipper: image exceeds 10 MiB")
	}
	ext := sniffWebImageExt(data)
	if ext == "" {
		return nil, "", errors.New("clipper: unsupported image format")
	}
	return data, ext, nil
}

func sniffWebImageExt(data []byte) string {
	if ext := sniffImageExt(data); ext != "" && ext != ".bmp" {
		return ext
	}
	if len(data) >= 12 && bytes.Equal(data[4:8], []byte("ftyp")) &&
		(bytes.Equal(data[8:12], []byte("avif")) || bytes.Equal(data[8:12], []byte("avis"))) {
		return ".avif"
	}
	return ""
}
