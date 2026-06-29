//go:build windows

package web

import "os/exec"

func configurePreviewProcess(_ *exec.Cmd) {}

func stopPreviewProcess(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
