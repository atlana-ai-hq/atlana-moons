//go:build !unix

package cliproc

import (
	"os"
	"os/exec"
)

// Windows has no process groups in the Unix sense; the MVP only kills the CLI itself.
func setProcessGroup(*exec.Cmd) {}

func terminate(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func kill(cmd *exec.Cmd) { terminate(cmd) }

func checkOwner(os.FileInfo) error { return nil }
