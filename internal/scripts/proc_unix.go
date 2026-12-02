//go:build unix

package scripts

import (
	"os/exec"
	"syscall"
)

// setProcessGroup starts the script in its own process group, so a timeout
// reaches every child it spawns.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
