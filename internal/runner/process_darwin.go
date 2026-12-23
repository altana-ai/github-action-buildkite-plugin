package runner

import "syscall"

func isolatedProcess() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}
