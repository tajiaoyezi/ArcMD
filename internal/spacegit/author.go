package spacegit

import (
	"bytes"
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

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
// includes.
func readSettings(root, file string, depth int, set func(key, value string)) {
	raw, err := os.ReadFile(file)
	if err != nil || depth > 10 { // as deep as Git goes
		return
	}
	cfg := format.New()
	if format.NewDecoder(bytes.NewReader(raw)).Decode(cfg) != nil {
		return // Git itself does nothing then but say so
	}
	include := func(options format.Options) {
		for _, at := range options.GetAll("path") {
			readSettings(root, under(filepath.Dir(file), ExpandHomePath(at)), depth+1, set)
		}
	}
	for _, s := range cfg.Sections {
		switch {
		case s.IsName("include"):
			include(s.Options)
		case s.IsName("includeIf"):
			for _, when := range s.Subsections {
				if holdsFor(root, file, when.Name) {
					include(when.Options)
				}
			}
		default:
			for _, o := range s.Options {
				set(strings.ToLower(s.Name+"."+o.Key), strings.TrimSpace(o.Value))
			}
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
		real, _ := filepath.EvalSymlinks(dir)
		have = []string{filepath.ToSlash(dir), filepath.ToSlash(real)}
	case "onbranch":
		if repo, err := openRepo(root); err == nil {
			if branch, err := currentBranch(repo); err == nil {
				have = []string{branch}
			}
		}
	case "hasconfig":
		pattern = strings.TrimPrefix(pattern, "remote.*.url:")
		if repo, err := openRepo(root); err == nil {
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
