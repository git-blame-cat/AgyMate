//go:build windows

package dock

import (
	"os/exec"
	"strconv"
)

func configureShellExecCmd(_ *exec.Cmd) {}

func killShellExecProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if pid := cmd.Process.Pid; pid > 0 {
		_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
	}
	_ = cmd.Process.Kill()
}

func buildShellExecCommand(command string) *exec.Cmd {
	return exec.Command("cmd.exe", "/C", command)
}
