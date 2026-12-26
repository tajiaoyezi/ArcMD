package spacegit

import (
	"bytes"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5/plumbing/format/gitignore"
)

// ignoreRules tells what Git ignores. go-git has rules of its own, but the last
// one that fits counts there, also if it is about a folder on the way: with
// "*", "!*/" and "!*.md", a common list for notes, it takes any file that is in
// a folder.
type ignoreRules struct {
	read    func(rel string) []byte // the .gitignore of a folder, nil for none
	lists   map[string][]ignoreRule // of the folders so far, by their paths
	user    []ignoreRule            // from outside of the documents
	folders map[string]bool         // which ones are ignored, so far
	fold    bool                    // whether names may differ in case
}

type ignoreRule struct {
	fits           *regexp.Regexp
	whole          bool // the path from the folder of the list on, not the name alone
	folders, keeps bool // it is for folders only; what fits is not ignored
}

func newIgnoreRules(user []byte, fold bool, read func(rel string) []byte) *ignoreRules {
	r := &ignoreRules{read: read, fold: fold}
	r.user = r.parse(user)
	r.forget()
	return r
}

// forget has the lists read again.
func (r *ignoreRules) forget() {
	r.lists, r.folders = map[string][]ignoreRule{}, map[string]bool{}
}

// Match has go-git go by r alone when it is the last of its patterns.
func (r *ignoreRules) Match(path []string, isDir bool) gitignore.MatchResult {
	if r.ignored(strings.Join(path, "/"), isDir) {
		return gitignore.Exclude
	}
	return gitignore.Include
}

// ignored reports whether Git ignores rel. In an ignored folder it does not
// look for exceptions.
func (r *ignoreRules) ignored(rel string, isDir bool) bool {
	in := path.Dir(rel)
	if in != "." {
		ignored, known := r.folders[in]
		if !known {
			ignored = r.ignored(in, true)
			r.folders[in] = ignored
		}
		if ignored {
			return true
		}
	}
	for ; ; in = path.Dir(in) {
		list, known := r.lists[in]
		if !known {
			list = r.parse(r.read(path.Join(in, ".gitignore")))
			r.lists[in] = list
		}
		if rule := lastFit(list, strings.TrimPrefix(rel, in+"/"), isDir); rule != nil {
			return !rule.keeps
		}
		if in == "." {
			break
		}
	}
	rule := lastFit(r.user, rel, isDir)
	return rule != nil && !rule.keeps
}

func lastFit(list []ignoreRule, rel string, isDir bool) *ignoreRule {
	for i := range slices.Backward(list) {
		rule, is := &list[i], rel
		if !rule.whole {
			is = path.Base(rel)
		}
		if (isDir || !rule.folders) && rule.fits.MatchString(is) {
			return rule
		}
	}
	return nil
}

func (r *ignoreRules) parse(list []byte) []ignoreRule {
	var rules []ignoreRule
	for line := range strings.SplitSeq(string(bytes.TrimPrefix(list, []byte("\ufeff"))), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if strings.HasPrefix(line, "#") {
			continue
		}
		for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, `\ `) {
			line = line[:len(line)-1]
		}
		var rule ignoreRule
		line, rule.keeps = strings.CutPrefix(line, "!")
		line, rule.folders = strings.CutSuffix(line, "/")
		rule.whole = strings.Contains(line, "/")
		fits, err := regexp.Compile(r.expression(strings.TrimPrefix(line, "/")))
		if line == "" || err != nil {
			continue
		}
		rule.fits = fits
		rules = append(rules, rule)
	}
	return rules
}

// expression has a pattern of Git as a regular expression.
func (r *ignoreRules) expression(pattern string) string {
	out := "(?s)^"
	if r.fold {
		out = "(?is)^"
	}
	for rest := pattern; rest != ""; {
		n, begins := 1, len(rest) == len(pattern) || pattern[len(pattern)-len(rest)-1] == '/'
		switch {
		case begins && strings.HasPrefix(rest, "**/"):
			out, n = out+"(.*/)?", 3
		case begins && rest == "**":
			out, n = out+".*", 2
		case rest[0] == '*':
			out += "[^/]*"
		case rest[0] == '?':
			out += "[^/]"
		case rest[0] == '[':
			var set string
			set, n = expressionOfSet(rest)
			out += set
		case rest[0] == '\\' && len(rest) > 1:
			out, n = out+regexp.QuoteMeta(rest[1:2]), 2
		default:
			out += regexp.QuoteMeta(rest[:1])
		}
		rest = rest[n:]
	}
	return out + "$"
}

// expressionOfSet is expression for the set of characters that pattern begins
// with, and tells its length. One that nothing closes is no expression.
func expressionOfSet(pattern string) (string, int) {
	out, rest := "[", pattern[1:]
	if strings.HasPrefix(rest, "!") || strings.HasPrefix(rest, "^") {
		out, rest = "[^/", rest[1:]
	}
	for first := true; rest != ""; first = false {
		n := 1
		switch end := strings.Index(rest, ":]"); {
		case rest[0] == ']' && !first:
			return out + "]", len(pattern) - len(rest) + 1
		case strings.HasPrefix(rest, "[:") && end > 0:
			out, n = out+rest[:end+2], end+2
		case rest[0] == '\\' && len(rest) > 1:
			out, n = out+`\`+rest[1:2], 2
		case rest[0] == '-':
			out += "-"
		default:
			out += regexp.QuoteMeta(rest[:1])
		}
		rest = rest[n:]
	}
	return "[", len(pattern)
}
