package spacegit

import (
	"bytes"
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/gcfg"
	format "github.com/go-git/go-git/v5/plumbing/format/config"
)

// Author returns the name and email commits get. Like GetRemote it waits for
// nothing.
func Author(root string) (name, email string) {
	ownName, ownEmail := OwnAuthor(root)
	name, email = UserAuthor(root)
	return cmp.Or(ownName, name), cmp.Or(ownEmail, email)
}

// OwnAuthor returns the name and email the repository itself has, if any.
func OwnAuthor(root string) (name, email string) {
	readSettings(root, filepath.Join(commonDir(root), "config"), 0, authorIn(&name, &email))
	return name, email
}

// UserAuthor returns the name and email of a repository that has none: those
// the user has set for Git, else ArcMD's.
func UserAuthor(root string) (name, email string) {
	name, email = defaultAuthorName, defaultAuthorEmail
	userSettings(root, authorIn(&name, &email))
	return name, email
}

func authorIn(name, email *string) func(key, value string) {
	return func(key, value string) {
		switch {
		case value == "":
		case key == "user.name":
			*name = value
		case key == "user.email":
			*email = value
		}
	}
}

// SetAuthor gives the repository a name and email of its own. Without one the
// user's counts again.
func SetAuthor(root, name, email string) error {
	return editConfig(root, func(cfg *format.Config) {
		user := cfg.Section("user")
		for _, o := range [][2]string{{"name", name}, {"email", email}} {
			if value := strings.TrimSpace(o[1]); value != "" {
				user.SetOption(o[0], value)
			} else {
				user.RemoveOption(o[0])
			}
		}
	})
}

// userSettings tells set what the user has set for Git outside of the
// repository at root, as it holds there. Of two values the later one counts.
func userSettings(root string, set func(key, value string)) {
	dir := cmp.Or(os.Getenv("XDG_CONFIG_HOME"), ExpandHomePath("~/.config"))
	for _, file := range []string{filepath.Join(dir, "git", "config"), ExpandHomePath("~/.gitconfig")} {
		readSettings(root, file, 0, set)
	}
}

// readSettings tells set what a file with settings of Git holds, and those it
// includes, one after the other: the last one counts. go-git would put sections
// of the same name together.
func readSettings(root, file string, depth int, set func(key, value string)) {
	raw, err := os.ReadFile(file)
	if err != nil || depth > 10 { // as deep as Git goes
		return
	}
	type setting struct{ section, of, key, value string }
	var all []setting
	if gcfg.ReadWithCallback(bytes.NewReader(raw), func(section, of, key, value string, _ bool) error {
		all = append(all, setting{strings.ToLower(section), of, strings.ToLower(key), strings.TrimSpace(value)})
		return nil
	}) != nil {
		return // Git itself does nothing then but say so
	}
	for _, s := range all {
		switch {
		case s.key == "": // where the section begins
		case s.section == "include" && s.of == "", s.section == "includeif" && holdsFor(root, file, s.of):
			if s.key == "path" {
				readSettings(root, under(filepath.Dir(file), ExpandHomePath(s.value)), depth+1, set)
			}
		case s.of == "":
			set(s.section+"."+s.key, s.value)
		}
	}
}

// holdsFor reports whether the repository at root meets a condition of an
// includeIf section in file. That is how the repositories of one's work get
// another name and email than one's own.
func holdsFor(root, file, when string) bool {
	kind, pattern, _ := strings.Cut(when, ":")
	var have []string
	switch kind {
	case "gitdir", "gitdir/i":
		switch home, _ := os.UserHomeDir(); {
		case strings.HasPrefix(pattern, "~/"):
			pattern = filepath.ToSlash(home) + pattern[1:]
		case strings.HasPrefix(pattern, "./"):
			pattern = filepath.ToSlash(filepath.Dir(file)) + pattern[1:]
		case !strings.HasPrefix(pattern, "/") && !filepath.IsAbs(pattern):
			pattern = "**/" + pattern
		}
		dir := gitDir(root)
		have = []string{filepath.ToSlash(dir)}
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			have = append(have, filepath.ToSlash(real))
		}
	case "onbranch":
		if repo, err := openConfig(root); err == nil {
			if branch, err := currentBranch(repo); err == nil {
				have = []string{branch}
			}
		}
	case "hasconfig":
		url, ok := strings.CutPrefix(pattern, "remote.*.url:")
		if !ok {
			return false
		}
		pattern = url
		if repo, err := openConfig(root); err == nil {
			remotes, _ := repo.Remotes()
			for _, r := range remotes {
				have = append(have, r.Config().URLs...)
			}
		}
	}
	if kind != "hasconfig" && strings.HasSuffix(pattern, "/") {
		pattern += "**"
	}
	return slices.ContainsFunc(have, func(s string) bool {
		if kind == "gitdir/i" {
			s, pattern = strings.ToLower(s), strings.ToLower(pattern)
		}
		return globbed(strings.Split(pattern, "/"), strings.Split(s, "/"))
	})
}

// globbed reports whether a path is what pattern describes, where ** stands for
// any number of folders.
func globbed(pattern, at []string) bool {
	switch {
	case len(pattern) == 0:
		return len(at) == 0
	case pattern[0] == "**":
		return globbed(pattern[1:], at) || len(at) > 0 && globbed(pattern, at[1:])
	case len(at) == 0:
		return false
	}
	ok, _ := path.Match(pattern[0], at[0])
	return ok && globbed(pattern[1:], at[1:])
}
