//go:build !linux

package pluginhost

// currentThreadID is not available on this platform. Returning 0 disables the
// inline path for nested main-thread calls; wrappers and the plugins they host
// are currently supported on Linux only.
func currentThreadID() int {
	return 0
}
