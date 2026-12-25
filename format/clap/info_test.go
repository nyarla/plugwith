package clap

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/nyarla/plugwith/host"
	core "github.com/nyarla/plugwith/lib/clap"
)

func TestInfoFromCoreDescriptor(t *testing.T) {
	t.Parallel()
	features := []string{"instrument", "synthesizer"}
	info := infoFromCore(core.Info{
		Path:        "/plugins/synth.clap",
		FileName:    "synth.clap",
		Format:      "CLAP",
		ID:          "jp.nyarla.synth",
		Name:        "Synth",
		Vendor:      "nyarla",
		URL:         "https://example.com/synth",
		ManualURL:   "https://example.com/synth/manual",
		SupportURL:  "https://example.com/synth/support",
		Version:     "1.2.3",
		Description: "a test instrument",
		CLAPVersion: core.Version{Major: 1, Minor: 2, Revision: 10},
		Features:    features,
		Kind:        core.KindInstrument,
	})

	if info.Path != "/plugins/synth.clap" || info.FileName != "synth.clap" {
		t.Errorf("path = %q / %q", info.Path, info.FileName)
	}
	if info.Format != "CLAP" {
		t.Errorf("Format = %q", info.Format)
	}
	if info.PluginName != "Synth" || info.Vendor != "nyarla" || info.Version != "1.2.3" {
		t.Errorf("identity = %+v", info)
	}
	if info.ProductName != "" {
		t.Errorf("ProductName = %q, want empty", info.ProductName)
	}
	if info.Kind != host.KindInstrument {
		t.Errorf("Kind = %q", info.Kind)
	}
	if info.HasEditor {
		t.Error("descriptor-only info reports an editor")
	}
	if !info.DescriptorOnly {
		t.Error("descriptor-only info does not say it came from the descriptor")
	}
	if info.Inputs != nil || info.Outputs != nil ||
		info.MIDIInputChannels != nil || info.MIDIOutputChannels != nil ||
		info.NumParams != nil || info.NumPrograms != nil {
		t.Errorf("descriptor-only info has capability pointers: %+v", info)
	}

	details := info.Details
	if details.ID != "jp.nyarla.synth" {
		t.Errorf("Details.ID = %q", details.ID)
	}
	if details.Description != "a test instrument" {
		t.Errorf("Details.Description = %q", details.Description)
	}
	if details.URL != "https://example.com/synth" ||
		details.ManualURL != "https://example.com/synth/manual" ||
		details.SupportURL != "https://example.com/synth/support" {
		t.Errorf("Details URLs = %+v", details)
	}
	if details.CLAPVersion != "1.2.10" {
		t.Errorf("Details.CLAPVersion = %q", details.CLAPVersion)
	}
	if !reflect.DeepEqual(details.Features, features) {
		t.Errorf("Details.Features = %v", details.Features)
	}

	// Features belong to the adapter, not to the lib/clap snapshot.
	features[0] = "mutated"
	if info.Details.Features[0] != "instrument" {
		t.Errorf("infoFromCore shares the core feature slice: %v", info.Details.Features)
	}
	info.Details.Features[1] = "changed"
	if features[1] != "synthesizer" {
		t.Errorf("Details.Features shares storage with the core slice: %v", features)
	}
}

func TestInfoKindMapping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		kind core.Kind
		want host.Kind
	}{
		{core.KindInstrument, host.KindInstrument},
		{core.KindEffect, host.KindEffect},
		{core.KindAnalysis, host.KindAnalysis},
		{core.KindMastering, host.KindMastering},
		{core.KindUnknown, host.KindUnknown},
		{core.Kind("something-else"), host.KindUnknown},
	}
	for _, test := range tests {
		if got := hostKindOf(test.kind); got != test.want {
			t.Errorf("hostKindOf(%q) = %q, want %q", test.kind, got, test.want)
		}
	}
}

func TestInfoFromInstanceFillsCapabilities(t *testing.T) {
	t.Parallel()
	info := infoFromInstance(core.Info{
		Path:               "/plugins/gain.clap",
		FileName:           "gain.clap",
		Format:             "CLAP",
		ID:                 "jp.nyarla.gain",
		Name:               "Gain",
		Vendor:             "nyarla",
		Version:            "1.0.0",
		CLAPVersion:        core.Version{Major: 1, Minor: 2, Revision: 10},
		Kind:               core.KindEffect,
		Inputs:             2,
		Outputs:            4,
		MIDIInputChannels:  1,
		MIDIOutputChannels: 3,
		HasGUI:             true,
		HasEditor:          true,
	}, 10)

	if info.Inputs == nil || *info.Inputs != 2 {
		t.Errorf("Inputs = %v", info.Inputs)
	}
	if info.Outputs == nil || *info.Outputs != 4 {
		t.Errorf("Outputs = %v", info.Outputs)
	}
	if info.MIDIInputChannels == nil || *info.MIDIInputChannels != 1 {
		t.Errorf("MIDIInputChannels = %v", info.MIDIInputChannels)
	}
	if info.MIDIOutputChannels == nil || *info.MIDIOutputChannels != 3 {
		t.Errorf("MIDIOutputChannels = %v", info.MIDIOutputChannels)
	}
	if info.NumParams == nil || *info.NumParams != 10 {
		t.Errorf("NumParams = %v", info.NumParams)
	}
	if info.DescriptorOnly {
		t.Error("an opened instance is still marked descriptor-only")
	}
	if info.NumPrograms != nil {
		t.Errorf("NumPrograms = %v, want nil", *info.NumPrograms)
	}
	if !info.HasGUI {
		t.Error("HasGUI = false")
	}
	// HasEditor needs the live instance's windowing API support, so
	// infoFromInstance alone must not claim it.
	if info.HasEditor {
		t.Error("infoFromInstance set HasEditor without checking the windowing API")
	}
	if info.Kind != host.KindEffect {
		t.Errorf("Kind = %q", info.Kind)
	}
}

func TestInfoJSONShapeDescriptorOnly(t *testing.T) {
	t.Parallel()
	info := infoFromCore(core.Info{
		Path:        "/plugins/gain.clap",
		FileName:    "gain.clap",
		Format:      "CLAP",
		ID:          "jp.nyarla.gain",
		Name:        "Gain",
		Vendor:      "nyarla",
		Version:     "1.0.0",
		CLAPVersion: core.Version{Major: 1, Minor: 2, Revision: 10},
		Features:    []string{"audio-effect", "stereo"},
		Kind:        core.KindEffect,
	})
	data, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{
		"path", "fileName", "format", "pluginName", "productName", "vendor",
		"version", "kind", "hasGUI", "hasEditor", "descriptorOnly", "details",
	} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("JSON is missing %q: %s", key, data)
		}
	}
	for _, key := range []string{
		"inputs", "outputs", "midiInputChannels", "midiOutputChannels",
		"numParams", "numPrograms",
	} {
		if _, ok := decoded[key]; ok {
			t.Errorf("JSON contains unknown capability %q: %s", key, data)
		}
	}
	details, ok := decoded["details"].(map[string]any)
	if !ok {
		t.Fatalf("details = %T", decoded["details"])
	}
	if details["id"] != "jp.nyarla.gain" || details["clapVersion"] != "1.2.10" {
		t.Errorf("details = %v", details)
	}
	if decoded["format"] != "CLAP" || decoded["kind"] != "effect" {
		t.Errorf("format/kind = %v/%v", decoded["format"], decoded["kind"])
	}
	if decoded["descriptorOnly"] != true {
		t.Errorf("descriptorOnly = %v, want true", decoded["descriptorOnly"])
	}
}

func TestInfoJSONShapeOpened(t *testing.T) {
	t.Parallel()
	info := infoFromInstance(core.Info{
		Path:               "/plugins/gain.clap",
		FileName:           "gain.clap",
		Format:             "CLAP",
		ID:                 "jp.nyarla.gain",
		Name:               "Gain",
		CLAPVersion:        core.Version{Major: 1, Minor: 2, Revision: 10},
		Inputs:             2,
		Outputs:            2,
		MIDIInputChannels:  1,
		MIDIOutputChannels: 0,
		HasGUI:             true,
		HasEditor:          true,
	}, 10)
	// Open / RefreshInfo fill the X11 capability after the conversion.
	info.HasEditor = true
	data, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded["inputs"] != float64(2) || decoded["outputs"] != float64(2) {
		t.Errorf("I/O JSON = %v/%v", decoded["inputs"], decoded["outputs"])
	}
	if decoded["midiInputChannels"] != float64(1) {
		t.Errorf("midiInputChannels = %v", decoded["midiInputChannels"])
	}
	if decoded["midiOutputChannels"] != float64(0) {
		t.Errorf("midiOutputChannels = %v", decoded["midiOutputChannels"])
	}
	if _, ok := decoded["descriptorOnly"]; ok {
		t.Errorf("opened Info JSON still has descriptorOnly: %s", data)
	}
	if decoded["numParams"] != float64(10) {
		t.Errorf("numParams = %v", decoded["numParams"])
	}
	if decoded["hasGUI"] != true || decoded["hasEditor"] != true {
		t.Errorf("hasGUI/hasEditor = %v/%v", decoded["hasGUI"], decoded["hasEditor"])
	}
}

func TestInfoJSONRoundTrip(t *testing.T) {
	t.Parallel()
	inputs, outputs, midiIn, midiOut, numParams, numPrograms := 2, 2, 1, 1, 10, 0
	want := Info{
		Path:               "/plugins/gain.clap",
		FileName:           "gain.clap",
		Format:             Format,
		PluginName:         "Gain",
		ProductName:        "Gain",
		Vendor:             "nyarla",
		Version:            "1.0.0",
		Kind:               host.KindEffect,
		Inputs:             &inputs,
		Outputs:            &outputs,
		MIDIInputChannels:  &midiIn,
		MIDIOutputChannels: &midiOut,
		NumParams:          &numParams,
		NumPrograms:        &numPrograms,
		HasGUI:             true,
		HasEditor:          true,
		Details: Details{
			ID:          "jp.nyarla.gain",
			Description: "gain",
			URL:         "https://example.com",
			ManualURL:   "https://example.com/manual",
			SupportURL:  "https://example.com/support",
			Features:    []string{"audio-effect"},
			CLAPVersion: "1.2.10",
		},
	}
	data, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Info
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip = %#v\nwant %#v", got, want)
	}
}
