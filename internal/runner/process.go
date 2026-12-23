package runner

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

func (r *Runner) execute(ctx context.Context, script string, env []string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	stdout, stderr := &lineWriter{handle: r.output.handle}, &lineWriter{handle: r.output.handle}
	cmd := exec.Command(r.Node, script)
	cmd.Dir, cmd.Env = r.Workspace, env
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.SysProcAttr = isolatedProcess()
	// A child process the action left running can hold the pipes open after Node exits.
	cmd.WaitDelay = 5 * time.Second

	started, finished := make(chan error, 1), make(chan error, 1)
	go func() {
		// The parent-death signal fires when the starting thread exits, not the process.
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		err := cmd.Start()
		started <- err
		if err == nil {
			finished <- cmd.Wait()
		}
	}()
	if err := <-started; err != nil {
		return fmt.Errorf("starting Node: %w", err)
	}

	err := r.wait(ctx, cmd.Process.Pid, finished)
	stdout.flush()
	stderr.flush()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return fmt.Errorf("the action failed: %s", exit)
	case errors.Is(err, exec.ErrWaitDelay):
		return nil
	}
	return err
}

// These are the waits GitHub's runner uses after each signal.
const (
	maxInterruptWait = 7500 * time.Millisecond
	maxTerminateWait = 2500 * time.Millisecond
)

// wait escalates like GitHub's runner, but faster when Buildkite's cancel timeout is short.
func (r *Runner) wait(ctx context.Context, pid int, finished <-chan error) error {
	select {
	case err := <-finished:
		return err
	case <-ctx.Done():
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		for _, step := range []struct {
			signal syscall.Signal
			wait   time.Duration
		}{{syscall.SIGINT, min(maxInterruptWait, r.CancelTimeout*3/10)}, {syscall.SIGTERM, min(maxTerminateWait, r.CancelTimeout/10)}} {
			_ = syscall.Kill(-pid, step.signal)
			select {
			case err := <-finished:
				return err
			case <-time.After(step.wait):
			}
		}
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	return <-finished
}
