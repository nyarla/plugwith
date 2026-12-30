// Package clapfixture builds the native CLAP test fixtures owned by
// lib/clap/testdata into the shared fixture cache.
package clapfixture

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/nyarla/plugwith/internal/fixturecache"
)

// Spec describes one native CLAP fixture to compile.
type Spec struct {
	// Name is the output file name without the .clap suffix.
	Name string
	// Source is the C source name in lib/clap/testdata, with or without .c.
	Source string
	// Flags are extra compiler flags passed after the canonical CLAP flags.
	Flags []string
}

// Compiler returns the C compiler that builds native CLAP fixtures. The CC
// environment variable overrides the default "cc".
func Compiler() (string, error) {
	return fixturecache.Compiler("CC", "cc")
}

// Build compiles one fixture into the shared cache and returns the output
// .clap path. The repository's vendored CLAP headers are used.
func Build(spec Spec) (string, error) {
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("native CLAP fixtures are not available on %s", runtime.GOOS)
	}
	name := spec.Name
	if name == "" || filepath.Base(name) != name || name == "." || name == ".." ||
		strings.HasSuffix(strings.ToLower(name), ".clap") {
		return "", fmt.Errorf("invalid fixture name %q", spec.Name)
	}
	sourceName := spec.Source
	if !strings.HasSuffix(sourceName, ".c") {
		sourceName += ".c"
	}
	if spec.Source == "" || filepath.Base(sourceName) != sourceName || sourceName == ".c" {
		return "", fmt.Errorf("invalid fixture source %q", spec.Source)
	}
	compiler, err := Compiler()
	if err != nil {
		return "", err
	}
	flags := []string{
		"-std=c11", "-shared", "-fPIC", "-O0",
		"-Wall", "-Wextra", "-Werror",
	}
	flags = append(flags, spec.Flags...)
	return fixturecache.Build(fixturecache.Spec{
		Name:     name + ".clap",
		Compiler: compiler,
		Flags:    flags,
		Includes: []string{"lib/clap/include"},
		Sources:  []string{filepath.Join("lib", "clap", "testdata", sourceName)},
		PostArgs: []string{"-lm"},
	})
}

// BuildAll compiles every fixture in specs into the shared cache and returns
// their paths keyed by Spec.Name.
func BuildAll(specs []Spec) (map[string]string, error) {
	paths := make(map[string]string, len(specs))
	for _, spec := range specs {
		path, err := Build(spec)
		if err != nil {
			return nil, err
		}
		paths[spec.Name] = path
	}
	return paths, nil
}

// TracedSpec returns the gain fixture compiled with the CLAP thread trace
// enabled plus any extra flags.
func TracedSpec(extraFlags ...string) Spec {
	flags := []string{"-DPWCLAP_THREAD_TRACE=1"}
	flags = append(flags, extraFlags...)
	return Spec{Name: "gain-traced", Source: "gain", Flags: flags}
}

func variant(name, source string, flags ...string) Spec {
	return Spec{Name: name, Source: source, Flags: flags}
}

var variants = []Spec{
	variant("gain", "gain"),
	variant("gain-bundled", "gain", "-DPWCLAP_BUNDLED=1"),
	variant("gain-bundled-fail", "gain", "-DPWCLAP_BUNDLED=1", "-DPWCLAP_FAIL_SECOND=1"),
	variant("gain-bundled-broken", "gain", "-DPWCLAP_BUNDLED=1", "-DPWCLAP_BAD_SECOND_DESCRIPTOR=1"),
	variant("gain-multi", "gain", "-DPWCLAP_MULTI_PORT=1"),
	variant("gain-asym-1in-2out", "gain", "-DPWCLAP_AUDIO_IN_CHANNELS=1", "-DPWCLAP_AUDIO_OUT_CHANNELS=2"),
	variant("gain-asym-2in-1out", "gain", "-DPWCLAP_AUDIO_IN_CHANNELS=2", "-DPWCLAP_AUDIO_OUT_CHANNELS=1"),
	variant("gain-asym-0in-2out", "gain", "-DPWCLAP_AUDIO_IN_CHANNELS=0", "-DPWCLAP_AUDIO_OUT_CHANNELS=2"),
	variant("gain-asym-2in-0out", "gain", "-DPWCLAP_AUDIO_IN_CHANNELS=2", "-DPWCLAP_AUDIO_OUT_CHANNELS=0"),
	variant("gain-param-step", "gain", "-DPWCLAP_PARAM_STEP=1"),
	variant("gain-noaudio", "gain", "-DPWCLAP_NO_AUDIO=1"),
	// gain-midi-only is an explicit alias kept as a separate cache entry so
	// per-fixture test maps can look it up by that name.
	variant("gain-midi-only", "gain", "-DPWCLAP_NO_AUDIO=1"),
	variant("gain-noparams", "gain", "-DPWCLAP_NO_PARAMS=1"),
	variant("gain-nostate", "gain", "-DPWCLAP_NO_STATE=1"),
	variant("gain-nogui", "gain", "-DPWCLAP_NO_GUI=1"),
	variant("gain-waylandgui", "gain", `-DPWCLAP_GUI_API="wayland"`),
	variant("gain-no64", "gain", "-DPWCLAP_NO_64=1"),
	variant("gain-partial64", "gain", "-DPWCLAP_PARTIAL_64=1"),
	variant("gain-notimer", "gain", "-DPWCLAP_NO_TIMER=1"),
	variant("gain-badinit", "gain", "-DPWCLAP_BAD_INIT=1"),
	variant("gain-badentry", "gain", "-DPWCLAP_BAD_ENTRY=1"),
	variant("gain-statefail", "gain", "-DPWCLAP_STATE_FAIL=1"),
	variant("gain-guifail", "gain", "-DPWCLAP_GUI_SHOW_FAIL=1"),
	variant("gain-guifloat", "gain", "-DPWCLAP_GUI_PREFER_FLOATING=1"),
	variant("gain-guiclosed", "gain", "-DPWCLAP_GUI_CLOSED_ON_HIDE=1"),
	variant("gain-guidestroyed", "gain", "-DPWCLAP_GUI_CLOSED_ON_HIDE=1", "-DPWCLAP_GUI_CLOSED_DESTROYED=1"),
	variant("gain-process-error", "gain", "-DPWCLAP_RETURN_STATUS=0"),
	variant("gain-process-notquiet", "gain", "-DPWCLAP_RETURN_STATUS=2"),
	variant("gain-process-tail", "gain", "-DPWCLAP_RETURN_STATUS=3"),
	variant("gain-process-sleep", "gain", "-DPWCLAP_RETURN_STATUS=4"),
	variant("gain-clapnotes", "gain", "-DPWCLAP_NOTE_DIALECT_CLAP_ONLY=1", "-DPWCLAP_NOTE_ECHO_CLAP_ONLY=1"),
	variant("gain-longnames", "gain", "-DPWCLAP_LONG_NAMES=1"),
	variant("gain-entrytrack", "gain", "-DPWCLAP_ENTRY_TRACE=1"),
	variant("gain-entrytrack-keep", "gain", "-DPWCLAP_ENTRY_TRACE=1"),
	variant("gain-entrytrack-badinit", "gain", "-DPWCLAP_ENTRY_TRACE=1", "-DPWCLAP_BAD_INIT=1"),
	variant("gain-process-error-after", "gain", "-DPWCLAP_PROCESS_ERROR_AFTER=1"),
	variant("badfactory", "badfactory"),
	variant("nullcreate", "nullcreate"),
	variant("noentry", "noentry"),
}

// BuildVariant compiles or reuses a named shared CLAP fixture.
func BuildVariant(name string) (string, error) {
	for _, spec := range variants {
		if spec.Name == name {
			spec.Flags = append([]string(nil), spec.Flags...)
			return Build(spec)
		}
	}
	return "", fmt.Errorf("unknown CLAP fixture %q", name)
}

// Names returns the names of the shared CLAP fixtures in declaration order.
func Names() []string {
	names := make([]string, 0, len(variants))
	for _, spec := range variants {
		names = append(names, spec.Name)
	}
	return names
}

// Variants returns every shared CLAP fixture definition used by the library
// and adapter tests.
func Variants() []Spec {
	result := make([]Spec, len(variants))
	for index, spec := range variants {
		result[index] = Spec{
			Name:   spec.Name,
			Source: spec.Source,
			Flags:  append([]string(nil), spec.Flags...),
		}
	}
	return result
}
