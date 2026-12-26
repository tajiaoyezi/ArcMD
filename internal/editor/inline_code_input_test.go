package editor

import (
	"slices"
	"testing"

	"github.com/Ciao1019/ArcMD/internal/document"
	"github.com/egoist/mygo/ui"
)

func TestInlineCodeClosingBacktick(t *testing.T) {
	for _, mode := range []string{"typed", "at caret", "composed", "pairing disabled"} {
		t.Run(mode, func(t *testing.T) {
			e, tt := newTester("说明")
			focus(e, tt)
			if mode == "pairing disabled" {
				changeOptions(e, func(o *Options) { o.NoAutoPair = true })
			}
			e.SetSelection(e.Len(), e.Len())
			tt.Type("`")
			tt.Compose("wen", 3)
			tt.Type("文字😀")
			typeKeys(tt, "_fn")
			before := e.Text()
			switch mode {
			case "at caret":
				r := e.Selection().Range
				e.ReplaceText(&r, "`")
			case "composed":
				tt.Compose("`", 1)
				if e.Text() != before {
					t.Fatal("an uncommitted backtick changed the saved text")
				}
				r, ok := e.MarkedRange()
				if !ok {
					t.Fatal("expected a provisional backtick")
				}
				e.ReplaceText(&r, "`")
			default:
				tt.Type("`")
			}
			want := []document.Run{{Text: "说明"}, {Text: "文字😀_fn", Style: document.Style{Code: true}}}
			if got := e.Doc.Blocks[0].Runs; !slices.Equal(got, want) || e.Composing() || e.CurrentStyle().Code {
				t.Fatalf("closing backtick left runs %+v, composing %t, typing code %t", got, e.Composing(), e.CurrentStyle().Code)
			}
			tt.Type("。")
			want = append(want, document.Run{Text: "。"})
			if got := e.Doc.Blocks[0].Runs; !slices.Equal(got, want) {
				t.Fatalf("continued typing: %+v", got)
			}
			tt.Key(ui.Cmd, ui.KeyZ)
			tt.Key(ui.Cmd, ui.KeyZ)
			if e.Text() != before || e.Caret != document.Len(before) {
				t.Fatalf("undoing the delimiter restored %q at %d, want %q", e.Text(), e.Caret, before)
			}
		})
	}
}

func TestBacktickInsideExistingInlineCodeIsLiteral(t *testing.T) {
	for _, tc := range []struct{ left, right string }{
		{"read_count", ",write_count"},
		{"read_count,", "write_count"},
		{"a😀", "b"},
	} {
		t.Run(tc.left+"|"+tc.right, func(t *testing.T) {
			const prefix = "见 "
			e, tt := newTester(prefix + "`" + tc.left + tc.right + "`。")
			focus(e, tt)
			pos := document.Len(prefix + tc.left)
			e.SetSelection(pos, pos)
			tt.Type("`")
			tt.Type("x")
			want := []document.Run{
				{Text: prefix},
				{Text: tc.left + "`x" + tc.right, Style: document.Style{Code: true}},
				{Text: "。"},
			}
			if got := e.Doc.Blocks[0].Runs; !slices.Equal(got, want) || !e.CurrentStyle().Code {
				t.Fatalf("typing inside code: %+v", got)
			}
			if got := ImportMarkdown(ExportMarkdown(e.Doc)).Blocks[0].Runs; !slices.Equal(got, want) {
				t.Fatalf("literal backtick changed on reopen: %+v", got)
			}
		})
	}
}

func TestInlineCodeIMECommitsTextAndCloserTogether(t *testing.T) {
	e, tt := newTester("前后")
	focus(e, tt)
	e.SetSelection(1, 1)
	tt.Type("`")
	tt.Compose("dai", 3)
	tt.Type("代码😀`")
	want := []document.Run{{Text: "前"}, {Text: "代码😀", Style: document.Style{Code: true}}, {Text: "后"}}
	if got := e.Doc.Blocks[0].Runs; !slices.Equal(got, want) || e.Composing() || e.Caret != document.Len("前代码😀") {
		t.Fatalf("committed runs %+v, composing %t, caret %d", got, e.Composing(), e.Caret)
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	if e.Text() != "前`后" || e.Caret != 2 {
		t.Fatalf("one undo after IME commit: %q, caret %d", e.Text(), e.Caret)
	}
}

func TestBacktickBeforeExistingInlineCodeStaysInProse(t *testing.T) {
	e, tt := newTester("前 `code`")
	focus(e, tt)
	pos := document.Len("前 ")
	e.SetSelection(pos, pos)
	tt.Type("`")
	want := []document.Run{{Text: "前 `"}, {Text: "code", Style: document.Style{Code: true}}}
	if got := e.Doc.Blocks[0].Runs; !slices.Equal(got, want) || e.CurrentStyle().Code {
		t.Fatalf("backtick at code boundary: %+v", got)
	}
}

func TestInlineCodeLiteralInput(t *testing.T) {
	for _, tc := range []struct{ name, markdown, text string }{
		{"code block", "```go\nx\n```", "x"},
		{"keycap", "<kbd>x</kbd>", "x"},
		{"longer fence", "", "`"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, tt := newTester(tc.markdown)
			focus(e, tt)
			e.SetSelection(e.Len(), e.Len())
			if tc.markdown == "" {
				tt.Type(tc.text)
			}
			typeKeys(tt, "`abc`")
			if got := e.Text(); got != tc.text+"`abc`" {
				t.Fatalf("literal input = %q", got)
			}
		})
	}

	t.Run("escaped opener", func(t *testing.T) {
		e, tt := newTester("")
		focus(e, tt)
		typeKeys(tt, "\\`abc`")
		want := []document.Run{{Text: "`abc`"}}
		if got := e.Doc.Blocks[0].Runs; !slices.Equal(got, want) {
			t.Fatalf("escaped backtick became code: %+v", got)
		}
		checkBackslashExport(t, e.Committed(), "\\`abc\\`\n")
	})

	t.Run("replace unrelated range", func(t *testing.T) {
		e := New("")
		e.ReplaceText(nil, "`abcX")
		r := ui.TextInputRange{Start: 4, End: 5}
		e.ReplaceText(&r, "`")
		if got := e.Text(); got != "`abc`" {
			t.Fatalf("replacement compiled outside the caret: %q", got)
		}
	})

	t.Run("paste in code", func(t *testing.T) {
		e, tt := newTester("`ab`")
		focus(e, tt)
		e.SetSelection(1, 1)
		tt.SetClipboard("`")
		tt.Key(ui.Cmd, ui.KeyV)
		runs := e.Doc.Blocks[0].Runs
		if len(runs) != 1 || !runs[0].Style.Code || runs[0].Text != "a`b" {
			t.Fatalf("pasted delimiter changed the span: %+v", runs)
		}
	})
}

func TestInlineCodeKeepsTypedContents(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	changeOptions(e, func(o *Options) { o.AutoSpace = true })
	const body = `print("中文x", "--flag...", $v$, *x*)`
	typeKeys(tt, "`"+body+"`")
	want := []document.Run{{Text: body, Style: document.Style{Code: true}}}
	if got := e.Doc.Blocks[0].Runs; !slices.Equal(got, want) {
		t.Fatalf("code contents changed while typing: %+v", got)
	}
	typeKeys(tt, " ...")
	if got := e.Text(); got != body+" …" {
		t.Fatalf("smart punctuation did not resume in prose: %q", got)
	}
}

func TestInlineCodePreeditDoesNotReinterpretReplacements(t *testing.T) {
	e, tt := newTester("")
	focus(e, tt)
	tt.Type("`")
	tt.Type("abcX")
	r := ui.TextInputRange{Start: 4, End: 5}
	e.SetSelection(r.Start, r.Start)
	e.SetMarkedText(&r, "x", ui.TextInputRange{Start: 1, End: 1})
	e.ReplaceText(nil, "`")
	if e.Composing() || e.Text() != "`abc`" {
		t.Fatalf("reconversion lost the intended replacement: %q", e.Text())
	}
}

func TestInlineCodeBatchCommitPreservesComment(t *testing.T) {
	e := New("")
	e.ReplaceText(nil, "`ab")
	b := e.Doc.Blocks[0]
	b.Comments = []document.InlineComment{{Offset: 2, Text: "<!--note-->"}}
	e.ReplaceText(nil, "文`")
	if b.Text() != "ab文" || len(b.Comments) != 1 || b.Comments[0].Offset != 1 {
		t.Fatalf("batch commit changed the comment: %+v", b)
	}
	if !e.rollbackSmartInput() || b.Text() != "`ab文`" || len(b.Comments) != 1 || b.Comments[0].Offset != 2 {
		t.Fatalf("rolling back the delimiter moved the comment: %+v", b)
	}
}

func TestInlineCodeDelimiterContext(t *testing.T) {
	for _, tc := range []struct {
		input, want string
		code        bool
	}{
		{"`https://example.com`", "https://example.com", true},
		{"https://example.com/`x`", "https://example.com/`x`", false},
		{"`<!--x-->`", "<!--x-->", true},
		{"<!--`x`", "<!--`x`", false},
	} {
		e, tt := newTester("")
		focus(e, tt)
		typeKeys(tt, tc.input)
		runs := e.Doc.Blocks[0].Runs
		if len(runs) != 1 || runs[0].Text != tc.want || runs[0].Style.Code != tc.code {
			t.Fatalf("typing %q left %+v", tc.input, runs)
		}
	}
}
