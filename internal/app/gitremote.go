package app

import (
	"cmp"
	"context"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/prefs"
	"github.com/Ciao1019/ArcMD/internal/space"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type gitRemoteModalState struct {
	open        bool
	spaceID     string
	remoteName  string
	url         string
	authType    spacegit.AuthType
	username    string
	token       string
	sshKeyPath  string
	sshPass     string
	authorName  string
	authorEmail string
	testing     bool
	testMsg     string
	testOK      bool
	cancelTest  context.CancelFunc
	tests       uint64 // numbers them and the saves, so that an old answer is not taken for a new one
	saving      bool

	// The name and email the repository itself has, and those it has without
	// them.
	ownAuthor, userAuthor [2]string
}

// gitSaved is the last save of a space's settings. Saves wait for what is under
// way in the repository, and a later one may be let in first.
type gitSaved struct {
	mu sync.Mutex
	n  uint64
}

func (rm *gitRemoteModalState) stopTest() {
	if rm.cancelTest != nil {
		rm.cancelTest()
		rm.cancelTest = nil
	}
	rm.testing = false
}

func (a *App) gitSecrets() prefs.Secrets {
	return prefs.Secrets{Dir: filepath.Join(a.cfg.ConfigDir, "credentials")}
}

func gitSecretKey(spaceID, kind string) string {
	clean := strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return '_'
	}, spaceID)
	return "git-" + clean + "-" + kind
}

func (a *App) loadGitRemoteConfig(sp *space.Space) spacegit.RemoteConfig {
	cfg := spacegit.RemoteConfig{Name: "origin"}
	if sp == nil || sp.Root == "" {
		return cfg
	}
	if name, url, err := spacegit.GetRemote(sp.Root); err == nil {
		if name != "" {
			cfg.Name = name
		}
		cfg.URL = url
	}
	sec := a.gitSecrets()
	if cfg.URL == "" {
		cfg.URL = a.gitPlannedRemote(sp)
	}
	if raw, err := sec.Get(gitSecretKey(sp.ID, "auth")); err == nil {
		switch strings.TrimSpace(string(raw)) {
		case "https":
			cfg.AuthType = spacegit.AuthHTTPSToken
		case "ssh":
			cfg.AuthType = spacegit.AuthSSHKey
		}
	}
	if raw, err := sec.Get(gitSecretKey(sp.ID, "user")); err == nil {
		cfg.Username = strings.TrimSpace(string(raw))
	}
	if raw, err := sec.Get(gitSecretKey(sp.ID, "token")); err == nil {
		cfg.Token = string(raw)
	}
	if raw, err := sec.Get(gitSecretKey(sp.ID, "ssh-path")); err == nil {
		cfg.SSHKeyPath = strings.TrimSpace(string(raw))
	}
	if raw, err := sec.Get(gitSecretKey(sp.ID, "ssh-pass")); err == nil {
		cfg.SSHPassphrase = string(raw)
	}
	return cfg
}

// gitPlannedRemote is the address that was saved for sp, for a space that has
// no repository to keep it in.
func (a *App) gitPlannedRemote(sp *space.Space) string {
	if sp == nil {
		return ""
	}
	raw, err := a.gitSecrets().Get(gitSecretKey(sp.ID, "remote-url"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(raw))
}

// saveGitRemoteConfig keeps what rm holds, unless a later save was let in first.
func (a *App) saveGitRemoteConfig(sp *space.Space, rm *gitRemoteModalState) error {
	if sp == nil || sp.Root == "" {
		return nil
	}
	v, _ := a.gitPanel.saves.LoadOrStore(sp.ID, &gitSaved{})
	last := v.(*gitSaved)
	last.mu.Lock()
	defer last.mu.Unlock()
	if rm.tests < last.n {
		return nil
	}
	last.n = rm.tests
	remName := strings.TrimSpace(rm.remoteName)
	if remName == "" {
		remName = "origin"
	}
	if spacegit.IsRepo(sp.Root) {
		if err := spacegit.SetRemote(sp.Root, remName, rm.url); err != nil {
			return err
		}
		// What nobody changed here stays out of the repository: other Git
		// programs would take it instead of what the user sets there later.
		author := rm.ownAuthor
		for i, now := range []string{rm.authorName, rm.authorEmail} {
			if now != cmp.Or(rm.ownAuthor[i], rm.userAuthor[i]) {
				author[i] = now
			}
		}
		if author != rm.ownAuthor {
			if err := spacegit.SetAuthor(sp.Root, author[0], author[1]); err != nil {
				return err
			}
		}
	}
	// Only what the chosen way of signing in needs stays on the disk.
	authStr, user, token, sshPath, sshPass := "none", "", "", "", ""
	switch rm.authType {
	case spacegit.AuthHTTPSToken:
		authStr, user, token = "https", strings.TrimSpace(rm.username), rm.token
	case spacegit.AuthSSHKey:
		authStr, sshPath, sshPass = "ssh", strings.TrimSpace(rm.sshKeyPath), rm.sshPass
	}
	sec := a.gitSecrets()
	for _, it := range [][2]string{
		{"remote-url", strings.TrimSpace(rm.url)}, {"auth", authStr}, {"user", user},
		{"token", token}, {"ssh-path", sshPath}, {"ssh-pass", sshPass},
	} {
		key, err := gitSecretKey(sp.ID, it[0]), error(nil)
		if it[1] == "" {
			err = sec.Delete(key)
		} else {
			err = sec.Set(key, []byte(it[1]))
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// forgetGitRemote deletes what a removed space signed in with. It waits for a
// save that is under way and keeps a later one from writing it again.
func (a *App) forgetGitRemote(spaceID string) {
	a.inBackground(func() func() {
		v, _ := a.gitPanel.saves.LoadOrStore(spaceID, &gitSaved{})
		last := v.(*gitSaved)
		last.mu.Lock()
		defer last.mu.Unlock()
		last.n = math.MaxUint64
		for _, kind := range []string{"remote-url", "auth", "user", "token", "ssh-path", "ssh-pass"} {
			_ = a.gitSecrets().Delete(gitSecretKey(spaceID, kind))
		}
		return func() {}
	})
}

func (a *App) openGitRemoteModal() {
	sp := a.gitSpace()
	if sp == nil {
		return
	}
	a.gitPanel.remote.stopTest()
	cfg := a.loadGitRemoteConfig(sp)
	var own, user [2]string
	own[0], own[1] = spacegit.OwnAuthor(sp.Root)
	user[0], user[1] = spacegit.UserAuthor(sp.Root)
	a.gitPanel.remote = gitRemoteModalState{
		open:        true,
		spaceID:     sp.ID,
		remoteName:  cfg.Name,
		url:         cfg.URL,
		authType:    cfg.AuthType,
		username:    cfg.Username,
		token:       cfg.Token,
		sshKeyPath:  cfg.SSHKeyPath,
		sshPass:     cfg.SSHPassphrase,
		authorName:  cmp.Or(own[0], user[0]),
		authorEmail: cmp.Or(own[1], user[1]),
		ownAuthor:   own,
		userAuthor:  user,
		tests:       a.gitPanel.remote.tests,
	}
	a.modelChanged()
}

func (a *App) closeGitRemoteModal() {
	a.gitPanel.remote.stopTest()
	a.gitPanel.remote.open = false
	a.modelChanged()
}

// config is the remote as the dialog has it.
func (rm *gitRemoteModalState) config() spacegit.RemoteConfig {
	return spacegit.RemoteConfig{
		Name: rm.remoteName, URL: strings.TrimSpace(rm.url), AuthType: rm.authType, Username: strings.TrimSpace(rm.username),
		Token: rm.token, SSHKeyPath: strings.TrimSpace(rm.sshKeyPath), SSHPassphrase: rm.sshPass,
	}
}

// testGitRemote asks the remote in the dialog for its branches. It saves
// nothing: the dialog can still be left without a change.
func (a *App) testGitRemote() {
	rm := &a.gitPanel.remote
	cfg := rm.config()
	if rm.testing || cfg.URL == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitNetworkTimeout)
	rm.tests++
	n := rm.tests
	rm.testing, rm.cancelTest, rm.testMsg = true, cancel, ""
	a.modelChanged()
	a.inBackground(func() func() {
		defer cancel()
		err := spacegit.TestRemote(ctx, cfg)
		return func() {
			if !rm.open || !rm.testing || rm.tests != n {
				return
			}
			rm.testing, rm.cancelTest = false, nil
			rm.testOK, rm.testMsg = true, i18n.T("连接成功")
			if err != nil {
				rm.testOK = false
				rm.testMsg, _ = gitReason(err, cfg)
			}
			a.modelChanged()
		}
	})
}

// submitGitRemote saves what the dialog holds. That waits for what is under
// way in the repository, the window does not.
func (a *App) submitGitRemote() {
	p := &a.gitPanel
	rm := &p.remote
	sp := a.state.Get(rm.spaceID)
	if sp == nil || rm.saving {
		return
	}
	rm.stopTest()
	rm.tests++
	rm.saving, rm.testMsg = true, ""
	with, at := *rm, &space.Space{ID: sp.ID, Root: sp.Root}
	a.modelChanged()
	a.inBackground(func() func() {
		err := a.saveGitRemoteConfig(at, &with)
		return func() {
			defer a.modelChanged()
			here := rm.open && rm.saving && rm.tests == with.tests
			if here {
				rm.saving = false
			}
			switch {
			case err != nil && here:
				rm.testOK, rm.testMsg = false, gitWhy(err)
				return
			case err != nil:
				a.notify("远端设置没有保存。%v", gitWhy(err))
				return
			case here:
				a.closeGitRemoteModal()
			}
			delete(p.checked, at.ID)
			if cur := a.gitSpace(); cur == nil || cur.ID != at.ID {
				return
			}
			if p.busy == gitIdle {
				p.failed = nil
			}
			p.look = true
			a.refreshGitPanel()
		}
	})
}

func (a *App) gitRemoteModalView() {
	rm := &a.gitPanel.remote
	if !rm.open {
		return
	}
	const width = 412 - 2*20
	a.spaceModalWithDismiss("git-remote-modal", &rm.open, a.closeGitRemoteModal, func(t *ui.Theme) {
		pal, look := gitColors(t.Dark), settingsColors(t, a.look)
		// The dialog has the color of the space, not that of the settings.
		look.segTrackBg, look.segTrackRim, look.segThumbBg, look.muted = pal.track, pal.line, pal.thumb, pal.dim
		fx := newGitFX(a, func(time.Time) {})
		edited := func() {
			// What the last test told is about another remote now.
			rm.stopTest()
			rm.testMsg = ""
		}
		input := func(key, label string, value *string) *ui.TextInputElement {
			var in *ui.TextInputElement
			ui.Column().Style(s.Gap(5), s.Grow(1), s.Basis(0), s.MinWidth(0), s.MarginBottom(12)).Children(func() {
				ui.Text(label).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(pal.dim), s.SingleLine(true))
				in = a.textInput(value)
				was := *value
				ui.Watch(func() string { a.watchModel(); return *value }, func(now, _ string) {
					if now != was {
						was = now
						edited()
						a.modelChanged()
					}
				})
				in.Key(key).Label(label).Style(
					s.Height(32), s.Padding(0, 11), s.Radius(8), s.FontSize(12.5), s.TextColor(pal.ink), s.PlaceholderColor(pal.dim.Alpha(.85)), s.Background(pal.field),
					s.BorderWidth(1), s.BorderColor(pal.fieldLine), s.Shadow(s.BoxShadow{}),
					s.FocusVisible(s.BorderColor(pal.current), s.Shadow(s.BoxShadow{Spread: .5, Color: pal.current})),
				).FocusRing(false)
			})
			return in
		}
		// two puts fields side by side.
		two := func(fields func()) {
			ui.Row().Style(s.Gap(10), s.Width(s.Fill)).Children(fields)
		}
		hint := func(text string) {
			ui.Text(text).Style(s.FontSize(12), s.TextColor(pal.dim), s.Margin(-2, 0, 12, 0), s.Pretty(true))
		}
		ui.Column().Style(s.Width(width)).Children(func() {
			ui.Row().Style(s.Height(30), s.Align(s.Center), s.MarginBottom(8)).Children(func() {
				ui.Text(i18n.T("远端设置")).Style(s.FontSize(15), s.FontWeight(600))
				ui.Spacer()
				iconButton("git-remote-close", iconX, i18n.T("关闭"), "", false).Style(s.MarginEnd(-6)).OnClick(a.closeGitRemoteModal)
			})
			ui.Row().Children(func() {
				input("git-rem-url", i18n.T("地址"), &rm.url).Placeholder("https://github.com/user/repo.git").OnSubmit(a.submitGitRemote)
			})
			ui.Text(i18n.T("登录方式")).Style(s.FontSize(12), s.FixedLineHeight(18), s.TextColor(pal.dim), s.MarginBottom(5))
			ways := []spacegit.AuthType{spacegit.AuthNone, spacegit.AuthHTTPSToken, spacegit.AuthSSHKey}
			at := slices.Index(ways, rm.authType)
			settingsSegmented(look, "git-auth", i18n.T("登录方式"), &at, i18n.T("不用登录"), i18n.T("访问令牌"), i18n.T("SSH 密钥")).
				Style(s.Columns(s.Repeat(3, s.Fr(1))), s.Width(s.Fill), s.MarginBottom(12)).OnChange(func() {
				rm.authType = ways[at]
				edited()
				a.modelChanged()
			})
			first := true
			ui.DynamicOn(func() spacegit.AuthType { a.watchModel(); return rm.authType }, func(way spacegit.AuthType) {
				box := ui.Column().Style(s.Width(s.Fill))
				if !first {
					box.Style(fx.comes(0, 130, 6, 4))
				}
				first = false
				box.Children(func() {
					switch way {
					case spacegit.AuthHTTPSToken:
						two(func() {
							input("git-rem-user", i18n.T("用户名"), &rm.username).Placeholder("git").OnSubmit(a.submitGitRemote)
							input("git-rem-tok", i18n.T("访问令牌"), &rm.token).Password(true).OnSubmit(a.submitGitRemote)
						})
						hint(i18n.T("令牌只保存在这台电脑的配置文件夹里，不会写进空间。"))
					case spacegit.AuthSSHKey:
						two(func() {
							input("git-rem-ssh", i18n.T("私钥文件"), &rm.sshKeyPath).Placeholder("~/.ssh/id_ed25519").OnSubmit(a.submitGitRemote)
							input("git-rem-pass", i18n.T("私钥密码"), &rm.sshPass).Password(true).Placeholder(i18n.T("没有可以不填")).OnSubmit(a.submitGitRemote)
						})
						hint(i18n.T("私钥留在原来的位置，这里只记住它的路径。"))
					default:
						hint(i18n.T("公开的仓库可以直接拉取，推送通常需要登录。"))
					}
				})
			})
			if a.gitPanel.snap.IsRepo {
				ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(pal.line), s.Margin(2, 0, 12, 0))
				two(func() {
					input("git-author-name", i18n.T("提交时的名字"), &rm.authorName).Placeholder(rm.userAuthor[0]).OnSubmit(a.submitGitRemote)
					input("git-author-email", i18n.T("提交时的邮箱"), &rm.authorEmail).Placeholder(rm.userAuthor[1]).OnSubmit(a.submitGitRemote)
				})
			}
			type result struct {
				saving, testing, ok bool
				text                string
			}
			ui.Row().Style(s.MinHeight(20), s.MarginBottom(10), s.Align(s.Center)).Children(func() {
				ui.DynamicOn(func() result { a.watchModel(); return result{rm.saving, rm.testing, rm.testOK, rm.testMsg} }, func(r result) {
					icon, ink, text := iconAlert, pal.err, r.text
					switch {
					case r.saving:
						icon, ink, text = iconLoader, pal.dim, i18n.T("正在保存…")
					case r.testing:
						icon, ink, text = iconLoader, pal.dim, i18n.T("正在测试连接…")
					case text == "":
						return
					case r.ok:
						icon, ink = iconCheck, pal.ok
					}
					ui.Row().Style(s.Gap(7), s.Align(s.Center), s.FontSize(12.5), s.TextColor(ink), fx.comes(0, 140, 4, 4)).Role(ui.RoleStatus).Children(func() {
						switch icon {
						case iconLoader:
							gitSpinner(14, ink)
						case iconCheck:
							gitCheck(15, ink)
						default:
							ui.Icon(icon).Style(s.FontSize(14), s.NoShrink(true))
						}
						ui.Text(text).Style(s.FixedLineHeight(18), s.Shrink(1), s.MinWidth(0), s.Pretty(true))
					})
				})
			})
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.DynamicOn(func() bool { a.watchModel(); return rm.testing || rm.saving || strings.TrimSpace(rm.url) == "" }, func(off bool) {
					a.button("git-rem-test", i18n.T("测试连接"), sbtnSecondary, off).OnClick(a.testGitRemote)
				})
				ui.Spacer()
				a.button("git-rem-cancel", i18n.T("取消"), sbtnSecondary, false).OnClick(a.closeGitRemoteModal)
				ui.DynamicOn(func() bool { a.watchModel(); return rm.saving }, func(saving bool) {
					a.button("git-rem-save", i18n.T("保存"), sbtnPrimary, saving).OnClick(a.submitGitRemote)
				})
			})
		})
	}, func(panel ui.Element) { panel.Style(s.Padding(17, 20, 16, 20)) })
}
