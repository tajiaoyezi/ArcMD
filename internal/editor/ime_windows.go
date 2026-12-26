package editor

import "syscall"

var (
	imeGetFocus       = syscall.NewLazyDLL("user32.dll").NewProc("GetFocus")
	imeDLL            = syscall.NewLazyDLL("imm32.dll")
	imeGetContext     = imeDLL.NewProc("ImmGetContext")
	imeNotify         = imeDLL.NewProc("ImmNotifyIME")
	imeReleaseContext = imeDLL.NewProc("ImmReleaseContext")
)

// DismissNativeIME drops what the input method of the focused window composes,
// and closes its candidate window. Away from the window's thread no window has
// the focus, and nothing happens.
func DismissNativeIME() {
	const compositionStr, cancel = 0x15, 4 // NI_COMPOSITIONSTR, CPS_CANCEL
	hwnd, _, _ := imeGetFocus.Call()
	if hwnd == 0 {
		return
	}
	if himc, _, _ := imeGetContext.Call(hwnd); himc != 0 {
		imeNotify.Call(himc, compositionStr, cancel, 0)
		imeReleaseContext.Call(hwnd, himc)
	}
}
