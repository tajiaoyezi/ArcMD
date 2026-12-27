package i18n

import (
	"runtime"
	"strings"
	"testing"
)

func TestPCKeys(t *testing.T) {
	for text, want := range map[string]string{
		"加粗 (⌘B)\nMarkdown：**文本**":           "加粗 (Ctrl+B)\nMarkdown：**文本**",
		"删除线 (⇧⌘X)":                          "删除线 (Ctrl+Shift+X)",
		"⌥⌘T 打开今日笔记":                         "Ctrl+Alt+T 打开今日笔记",
		"⌃⌘↑ / ⌃⌘↓ 在书签之间跳转":                  "Ctrl+Alt+Up / Ctrl+Alt+Down 在书签之间跳转",
		"⌃1…⌃9":                              "Ctrl+1…Ctrl+9",
		"缩小 (⌘-)、放大 (⌘+)、后退 ⌘[":              "缩小 (Ctrl+-)、放大 (Ctrl++)、后退 Ctrl+[",
		`**⌘\** folds the sidebar away`:      `**Ctrl+\** folds the sidebar away`,
		"⌘ 点击":                               "Ctrl 点击",
		"上一个 (⇧Enter)":                       "上一个 (Shift+Enter)",
		"⌘↩ 保存 · Esc 取消":                     "Ctrl+Enter 保存 · Esc 取消",
		"↑↓ 选择 · ↩ 确认，⌫ 清除":                  "↑↓ 选择 · Enter 确认，Backspace 清除",
		"用「/」插入，“引号”和 → 不变…":                 "用「/」插入，“引号”和 → 不变…",
		"Ctrl+K stays as it is, and so does": "Ctrl+K stays as it is, and so does",
	} {
		if got := PCKeys(text); got != want {
			t.Errorf("PCKeys(%q) = %q, want %q", text, got, want)
		}
	}
}

// TestMessagesNameTheKeysOfTheSystem looks through every message with a key in it,
// in each language, as it is shown on this system.
func TestMessagesNameTheKeysOfTheSystem(t *testing.T) {
	defer SetLanguage("zh-Hans")
	mac, seen := runtime.GOOS == "darwin", 0
	for zh := range en {
		if !strings.ContainsAny(zh, "⌘⌥⌃⇧") {
			continue
		}
		seen++
		for _, lang := range Languages {
			SetLanguage(lang)
			if got := T(zh); strings.ContainsAny(got, "⌘⌥⌃⇧") != mac {
				t.Errorf("%s: %q is shown as %q", lang, zh, got)
			}
		}
	}
	if seen == 0 {
		t.Fatal("no message names a key")
	}
}
