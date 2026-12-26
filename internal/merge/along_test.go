package merge

import (
	"math/rand"
	"slices"
	"strings"
	"testing"
)

func TestAlong(t *testing.T) {
	const (
		was   = "# Plan\n\nFirst.\n\nSecond.\n\nThird.\n"
		other = "# Plan\n\nFirst.\n\nSecond, by them.\n\nThird.\n"
		base  = "# Plan\n\nFirst.\n\nSecond, as it was.\n\nThird.\n"
	)
	for _, c := range []struct {
		name, was, now string
		others, want   []string
	}{
		{"a paragraph far away", was, "# Plan\n\nNew.\n\nFirst.\n\nSecond.\n\nThird.\n", []string{base, other}, []string{
			"# Plan\n\nNew.\n\nFirst.\n\nSecond, as it was.\n\nThird.\n", "# Plan\n\nNew.\n\nFirst.\n\nSecond, by them.\n\nThird.\n",
		}},
		{"what they changed too", was, "# Plan\n\nFirst.\n\nSecond, once more.\n\nThird.\n", []string{base, other}, []string{base, other}},
		{"what one of them changed too", was, "# Plan\n\nFirst.\n\nSecond, once more.\n\nThird!\n", []string{was, other}, []string{
			"# Plan\n\nFirst.\n\nSecond.\n\nThird!\n", "# Plan\n\nFirst.\n\nSecond, by them.\n\nThird!\n",
		}},
		{"a paragraph that is gone", "Zero.\n\n" + was, was, []string{"Zero.\n\n" + base, "Zero.\n\n" + other}, []string{base, other}},
		{"a paragraph beside it that is gone", was, "# Plan\n\nSecond.\n\nThird.\n", []string{base, other}, []string{
			"# Plan\n\nSecond, as it was.\n\nThird.\n", "# Plan\n\nSecond, by them.\n\nThird.\n",
		}},
		{"a line beside it that is gone", "- First.\n- Second.\n", "- Second.\n", []string{"- First.\n- Second, by them.\n"}, []string{"- First.\n- Second, by them.\n"}},
		{"a property", "---\nicon: a\n---\n" + was, "---\nicon: b\n---\n" + was, []string{"---\nicon: a\ngoal: 5\n---\n" + base, "---\nicon: a\n---\n" + other}, []string{
			"---\nicon: b\ngoal: 5\n---\n" + base, "---\nicon: b\n---\n" + other,
		}},
		{"properties in one place", "---\nicon: a\n---\n" + was, "---\nicon: a\ncover: x\ngoal: 5\n---\n" + was, []string{"---\nicon: a\n---\n" + base, "---\nicon: b\n---\n" + other}, []string{
			"---\nicon: a\ncover: x\ngoal: 5\n---\n" + base, "---\nicon: b\ncover: x\ngoal: 5\n---\n" + other,
		}},
		{"properties one of which they have too", "---\nicon: a\n---\n" + was, "---\nicon: a\ncover: x\ngoal: 5\n---\n" + was, []string{"---\nicon: a\ngoal: 9\n---\n" + base}, []string{
			"---\nicon: a\ncover: x\ngoal: 9\n---\n" + base,
		}},
		{"nothing to compare with", "", was, []string{base, other}, []string{base, other}},
		{"an empty version", was, "New.\n\n" + was, []string{""}, []string{""}},
	} {
		if got := Along(c.was, c.now, c.others...); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// What was taken along changes nothing about the merge itself.
func TestAlongSaysTheSame(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	word := func() string { return string(rune('a' + rng.Intn(26))) }
	edit := func(lines []string) []string {
		out := slices.Clone(lines)
		for range 1 + rng.Intn(3) {
			at := rng.Intn(len(out) + 1)
			switch rng.Intn(3) {
			case 0:
				out = slices.Insert(out, at, word()+word())
			case 1:
				if at < len(out) {
					out[at] += word()
				}
			default:
				if at < len(out) && len(out) > 1 {
					out = slices.Delete(out, at, at+1)
				}
			}
		}
		return out
	}
	text := func(lines []string) string { return strings.Join(lines, "\n") + "\n" }
	clean := 0
	for range 2000 {
		var base []string
		for range 4 + rng.Intn(20) {
			base = append(base, word())
		}
		local, remote := edit(base), edit(base)
		now := edit(local)
		plain := NewSession(text(base), text(now), text(remote))
		plain.ApplyNonConflicting()
		with := Along(text(local), text(now), text(base), text(remote))
		along := NewSession(with[0], text(now), with[1])
		along.ApplyNonConflicting()
		if plain.UnresolvedConflicts() > 0 || along.UnresolvedConflicts() > 0 {
			continue
		}
		clean++
		// Lines that both sides added in one place may come in another order.
		a, b := SplitLines(plain.ResultText()), SplitLines(along.ResultText())
		slices.Sort(a)
		slices.Sort(b)
		if !slices.Equal(a, b) {
			t.Fatalf("base %q\nlocal %q\nnow %q\nremote %q\nplain %q\nalong %q", base, local, now, remote, plain.ResultText(), along.ResultText())
		}
	}
	if clean < 250 {
		t.Fatalf("only %d merges without a conflict", clean)
	}
}
