// Package clapfixture builds the native CLAP test fixtures owned by
// lib/clap/testdata for repository tests.
package clapfixture

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Spec describes one native CLAP fixture to compile.
type Spec struct {
	// Name is the output file name without the .clap suffix.
	Name string
	// Source is the C source name in lib/clap/testdata, with or without .c.
	Source string
	// Flags are extra compiler flags passed before the source file.
	Flags []string
}

// Compiler returns the C compiler that builds native CLAP fixtures. The CC
// environment variable overrides the default "cc".
func Compiler() (string, error) {
	cc := os.Getenv("CC")
	if cc == "" {
		cc = "cc"
	}
	path, err := exec.LookPath(cc)
	if err != nil {
		return "", fmt.Errorf("C compiler %q not available: %w", cc, err)
	}
	return path, nil
}

// Build compiles one fixture from lib/clap/testdata into dir and returns the
// output .clap path. The repository's vendored CLAP headers are used.
func Build(dir string, spec Spec) (string, error) {
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("native CLAP fixtures are not available on %s", runtime.GOOS)
	}
	name := spec.Name
	if name == "" || filepath.Base(name) != name || name == "." || name == ".." {
		return "", fmt.Errorf("invalid fixture name %q", spec.Name)
	}
	sourceName := spec.Source
	if !strings.HasSuffix(sourceName, ".c") {
		sourceName += ".c"
	}
	if spec.Source == "" || filepath.Base(sourceName) != sourceName || sourceName == ".c" {
		return "", fmt.Errorf("invalid fixture source %q", spec.Source)
	}
	root, err := repoRoot()
	if err != nil {
		return "", err
	}
	compiler, err := Compiler()
	if err != nil {
		return "", err
	}
	if dir == "" {
		return "", errors.New("fixture output directory is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create fixture directory: %w", err)
	}

	include := filepath.Join(root, "lib", "clap", "include")
	source := filepath.Join(root, "lib", "clap", "testdata", sourceName)
	output := filepath.Join(dir, name+".clap")
	args := []string{
		"-std=c11", "-shared", "-fPIC", "-O0",
		"-Wall", "-Wextra", "-Werror",
		"-I", include,
		"-o", output,
	}
	args = append(args, spec.Flags...)
	args = append(args, source, "-lm")
	cmd := exec.Command(compiler, args...)
	if combined, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("build %s: %w\n%s", name, err, combined)
	}
	return output, nil
}

// BuildAll compiles every fixture in specs into dir.
func BuildAll(dir string, specs []Spec) error {
	for _, spec := range specs {
		if _, err := Build(dir, spec); err != nil {
			return err
		}
	}
	return nil
}

func repoRoot() (string, error) {
	if _, file, _, ok := runtime.Caller(0); ok && filepath.IsAbs(file) {
		root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if isRepoRoot(root) {
			return root, nil
		}
	}
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("locate repository root: %w", err)
	}
	for {
		if isRepoRoot(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", errors.New("cannot locate repository root for CLAP fixtures")
}

func isRepoRoot(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "lib", "clap", "include", "clap", "clap.h")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "lib", "clap", "testdata", "gain.c")); err != nil {
		return false
	}
	return true
}
