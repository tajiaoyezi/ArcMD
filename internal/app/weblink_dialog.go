package app

import (
	"github.com/Ciao1019/ArcMD/internal/editor"
	"github.com/Ciao1019/ArcMD/internal/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Keep both drafts local to the mounted dialog until the user submits.
func (a *App) webLinkDialog(d editor.WebLinkDialog) {
	a.spaceModalWithDismiss("edit-web-link", d.Open, d.Dismiss, func(t *ui.Theme) {
		size := ui.Current().Size()
		valid := func() bool { a.watchModel(); return d.ValidURL(d.URL) }
		submit := func() {
			if valid() {
				d.Submit(d.Text, d.URL)
			}
		}
		// The surrounding space modal reserves 20 on both sides of the panel,
		// plus 20 of padding and a one-pixel border inside each edge.
		const inset = 20 + 20 + 1
		ui.Column().Style(s.Width(func() float32 { return min(380, max(0, size.Get().Width-2*inset)) }), s.Gap(12)).Children(func() {
			// Catch presses in the gaps behind the controls. KeepFocus on the
			// column itself would prevent moving focus between the inputs.
			ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Fill), s.Height(s.Fill)).KeepFocus().OnClick(func() {})
			row := s.Of(s.Gap(10), s.Align(s.Center))
			field := func(label, name string, value *string) *ui.TextInputElement {
				ui.Text(label).Style(s.Width(36), s.FontSize(13), s.TextColor(t.TextMuted), s.NoWrap(true))
				in := a.textInput(value)
				in.Label(name)
				in.Style(s.Width(0), s.MinWidth(0), s.Grow(1))
				in.OnSubmit(submit)
				return in
			}
			ui.Row().Style(row).Children(func() {
				field(i18n.T("文本"), i18n.T("链接文字"), &d.Text).Placeholder(func() string {
					a.watchModel()
					return d.LabelPlaceholder(d.URL)
				})
			})
			ui.Row().Style(row).Children(func() {
				field(i18n.T("链接"), i18n.T("链接地址"), &d.URL).Placeholder("https://").AutoFocus()
				a.button("web-link-ok", i18n.T("确定"), sbtnPrimary, false).Disabled(func() bool { return !valid() }).OnClick(submit)
			})
			ui.Show(func() bool { return !valid() }, func() {
				ui.Text(i18n.T("请输入有效的链接地址")).Style(s.FontSize(12), s.TextColor(t.Warning))
			})
		})
	})
}
