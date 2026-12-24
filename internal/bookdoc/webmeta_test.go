package bookdoc

import (
	"strings"
	"testing"
)

func TestPageMetadata(t *testing.T) {
	m := ReadPageMetadata(strings.NewReader(`<head><title>fallback</title><meta name="twitter:title" content="twitter"><meta property="og:title" content="  甲 &amp; 乙 "><meta property="og:title" content="second"><meta name="twitter:image" content="thumb.jpg"><meta name="description" content="plain"><meta property="og:description" content="a   b"></head><body><meta property="og:image" content="other.jpg"></body>`))
	if m.Title != "甲 & 乙" || m.Description != "a b" || m.Image != "thumb.jpg" {
		t.Fatal(m)
	}
	m = ReadPageMetadata(strings.NewReader("<title>书  名</title><meta name=description content='书 名'>"))
	if m.Title != "书 名" || m.Description != "" {
		t.Fatal(m)
	}
	if m = ReadPageMetadata(strings.NewReader("<title>" + strings.Repeat("字", 400) + "</title>")); len([]rune(m.Title)) != 256 {
		t.Fatal(m.Title)
	}
}

func TestPageMetadataIcon(t *testing.T) {
	cases := []struct{ head, icon string }{
		{`<link rel="SHORTCUT ICON" href="//cdn.example.org/site.ico">`, "//cdn.example.org/site.ico"},
		{`<link rel="apple-touch-icon" href="/ios.png"><link rel="icon" href="/tab.ico">`, "/tab.ico"},
		{`<link rel="icon" href="logo.svg"><link rel="alternate icon" href="small.png"><link rel="icon" href="best.png?v=1&amp;a=b" sizes="32x32">`, "best.png?v=1&a=b"},
		{`<link rel="apple-touch-icon" href="ios.png"><link rel="mask-icon" href="/mask.svg">`, "ios.png"},
		{`<link rel="icon" type="image/svg+xml" href="/vector"><link rel="icon" href="data:image/png;base64,AAAA"><body><link rel="icon" href="body.png">`, ""},
	}
	for _, tc := range cases {
		if got := ReadPageMetadata(strings.NewReader(tc.head)).Icon; got != tc.icon {
			t.Errorf("%s: got %q, want %q", tc.head, got, tc.icon)
		}
	}
}
