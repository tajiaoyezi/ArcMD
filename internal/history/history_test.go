package history

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRecordCoalescesAndKeeps(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 11, 8, 9, 0, 0, 0, time.Local)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(Record(root, "Notes/Plan.arcmd", "v1", t0, true))
	must(Record(root, "Notes/Plan.arcmd", "v1", t0.Add(time.Minute), false)) // unchanged
	must(Record(root, "Notes/Plan.arcmd", "v2", t0.Add(2*time.Minute), false))
	must(Record(root, "Notes/Plan.arcmd", "v3", t0.Add(4*time.Minute), false)) // replaces v2
	must(Record(root, "Notes/Plan.arcmd", "v4", t0.Add(30*time.Minute), false))
	vs, err := List(root, "Notes/Plan.arcmd")
	must(err)
	var got []string
	for _, v := range vs {
		text, err := Read(root, "Notes/Plan.arcmd", v)
		must(err)
		got = append(got, text)
	}
	if !slices.Equal(got, []string{"v4", "v3", "v1"}) {
		t.Fatalf("versions %q", got)
	}
	if !vs[0].Time.Equal(t0.Add(30 * time.Minute)) {
		t.Errorf("time %v", vs[0].Time)
	}
	if _, err := Read(root, "Notes/Plan.arcmd", Version{File: "../x"}); err == nil {
		t.Error("read outside the history")
	}
	if _, err := List(root, "../x.arcmd"); err == nil {
		t.Error("listed outside the space")
	}

	must(Record(root, "Notes/Doc.md", "# v1\n", t0, true))
	must(Record(root, "Notes/Doc.md", "# v2\n", t0.Add(2*time.Minute), false))
	mdVs, err := List(root, "Notes/Doc.md")
	must(err)
	if len(mdVs) != 2 || filepath.Ext(mdVs[0].File) != ".md" {
		t.Fatalf("markdown snapshots %+v", mdVs)
	}
}

// TestRetain keeps what is about to be replaced, once.
func TestRetain(t *testing.T) {
	root, rel := t.TempDir(), "Tasks.db.md"
	t0 := time.Date(2026, 11, 8, 9, 0, 0, 0, time.Local)
	for i, step := range []struct {
		content string
		retain  bool
		want    []string
	}{
		{"v1", true, []string{"v1"}},
		{"v2", false, []string{"v2", "v1"}},
		{"v2", true, []string{"v2", "v1"}},
		{"v2", true, []string{"v2", "v1"}},
		{"v3", false, []string{"v3", "v2", "v1"}},
		{"unsaved", true, []string{"unsaved", "v3", "v2", "v1"}},
		{"v4", false, []string{"v4", "unsaved", "v3", "v2", "v1"}},
	} {
		at, err := t0.Add(time.Duration(i)*time.Second), error(nil)
		if step.retain {
			err = Retain(root, rel, step.content, at)
		} else {
			err = Record(root, rel, step.content, at, false)
		}
		if err != nil {
			t.Fatal(err)
		}
		versions, err := List(root, rel)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, v := range versions {
			got = append(got, ReadOrEmpty(t, root, rel, v))
		}
		if !slices.Equal(got, step.want) {
			t.Fatalf("step %d: versions %q, want %q", i, got, step.want)
		}
	}
}

func TestKeepLimit(t *testing.T) {
	root := t.TempDir()
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.Local)
	for i := range Keep + 5 {
		if err := Record(root, "a.arcmd", fmt.Sprint(i), t0.Add(time.Duration(i)*time.Hour), false); err != nil {
			t.Fatal(err)
		}
	}
	vs, _ := List(root, "a.arcmd")
	if len(vs) != Keep {
		t.Fatalf("%d versions kept", len(vs))
	}
	if text, _ := Read(root, "a.arcmd", vs[len(vs)-1]); text != "5" {
		t.Errorf("oldest kept %q", text)
	}
}

// A save each minute makes one version of an hour. When what it holds is about
// to be replaced, it stays.
func TestRecordKeepsWhatTheLastVersionHolds(t *testing.T) {
	root, rel := t.TempDir(), "a.md"
	start := time.Date(2026, 1, 1, 9, 0, 0, 0, time.Local)
	record := func(minute int, content string, keep bool) {
		t.Helper()
		if err := Record(root, rel, content, start.Add(time.Duration(minute)*time.Minute), keep); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 60 {
		record(i, fmt.Sprint("minute ", i), false)
	}
	record(60, "minute 59", true)
	record(61, "other", false)
	vs, _ := List(root, rel)
	if len(vs) != 2 || ReadOrEmpty(t, root, rel, vs[1]) != "minute 59" || !vs[1].Kept || !vs[1].Time.Equal(start.Add(59*time.Minute)) {
		t.Fatalf("versions %+v", vs)
	}
}

// A session a day, which starts from what the last one left, leaves a version,
// not one more that stays for good.
func TestBeginWithTheLastVersion(t *testing.T) {
	root, rel := t.TempDir(), "a.md"
	was, at := "", time.Date(2026, 1, 1, 9, 0, 0, 0, time.Local)
	session := func(text string, now time.Time) {
		t.Helper()
		if err := Begin(root, rel, was, at, now); err != nil {
			t.Fatal(err)
		}
		if err := Record(root, rel, text, now, false); err != nil {
			t.Fatal(err)
		}
		was, at = text, now
	}
	for i := range Keep + 30 {
		session(fmt.Sprint("day ", i), at.Add(24*time.Hour))
	}
	vs, _ := List(root, rel)
	if len(vs) != Keep+1 || vs[0].Kept || !vs[Keep].Kept || ReadOrEmpty(t, root, rel, vs[Keep]) != "" {
		t.Fatalf("%d versions, the first %+v, want %d and what was there before", len(vs), vs[len(vs)-1], Keep)
	}
	session("soon after", at.Add(time.Minute))
	if vs, _ = List(root, rel); !vs[1].Kept || ReadOrEmpty(t, root, rel, vs[1]) != fmt.Sprint("day ", Keep+29) {
		t.Fatalf("what a session replaced soon after the last is gone: %+v", vs[1])
	}
}

// What replaced the last version comes after it, whatever time its file has.
func TestRecordKeepsTheOrder(t *testing.T) {
	root, rel := t.TempDir(), "a.md"
	now := time.Date(2026, 1, 1, 9, 0, 0, 0, time.Local)
	for _, step := range []struct {
		content string
		at      time.Time
		keep    bool
	}{
		{"mine", now, false},
		{"an older file", now.Add(-48 * time.Hour), true},
		{"written in that", now.Add(time.Minute), false},
	} {
		if err := Record(root, rel, step.content, step.at, step.keep); err != nil {
			t.Fatal(err)
		}
	}
	var got []string
	vs, _ := List(root, rel)
	for _, v := range vs {
		got = append(got, ReadOrEmpty(t, root, rel, v))
	}
	if want := []string{"written in that", "an older file", "mine"}; !slices.Equal(got, want) {
		t.Fatalf("versions %q, want %q", got, want)
	}
}

// Many short sessions leave a version each. They do not take the place of
// those of earlier days, nor is what the last of them replaced soon gone.
func TestKeepLimitOfShortSessions(t *testing.T) {
	root, rel := t.TempDir(), "a.md"
	at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.Local)
	content := ""
	session := func(next string, later time.Duration) {
		t.Helper()
		at = at.Add(later)
		if content != "" {
			if err := Record(root, rel, content, at, true); err != nil {
				t.Fatal(err)
			}
		}
		content = next
		if err := Record(root, rel, content, at.Add(time.Second), false); err != nil {
			t.Fatal(err)
		}
	}
	const days, visits = 40, 150
	for i := range days {
		session(fmt.Sprint("day ", i), 24*time.Hour)
	}
	for i := range visits {
		session(fmt.Sprint("visit ", i), time.Minute)
	}
	vs, _ := List(root, rel)
	// Nothing comes after the last visit yet, so it is one more.
	if len(vs) != days+Keep+1 {
		t.Fatalf("%d versions, want %d", len(vs), days+Keep+1)
	}
	has := map[string]bool{}
	for _, v := range vs {
		has[ReadOrEmpty(t, root, rel, v)] = true
	}
	for i := range days {
		if day := fmt.Sprint("day ", i); !has[day] {
			t.Errorf("%s is gone", day)
		}
	}
	for i := visits - Keep/2; i < visits; i++ {
		if visit := fmt.Sprint("visit ", i); !has[visit] {
			t.Errorf("%s is gone", visit)
		}
	}
}

// Versions that stay have no limit where they are apart, as the one each
// session leaves. An earlier ArcMD never removed any of them, and a user who
// gets a newer one must not lose hundreds with the first save.
func TestVersionsThatStayHaveNoLimit(t *testing.T) {
	root, rel := t.TempDir(), "a.md"
	record := func(content string, at time.Time, keep bool) {
		t.Helper()
		if err := Record(root, rel, content, at, keep); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2025, 1, 1, 9, 0, 0, 0, time.Local)
	const sessions = 3 * Keep
	dir := filepath.Join(root, filepath.FromSlash(Dir), rel)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range sessions {
		at = at.Add(Gap)
		if err := os.WriteFile(filepath.Join(dir, at.Format(stamp)+"~.md"), fmt.Append(nil, "session ", i), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	count := func() (stay, others int) {
		vs, _ := List(root, rel)
		for _, v := range vs {
			if v.Kept {
				stay++
			} else {
				others++
			}
		}
		return stay, others
	}
	record("the first save", at.Add(Gap), false)
	if stay, others := count(); stay != sessions || others != 1 {
		t.Fatalf("%d versions of %d that stay, and %d", stay, sessions, others)
	}
	for i := range Keep + 2 {
		at = at.Add(2 * Gap)
		record(fmt.Sprint("save ", i), at, false)
	}
	if stay, others := count(); stay != sessions || others != Keep {
		t.Fatalf("%d versions of %d that stay, and %d, want %d", stay, sessions, others, Keep)
	}
}

// An agent that replaces the document again and again leaves a version each
// time. Only those go, not what the user wrote shortly before.
func TestManyReplacedVersionsLeaveTheOthers(t *testing.T) {
	root, rel := t.TempDir(), "a.md"
	at := time.Date(2026, 1, 1, 9, 0, 0, 0, time.Local)
	retain := func(content string, later time.Duration) {
		t.Helper()
		at = at.Add(later)
		if err := Retain(root, rel, content, at); err != nil {
			t.Fatal(err)
		}
	}
	for i := range Keep {
		at = at.Add(24 * time.Hour)
		if err := Record(root, rel, fmt.Sprint("day ", i), at, false); err != nil {
			t.Fatal(err)
		}
	}
	retain("opened", 24*time.Hour)
	retain("the user's", 2*time.Minute)
	for i := range 2 * Keep {
		retain(fmt.Sprint("agent ", i), time.Second)
	}
	has := map[string]bool{}
	vs, _ := List(root, rel)
	for _, v := range vs {
		has[ReadOrEmpty(t, root, rel, v)] = true
	}
	if len(vs) != Keep+1+Keep+1 { // the days, what was opened, and the last one
		t.Errorf("%d versions", len(vs))
	}
	for _, want := range []string{"day 0", "opened", "the user's", fmt.Sprint("agent ", 2*Keep-1), fmt.Sprint("agent ", 2*Keep-Keep/2)} {
		if !has[want] {
			t.Errorf("%q is gone", want)
		}
	}
}

func TestMove(t *testing.T) {
	root := t.TempDir()
	if err := Record(root, "Old/a.arcmd", "x", time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if err := Move(root, "Old", "New"); err != nil {
		t.Fatal(err)
	}
	if vs, _ := List(root, "New/a.arcmd"); len(vs) != 1 {
		t.Error("versions did not follow the folder")
	}
	if _, err := os.Stat(filepath.Join(root, ".arcmd/history/Old")); !os.IsNotExist(err) {
		t.Error("old history left")
	}
	if err := Move(root, "Missing.arcmd", "Other.arcmd"); err != nil {
		t.Error(err)
	}
}

func TestDiff(t *testing.T) {
	a := []string{"title", "one", "two", "three", "end"}
	b := []string{"title", "one", "2", "three", "four", "end"}
	var got []string
	for _, l := range Diff(a, b) {
		got = append(got, [...]string{" ", "+", "-"}[l.Op]+l.Text)
	}
	want := []string{" title", " one", "+2", "-two", " three", "+four", " end"}
	if !slices.Equal(got, want) {
		t.Errorf("diff %q", got)
	}
	if d := Diff(nil, []string{"x"}); len(d) != 1 || d[0].Op != Added {
		t.Errorf("from nothing %v", d)
	}
}

// A few edits far apart in a long document are a few changed lines, however
// much is between them.
func TestDiffOfALongText(t *testing.T) {
	var a, b []string
	for i := range 3000 {
		a, b = append(a, fmt.Sprintf("paragraph %d", i), ""), append(b, fmt.Sprintf("paragraph %d", i), "")
		if i%150 == 75 {
			b[len(b)-2] += " changed"
		}
	}
	b = append(b[:4000:4000], append([]string{"new", ""}, b[4000:]...)...)
	var was, now []string
	count := map[Op]int{}
	for _, l := range Diff(a, b) {
		count[l.Op]++
		if l.Op != Added {
			was = append(was, l.Text)
		}
		if l.Op != Removed {
			now = append(now, l.Text)
		}
	}
	if !slices.Equal(was, a) || !slices.Equal(now, b) {
		t.Error("the difference does not turn one text into the other")
	}
	if count[Removed] != 20 || count[Added] != 22 {
		t.Errorf("removed %d, added %d", count[Removed], count[Added])
	}

	// Lines in another order, or with none in common.
	back := slices.Clone(a)
	slices.Reverse(back)
	for _, b := range [][]string{back, slices.Repeat([]string{"x"}, 5000)} {
		was, now = nil, nil
		for _, l := range Diff(a, b) {
			if l.Op != Added {
				was = append(was, l.Text)
			}
			if l.Op != Removed {
				now = append(now, l.Text)
			}
		}
		if !slices.Equal(was, a) || !slices.Equal(now, b) {
			t.Error("the difference does not turn one text into the other")
		}
	}
}

func joinSpans(spans []Span) string {
	var out string
	for _, sp := range spans {
		out += sp.Text
	}
	return out
}

func TestInlineGraphemeDiffCJKAndEmoji(t *testing.T) {
	a := []string{"今天在 👨‍👩‍👧‍👦 和 👍🏽 这里讨论架构", "完全不相关的一整行abcdefg"}
	b := []string{"明天在 👨‍👩‍👧‍👦 和 👍🏽 这里审核架构", "xyz123987"}
	d := Diff(a, b)

	var foundAdd, foundRem bool
	for _, l := range d {
		if l.Op == Added && l.Text == b[0] {
			foundAdd = true
			if len(l.Spans) == 0 {
				t.Fatalf("expected inline Spans on modified Added line %q", l.Text)
			}
			if got := joinSpans(l.Spans); got != l.Text {
				t.Fatalf("Added spans reconstruct %q != %q", got, l.Text)
			}
			var changed []string
			for _, sp := range l.Spans {
				if sp.Changed {
					changed = append(changed, sp.Text)
				} else if sp.Text == "👨‍👩‍👧‍👦" || sp.Text == "👍🏽" {
					t.Fatalf("emoji split unexpectedly: %+v", l.Spans)
				}
			}
			if !slices.Equal(changed, []string{"明", "审核"}) {
				t.Fatalf("unexpected Added changed spans: %+v", l.Spans)
			}
		}
		if l.Op == Removed && l.Text == a[0] {
			foundRem = true
			if len(l.Spans) == 0 {
				t.Fatalf("expected inline Spans on modified Removed line %q", l.Text)
			}
			if got := joinSpans(l.Spans); got != l.Text {
				t.Fatalf("Removed spans reconstruct %q != %q", got, l.Text)
			}
			var changed []string
			for _, sp := range l.Spans {
				if sp.Changed {
					changed = append(changed, sp.Text)
				}
			}
			if !slices.Equal(changed, []string{"今", "讨论"}) {
				t.Fatalf("unexpected Removed changed spans: %+v", l.Spans)
			}
		}
		if l.Text == a[1] || l.Text == b[1] {
			if len(l.Spans) != 0 {
				t.Fatalf("unrelated line should not get inline spans: %+v", l)
			}
		}
	}
	if !foundAdd || !foundRem {
		t.Fatalf("missing modified lines in diff: %+v", d)
	}
}

func TestMilestonesSurviveKeepAndCopyTo(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()
	t0 := time.Date(2026, 2, 1, 10, 0, 0, 0, time.Local)

	v1, err := SaveMilestone(root1, "Plan.arcmd", "v1 milestone body", "定稿 v1", t0)
	if err != nil {
		t.Fatal(err)
	}
	if !v1.Kept || v1.Label != "定稿 v1" {
		t.Fatalf("unexpected milestone: %+v", v1)
	}

	// Same content promoted in place when newest unlabeled version matches.
	if err := Record(root1, "Plan.arcmd", "v2 ordinary", t0.Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	v2, err := SaveMilestone(root1, "Plan.arcmd", "v2 ordinary", "评审前", t0.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if v2.Label != "评审前" || !v2.Kept {
		t.Fatalf("failed in-place promotion: %+v", v2)
	}

	// Recording > Keep ordinary snapshots never evicts milestones.
	for i := range Keep + 10 {
		if err := Record(root1, "Plan.arcmd", fmt.Sprintf("auto-%d", i), t0.Add(time.Duration(i+3)*time.Hour), false); err != nil {
			t.Fatal(err)
		}
	}
	vs, err := List(root1, "Plan.arcmd")
	if err != nil {
		t.Fatal(err)
	}
	labels := map[string]bool{}
	for _, v := range vs {
		if v.Label != "" {
			labels[v.Label] = true
		}
	}
	if !labels["定稿 v1"] || !labels["评审前"] {
		t.Fatalf("milestones lost after Keep limit: %+v", labels)
	}

	// CopyTo preserves labels even across timestamp collision in root2.
	if err := Record(root2, "Copied.arcmd", "different content at same stamp", t0, false); err != nil {
		t.Fatal(err)
	}
	if err := CopyTo(root1, "Plan.arcmd", root2, "Copied.arcmd", nil); err != nil {
		t.Fatal(err)
	}
	copied, err := List(root2, "Copied.arcmd")
	if err != nil {
		t.Fatal(err)
	}
	copiedLabels := map[string]string{}
	for _, v := range copied {
		if v.Label != "" {
			copiedLabels[v.Label] = ReadOrEmpty(t, root2, "Copied.arcmd", v)
		}
	}
	if copiedLabels["定稿 v1"] != "v1 milestone body" || copiedLabels["评审前"] != "v2 ordinary" {
		t.Fatalf("CopyTo did not preserve milestone labels cleanly: %+v", copiedLabels)
	}

	// Rename label via SetLabel.
	if err := SetLabel(root1, "Plan.arcmd", v1.File, "最终归档"); err != nil {
		t.Fatal(err)
	}
	vs, _ = List(root1, "Plan.arcmd")
	renamed := false
	for _, v := range vs {
		if v.File == v1.File && v.Label == "最终归档" {
			renamed = true
		}
	}
	if !renamed {
		t.Fatal("SetLabel did not update version label")
	}
}

func ReadOrEmpty(t *testing.T, root, rel string, v Version) string {
	t.Helper()
	s, err := Read(root, rel, v)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWhiteboardHistoryAndCopyTo(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()
	t0 := time.Date(2026, 3, 1, 9, 0, 0, 0, time.Local)
	if err := Record(root1, "Arch.excalidraw", `{"version":2,"elements":[{"id":"a"}]}`, t0, true); err != nil {
		t.Fatal(err)
	}
	if err := Record(root1, "Arch.excalidraw", `{"version":2,"elements":[{"id":"a"},{"id":"b"}]}`, t0.Add(time.Minute), false); err != nil {
		t.Fatal(err)
	}
	vs, err := List(root1, "Arch.excalidraw")
	if err != nil || len(vs) != 2 {
		t.Fatalf("List = %+v, %v", vs, err)
	}
	if filepath.Ext(vs[0].File) != ".excalidraw" {
		t.Fatalf("expected .excalidraw snapshot extension, got %q", vs[0].File)
	}
	if err := CopyTo(root1, "Arch.excalidraw", root2, "Arch.excalidraw", nil); err != nil {
		t.Fatal(err)
	}
	copied, err := List(root2, "Arch.excalidraw")
	if err != nil || len(copied) != 2 {
		t.Fatalf("copied List = %+v, %v", copied, err)
	}

	if err := Record(root1, "Diagram.excalidraw.svg", `<svg><!-- payload-start -->e30=<!-- payload-end --></svg>`, t0, true); err != nil {
		t.Fatal(err)
	}
	svgVs, err := List(root1, "Diagram.excalidraw.svg")
	if err != nil || len(svgVs) != 1 || !strings.HasSuffix(svgVs[0].File, ".excalidraw.svg") {
		t.Fatalf("svg List = %+v, %v", svgVs, err)
	}
	if err := CopyTo(root1, "Diagram.excalidraw.svg", root2, "Diagram.excalidraw.svg", nil); err != nil {
		t.Fatal(err)
	}
	svgCopied, err := List(root2, "Diagram.excalidraw.svg")
	if err != nil || len(svgCopied) != 1 {
		t.Fatalf("svg copied List = %+v, %v", svgCopied, err)
	}
}

// A document gets the name of one that is gone. Its versions go along, and
// those of the other one are not lost.
func TestMoveToANameUsedBefore(t *testing.T) {
	root := t.TempDir()
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.Local)
	for rel, text := range map[string]string{"Plan.md": "the deleted one", "Draft.md": "mine"} {
		if err := Record(root, rel, text, at, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SaveMilestone(root, "Draft.md", "mine, too", "Ready", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := Move(root, "Draft.md", "Plan.md"); err != nil {
		t.Fatal(err)
	}
	vs, err := List(root, "Plan.md")
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, v := range vs {
		text, err := Read(root, "Plan.md", v)
		if err != nil {
			t.Fatal(err)
		}
		texts = append(texts, v.Label+":"+text)
	}
	slices.Sort(texts)
	if want := []string{":mine", ":the deleted one", "Ready:mine, too"}; !slices.Equal(texts, want) {
		t.Errorf("Plan.md has %q", texts)
	}
	if vs, _ := List(root, "Draft.md"); len(vs) != 0 {
		t.Errorf("%d versions are left at the old name", len(vs))
	}
	if err := Move(root, "Plan.md", "Plan.md"); err != nil {
		t.Fatal(err)
	}
	if vs, _ := List(root, "Plan.md"); len(vs) != 3 {
		t.Errorf("%d versions are left after a rename to the same name", len(vs))
	}
}
