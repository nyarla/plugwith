package clap

import (
	"debug/elf"
	"fmt"
	"os"
	"runtime"
)

// Preflight checks that path is something the CLAP loader can open on this
// platform. It runs before dlopen so an obvious mismatch is reported as a CLAP
// error instead of a generic loader failure.
//
// On Linux a CLAP plugin is a regular ELF shared object exporting the
// clap_entry symbol. The macOS .clap bundle (a directory) and Windows .clap
// DLL are not supported by this build. The platform check matches
// openModuleEntry: every non-Linux path is ErrUnsupported, not a path that
// passes Preflight and fails later in Open (X-29).
func Preflight(path string) error {
	if !platformSupported(runtime.GOOS) {
		return &Error{Path: path, Op: "preflight", Message: "unsupported platform", Kind: ErrUnsupported}
	}
	if path == "" {
		return &Error{Op: "preflight", Message: "empty path", Kind: ErrNotCLAP}
	}
	st, err := os.Stat(path)
	if err != nil {
		return &Error{Path: path, Op: "preflight", Message: err.Error(), Kind: err}
	}
	if st.IsDir() {
		return &Error{
			Path:    path,
			Op:      "preflight",
			Message: "CLAP bundles and directories are not supported (expected a Linux .clap shared library)",
			Kind:    ErrNotCLAP,
		}
	}
	if !st.Mode().IsRegular() {
		return &Error{Path: path, Op: "preflight", Message: "not a regular file", Kind: ErrNotCLAP}
	}

	f, err := elf.Open(path)
	if err != nil {
		return &Error{Path: path, Op: "preflight", Message: "not an ELF shared library: " + err.Error(), Kind: ErrNotCLAP}
	}
	defer f.Close()
	if f.Type != elf.ET_DYN {
		return &Error{Path: path, Op: "preflight", Message: fmt.Sprintf("not a shared library: %s", f.Type), Kind: ErrNotCLAP}
	}
	syms, err := f.DynamicSymbols()
	if err != nil {
		return &Error{Path: path, Op: "preflight", Message: "no dynamic symbols: " + err.Error(), Kind: ErrNotCLAP}
	}
	for _, sym := range syms {
		if sym.Name == EntrySymbol {
			return nil
		}
	}
	return &Error{Path: path, Op: "preflight", Message: "missing " + EntrySymbol + " entry point", Kind: ErrNotCLAP}
}

// platformSupported reports whether this build has a CLAP loader for goos.
// The loader is shared by Preflight and openModuleEntry so both report the
// same platform support.
func platformSupported(goos string) bool { return goos == "linux" }

// LooksLikeCLAP reports whether path passes Preflight. It is a convenience for
// scanners; Preflight should be used when the reason matters.
func LooksLikeCLAP(path string) bool {
	return Preflight(path) == nil
}
