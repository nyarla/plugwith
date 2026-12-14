package vst3

import (
	"debug/elf"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// entrySymbol is the symbol every VST3 module exports.
const entrySymbol = "GetPluginFactory"

// ModulePath returns the absolute path of the shared library that backs the
// VST3 bundle at path. A VST3 plugin is a directory (Foo.vst3) containing
// Contents/<machine>-linux/Foo.so; passing the shared library directly is
// accepted as well.
//
// The returned path is absolute so that the C++ module cache uses one key for
// a module regardless of how the caller spelled it.
func ModulePath(path string) (string, error) {
	if path == "" {
		return "", &Error{Op: "stat", Message: "empty path", Kind: ErrNotVST3}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", &Error{Path: path, Op: "abs", Message: err.Error()}
	}
	st, err := os.Stat(abs)
	if err != nil {
		return "", &Error{Path: abs, Op: "stat", Message: err.Error()}
	}
	if !st.IsDir() {
		return abs, nil
	}

	contents := filepath.Join(abs, "Contents")
	entries, err := os.ReadDir(contents)
	if err != nil {
		return "", &Error{
			Path:    abs,
			Op:      "resolve",
			Message: "no VST3 module under Contents/*-linux",
			Kind:    ErrNotVST3,
		}
	}

	stem := strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs))
	preferredArch := machineName() + "-linux"
	var archDirs []string
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasSuffix(entry.Name(), "-linux") {
			continue
		}
		archDirs = append(archDirs, entry.Name())
	}
	sort.Slice(archDirs, func(i, j int) bool {
		if archDirs[i] == preferredArch {
			return true
		}
		if archDirs[j] == preferredArch {
			return false
		}
		return archDirs[i] < archDirs[j]
	})

	for _, arch := range archDirs {
		dir := filepath.Join(contents, arch)
		files, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		var names []string
		for _, file := range files {
			if !file.IsDir() && strings.HasSuffix(file.Name(), ".so") {
				names = append(names, file.Name())
			}
		}
		sort.Strings(names)
		// Prefer the module named after the bundle, then fall back to the
		// first .so in the architecture directory.
		for _, candidate := range names {
			if candidate == stem+".so" {
				return filepath.Join(dir, candidate), nil
			}
		}
		for _, candidate := range names {
			return filepath.Join(dir, candidate), nil
		}
	}
	return "", &Error{
		Path:    abs,
		Op:      "resolve",
		Message: "no VST3 module under Contents/*-linux",
		Kind:    ErrNotVST3,
	}
}

// LooksLikeVST3 reports whether path appears to be a VST3 plugin. It is more
// conservative than ModulePath: a directory is accepted when it has the .vst3
// extension or actually contains a loadable module with the GetPluginFactory
// entry point, not merely because it is a directory.
func LooksLikeVST3(path string) bool {
	if path == "" {
		return false
	}
	if strings.EqualFold(filepath.Ext(path), ".vst3") {
		return true
	}
	modulePath, err := ModulePath(path)
	if err != nil {
		return false
	}
	if runtime.GOOS != "linux" {
		return strings.EqualFold(filepath.Ext(path), ".so") ||
			strings.EqualFold(filepath.Ext(path), ".dll")
	}
	return hasEntryPoint(modulePath)
}

func hasEntryPoint(path string) bool {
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

// Preflight checks that path is something the VST3 shim can load. The check
// runs before dlopen so that an obvious mismatch is reported clearly and the
// loader is never asked to resolve a file that is not a VST3 plugin.
//
// The platform check runs first and matches Open: on platforms without a VST3
// loader it returns ErrUnsupported without trying to resolve a bundle (X-29).
func Preflight(path string) error {
	if runtimeUnsupported() {
		return &Error{
			Path:    path,
			Op:      "preflight",
			Message: "unsupported platform",
			Kind:    ErrUnsupported,
		}
	}
	modulePath, err := ModulePath(path)
	if err != nil {
		return err
	}
	st, err := os.Stat(modulePath)
	if err != nil {
		return &Error{Path: modulePath, Op: "stat", Message: err.Error()}
	}
	if st.IsDir() {
		return &Error{
			Path:    modulePath,
			Op:      "preflight",
			Message: "module path is a directory",
			Kind:    ErrNotVST3,
		}
	}
	f, err := elf.Open(modulePath)
	if err != nil {
		return &Error{
			Path:    modulePath,
			Op:      "preflight",
			Message: "cannot read ELF module: " + err.Error(),
			Kind:    ErrNotVST3,
		}
	}
	defer f.Close()
	if f.Type != elf.ET_DYN {
		return &Error{
			Path:    modulePath,
			Op:      "preflight",
			Message: fmt.Sprintf("not a shared library: %s", f.Type),
			Kind:    ErrNotVST3,
		}
	}
	symbols, err := f.DynamicSymbols()
	if err != nil {
		return &Error{
			Path:    modulePath,
			Op:      "preflight",
			Message: "no dynamic symbols: " + err.Error(),
			Kind:    ErrNotVST3,
		}
	}
	for _, symbol := range symbols {
		if symbol.Name == entrySymbol {
			return nil
		}
	}
	return &Error{
		Path:    modulePath,
		Op:      "preflight",
		Message: "missing " + entrySymbol + " entry point",
		Kind:    ErrNotVST3,
	}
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

// IsUnsupported reports whether err means that the platform cannot load VST3
// modules.
func IsUnsupported(err error) bool {
	return errors.Is(err, ErrUnsupported)
}
