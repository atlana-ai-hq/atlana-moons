//go:build !unix

package claudecli

import "os/exec"

// Windows has no process groups in the Unix sense; the MVP only kills the CLI
// itself (Windows is built but not tested, see the tech spec's boundaries).
func setProcessGroup(*exec.Cmd) {}

func terminate(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func kill(cmd *exec.Cmd) { terminate(cmd) }
