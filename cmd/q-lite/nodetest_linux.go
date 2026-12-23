//go:build linux

package main

import (
	"os/exec"
	"runtime"
	"syscall"
)

// endWithParent makes sure that rpcd cannot leave a core behind by ending this
// program early. The kernel watches the thread, so keep the one that starts it.
func endWithParent(c *exec.Cmd) {
	runtime.LockOSThread()
	c.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}
