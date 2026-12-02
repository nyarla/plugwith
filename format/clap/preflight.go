package clap

import (
	"debug/elf"
	"fmt"
	"os"
	"runtime"
)

// entrySymbol is the symbol every CLAP shared library exports.
const entrySymbol = "clap_entry"

// Preflight checks that path is something the CLAP loader can open.
//
// The check runs before dlopen so that an obvious mismatch is reported
// clearly and the loader is never asked to resolve a file that is not a
// CLAP plugin. dlerror is not touched, because format/vst2/preflight.go documents
// a heap corruption bug in the existing VST2 loader when it frees the
// error string; this package avoids the same trap.
//
// macOS bundles are directories and are not supported yet. On platforms
// other than Linux the check only verifies that the path exists.
func Preflight(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return fmt.Errorf("CLAP bundles are not supported yet: %s", path)
	}
	if runtime.GOOS != "linux" {
		return nil
	}
	f, err := elf.Open(path)
	if err != nil {
		return fmt.Errorf("not a CLAP plugin: %w", err)
	}
	defer f.Close()
	if f.Type != elf.ET_DYN {
		return fmt.Errorf("not a shared library: %s", f.Type)
	}
	syms, err := f.DynamicSymbols()
	if err != nil {
		return fmt.Errorf("no dynamic symbols: %w", err)
	}
	for _, sym := range syms {
		if sym.Name == entrySymbol {
			return nil
		}
	}
	return fmt.Errorf("missing %s entry point", entrySymbol)
}
