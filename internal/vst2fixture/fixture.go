// Package vst2fixture builds the native VST2 test fixtures into the shared
// fixture cache.
package vst2fixture

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nyarla/plugwith/internal/fixturecache"
)

// Spec describes one native VST2 fixture to compile.
type Spec struct {
	// Name is the output file name without the .so suffix.
	Name string
	// Source is a repository-relative C source path.
	Source string
	// Flags are extra compiler flags.
	Flags []string
	// Includes are repository-relative include directories.
	Includes []string
	// PostArgs are compiler arguments passed after the source file.
	PostArgs []string
}

// Compiler returns the C compiler that builds native VST2 fixtures.
func Compiler() (string, error) {
	return fixturecache.Compiler("CC", "cc")
}

// Build compiles one fixture into the shared cache.
func Build(spec Spec) (string, error) {
	name := spec.Name
	if name == "" || filepath.Base(name) != name || name == "." || name == ".." ||
		strings.HasSuffix(strings.ToLower(name), ".so") {
		return "", fmt.Errorf("invalid VST2 fixture name %q", spec.Name)
	}
	if spec.Source == "" {
		return "", fmt.Errorf("VST2 fixture %s has no source", spec.Name)
	}
	compiler, err := Compiler()
	if err != nil {
		return "", err
	}
	flags := []string{"-std=c11", "-shared", "-fPIC", "-O0"}
	flags = append(flags, spec.Flags...)
	includes := append([]string(nil), spec.Includes...)
	return fixturecache.Build(fixturecache.Spec{
		Name:     name + ".so",
		Compiler: compiler,
		Flags:    flags,
		Includes: includes,
		Sources:  []string{spec.Source},
		PostArgs: append([]string(nil), spec.PostArgs...),
	})
}

// Gain builds the shared format/vst2 gain fixture.
func Gain() (string, error) {
	return Build(Spec{Name: "gain", Source: filepath.Join("format", "vst2", "testdata", "gain.c")})
}

// Plugin builds the lib/vst2 plugin fixture.
func Plugin() (string, error) {
	return BuildVariant("plugin")
}

func pluginVariant(name string, flags ...string) Spec {
	flags = append([]string{"-DPW_VST2_FIXTURE_MIDI_ECHO=1"}, flags...)
	return Spec{
		Name:     name,
		Source:   filepath.Join("lib", "vst2", "testdata", "plugin.c"),
		Flags:    flags,
		Includes: []string{filepath.Join("lib", "vst2", "include")},
	}
}

var variants = map[string]Spec{
	"plugin": pluginVariant("plugin"),
	"plugin-asym-1in-2out": pluginVariant(
		"plugin-asym-1in-2out",
		"-DPW_VST2_FIXTURE_INPUTS=1",
		"-DPW_VST2_FIXTURE_OUTPUTS=2",
	),
	"plugin-asym-2in-1out": pluginVariant(
		"plugin-asym-2in-1out",
		"-DPW_VST2_FIXTURE_INPUTS=2",
		"-DPW_VST2_FIXTURE_OUTPUTS=1",
	),
	"plugin-asym-0in-2out": pluginVariant(
		"plugin-asym-0in-2out",
		"-DPW_VST2_FIXTURE_INPUTS=0",
		"-DPW_VST2_FIXTURE_OUTPUTS=2",
	),
	"plugin-asym-2in-0out": pluginVariant(
		"plugin-asym-2in-0out",
		"-DPW_VST2_FIXTURE_INPUTS=2",
		"-DPW_VST2_FIXTURE_OUTPUTS=0",
	),
	"plugin-param-step": pluginVariant(
		"plugin-param-step",
		"-DPW_VST2_FIXTURE_PARAM_STEP=1",
	),
	"plugin-midi-only": pluginVariant(
		"plugin-midi-only",
		"-DPW_VST2_FIXTURE_INPUTS=0",
		"-DPW_VST2_FIXTURE_OUTPUTS=0",
	),
}

// BuildVariant compiles or reuses a named shared VST2 fixture.
func BuildVariant(name string) (string, error) {
	spec, ok := variants[name]
	if !ok {
		return "", fmt.Errorf("unknown VST2 fixture %q", name)
	}
	spec.Flags = append([]string(nil), spec.Flags...)
	spec.Includes = append([]string(nil), spec.Includes...)
	return Build(spec)
}

// Names returns the sorted names of the shared VST2 fixtures.
func Names() []string {
	names := make([]string, 0, len(variants))
	for name := range variants {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Testdata builds a fixture from lib/vst2/testdata using the repository VST2
// header.
func Testdata(name string) (string, error) {
	return Build(Spec{
		Name:     name,
		Source:   filepath.Join("lib", "vst2", "testdata", name+".c"),
		Includes: []string{filepath.Join("lib", "vst2", "include")},
	})
}
