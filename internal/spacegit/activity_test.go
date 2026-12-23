package spacegit

import (
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestActivityLog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := time.Date(2026, 12, 23, 9, 30, 0, 0, time.UTC)
	if err := LogActivity(dir, Activity{Kind: ActivityPush, When: at}); err == nil {
		t.Fatal("want an error outside a repository")
	}
	writeTestFile(t, dir, "doc.md", "v1\n")
	must(t, Init(dir))
	must(t, SetAuthor(dir, "Alice", "a@e.com"))
	if got := ReadActivity(dir); len(got) != 0 {
		t.Fatalf("a new repository has no log, got %+v", got)
	}
	must(t, LogActivity(dir, Activity{Kind: ActivityPush, When: at, Remote: "origin", Count: 3}))
	must(t, LogActivity(dir, Activity{Kind: ActivitySwitch, When: at.Add(time.Minute), Branch: "idea", Author: "Bob"}))
	got := ReadActivity(dir)
	if len(got) != 2 || got[0].Author != "Alice" || got[0].Count != 3 || !got[0].When.Equal(at) || got[1].Author != "Bob" || got[1].Branch != "idea" {
		t.Fatalf("unexpected log %+v", got)
	}
	// The log is not part of the documents.
	snap, err := Status(dir)
	must(t, err)
	if len(snap.Changes) != 0 {
		t.Fatalf("the log must not show as a change, got %+v", snap.Changes)
	}

	full := make([]Activity, maxActivities)
	for i := range full {
		full[i] = Activity{Kind: ActivityPush, When: at, Author: "Alice", Count: i + 1}
	}
	raw, err := json.Marshal(full)
	must(t, err)
	must(t, os.WriteFile(activityPath(dir), raw, 0o600))
	must(t, LogActivity(dir, Activity{Kind: ActivityCreate, When: at, Branch: "newest"}))
	if got = ReadActivity(dir); len(got) != maxActivities || got[0].Count != 2 || got[maxActivities-1].Branch != "newest" {
		t.Fatalf("want the newest %d entries, got %d starting with %+v", maxActivities, len(got), got[0])
	}

	must(t, os.WriteFile(activityPath(dir), []byte("{broken"), 0o600))
	must(t, LogActivity(dir, Activity{Kind: ActivityCreate, When: at, Branch: "next"}))
	if got = ReadActivity(dir); len(got) != 1 || got[0].Branch != "next" {
		t.Fatalf("a broken log starts over, got %+v", got)
	}
}
