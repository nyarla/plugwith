//go:build linux

package pluginhost

import "syscall"

// currentThreadID returns the kernel thread id of the calling OS thread. The
// value is only used to recognise the executor's own thread for nested calls.
func currentThreadID() int {
	return syscall.Gettid()
}
