package spacegit

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/Ciao1019/ArcMD/internal/fsutil"
)

// ActivityKind names what an Activity tells.
type ActivityKind string

const (
	ActivityInit   ActivityKind = "init"
	ActivityPush   ActivityKind = "push"
	ActivityRewind ActivityKind = "rewind"
	ActivitySwitch ActivityKind = "switch"
	ActivityCreate ActivityKind = "create"
	ActivityDelete ActivityKind = "delete"
)

// ActivityResult tells how an Activity ended.
type ActivityResult string

const (
	ActivityDone     ActivityResult = ""
	ActivityFailed   ActivityResult = "failed"
	ActivityCanceled ActivityResult = "canceled"
)

// Activity is something done with a repository on this machine that its
// commits do not tell, such as a push or a change of branch.
type Activity struct {
	Kind   ActivityKind   `json:"kind"`
	When   time.Time      `json:"when"`
	Result ActivityResult `json:"result,omitempty"`
	Author string         `json:"author,omitempty"`
	// Branch is the branch switched to, created or deleted, and for a
	// rewind the one it started. From is the one that was current before.
	Branch string `json:"branch,omitempty"`
	From   string `json:"from,omitempty"`
	Remote string `json:"remote,omitempty"`
	// Count is how many commits were pushed.
	Count int `json:"count,omitempty"`
	// Commit is the first commit of an init and the version a rewind went
	// back to, CommitTime when that version was made.
	Commit     string    `json:"commit,omitempty"`
	CommitTime time.Time `json:"commitTime,omitzero"`
	// Head was the current version before it was done. Commits only keep the
	// second they were made in, so it tells which of them came first.
	Head string `json:"head,omitempty"`
}

// maxActivities bounds the log: older entries tell nothing anyone looks for.
const maxActivities = 200

func activityPath(root string) string {
	return filepath.Join(gitDir(root), "arcmd-activity.json")
}

// LogActivity adds act to the repository's log, which never leaves this
// machine.
func LogActivity(root string, act Activity) error {
	if !IsRepo(root) {
		return errors.New("not a repository")
	}
	unlock := lockRepo(root)
	defer unlock()
	if act.Author == "" {
		if repo, err := openRepo(root); err == nil {
			act.Author, _ = authorFromRepo(repo)
		}
	}
	log := append(readActivityUnlocked(root), act)
	if n := len(log) - maxActivities; n > 0 {
		log = log[n:]
	}
	raw, err := json.Marshal(log)
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(activityPath(root), raw, 0o600)
}

// ReadActivity returns the repository's log, oldest first.
func ReadActivity(root string) []Activity {
	if !IsRepo(root) {
		return nil
	}
	unlock := lockRepo(root)
	defer unlock()
	return readActivityUnlocked(root)
}

// readActivityUnlocked treats a log that cannot be read as empty. It only
// says what was done, so nothing is lost by starting it over.
func readActivityUnlocked(root string) []Activity {
	raw, err := os.ReadFile(activityPath(root))
	if err != nil {
		return nil
	}
	var log []Activity
	if json.Unmarshal(raw, &log) != nil {
		return nil
	}
	return log
}
