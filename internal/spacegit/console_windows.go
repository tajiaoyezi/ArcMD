package spacegit

import (
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"

	"golang.org/x/sys/windows"
)

var (
	kernel32      = windows.NewLazySystemDLL("kernel32.dll")
	getConsoleCP  = kernel32.NewProc("GetConsoleCP")
	attachConsole = kernel32.NewProc("AttachConsole")
)

// shareConsole gives this program a console that has no window. go-git runs
// Git for a remote that is a folder, and Windows opens a terminal, which takes
// the keys from the user, for each such program that gets no console from the
// one that started it. An app with a window has none to give.
var shareConsole = sync.OnceFunc(func() {
	if cp, _, _ := getConsoleCP.Call(); cp != 0 {
		return
	}
	system, err := windows.GetSystemDirectory()
	if err != nil {
		return
	}
	// The console is made for this command, and stays once both have it. The
	// command says something when its console is there, and waits to be told
	// to end.
	cmd := exec.Command(filepath.Join(system, "cmd.exe"))
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd.exe /d /c "echo.&set /p _="`, CreationFlags: windows.CREATE_NO_WINDOW}
	in, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return
	}
	if _, err := out.Read(make([]byte, 1)); err == nil {
		attachConsole.Call(uintptr(cmd.Process.Pid))
	}
	in.Close()
	cmd.Wait()
})
