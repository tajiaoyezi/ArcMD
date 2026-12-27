package i18n

import (
	"strings"
	"testing"
)

// A name goes into a translation with %s. One joined on after an opening quote
// would close with the mark of another language.
func TestQuotesCloseWhereTheyOpen(t *testing.T) {
	for lang, table := range map[string]map[string]string{"en": en, "zh-Hant": zhHant} {
		for zh, text := range table {
			for _, pair := range []string{"“”", "「」", "『』"} {
				marks := []rune(pair)
				if strings.Count(text, string(marks[0])) != strings.Count(text, string(marks[1])) {
					t.Errorf("%s: %q is %q", lang, zh, text)
				}
			}
		}
	}
}
