package vst2

import (
	"debug/elf"
	"fmt"
	"os"
	"runtime"
)

// pluginEntryPoint is the symbol the VST2 loader looks for on Linux.
const pluginEntryPoint = "VSTPluginMain"

// Preflight checks that path is something vst2.Open can load. The actual load
// is performed by lib/vst2, which copies dlerror without freeing it and rejects
// directories on Linux. This ELF check remains as a cheap format probe for the
// mixed-format scanners and gives a precise error before the shared library is
// loaded.
func Preflight(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if st.IsDir() {
		if runtime.GOOS == "linux" {
			return fmt.Errorf("not a VST2 plugin: is a directory")
		}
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
