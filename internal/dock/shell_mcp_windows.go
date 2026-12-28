//go:build windows

package dock

import "os/exec"

func configureShellExecCmd(_ *exec.Cmd) {}

func killShellExecProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}

func buildShellExecCommand(command string) *exec.Cmd {
	return exec.Command("cmd.exe", "/C", command)
}
