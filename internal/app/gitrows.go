package app

import (
	"fmt"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Ciao1019/ArcMD/internal/i18n"
	"github.com/Ciao1019/ArcMD/internal/spacegit"
	"github.com/Ciao1019/ArcMD/internal/vault"
	"github.com/egoist/mygo/ui"
)

// gitSide says how the commits of a branch left behind show.
type gitSide uint8

const (
	gitSideFolded gitSide = iota
	gitSideOpen
	// gitSideLeft is a branch left a moment ago: its commits stay where they
	// were, without a line to fold them.
	gitSideLeft
)

// gitOlderKey and the like name the rows of the two timelines.
const gitOlderKey = "older"

func gitCommitKey(hash string) string { return "c:" + hash }
func gitFoldKey(branch string) string { return "f:" + branch }

func gitMergeKey(pm *gitPending) string { return fmt.Sprintf("m:%d", pm.Since.UnixNano()) }

func gitStartKey(begun *spacegit.Activity) string { return fmt.Sprintf("v:%d", begun.When.UnixNano()) }

func gitActivityKey(act spacegit.Activity) string { return fmt.Sprintf("a:%d", act.When.UnixNano()) }

// gitBrought tells which merge brought each node in: its index, the number of
// nodes for the merge that is not finished, or -1. more holds the merges that
// brought commits which are not among the nodes.
func gitBrought(nodes []spacegit.CommitNode) (by []int, more map[int]bool) {
	at := make(map[string]int, len(nodes))
	by, more = make([]int, len(nodes)), map[int]bool{}
	for i, n := range nodes {
		at[n.Hash], by[i] = i, -1
	}
	walk := func(hash string, visit func(int) bool) (whole bool) {
		stack := []string{hash}
		whole = true
		for len(stack) > 0 {
			i, ok := at[stack[len(stack)-1]]
			stack = stack[:len(stack)-1]
			whole = whole && ok
			if ok && visit(i) {
				stack = append(stack, nodes[i].Parents...)
			}
		}
		return whole
	}
	for m, n := range nodes {
		if len(n.Parents) < 2 {
			continue
		}
		had := map[int]bool{}
		walk(n.Parents[0], func(i int) bool {
			seen := had[i]
			had[i] = true
			return !seen
		})
		more[m] = !walk(n.Parents[1], func(i int) bool {
			if had[i] || by[i] >= 0 {
				return false
			}
			by[i] = m
			return true
		})
	}
	for i, n := range nodes {
		if n.Incoming {
			by[i] = len(nodes)
		}
	}
	return by, more
}

func gitCount(by []int, merge int) int {
	n := 0
	for _, m := range by {
		if m == merge {
			n++
		}
	}
	return n
}

// gitPulled is the title Git gives a merge that a pull makes.
var gitPulled = regexp.MustCompile(`^Merge branch '.+' of .+`)

// gitMergesRemote reports whether a merge has the title that ArcMD and Git
// give one with what the remote had. Any other merge keeps its title.
func gitMergesRemote(title, remote string) bool {
	return slices.ContainsFunc([]string{"Merge ", "合并 ", "合併 ", "Merge remote-tracking branch '"}, func(p string) bool {
		return strings.HasPrefix(title, p+remote+"/")
	}) || gitPulled.MatchString(title)
}

// gitMerged tells how much a merge with the remote brought, with one of two
// texts: for a number, and for when not all of it was read.
func gitMerged(n int, more bool, count, some string) string {
	if more || n == 0 {
		return i18n.T(some)
	}
	return gitPlural(count, n)
}

// gitBegun returns the going back that started the current branch while the
// branch has no commit of its own.
func (a *App) gitBegun() *spacegit.Activity {
	p := &a.gitPanel
	head := slices.IndexFunc(p.timeline.Nodes, func(n spacegit.CommitNode) bool { return n.IsHead })
	if p.pending != nil || head < 0 {
		return nil
	}
	for i := len(p.log) - 1; i >= 0; i-- {
		if act := &p.log[i]; act.Kind == spacegit.ActivityRewind && act.Branch == p.branch {
			if act.Commit == p.timeline.Nodes[head].Hash {
				return act
			}
			return nil
		}
	}
	return nil
}

// gitCommitRows are the versions of all branches, oldest first, with those of
// a branch left behind folded into one line.
func (a *App) gitCommitRows() []gitRow {
	p := &a.gitPanel
	tl := &p.timeline
	key := func(hash string) string { return p.commits.keyOf(gitCommitKey(hash)) }
	by, more := gitBrought(tl.Nodes)
	side := make([]int, len(tl.Nodes))
	for i, sd := range tl.Sides {
		for _, n := range sd.Rows {
			side[n] = i + 1
		}
	}
	begun := a.gitBegun()

	rows := make([]gitRow, 0, len(tl.Nodes)+4)
	if older := tl.Total + gitCount(by, len(tl.Nodes)) - len(tl.Nodes); older > 0 {
		rows = append(rows, gitRow{key: gitOlderKey, kind: gitOlderRow, title: gitPlural("更早的 %d 个版本", older)})
	}
	ends := 0
	for i := range tl.Nodes {
		n := &tl.Nodes[i]
		r := gitRow{
			key: key(n.Hash), title: n.Title, author: n.Author, count: n.FileCount, when: n.When,
			up: n.Unpushed, node: *n, can: n.Reachable && !n.IsHead,
		}
		if side[i] > 0 {
			sd := tl.Sides[side[i]-1]
			show := p.sides[sd.Name]
			if i == sd.Rows[0] && show != gitSideLeft {
				rows = append(rows, gitRow{
					key: gitFoldKey(sd.Name), kind: gitFoldRow, title: sd.Name, count: len(sd.Rows), open: show == gitSideOpen,
				})
			}
			if show == gitSideFolded {
				continue
			}
			r.dot, r.stop, r.to, r.can = gitDotOff, i == sd.Rows[len(sd.Rows)-1], sd.Name, true
		}
		if n.IsMerge {
			r.icon = iconGitMerge
			if gitMergesRemote(n.Title, p.origin) {
				r.title = gitMerged(gitCount(by, i), more[i], "合并远端的 %d 个提交", "合并远端的提交")
			}
		}
		for _, h := range n.Parents {
			r.parents = append(r.parents, key(h))
		}
		names := slices.Clone(n.Branches)
		if n.IsHead {
			if begun == nil {
				r.dot = gitDotCurrent
				if k := slices.Index(names, p.branch); k > 0 {
					names[0], names[k] = names[k], names[0]
				}
			} else {
				names = slices.DeleteFunc(names, func(b string) bool { return b == begun.Branch })
			}
		}
		if len(names) > 0 {
			r.tag, r.more = names[0], len(names)-1
			ends += len(names)
		}
		rows = append(rows, r)
	}
	if begun != nil {
		ends++
		rows = append(rows, gitRow{
			key: gitStartKey(begun), kind: gitStartRow, title: i18n.T("从这里继续"), icon: iconRotateCcw,
			tag: begun.Branch, when: begun.When, dot: gitDotCurrent, parents: []string{key(begun.Commit)},
		})
	}
	if pm := p.pending; pm != nil {
		files := map[string]bool{}
		for _, rel := range slices.Concat(pm.WrittenPaths, pm.Resolved) {
			files[rel] = true
		}
		for _, cf := range pm.Conflicts {
			files[cf.Path] = true
		}
		rows = append(rows, gitRow{
			key: gitMergeKey(pm), kind: gitMergeRow, icon: iconGitMerge, dot: gitDotWarn, when: pm.Since,
			title:   gitPlural("合并远端的 %d 个提交", pm.Count),
			count:   len(files),
			parents: []string{key(pm.LocalHash), key(pm.RemoteHash)},
		})
	}
	// One branch needs no name: the title row tells it.
	if ends < 2 {
		for i := range rows {
			rows[i].tag = ""
		}
	}
	return rows
}

// gitSay splits a sentence at its {} and puts words there.
func gitSay(sentence string, words ...gitWord) []gitWord {
	var out []gitWord
	for i, text := range strings.Split(sentence, "{}") {
		if i > 0 && i <= len(words) {
			out = append(out, words[i-1])
		}
		if text != "" {
			out = append(out, gitWord{text: text})
		}
	}
	return out
}

func gitChip(icon *ui.SVG, text string) gitWord {
	return gitWord{kind: gitWordChip, icon: icon, text: text}
}

// gitOne finds a number of one before a word for many.
var gitOne = regexp.MustCompile(`\b1((?:\*\*)? (?:new |more |older |later |unchanged )?(?:commit|version|branch|file|change|conflict|event|paragraph|passage|document|line))(?:es|s)\b`)

// gitPlural fills numbers into a text. English says "1 commit" but "2
// commits", and its texts are written for many.
func gitPlural(text string, args ...any) string {
	return gitOne.ReplaceAllString(fmt.Sprintf(i18n.T(text), args...), "1$1")
}

// gitFill puts text into a sentence, with a space where a Chinese character
// meets a letter or a digit.
func gitFill(sentence, text string) string {
	before, after, ok := strings.Cut(sentence, "%s")
	if !ok {
		return sentence
	}
	if strings.HasPrefix(text, "Today") || strings.HasPrefix(text, "Yesterday") {
		text = strings.ToLower(text)
	}
	join := func(a, b string) string {
		l, _ := utf8.DecodeLastRuneInString(a)
		r, _ := utf8.DecodeRuneInString(b)
		wide := unicode.Is(unicode.Han, l) && r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) ||
			unicode.Is(unicode.Han, r) && l < 128 && (unicode.IsLetter(l) || unicode.IsDigit(l))
		if wide {
			return a + " " + b
		}
		return a + b
	}
	return join(join(before, text), after)
}

// gitMentions finds @ and the name of someone who committed in a note.
func gitMentions(text string, nodes []spacegit.CommitNode) []gitWord {
	var out []gitWord
	say := func(kind uint8, s string) {
		if s != "" {
			out = append(out, gitWord{kind: kind, text: s})
		}
	}
	from := 0
	for i := 0; i < len(text); i++ {
		if text[i] != '@' {
			continue
		}
		name := ""
		for _, n := range nodes {
			if len(n.Author) > len(name) && strings.HasPrefix(text[i+1:], n.Author) {
				name = n.Author
			}
		}
		if name != "" {
			say(gitWordPlain, text[from:i])
			say(gitWordPerson, "@"+name)
			from = i + 1 + len(name)
			i = from - 1
		}
	}
	say(gitWordPlain, text[from:])
	return out
}

func gitNumbers(added, removed int) []gitWord {
	var out []gitWord
	if added > 0 {
		out = append(out, gitWord{kind: gitWordNumber, text: fmt.Sprintf("+%d", added)})
	}
	if removed > 0 {
		out = append(out, gitWord{kind: gitWordNumber, text: fmt.Sprintf("−%d", removed)})
	}
	return out
}

// gitPlainTitle reports whether nobody wrote the title of a commit.
func gitPlainTitle(title string) bool {
	if title == "" || title == "更新文档" || title == "初始提交" {
		return true
	}
	for _, format := range []string{"更新 %d 个文件", i18n.T("更新 %d 个文件")} {
		var n int
		if k, _ := fmt.Sscanf(title, format, &n); k == 1 && gitPlural(format, n) == title {
			return true
		}
	}
	return false
}

// gitFileName is the title of a document, and any other file's whole name.
func gitFileName(rel string) string {
	if !vault.IsDocument(rel) {
		return path.Base(rel)
	}
	return docName(vault.Title(rel))
}

// gitCommitSays tells what a commit did: the document it changed, or its
// message when it changed several.
func gitCommitSays(n spacegit.CommitNode) []gitWord {
	var says []gitWord
	title := gitWord{kind: gitWordTitle, text: n.Title}
	switch {
	case len(n.Files) != 1:
		says = gitSay(i18n.T("提交了 {}"), title)
	case !gitPlainTitle(n.Title):
		says = append(gitSay(i18n.T("提交了 {}"), title), gitWord{text: " "}, gitChip(fileIconGlyph(n.Files[0].Path), gitFileName(n.Files[0].Path)))
	default:
		f := n.Files[0]
		sentence := i18n.T("更新了 {}")
		switch f.Status {
		case spacegit.StatusAdded, spacegit.StatusUntracked:
			sentence = i18n.T("新建了 {}")
		case spacegit.StatusDeleted:
			sentence = i18n.T("删除了 {}")
		}
		says = gitSay(sentence, gitChip(fileIconGlyph(f.Path), gitFileName(f.Path)))
	}
	return append(says, gitNumbers(n.TotalAdd, n.TotalDel)...)
}

// gitPushSays tells of a push with one of two texts, for a number of commits
// and for a whole branch. Only English tells a push that worked from one that
// did not and one under way: a {} more, which stays empty, keeps them apart.
func gitPushSays(act spacegit.Activity, count, whole string) []gitWord {
	to := gitChip(iconCloud, act.Remote)
	if act.Count > 0 {
		return gitSay(gitPlural(count, act.Count), to)
	}
	return gitSay(i18n.T(whole), to)
}

// gitActivityRow tells what was done besides commits.
func gitActivityRow(act spacegit.Activity, now time.Time) gitRow {
	r := gitRow{key: gitActivityKey(act), kind: gitEventRow, author: act.Author, when: act.When}
	branch := gitChip(iconGitBranch, act.Branch)
	switch act.Kind {
	case spacegit.ActivityInit:
		r.says = gitSay(i18n.T("开启了 Git"))
	case spacegit.ActivityPush:
		count, whole := "推送 %d 个提交到 {}{}", "推送这个分支到 {}{}"
		switch act.Result {
		case spacegit.ActivityFailed:
			r.badge, r.tone, r.dot = i18n.T("推送失败"), gitToneFailed, gitDotFailed
		case spacegit.ActivityCanceled:
			r.badge = i18n.T("已取消")
		default:
			count, whole = "推送 %d 个提交到 {}", "推送这个分支到 {}"
			r.badge, r.tone = i18n.T("已推送"), gitToneOK
		}
		r.says = gitPushSays(act, count, whole)
	case spacegit.ActivityRewind:
		r.says = gitSay(gitFill(i18n.T("回到%s的版本 {}"), gitWhen(act.CommitTime, now)), branch)
	case spacegit.ActivitySwitch:
		r.says = gitSay(i18n.T("切换到 {}"), branch)
	case spacegit.ActivityCreate:
		r.says = gitSay(i18n.T("新建了分支 {}"), branch)
	case spacegit.ActivityDelete:
		r.says = gitSay(i18n.T("删除了分支 {}"), branch)
	}
	return r
}

// gitEventRows are what happened, oldest first: everything done on this
// machine on one line, and what came from the remote or another branch on a
// line that joins it where it was merged.
func (a *App) gitEventRows() []gitRow {
	p := &a.gitPanel
	nodes := p.timeline.Nodes
	now := a.gitNow()
	key := func(hash string) string { return p.events.keyOf(gitCommitKey(hash)) }
	by, more := gitBrought(nodes)
	at := make(map[string]int, len(nodes))
	for i, n := range nodes {
		at[n.Hash] = i
	}

	var rows []gitRow
	last, day := "", ""
	add := func(r gitRow) {
		if d := gitDay(r.when, now); d != day {
			r.day, day = d, d
		}
		rows = append(rows, r)
	}
	// Two things may have been done at the same moment by a clock that was
	// set back. Each still has a key of its own.
	known := map[string]bool{}
	own := func(r gitRow) {
		for known[r.key] {
			r.key += "+"
		}
		known[r.key] = true
		if last != "" {
			r.parents = append([]string{last}, r.parents...)
		}
		last = r.key
		add(r)
	}

	log := p.log
	whole := len(nodes)-gitCount(by, len(nodes)) >= p.timeline.Total
	if !whole {
		rows = append(rows, gitRow{key: gitOlderKey, kind: gitOlderRow, title: i18n.T("更早的动态")})
		log = slices.DeleteFunc(slices.Clone(log), func(act spacegit.Activity) bool { return act.When.Before(nodes[0].When) })
	}
	started := map[string]spacegit.Activity{}
	log = slices.DeleteFunc(slices.Clone(log), func(act spacegit.Activity) bool {
		if _, ok := at[act.Commit]; ok && act.Kind == spacegit.ActivityInit {
			started[act.Commit] = act
			return true
		}
		return p.op != nil && act.Kind == p.op.act.Kind && act.When.Equal(p.op.act.When)
	})
	// Commits keep only the second they were made in. Within it, one that
	// was there before something was done is an ancestor of that version.
	had := func(act spacegit.Activity, hash string) bool {
		next, seen := []string{act.Head}, map[string]bool{}
		for len(next) > 0 {
			h := next[len(next)-1]
			next = next[:len(next)-1]
			if h == hash {
				return true
			}
			if i, ok := at[h]; ok && !seen[h] {
				seen[h] = true
				next = append(next, nodes[i].Parents...)
			}
		}
		return false
	}
	until := func(t time.Time, hash string) {
		for len(log) > 0 {
			if when := log[0].When; when.Unix() != t.Unix() || log[0].Head == "" {
				if when.After(t) {
					return
				}
			} else if had(log[0], hash) {
				return
			}
			r := gitActivityRow(log[0], now)
			r.key = p.events.keyOf(r.key)
			own(r)
			log = log[1:]
		}
	}
	for i, n := range nodes {
		r := gitRow{
			key: key(n.Hash), kind: gitEventRow, author: n.Author, when: n.When,
			says: gitCommitSays(n), note: n.Body, node: n,
		}
		if by[i] >= 0 {
			for _, h := range n.Parents {
				r.parents = append(r.parents, key(h))
			}
			add(r)
			continue
		}
		until(n.When, n.Hash)
		if _, ok := started[n.Hash]; ok {
			r.says = gitSay(i18n.T("开启了 Git，提交了 {}"), gitWord{kind: gitWordChip, text: gitPlural("%d 个文件", n.FileCount)})
		} else if n.IsMerge {
			if gitMergesRemote(n.Title, p.origin) {
				r.says = gitSay(gitMerged(gitCount(by, i), more[i], "合并了远端的 %d 个提交", "合并了远端的提交"))
			}
			r.parents = []string{key(n.Parents[1])}
			if r.key != gitCommitKey(n.Hash) { // it had conflicts a moment ago
				r.badge, r.tone = i18n.T("已完成"), gitToneOK
			}
		}
		own(r)
	}
	until(time.Unix(math.MaxInt32, 0), "")
	if op := p.op; op != nil {
		r := gitActivityRow(op.act, now)
		r.key, r.work, r.badge, r.dot = p.events.keyOf(gitActivityKey(op.act)), true, "", gitDotPlain
		r.says = gitPushSays(op.act, "推送 %d 个提交到 {}{}{}", "推送这个分支到 {}{}{}")
		own(r)
	}
	if pm := p.pending; pm != nil {
		r := gitRow{
			key: gitMergeKey(pm), kind: gitEventRow, author: p.author, when: pm.Since, dot: gitDotWarn,
			says:    gitSay(gitPlural("合并远端的 %d 个提交{}", pm.Count)),
			parents: []string{key(pm.RemoteHash)},
		}
		if n := len(pm.Conflicts); n > 0 {
			r.badge, r.tone = gitPlural("%d 个文件有冲突", n), gitToneWarn
		}
		own(r)
	}
	if n := len(rows); n > 0 && rows[n-1].dot == gitDotPlain {
		rows[n-1].dot = gitDotCurrent
	}
	return rows
}

// gitWhen is when a version was made: the day of this week and the time, and
// only the date before that.
func gitWhen(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.In(now.Location())
	if d := now.Sub(t); d < time.Minute && d > -time.Minute {
		return i18n.T("刚刚")
	}
	day := gitDay(t, now)
	if gitDaysAgo(t, now) <= max(1, gitWeekday(now)) {
		return day + " " + t.Format("15:04")
	}
	return day
}

// gitClock is the time within the day a label tells.
func gitClock(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	if d := now.Sub(t); d < time.Minute && d > -time.Minute {
		return i18n.T("刚刚")
	}
	return t.In(now.Location()).Format("15:04")
}

// gitEdited is when a file was last written.
func gitEdited(t, now time.Time) string {
	if d := now.Sub(t); !t.IsZero() && d >= time.Minute && d < time.Hour {
		return strings.TrimSpace(ago(t, now))
	}
	return gitWhen(t, now)
}

func gitDaysAgo(t, now time.Time) int {
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 12, 0, 0, 0, time.UTC) }
	return int(day(now).Sub(day(t.In(now.Location()))) / (24 * time.Hour))
}

// gitWeekday is how many days of the week have passed; it begins on Monday.
func gitWeekday(now time.Time) int { return (int(now.Weekday()) + 6) % 7 }

var gitWeekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// gitDay names the day t was on.
func gitDay(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.In(now.Location())
	switch days := gitDaysAgo(t, now); {
	case days <= 0:
		return i18n.T("今天")
	case days == 1:
		return i18n.T("昨天")
	case days <= gitWeekday(now):
		return i18n.T(gitWeekdays[t.Weekday()])
	case t.Year() == now.Year():
		return t.Format(i18n.T("1 月 2 日"))
	}
	return t.Format(i18n.T("2006 年 1 月 2 日"))
}

// gitFolder is the second text of a file: its folder and when it was written.
func gitFolder(rel, when string) string {
	dir := path.Dir(rel)
	if dir == "." {
		return when
	}
	if when == "" {
		return dir
	}
	return dir + " · " + when
}
