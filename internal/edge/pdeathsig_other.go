//go:build !linux

package edge

import "syscall"

// setPdeathsig is Linux only; other platforms rely on the manager
// always running the stop sequence.
func setPdeathsig(attr *syscall.SysProcAttr) {}
