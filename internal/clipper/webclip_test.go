package clipper

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestWebClipURLValidationAndExtraction(t *testing.T) {
	// Extracts first URL from Chinese share text.
	got := ExtractFirstURL("推荐阅读【深度好文】https://mp.weixin.qq.com/s/abc123?utm_source=wx，快来查看！")
	if got != "https://mp.weixin.qq.com/s/abc123?utm_source=wx" {
		t.Fatalf("ExtractFirstURL got %q", got)
	}

	// Bare domain auto-upgrades to https.
	u, err := ParseClipURL("example.com/posts/1#section")
	if err != nil || u.String() != "https://example.com/posts/1" {
		t.Fatalf("ParseClipURL bare domain got u=%v err=%v", u, err)
	}

	// Blocks private/loopback/local hosts and credentials.
	for _, bad := range []string{
		"",
		"javascript:alert(1)",
		"file:///etc/passwd",
		"https://user:pass@example.com/a",
		"http://localhost:8080/a",
		"http://127.0.0.1/a",
		"http://10.0.0.1/a",
		"http://172.16.5.1/a",
		"http://192.168.1.1/a",
		"http://169.254.169.254/latest/meta-data",
		"http://[::1]/a",
		"http://printer.local/a",
		"http://intranet/a",
	} {
		if _, err := ParseClipURL(bad); err == nil {
			t.Fatalf("expected ParseClipURL(%q) to fail", bad)
		}
	}

	// IPv6 mapped IPv4 loopback/private must be blocked.
	if !IsBlockedIP(netip.MustParseAddr("::ffff:127.0.0.1")) {
		t.Fatal("expected ::ffff:127.0.0.1 to be blocked")
	}
	if IsBlockedIP(netip.MustParseAddr("93.184.216.34")) {
		t.Fatal("expected public IPv4 93.184.216.34 to be allowed")
	}

	// IsAllowedNavigation allows public http(s) and about:blank, blocks local.
	if !IsAllowedNavigation("about:blank") || !IsAllowedNavigation("https://example.com/a") {
		t.Fatal("expected about:blank and public https to be allowed")
	}
	if IsAllowedNavigation("http://127.0.0.1:9000/") || IsAllowedNavigation("file:///tmp/x") {
		t.Fatal("expected local/file navigation to be blocked")
	}

	// Access gate detection.
	if !IsAccessGate("https://passport.example.com/login", "请登录", 30) {
		t.Fatal("expected login URL/title with short body to trigger access gate")
	}
	if !IsAccessGate("https://example.com/post", "Just a moment...", 15) {
		t.Fatal("expected challenge title with short body to trigger access gate")
	}
	if IsAccessGate("https://example.com/login-guide", "如何设计安全登录系统", 800) {
		t.Fatal("long article (>200 words) should not trigger access gate")
	}
}

// Behind a proxy in fake-IP mode every public site resolves to 198.18.0.0/15,
// so such an answer must not count as a local address. The same address in a
// URL does, and so does a private address in either place.
func TestWebClipAllowsProxyFakeIP(t *testing.T) {
	for _, tc := range []struct {
		ip            string
		answer, inURL bool
	}{
		{"198.18.2.10", false, true},
		{"198.19.255.254", false, true},
		{"::ffff:198.18.2.10", false, true},
		{"93.184.216.34", false, false},
		{"198.20.0.1", false, false},
		{"127.0.0.1", true, true},
		{"10.0.0.1", true, true},
		{"192.168.1.1", true, true},
		{"169.254.169.254", true, true},
		{"::1", true, true},
	} {
		ip := netip.MustParseAddr(tc.ip)
		if got := isBlockedAnswer(ip); got != tc.answer {
			t.Errorf("isBlockedAnswer(%s) = %v, want %v", tc.ip, got, tc.answer)
		}
		address := netip.AddrPortFrom(ip, 443).String()
		if err := refusePrivateDial("tcp", address, nil); (err != nil) != tc.answer {
			t.Errorf("dialing the answer %s: %v, want refused = %v", address, err, tc.answer)
		}
		if got := ResolvesToBlockedAddress(t.Context(), tc.ip); got != tc.inURL {
			t.Errorf("ResolvesToBlockedAddress(%s) = %v, want %v", tc.ip, got, tc.inURL)
		}
		if !tc.inURL {
			continue
		}
		res, err := NewSafeImageClient(false).Get("http://" + address + "/a.png")
		if err == nil {
			res.Body.Close()
		}
		if !errors.Is(err, errBlockedImageAddress) {
			t.Errorf("image at %s: %v, want %v", address, err, errBlockedImageAddress)
		}
	}
}

func TestWebClipMarkdownCleanup(t *testing.T) {
	in := strings.Join([]string{
		`阅读 [知乎外链](https://link.zhihu.com/?target=https%3A%2F%2Fexample.com%2F%E6%96%87%E6%A1%A3%3Futm_source%3Dzhihu%26id%3D42) 和 [知乎直答](https://zhida.zhihu.com/search?q=test)。`,
		``,
		``,
		``,
		`![封面](https://cdn.example.com/cover.png "Cover")`,
		`![封面重复](https://cdn.example.com/cover.png)`,
		`![图2](https://cdn.example.com/pic2.webp)`,
	}, "\n")

	cleaned := CleanClipMarkdown(in)
	if !strings.Contains(cleaned, "[知乎外链](https://example.com/文档?id=42)") {
		t.Fatalf("expected unwrapped & cleaned zhihu link, got:\n%s", cleaned)
	}
	if strings.Contains(cleaned, "zhida.zhihu.com") || !strings.Contains(cleaned, "知乎直答") {
		t.Fatalf("expected text-only host to strip URL and keep text, got:\n%s", cleaned)
	}
	if strings.Contains(cleaned, "\n\n\n") {
		t.Fatalf("expected collapsed blank lines, got:\n%s", cleaned)
	}

	imgs := CollectImageURLs(cleaned)
	if len(imgs) != 2 || imgs[0] != "https://cdn.example.com/cover.png" || imgs[1] != "https://cdn.example.com/pic2.webp" {
		t.Fatalf("unexpected collected images: %#v", imgs)
	}

	rewritten := RewriteImageURLs(cleaned, map[string]string{
		"https://cdn.example.com/cover.png": "assets/01.png",
	})
	if !strings.Contains(rewritten, `![封面](assets/01.png "Cover")`) || !strings.Contains(rewritten, `![图2](https://cdn.example.com/pic2.webp)`) {
		t.Fatalf("unexpected rewritten markdown:\n%s", rewritten)
	}
}

func TestWebClipImageDownloadAndDefuddleEmbed(t *testing.T) {
	// Defuddle script embeds cleanly and wraps module/exports guards.
	js := DefuddleExtractorJS()
	if !strings.Contains(js, "const module = undefined") || !strings.Contains(js, "new Defuddle(") {
		t.Fatal("DefuddleExtractorJS missing wrapper")
	}

	// Minimal valid 1x1 PNG bytes.
	pngBytes := []byte{
		0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A,
		0x00, 0x00, 0x00, 0x0D, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
		0xDE, 0x00, 0x00, 0x00, 0x0C, 0x49, 0x44, 0x41,
		0x54, 0x08, 0xD7, 0x63, 0xF8, 0xCF, 0xC0, 0x00,
		0x00, 0x03, 0x01, 0x01, 0x00, 0x18, 0xDD, 0x8D,
		0xB0, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4E,
		0x44, 0xAE, 0x42, 0x60, 0x82,
	}

	var gotReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotReferer = r.Header.Get("Referer")
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/evil.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(`<svg onload="alert(1)"></svg>`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Safe client with allowPrivate=false must refuse 127.0.0.1.
	strictClient := NewSafeImageClient(false)
	_, _, strictErr := fetchClipImage(context.Background(), strictClient, srv.URL+"/ok.png", "")
	if !errors.Is(strictErr, errBlockedImageAddress) {
		t.Fatalf("expected strict SSRF dial guard error, got %v", strictErr)
	}

	// Test client with allowPrivate=true downloads valid PNG and skips SVG/404.
	testClient := NewSafeImageClient(true)
	urls := []string{srv.URL + "/ok.png", srv.URL + "/evil.svg", srv.URL + "/missing.png"}
	repl, saved, failed := DownloadImages(context.Background(), testClient, "https://article.example.com/1", urls, func(idx int, imgURL string, data []byte, ext string) (string, error) {
		if ext != ".png" {
			t.Fatalf("unexpected ext %q", ext)
		}
		return "assets/img-01.png", nil
	})
	if saved != 1 || failed != 2 || repl[srv.URL+"/ok.png"] != "assets/img-01.png" {
		t.Fatalf("unexpected download summary: saved=%d failed=%d repl=%v", saved, failed, repl)
	}
	if gotReferer != "https://article.example.com/1" {
		t.Fatalf("expected Referer header, got %q", gotReferer)
	}

	doc := BuildClipDocumentMarkdown(WebClipPage{
		FinalURL: "https://article.example.com/1",
		Title:    "测试文章",
		Site:     "Example",
		Author:   "Alice",
	}, "正文内容", time.Date(2026, 12, 6, 20, 0, 0, 0, time.FixedZone("CST", 8*3600)))
	if !strings.Contains(doc, "source: \"https://article.example.com/1\"") || !strings.Contains(doc, "# 测试文章\n\n正文内容") {
		t.Fatalf("unexpected document markdown:\n%s", doc)
	}
}
