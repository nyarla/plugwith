package clap

import (
	core "github.com/nyarla/plugwith/lib/clap"
)

// Preflight checks that path is something the CLAP loader can open.
//
// The check runs before dlopen so that an obvious mismatch is reported
// clearly and the loader is never asked to resolve a file that is not a
// CLAP plugin. macOS bundles are directories and are not supported.
func Preflight(path string) error {
	return core.Preflight(path)
}
