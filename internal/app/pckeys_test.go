package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/egoist/mygo/ui"
)

// TestStarterPageOfAnotherSystem has the page of a new space come from macOS and
// from elsewhere: nobody wrote in either.
func TestStarterPageOfAnotherSystem(t *testing.T) {
	for _, text := range []string{starter, i18n.PCKeys(starter), starterEnglish, i18n.PCKeys(starterEnglish)} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, starterName), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if n, rel, err := inspectLocalSpaceFiles(dir); n != 1 || rel != starterName || err != nil {
			t.Errorf("%d files, the starter page is %q, %v:\n%s", n, rel, err, text)
		}
	}
}

// TestHintsNameTheKeysOfTheSystem reads the hints in several places: away from
// macOS, whose signs are on no other keyboard, they say Ctrl, Alt and Shift.
func TestHintsNameTheKeysOfTheSystem(t *testing.T) {
	a, tt := newTestApp(t)
	pc := ui.Cmd == ui.Ctrl
	check := func(where string, want ...string) {
		t.Helper()
		texts := strings.Join(tt.Texts(), "\n")
		for _, w := range want {
			if pc {
				w = i18n.PCKeys(w)
			}
			if !strings.Contains(texts, w) {
				t.Errorf("%s: no %q in %q", where, w, texts)
			}
		}
		if at := strings.IndexAny(texts, "⌘⌥⌃⇧"); pc && at >= 0 {
			t.Errorf("%s: a key of the Mac in %q", where, texts[max(0, at-60):min(len(texts), at+30)])
		}
	}
	raw, err := os.ReadFile(filepath.Join(a.state.ActiveSpace().Root, "Welcome.md"))
	if err != nil || strings.Contains(string(raw), "⌘") == pc || strings.Contains(string(raw), "**Ctrl+Shift+M**") != pc {
		t.Errorf("the welcome page has the keys of another system: %v\n%s", err, raw)
	}
	check("the window")

	a.openSettings(tabShortcuts)
	tt.Frame()
	check("the shortcuts", "⌘Z / ⇧⌘Z", "⌃⇧1…⌃⇧4", "⌘ 点击")
	if pc && (!tt.HasText("Ctrl+1…Ctrl+9") || tt.HasText("Ctrl+1…Ctrl+9 / Ctrl+1…Ctrl+9")) {
		t.Errorf("the keys of the spaces: %q", tt.Texts())
	}
	bare := combo(0, ui.KeyK)
	a.rebind("palette", &bare)
	tt.Frame()
	check("a shortcut that is none", "快捷键需要包含")
	if pc && !tt.HasText("快捷键需要包含 Ctrl 或 Alt（功能键除外）。") {
		t.Errorf("the keys a shortcut needs: %q", tt.Texts())
	}
	a.settingsOpen = false

	a.openPalette()
	tt.Frame()
	check("the command bar")
	hints := 0
	for _, act := range a.actions() {
		if pc && strings.ContainsAny(act.title+act.hint, "⌘⌥⌃⇧") || strings.Contains(act.hint, "Cmd") {
			t.Errorf("the command %q has the hint %q", act.title, act.hint)
		}
		if act.hint != "" {
			hints++
		}
	}
	if hints == 0 {
		t.Error("no command has a hint")
	}
}
