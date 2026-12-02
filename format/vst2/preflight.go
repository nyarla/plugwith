package vst2

import (
	"debug/elf"
	"fmt"
	"os"
	"runtime"
)

// pluginEntryPoint is the symbol the VST2 loader looks for on Linux.
const pluginEntryPoint = "VSTPluginMain"

// Preflight checks that path is something vst2.Open can load.
//
// pipelined.dev/audio/vst2 frees the string returned by dlerror, which
// corrupts the heap whenever dlopen or dlsym fails. Rejecting files that
// obviously are not VST2 plugins before they reach the loader keeps the
// most common failures from aborting the host. The check is best effort:
// on platforms other than Linux, and for plugin bundles, it does nothing.
func Preflight(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.IsDir() {
		// macOS plugin bundles are directories.
		return nil
	}
	if runtime.GOOS != "linux" {
		return nil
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
