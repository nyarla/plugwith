// Package vst3fixture builds the native VST3 test fixtures into the shared
// fixture cache. Raw VST3 modules use the .so suffix, matching the shared
// library extension used by the VST3 loader tests.
package vst3fixture

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nyarla/plugwith/internal/fixturecache"
)

// Spec describes one native VST3 fixture to compile.
type Spec struct {
	// Name is the output file name without the .so suffix.
	Name string
	// Source is a repository-relative C++ source path.
	Source string
	// Flags are extra compiler flags.
	Flags []string
	// Includes are additional repository-relative include directories.
	Includes []string
	// PostArgs are compiler arguments passed after the source file.
	PostArgs []string
}

// Compiler returns the C++ compiler that builds native VST3 fixtures.
func Compiler() (string, error) {
	return fixturecache.Compiler("CXX", "g++")
}

// Build compiles one fixture into the shared cache.
func Build(spec Spec) (string, error) {
	name := spec.Name
	if name == "" || filepath.Base(name) != name || name == "." || name == ".." ||
		strings.HasSuffix(strings.ToLower(name), ".vst3") ||
		strings.HasSuffix(strings.ToLower(name), ".so") {
		return "", fmt.Errorf("invalid VST3 fixture name %q", spec.Name)
	}
	if spec.Source == "" {
		return "", fmt.Errorf("VST3 fixture %s has no source", spec.Name)
	}
	compiler, err := Compiler()
	if err != nil {
		return "", err
	}
	flags := []string{"-std=c++17", "-shared", "-fPIC", "-O0"}
	flags = append(flags, spec.Flags...)
	includes := []string{filepath.Join("lib", "vst3", "include")}
	includes = append(includes, spec.Includes...)
	return fixturecache.Build(fixturecache.Spec{
		Name:     name + ".so",
		Compiler: compiler,
		Flags:    flags,
		Includes: includes,
		Sources:  []string{spec.Source},
		PostArgs: append([]string(nil), spec.PostArgs...),
	})
}

func variant(name, source string, flags ...string) Spec {
	return Spec{Name: name, Source: source, Flags: flags}
}

var variants = map[string]Spec{
	"gain": variant("gain", filepath.Join("lib", "vst3", "testdata", "gain.cpp")),
	"gain-multi": variant(
		"gain-multi",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_MULTI_CLASS=1",
	),
	"gain-multi-fail": variant(
		"gain-multi-fail",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_MULTI_CLASS=1",
		"-DPW_VST3_FIXTURE_FAIL_SECOND_CLASS=1",
	),
	"gain-longname": variant(
		"gain-longname",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_LONG_NAMES=1",
	),
	"gain-floatonly": variant(
		"gain-floatonly",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_FLOAT_ONLY=1",
	),
	"gain-nocontroller": variant(
		"gain-nocontroller",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_NO_CONTROLLER=1",
	),
	"gain-multibus": variant(
		"gain-multibus",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_MULTI_BUS=1",
	),
	"gain-asym-1in-2out": variant(
		"gain-asym-1in-2out",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_AUDIO_IN=1",
		"-DPW_VST3_FIXTURE_AUDIO_OUT=2",
	),
	"gain-asym-2in-1out": variant(
		"gain-asym-2in-1out",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_AUDIO_IN=2",
		"-DPW_VST3_FIXTURE_AUDIO_OUT=1",
	),
	"gain-asym-0in-2out": variant(
		"gain-asym-0in-2out",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_AUDIO_IN=0",
		"-DPW_VST3_FIXTURE_AUDIO_OUT=2",
	),
	"gain-asym-2in-0out": variant(
		"gain-asym-2in-0out",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_AUDIO_IN=2",
		"-DPW_VST3_FIXTURE_AUDIO_OUT=0",
	),
	"gain-param-step": variant(
		"gain-param-step",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_PARAM_STEP=1",
	),
	"gain-midi-only": variant(
		"gain-midi-only",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_AUDIO_IN=0",
		"-DPW_VST3_FIXTURE_AUDIO_OUT=0",
	),
	"gain-midi-cc": variant(
		"gain-midi-cc",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_MIDI_CC=1",
	),
	"gain-programchange": variant(
		"gain-programchange",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_PROGRAM_CHANGE=1",
	),
	"gain-programchange-empty": variant(
		"gain-programchange-empty",
		filepath.Join("lib", "vst3", "testdata", "gain.cpp"),
		"-DPW_VST3_FIXTURE_PROGRAM_CHANGE=1",
		"-DPW_VST3_FIXTURE_EMPTY_PROGRAM_LIST=1",
	),
	"badfactory": variant(
		"badfactory",
		filepath.Join("lib", "vst3", "testdata", "badfactory.cpp"),
	),
	"badentry": variant(
		"badentry",
		filepath.Join("lib", "vst3", "testdata", "badentry.cpp"),
	),
	"noentry": variant(
		"noentry",
		filepath.Join("lib", "vst3", "testdata", "noentry.cpp"),
	),
	"controlleronly": variant(
		"controlleronly",
		filepath.Join("lib", "vst3", "testdata", "controlleronly.cpp"),
	),
	"minimal": variant(
		"minimal",
		filepath.Join("format", "vst3", "testdata", "minimal.cpp"),
	),
	"minimal-traced": variant(
		"minimal-traced",
		filepath.Join("format", "vst3", "testdata", "minimal.cpp"),
		"-DPW_VST3_THREAD_TRACE=1",
	),
}

// BuildVariant compiles or reuses a named shared VST3 fixture.
func BuildVariant(name string) (string, error) {
	spec, ok := variants[name]
	if !ok {
		return "", fmt.Errorf("unknown VST3 fixture %q", name)
	}
	spec.Flags = append([]string(nil), spec.Flags...)
	spec.Includes = append([]string(nil), spec.Includes...)
	spec.PostArgs = append([]string(nil), spec.PostArgs...)
	return Build(spec)
}

// Names returns the sorted names of the shared VST3 fixtures.
func Names() []string {
	names := make([]string, 0, len(variants))
	for name := range variants {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
