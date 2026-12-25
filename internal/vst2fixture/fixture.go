// Package vst2fixture builds the native VST2 test fixtures into the shared
// fixture cache.
package vst2fixture

import (
	"fmt"
	"path/filepath"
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
	return Build(Spec{
		Name:     "plugin",
		Source:   filepath.Join("lib", "vst2", "testdata", "plugin.c"),
		Includes: []string{filepath.Join("lib", "vst2", "include")},
	})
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
