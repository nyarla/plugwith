package clap

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	core "github.com/nyarla/plugwith/lib/clap"
)

const coreCLAPImport = "github.com/nyarla/plugwith/lib/clap"

// TestFormatCLAPUsesLocalLibrary guards the migration from the local C shim
// to lib/clap. format/clap may not talk to C directly anymore, and its
// production files must go through the local CLAP library.
func TestFormatCLAPUsesLocalLibrary(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}

	var production []string
	coreImports := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		production = append(production, name)

		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(source), "#cgo") {
			t.Errorf("%s still contains a cgo directive", name)
		}

		file, err := parser.ParseFile(token.NewFileSet(), name, source, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, spec := range file.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatalf("%s: invalid import %s", name, spec.Path.Value)
			}
			switch imported {
			case "C":
				t.Errorf("%s imports C; CLAP calls must go through lib/clap", name)
			case coreCLAPImport:
				coreImports++
			}
		}
	}
	if len(production) == 0 {
		t.Fatal("found no production files")
	}
	if coreImports == 0 {
		t.Fatalf("no production file imports %s", coreCLAPImport)
	}

	for _, name := range []string{"shim.c", "shim.h"} {
		if _, err := os.Stat(name); err == nil {
			t.Errorf("%s must not exist; lib/clap owns the C bridge", name)
		} else if !os.IsNotExist(err) {
			t.Fatalf("stat %s: %v", name, err)
		}
	}
	for _, pattern := range []string{"*.c", "*.h", "*.cpp", "*.cc"} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		if len(matches) > 0 {
			t.Errorf("format/clap contains C sources: %v", matches)
		}
	}
}

// TestCLAPHeadersAreOnlyInLib guards the single source of truth for the
// vendored CLAP headers. The top-level include/clap copy was merged into
// lib/clap/include; recreating it would make the two copies drift.
func TestCLAPHeadersAreOnlyInLib(t *testing.T) {
	t.Parallel()
	topLevel := filepath.Join("..", "..", "include", "clap")
	if _, err := os.Stat(topLevel); err == nil {
		t.Fatalf("%s still exists; CLAP headers must live in lib/clap/include", topLevel)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat %s: %v", topLevel, err)
	}
	license := filepath.Join("..", "..", "lib", "clap", "include", "clap", "LICENSE")
	if _, err := os.Stat(license); err != nil {
		t.Fatalf("CLAP headers are missing from lib/clap/include: %v", err)
	}
}

// TestFixturesComeFromLibCLAP keeps the adapter tests from acquiring a second
// set of native fixtures. The C sources are owned by lib/clap/testdata.
func TestFixturesComeFromLibCLAP(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("testdata"); err == nil {
		t.Fatal("format/clap/testdata must not exist; use lib/clap/testdata")
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	fixtures := filepath.Join("..", "..", "lib", "clap", "testdata", "gain.c")
	if _, err := os.Stat(fixtures); err != nil {
		t.Fatalf("lib/clap fixture is missing: %v", err)
	}
}

// TestAliases makes the compile-time contract explicit: callers can exchange
// these values with lib/clap without conversion.
func TestAliases(t *testing.T) {
	t.Parallel()
	var version Version = core.Version{Major: 1, Minor: 2, Revision: 10}
	if version.String() != "1.2.10" {
		t.Errorf("Version = %s", version)
	}
	var port AudioPort = core.AudioPort{ID: 1, ChannelCount: 2, Name: "Input"}
	if port.ChannelCount != 2 {
		t.Errorf("AudioPort = %+v", port)
	}
	var note NotePort = core.NotePort{ID: 2, Name: "Notes"}
	if note.ID != 2 {
		t.Errorf("NotePort = %+v", note)
	}
	var param ParamInfo = core.Parameter{ID: 3, Name: "Gain"}
	if param.ID != 3 {
		t.Errorf("ParamInfo = %+v", param)
	}
	var requests Requests
	if !requests.Empty() {
		t.Errorf("zero Requests = %+v", requests)
	}
	var clear ParameterClear = core.ParameterClear{ID: 1, Flags: core.ParamClearAll}
	if clear.ID != 1 || clear.Flags != core.ParamClearAll {
		t.Errorf("ParameterClear = %+v", clear)
	}
	var gui GUIRequests = core.GUIRequests{Resize: true, Width: 320, Height: 240}
	if !gui.Resize || gui.Width != 320 {
		t.Errorf("GUIRequests = %+v", gui)
	}
	if Format != "CLAP" {
		t.Errorf("Format = %q", Format)
	}
	if core.EntrySymbol != "clap_entry" {
		t.Errorf("core.EntrySymbol = %q", core.EntrySymbol)
	}
	if GUIApiX11 != core.GUIApiX11 {
		t.Errorf("GUIApiX11 = %q", GUIApiX11)
	}
	if NoteDialectMIDI != core.NoteDialectMIDI || ParamIsBypass != core.ParamIsBypass {
		t.Error("CLAP constants do not match lib/clap")
	}
}

// TestNoUnexpectedCImport walks all files, including tests, and makes sure no
// test reintroduces cgo behind the migration guard.
func TestNoUnexpectedCImport(t *testing.T) {
	t.Parallel()
	err := filepath.WalkDir(".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range file.Imports {
			if spec.Path.Value == `"C"` {
				t.Errorf("%s imports C", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
