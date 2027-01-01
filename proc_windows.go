//go:build windows

package main

import (
	"os/exec"
	"syscall"
)

// hideConsole: HotBoxTV.exe is a windowed program, so a console tool it starts would flash a black window.
func hideConsole(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
}
