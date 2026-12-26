//go:build linux

package edge

import "syscall"

// setPdeathsig asks the kernel to terminate the child when the manager
// dies, so no orphan nginx survives a crash.
func setPdeathsig(attr *syscall.SysProcAttr) {
	attr.Pdeathsig = syscall.SIGTERM
}
