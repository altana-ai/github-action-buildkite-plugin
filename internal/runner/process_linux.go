package runner

import "syscall"

// isolatedProcess uses its own group so a cancel reaches the action only through wait.
func isolatedProcess() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
}
