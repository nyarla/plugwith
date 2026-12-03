package vst3

import (
	"debug/elf"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// entrySymbol is the symbol every VST3 module exports.
const entrySymbol = "GetPluginFactory"

// ModulePath returns the shared library that backs the VST3 bundle at path.
// A VST3 plugin is a directory (Foo.vst3) containing
// Contents/<machine>-linux/Foo.so; passing the shared library directly is
// accepted as well.
func ModulePath(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return path, nil
	}

	contents := filepath.Join(path, "Contents")
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	candidates := []string{
		filepath.Join(contents, machineName()+"-linux", stem+".so"),
	}
	if matches, err := filepath.Glob(filepath.Join(contents, "*-linux", stem+".so")); err == nil {
		candidates = append(candidates, matches...)
	}
	if matches, err := filepath.Glob(filepath.Join(contents, "*-linux", "*.so")); err == nil {
		candidates = append(candidates, matches...)
	}
	for _, candidate := range candidates {
		if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("%s: no VST3 module under Contents/*-linux", path)
}

// LooksLikeVST3 reports whether path appears to be a VST3 plugin. It is used
// by the CLI to tell VST3 from VST2 when the extension alone is not enough
// (a VST3 module inside a bundle is an ordinary .so).
func LooksLikeVST3(path string) bool {
	if strings.EqualFold(filepath.Ext(path), ".vst3") {
		return true
	}
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return true
	}
	modulePath, err := ModulePath(path)
	if err != nil {
		return false
	}
	return hasEntryPoint(modulePath)
}

func hasEntryPoint(path string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	f, err := elf.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	symbols, err := f.DynamicSymbols()
	if err != nil {
		return false
	}
	for _, symbol := range symbols {
		if symbol.Name == entrySymbol {
			return true
		}
	}
	return false
}

// Preflight checks that path is something the VST3 shim can load.
//
// The check runs before dlopen so that an obvious mismatch is reported
// clearly and the loader is never asked to resolve a file that is not a
// VST3 plugin.
func Preflight(path string) error {
	modulePath, err := ModulePath(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(modulePath)
	if err != nil {
		return err
	}
	if st.IsDir() {
		return fmt.Errorf("not a VST3 module: %s is a directory", modulePath)
	}
	if runtime.GOOS != "linux" {
		return nil
	}
	f, err := elf.Open(modulePath)
	if err != nil {
		return fmt.Errorf("not a VST3 plugin: %w", err)
	}
	defer f.Close()
	if f.Type != elf.ET_DYN {
		return fmt.Errorf("not a shared library: %s", f.Type)
	}
	symbols, err := f.DynamicSymbols()
	if err != nil {
		return fmt.Errorf("no dynamic symbols: %w", err)
	}
	for _, symbol := range symbols {
		if symbol.Name == entrySymbol {
			return nil
		}
	}
	return fmt.Errorf("missing %s entry point", entrySymbol)
}

func machineName() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x86_64"
	case "arm64":
		return "aarch64"
	case "386":
		return "i386"
	case "arm":
		return "armv7l"
	default:
		return runtime.GOARCH
	}
}
