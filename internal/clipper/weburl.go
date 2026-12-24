package clipper

import (
	"context"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
)

const maxClipURLLength = 4096

var (
	blockedHostSuffixes = []string{".localhost", ".local", ".internal", ".lan", ".home.arpa"}
	blockedNetPrefixes  = []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("198.18.0.0/15"),
		netip.MustParsePrefix("240.0.0.0/4"),
	}
	schemePrefixRe   = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
	firstHTTPURLRe   = regexp.MustCompile(`https?://[^\s<>\]\["""''‘’，。！？、；：]+`)
	accessGatePathRe = regexp.MustCompile(`(?i)/(?:signin|sign-in|login|log-in|passport|captcha|unhuman|verify|challenge)(?:[/?#.]|$)`)
	accessGateTitle  = regexp.MustCompile(`(?i)^(?:安全验证|人机验证|验证码|登录|登錄|用户登录|账号登录|sign in|log in|just a moment|attention required|access denied)(?:$|[\s|·_:：\-–—.…!！])`)
)

const accessGateMaxWords = 200

// ExtractFirstURL pulls the first http(s) URL out of pasted share copy (such as
// WeChat / Xiaohongshu share text) or returns the trimmed input if none is
// embedded so bare domains like example.com/post still work.
func ExtractFirstURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if match := firstHTTPURLRe.FindString(trimmed); match != "" {
		match = strings.TrimRight(match, ".,;:!?\"'”’】》」")
		// Strip unmatched trailing ')' from prose wrappers like "(https://a.com/x)".
		for strings.HasSuffix(match, ")") && strings.Count(match, ")") > strings.Count(match, "(") {
			match = strings.TrimSuffix(match, ")")
		}
		return match
	}
	return trimmed
}

// ParseClipURL validates and normalizes a user-supplied URL for web clipping.
// Only public http(s) URLs without embedded credentials are permitted.
func ParseClipURL(raw string) (*url.URL, error) {
	text := ExtractFirstURL(raw)
	if text == "" || len(text) > maxClipURLLength {
		return nil, newWebClipError(ErrInvalidURL, "链接无效")
	}
	candidate := text
	if !schemePrefixRe.MatchString(candidate) {
		candidate = "https://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil || u.Host == "" {
		return nil, newWebClipError(ErrInvalidURL, "链接无效")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, newWebClipError(ErrInvalidURL, "只支持 http 或 https 网页")
	}
	u.Scheme = scheme
	if u.User != nil {
		return nil, newWebClipError(ErrInvalidURL, "链接不能包含用户名或密码")
	}
	host := u.Hostname()
	if IsBlockedHost(host) {
		return nil, newWebClipError(ErrBlocked, "不能剪藏本机或局域网地址")
	}
	u.Fragment = ""
	return u, nil
}

// IsBlockedHost reports whether hostname is a loopback, link-local, private,
// reserved, or single-label intranet host.
func IsBlockedHost(hostname string) bool {
	host := strings.ToLower(strings.TrimSpace(hostname))
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	host = strings.TrimSuffix(host, ".")
	if host == "" || host == "localhost" {
		return true
	}
	for _, suffix := range blockedHostSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return IsBlockedIP(addr)
	}
	return !strings.Contains(host, ".")
}

// IsBlockedIP reports whether ip belongs to loopback, private, link-local,
// multicast, unspecified, or reserved IPv4/IPv6 ranges.
func IsBlockedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() {
		return true
	}
	if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return true
	}
	for _, prefix := range blockedNetPrefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// IsAllowedNavigation validates frame navigations inside the web clipper
// window, allowing about:blank and data:/blob: while blocking local/private hosts.
func IsAllowedNavigation(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "about:blank" {
		return true
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "data", "blob", "about":
		return true
	case "http", "https":
		return !IsBlockedHost(u.Hostname())
	default:
		return false
	}
}

// fakeIPPrefix is the range that proxies such as Clash and Surge answer DNS
// lookups from in fake-IP mode.
var fakeIPPrefix = netip.MustParsePrefix("198.18.0.0/15")

// isBlockedAnswer is IsBlockedIP for an address a hostname resolved to. A
// proxy's fake IP says nothing about where the host is, and behind such a proxy
// every public site has one. An address written in the URL is not an answer.
func isBlockedAnswer(ip netip.Addr) bool {
	return IsBlockedIP(ip) && !fakeIPPrefix.Contains(ip.Unmap())
}

// ResolvesToBlockedAddress checks DNS answers for hostname before opening it in
// the web view, rejecting any hostname that resolves to a private/local IP.
// Lookup errors are left to the page loader so real network messages surface.
func ResolvesToBlockedAddress(ctx context.Context, hostname string) bool {
	host := strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(hostname), "]"), "[")
	if host == "" {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return IsBlockedIP(addr)
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if isBlockedAnswer(addr) {
			return true
		}
	}
	return false
}

// IsAccessGate detects login walls, CAPTCHA gates, and anti-bot challenge pages
// when extracted word count is short.
func IsAccessGate(finalURL, title string, wordCount int) bool {
	if wordCount > accessGateMaxWords {
		return false
	}
	pathname := ""
	if u, err := url.Parse(strings.TrimSpace(finalURL)); err == nil {
		pathname = u.Path
	}
	return accessGatePathRe.MatchString(pathname) || accessGateTitle.MatchString(strings.TrimSpace(title))
}
