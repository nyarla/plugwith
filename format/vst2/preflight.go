package vst2

import (
	"debug/elf"
	"fmt"
	"os"
	"runtime"

	vst2lib "github.com/nyarla/plugwith/lib/vst2"
)

// pluginEntryPoint is the symbol the VST2 loader looks for on Linux.
const pluginEntryPoint = "VSTPluginMain"

// Preflight checks that path is something vst2.Open can load. The actual load
// is performed by lib/vst2, which copies dlerror without freeing it and rejects
// directories on Linux. This ELF check remains as a cheap format probe for the
// mixed-format scanners and gives a precise error before the shared library is
// loaded.
//
// The platform check matches lib/vst2.Open: on any platform without a VST2
// loader this returns an error wrapping lib/vst2.ErrUnsupported instead of
// accepting a macOS bundle directory and failing later (X-29).
func Preflight(path string) error {
	if !platformSupported(runtime.GOOS) {
		return fmt.Errorf("not a VST2 plugin: %w", vst2lib.ErrUnsupported)
	}
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return fmt.Errorf("not a VST2 plugin: is a directory")
	}
	f, err := elf.Open(path)
	if err != nil {
		return fmt.Errorf("not a VST2 plugin: %w", err)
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
		if sym.Name == pluginEntryPoint {
			return nil
		}
	}
	return fmt.Errorf("missing %s entry point", pluginEntryPoint)
}

// platformSupported reports whether this build has a VST2 loader for goos.
// lib/vst2 has a loader only on Linux, and Preflight must not accept paths
// that Open will reject (X-29).
func platformSupported(goos string) bool { return goos == "linux" }
