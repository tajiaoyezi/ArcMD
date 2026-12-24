package bookdoc

import (
	"bytes"
	"io"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// PageMetadata contains untrusted text, never markup. Image may be relative to
// the final document URL. Stop at the body rather than importing an entire book.
type PageMetadata struct{ Title, Description, Image, Icon string }

// ReadPageMetadata stops reading as soon as the head ends, even when
// the rest of the response is slow or interrupted. The caller limits r.
func ReadPageMetadata(r io.Reader) PageMetadata {
	var raw bytes.Buffer
	z := html.NewTokenizer(io.TeeReader(r, &raw))
	m := pageMetadata(z)
	// Ignore read-ahead into the body, which may end mid-rune. Replay
	// only non-UTF-8 pages through the book reader's charset detection.
	head := raw.Bytes()[:raw.Len()-len(z.Buffered())]
	if !utf8.Valid(head) {
		return pageMetadata(html.NewTokenizer(strings.NewReader(decodeHTMLBytes(head))))
	}
	return m
}

func pageMetadata(z *html.Tokenizer) PageMetadata {
	var og, twitter, plain PageMetadata
	var title bool
	var icon string
	var iconRank int
	for {
		typ := z.Next()
		if typ == html.ErrorToken {
			break
		}
		if typ == html.TextToken && title {
			plain.Title = string(z.Text())
			continue
		}
		if typ != html.StartTagToken && typ != html.SelfClosingTagToken && typ != html.EndTagToken {
			continue
		}
		t := z.Token()
		if t.DataAtom == atom.Body || typ == html.EndTagToken && t.DataAtom == atom.Head {
			break
		}
		title = t.DataAtom == atom.Title && typ == html.StartTagToken
		if t.DataAtom == atom.Link && typ != html.EndTagToken {
			n := &html.Node{Attr: t.Attr}
			href := strings.TrimSpace(nodeAttr(n, "href"))
			if href != "" && len(href) <= 8192 && !strings.HasPrefix(strings.ToLower(href), "data:") {
				if rank := pageIconRank(n, href); rank > iconRank {
					icon, iconRank = href, rank
				}
			}
			continue
		}
		if t.DataAtom != atom.Meta {
			continue
		}
		n := &html.Node{Attr: t.Attr}
		name, key, content := metaAttributes(n)
		if content == "" {
			continue
		}

		if key == "" {
			key = name
		}
		var field *string
		switch key {
		case "og:title":
			field = &og.Title
		case "og:description":
			field = &og.Description
		case "og:image", "og:image:url":
			field = &og.Image
		case "twitter:title":
			field = &twitter.Title
		case "twitter:description":
			field = &twitter.Description
		case "twitter:image", "twitter:image:src":
			field = &twitter.Image
		case "description":
			field = &plain.Description
		}
		if field != nil && *field == "" {
			*field = content
		}
	}
	first := func(limit int, values ...string) string {
		for _, v := range values {
			if v = strings.Join(strings.Fields(v), " "); v != "" {
				r := []rune(v)
				return string(r[:min(len(r), limit)])
			}
		}
		return ""
	}
	m := PageMetadata{Title: first(256, og.Title, twitter.Title, plain.Title), Description: first(512, og.Description, plain.Description, twitter.Description), Image: og.Image, Icon: icon}
	if m.Image == "" {
		m.Image = twitter.Image
	}
	if m.Description == m.Title {
		m.Description = ""
	}
	return m
}

// Prefer a small raster favicon over a large touch icon. The link preview
// only decodes pixels, so an SVG must not hide an alternate PNG or ICO.
func pageIconRank(n *html.Node, href string) int {
	path, _, _ := strings.Cut(strings.ToLower(href), "?")
	path, _, _ = strings.Cut(path, "#")
	mime := strings.ToLower(nodeAttr(n, "type"))
	if mime == "image/svg+xml" || strings.HasSuffix(path, ".svg") {
		return 0
	}
	for _, rel := range strings.Fields(strings.ToLower(nodeAttr(n, "rel"))) {
		switch rel {
		case "apple-touch-icon", "apple-touch-icon-precomposed":
			return 1
		case "icon":
			if mime == "image/png" || strings.HasSuffix(path, ".png") {
				switch strings.ToLower(nodeAttr(n, "sizes")) {
				case "32x32", "48x48":
					return 4
				}
				return 3
			}
			return 2
		}
	}
	return 0
}
