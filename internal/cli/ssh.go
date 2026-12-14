package cli

// US-33: the user's own ssh starts `moons task-run` on a worker.

import (
	"context"
	"os/exec"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
)

// sshDial runs `ssh -T -o BatchMode=yes -- <host> moons task-run`: no
// password prompt, no agent forwarding, nothing on argv but the command.
// The connection outlives ctx, the request that started the task.
func (a *App) sshDial(_ context.Context, host string) (*task.Pipe, error) {
	if !moonspec.ValidWorkerName(host) {
		return nil, &task.Error{Code: task.CodeUnknownWorker, Message: "invalid worker " + host}
	}
	command := exec.Command
	if a.Env.Command != nil {
		command = a.Env.Command
	}
	cmd := command("ssh", "-T", "-o", "BatchMode=yes", "-o", "ForwardAgent=no", "--", host, "moons", "task-run")
	cmd.Stderr = nil
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	var once sync.Once
	return &task.Pipe{In: in, Out: out, Close: func() {
		once.Do(func() {
			_ = in.Close()
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		})
	}}, nil
}
