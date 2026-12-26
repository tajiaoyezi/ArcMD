package spacegit

import (
	"os"
	"os/exec"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// An app with a window has no console, and Git must not open one that shows.
func TestGitOfAFolderOpensNoTerminal(t *testing.T) {
	if remote := os.Getenv("ARCMD_TEST_REMOTE"); remote != "" {
		must(t, TestRemote(t.Context(), RemoteConfig{URL: remote}))
		if cp, _, _ := getConsoleCP.Call(); cp == 0 {
			t.Fatal("Git had to open a console of its own")
		}
		if w, _, _ := kernel32.NewProc("GetConsoleWindow").Call(); w != 0 && windows.IsWindowVisible(windows.HWND(w)) {
			t.Fatal("the console has a window")
		}
		return
	}
	bare := t.TempDir()
	realGit(t, bare, "init", "-q", "--bare")
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$", "-test.v")
	cmd.Env = append(os.Environ(), "ARCMD_TEST_REMOTE="+bare)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
