package vst3

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	core "github.com/nyarla/plugwith/lib/vst3"
)

const coreVST3Import = "github.com/nyarla/plugwith/lib/vst3"

// TestFormatVST3UsesLocalLibrary guards the migration from the local C++ shim
// to lib/vst3. format/vst3 may not talk to C or C++ directly anymore, and its
// production files must go through the local VST3 library.
func TestFormatVST3UsesLocalLibrary(t *testing.T) {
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

		path := filepath.Join(".", name)
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(source), "#cgo") {
			t.Errorf("%s still contains a cgo directive", name)
		}

		file, err := parser.ParseFile(token.NewFileSet(), path, source, parser.ImportsOnly)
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
				t.Errorf("%s imports C; VST3 calls must go through lib/vst3", name)
			case coreVST3Import:
				coreImports++
			}
		}
	}
	if len(production) == 0 {
		t.Fatal("found no production files")
	}
	if coreImports == 0 {
		t.Fatalf("no production file imports %s", coreVST3Import)
	}

	// The native bridge now lives in lib/vst3 only. Keep the format package
	// free of a second copy.
	for _, name := range []string{"shim.cpp", "shim.h", "shim.c"} {
		if _, err := os.Stat(name); err == nil {
			t.Errorf("%s must not exist; lib/vst3 owns the C++ bridge", name)
		}
	}
	topLevelCpp, err := filepath.Glob("*.cpp")
	if err != nil {
		t.Fatal(err)
	}
	if len(topLevelCpp) > 0 {
		t.Errorf("format/vst3 contains C++ sources: %v", topLevelCpp)
	}
}

// TestMIDIEventIsCoreAlias makes the compile-time contract explicit: callers
// such as runtime/jack and runtime/pluginhost exchange format/vst3.MIDIEvent
// values with lib/vst3 without conversions.
// TestVST3HeadersAreOnlyInLib guards the single source of truth for the
// vendored VST3 interface headers. The top-level include/vst3 copy was merged
// into lib/vst3/include; recreating it would make the two copies drift.
func TestVST3HeadersAreOnlyInLib(t *testing.T) {
	t.Parallel()
	topLevel := filepath.Join("..", "..", "include", "vst3")
	if _, err := os.Stat(topLevel); err == nil {
		t.Fatalf("%s still exists; VST3 headers must live in lib/vst3/include", topLevel)
	} else if !os.IsNotExist(err) {
		t.Fatalf("stat %s: %v", topLevel, err)
	}
	license := filepath.Join("..", "..", "lib", "vst3", "include", "LICENSE")
	if _, err := os.Stat(license); err != nil {
		t.Fatalf("VST3 headers are missing from lib/vst3/include: %v", err)
	}
}

func TestMIDIEventIsCoreAlias(t *testing.T) {
	t.Parallel()
	event := MIDIEvent{Frame: 3, Data: []byte{0x90, 60, 100}}
	var coreEvent core.MIDIEvent = event
	if coreEvent.Frame != 3 || len(coreEvent.Data) != 3 {
		t.Fatalf("core event = %+v", coreEvent)
	}
	var back MIDIEvent = coreEvent
	if back.Frame != event.Frame || len(back.Data) != len(event.Data) {
		t.Fatalf("round-trip = %+v", back)
	}
}
