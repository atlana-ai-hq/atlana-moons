//go:build !unix

package scripts

import "os/exec"

func setProcessGroup(*exec.Cmd) {}
