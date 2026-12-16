package testbin

import (
	"os/exec"
	"strings"
	"syscall"
)

// HookProcess starts a legacy Claude hook directly and runs a Claude shell
// hook in PowerShell. Codex names PowerShell in commandWindows, so pass that
// exact command line to CreateProcess.
func HookProcess(command string, args ...string) *exec.Cmd {
	if command == "duolog" {
		return exec.Command(command, args...)
	}

	if strings.HasPrefix(command, "powershell -NoProfile -NonInteractive -Command ") {
		cmd := exec.Command("powershell")
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: command}
		return cmd
	}
	return exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", command)
}
