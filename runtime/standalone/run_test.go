package standalone

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nyarla/plugwith/format"
	"github.com/nyarla/plugwith/format/clap"
	vst2host "github.com/nyarla/plugwith/format/vst2"
	vst3host "github.com/nyarla/plugwith/format/vst3"
	"github.com/nyarla/plugwith/host"
)

type fakeProbeResult struct {
	infos []pluginInfo
	err   error
}

type fakeProber map[string]fakeProbeResult

func (f fakeProber) probe(path string, _ options) ([]pluginInfo, error) {
	result := f[path]
	return result.infos, result.err
}

func testVST2Info(name string) pluginInfo {
	latency := uint32(12)
	return pluginInfo{
		Format: vst2Format,
		VST2: &vst2host.Info{
			Path:            "/fake/" + name + ".so",
			FileName:        name + ".so",
			PluginName:      name,
			Vendor:          "nyarla",
			CategoryName:    "Effect",
			Kind:            host.KindEffect,
			HeaderAvailable: true,
			Inputs:          2,
			Outputs:         2,
			NumParams:       2,
			NumPrograms:     1,
			LatencySamples:  &latency,
			Parameters:      []vst2host.Parameter{{Index: 0, Name: "Gain"}},
			Programs:        []string{"Init"},
			Capabilities:    []vst2host.Capability{{Name: "supportsDouble", Answer: 1}},
		},
	}
}

func testVST3Info(name string) pluginInfo {
	count := 2
	return pluginInfo{
		Format: vst3host.Format,
		VST3: &vst3host.Info{
			Path:       "/fake/" + name + ".vst3",
			FileName:   name + ".vst3",
			PluginName: name,
			Vendor:     "nyarla",
			Kind:       host.KindEffect,
			Inputs:     2,
			Outputs:    2,
			NumParams:  &count,
			Buses:      []vst3host.Bus{{MediaType: vst3host.BusMediaAudio, Direction: vst3host.BusDirectionInput, Channels: 2}},
			Parameters: []vst3host.Parameter{{Index: 0, ID: 1, Name: "Gain"}},
			Programs:   []string{"Init"},
			ProgramLists: []vst3host.ProgramList{
				{ID: 0, Name: "Programs", Count: 1, Programs: []string{"Init"}},
			},
			Details: vst3host.Details{SubCategories: []string{"Fx"}},
		},
	}
}

func testCLAPInfo(name string) pluginInfo {
	count := 2
	return pluginInfo{
		Format: clap.Format,
		CLAP: &clap.Info{
			Path:       "/fake/" + name + ".clap",
			FileName:   name + ".clap",
			PluginName: name,
			Vendor:     "nyarla",
			Kind:       host.KindEffect,
			NumParams:  &count,
			// The CLI / scan probes are descriptor-only (CL-09).
			DescriptorOnly: true,
			Details: clap.Details{
				ID:          "jp.nyarla." + name,
				CLAPVersion: "1.2.10",
				Description: "test plugin",
				URL:         "https://example.com",
				Features:    []string{"audio-effect"},
			},
		},
	}
}

func TestReorderArgs(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		in   []string
		want []string
	}{
		{"options first", []string{"-json", "x.so"}, []string{"-json", "x.so"}},
		{"options last", []string{"x.so", "-json"}, []string{"-json", "x.so"}},
		{"timeout value", []string{"x.so", "-timeout", "5s", "-debug"}, []string{"-timeout", "5s", "-debug", "x.so"}},
		{"end of options", []string{"x.so", "--", "-json"}, []string{"x.so", "--", "-json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reorderArgs(tc.in); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("reorderArgs(%v) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestRunInfoJSONIsAlwaysArray(t *testing.T) {
	t.Parallel()
	prober := fakeProber{"/plugin.so": {infos: []pluginInfo{testVST2Info("Gain")}}}
	var out, errOut bytes.Buffer
	if err := runInfoWith(prober.probe, []string{"-json", "/plugin.so"}, &out, &errOut); err != nil {
		t.Fatalf("runInfoWith: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(out.String()), "[") {
		t.Errorf("JSON output is not an array:\n%s", out.String())
	}
	var entries []map[string]any
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	if entries[0]["format"] != vst2Format {
		t.Errorf("format = %v, want %q", entries[0]["format"], vst2Format)
	}
}

func TestWriteReportJSONShortOmitsDetailLists(t *testing.T) {
	t.Parallel()
	entries := []reportEntry{
		{Path: "/gain.so", Info: testVST2Info("Gain")},
		{Path: "/gain.vst3", Info: testVST3Info("Gain3")},
		{Path: "/gain.clap", Info: testCLAPInfo("GainC")},
	}

	var full bytes.Buffer
	if err := writeReport(&full, entries, options{json: true}); err != nil {
		t.Fatalf("writeReport full: %v", err)
	}
	var fullEntries []map[string]any
	if err := json.Unmarshal(full.Bytes(), &fullEntries); err != nil {
		t.Fatalf("decode full JSON: %v", err)
	}
	if len(fullEntries) != 3 {
		t.Fatalf("full entries = %d, want 3", len(fullEntries))
	}
	fullInfos := map[string]map[string]any{}
	for _, entry := range fullEntries {
		info, ok := entry["info"].(map[string]any)
		if !ok {
			t.Fatalf("info is not an object: %v", entry["info"])
		}
		fullInfos[entry["path"].(string)] = info
	}
	if _, ok := fullInfos["/gain.so"]["parameters"]; !ok {
		t.Error("full VST2 JSON has no parameters")
	}
	if _, ok := fullInfos["/gain.vst3"]["buses"]; !ok {
		t.Error("full VST3 JSON has no buses")
	}
	details, _ := fullInfos["/gain.clap"]["details"].(map[string]any)
	if _, ok := details["features"]; !ok {
		t.Error("full CLAP JSON has no features")
	}

	var short bytes.Buffer
	if err := writeReport(&short, entries, options{json: true, short: true}); err != nil {
		t.Fatalf("writeReport short: %v", err)
	}
	var shortEntries []map[string]any
	if err := json.Unmarshal(short.Bytes(), &shortEntries); err != nil {
		t.Fatalf("decode short JSON: %v", err)
	}
	for _, entry := range shortEntries {
		info, _ := entry["info"].(map[string]any)
		for _, key := range []string{"parameters", "programs", "programLists", "capabilities", "buses"} {
			if _, ok := info[key]; ok {
				t.Errorf("short JSON entry %v still has %q", entry["path"], key)
			}
		}
		if details, ok := info["details"].(map[string]any); ok {
			for _, key := range []string{"description", "url", "manualURL", "supportURL", "features"} {
				if _, ok := details[key]; ok {
					t.Errorf("short CLAP JSON still has details.%q", key)
				}
			}
		}
	}
}

func TestWriteReportTextDoesNotStartWithBlankLine(t *testing.T) {
	t.Parallel()
	entries := []reportEntry{
		{Path: "/bad.so", Err: errors.New("boom")},
		{Path: "/one.so", Info: testVST2Info("One")},
		{Path: "/two.vst3", Info: testVST3Info("Two")},
	}
	var out bytes.Buffer
	if err := writeReport(&out, entries, options{short: true}); err != nil {
		t.Fatalf("writeReport: %v", err)
	}
	text := out.String()
	if strings.HasPrefix(text, "\n") {
		t.Errorf("text output starts with a blank line:\n%q", text)
	}
	if got := strings.Count(text, "\n\n"); got != 1 {
		t.Errorf("blank line separators = %d, want 1:\n%s", got, text)
	}
}

func TestRunInfoCountsPathsNotBundledInfos(t *testing.T) {
	t.Parallel()
	prober := fakeProber{
		"/bundle.clap":  {infos: []pluginInfo{testCLAPInfo("One"), testCLAPInfo("Two")}},
		"/missing.vst3": {err: errors.New("boom")},
	}
	var out, errOut bytes.Buffer
	err := runInfoWith(prober.probe, []string{"-json", "/bundle.clap", "/missing.vst3"}, &out, &errOut)
	if err == nil {
		t.Fatal("runInfoWith succeeded although one path failed")
	}
	if got, want := err.Error(), "1 of 2 plugins could not be inspected"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if !strings.Contains(errOut.String(), "plugwith: /missing.vst3: boom") {
		t.Errorf("stderr does not report the failing path: %q", errOut.String())
	}
	var entries []map[string]any
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if len(entries) != 3 {
		t.Errorf("entries = %d, want 2 bundled infos and 1 error", len(entries))
	}
}

func TestRunInfoPartialFailureIsInJSON(t *testing.T) {
	t.Parallel()
	prober := fakeProber{
		"/bundle.clap": {
			infos: []pluginInfo{testCLAPInfo("One")},
			err:   errors.New("broken descriptor"),
		},
	}
	var out, errOut bytes.Buffer
	err := runInfoWith(prober.probe, []string{"-json", "/bundle.clap"}, &out, &errOut)
	if err == nil {
		t.Fatal("runInfoWith succeeded although a bundled descriptor failed")
	}
	var entries []map[string]any
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want one info and one error", len(entries))
	}
	if _, ok := entries[0]["info"]; !ok {
		t.Errorf("first entry has no info: %v", entries[0])
	}
	if got := entries[1]["error"]; got != "broken descriptor" {
		t.Errorf("partial failure error = %v, want broken descriptor", got)
	}
	if errOut.Len() != 0 {
		t.Errorf("single-path info printed errors to stderr: %q", errOut.String())
	}
}

func TestDecodeProbeResponsesRejectsUnknownFormat(t *testing.T) {
	t.Parallel()
	_, err := decodeProbeResponses([]probeResponse{{
		Path:   "/unknown",
		Format: "Mystery",
		Info:   json.RawMessage(`{}`),
	}})
	if err == nil {
		t.Fatal("decodeProbeResponses accepted an unknown format")
	}
	if !strings.Contains(err.Error(), `unknown probe format "Mystery"`) {
		t.Errorf("error = %q, want an unknown format explanation", err)
	}
}

func TestWriteScanTableMixedFormats(t *testing.T) {
	t.Parallel()
	entries := []reportEntry{
		{Path: "/gain.so", Info: testVST2Info("Gain")},
		{Path: "/gain.vst3", Info: testVST3Info("Gain3")},
		{Path: "/gain.clap", Info: testCLAPInfo("GainC")},
		{Path: "/bad.so", Err: errors.New("boom")},
	}
	var out bytes.Buffer
	writeScanTable(&out, entries, false)
	text := out.String()
	for _, want := range []string{"Name", "Format", "Vendor", "VST2", "VST3", "CLAP", "/gain.so", "/gain.vst3", "/gain.clap", "audio-effect", "Fx"} {
		if !strings.Contains(text, want) {
			t.Errorf("scan table does not contain %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "/bad.so") {
		t.Errorf("scan table lists the failed candidate:\n%s", text)
	}

	var short bytes.Buffer
	writeScanTable(&short, entries, true)
	shortText := short.String()
	if !strings.Contains(shortText, "Format") || !strings.Contains(shortText, "/gain.clap") {
		t.Errorf("short scan table is missing its columns:\n%s", shortText)
	}
	if strings.Contains(shortText, "Vendor") || strings.Contains(shortText, "Programs") {
		t.Errorf("short scan table has long columns:\n%s", shortText)
	}
}

func TestRunScanContinuesAfterMissingRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	vst2Path := filepath.Join(root, "gain.so")
	clapPath := filepath.Join(root, "gain.clap")
	for _, path := range []string{vst2Path, clapPath} {
		if err := os.WriteFile(path, []byte("fixture"), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	missing := filepath.Join(root, "missing")
	prober := fakeProber{
		vst2Path: {infos: []pluginInfo{testVST2Info("Gain")}},
		clapPath: {infos: []pluginInfo{testCLAPInfo("GainC")}},
	}
	var out, errOut bytes.Buffer
	if err := runScanWith(format.DiscoverPlugins, prober.probe, []string{missing, root}, &out, &errOut); err != nil {
		t.Fatalf("runScanWith: %v", err)
	}
	for _, want := range []string{vst2Path, clapPath} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("scan output does not contain %q:\n%s", want, out.String())
		}
	}
	if !strings.Contains(errOut.String(), missing) {
		t.Errorf("stderr does not report the missing root: %q", errOut.String())
	}
}

func TestRunScanReportsAllFailures(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, "bad.so")
	if err := os.WriteFile(path, []byte("fixture"), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	prober := fakeProber{path: {err: errors.New("boom")}}
	var out, errOut bytes.Buffer
	err := runScanWith(format.DiscoverPlugins, prober.probe, []string{root}, &out, &errOut)
	if err == nil {
		t.Fatal("runScanWith succeeded although every candidate failed")
	}
	if got, want := err.Error(), "1 of 1 plugins could not be inspected"; got != want {
		t.Errorf("summary = %q, want %q", got, want)
	}
	if !strings.Contains(errOut.String(), path) {
		t.Errorf("stderr does not report the failed candidate: %q", errOut.String())
	}
}

func TestRunScanNoCandidates(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var out, errOut bytes.Buffer
	err := runScanWith(format.DiscoverPlugins, fakeProber{}.probe, []string{root}, &out, &errOut)
	if err == nil {
		t.Fatal("runScanWith succeeded without candidates")
	}
	if !strings.Contains(err.Error(), "no plugins found") {
		t.Errorf("error = %q, want no plugins found", err)
	}

	missing := filepath.Join(root, "missing")
	err = runScanWith(format.DiscoverPlugins, fakeProber{}.probe, []string{missing}, &out, &errOut)
	if err == nil {
		t.Fatal("runScanWith succeeded with only a missing root")
	}
	if !strings.Contains(err.Error(), "could not be scanned") {
		t.Errorf("error = %q, want a scan warning explanation", err)
	}
}

func TestRunScanPartialFailureIsReportedButDoesNotFail(t *testing.T) {
	t.Parallel()
	discover := func([]string) ([]string, []format.ScanWarning) {
		return []string{"/bundle.clap"}, nil
	}
	prober := fakeProber{
		"/bundle.clap": {
			infos: []pluginInfo{testCLAPInfo("One")},
			err:   errors.New("broken descriptor"),
		},
	}
	var out, errOut bytes.Buffer
	if err := runScanWith(discover, prober.probe, []string{"-json", "/plugins"}, &out, &errOut); err != nil {
		t.Fatalf("runScanWith failed for a partially successful bundle: %v", err)
	}
	if !strings.Contains(errOut.String(), "broken descriptor") {
		t.Errorf("stderr does not report the partial failure: %q", errOut.String())
	}
	var entries []map[string]any
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want one info and one error", len(entries))
	}
	if _, ok := entries[0]["info"]; !ok {
		t.Errorf("first entry has no info: %v", entries[0])
	}
	if got := entries[1]["error"]; got != "broken descriptor" {
		t.Errorf("partial failure error = %v, want broken descriptor", got)
	}
}

func TestRunScanAllFailuresJSON(t *testing.T) {
	t.Parallel()
	discover := func([]string) ([]string, []format.ScanWarning) {
		return []string{"/bad.so"}, nil
	}
	prober := fakeProber{"/bad.so": {err: errors.New("boom")}}
	var out, errOut bytes.Buffer
	err := runScanWith(discover, prober.probe, []string{"-json", "/plugins"}, &out, &errOut)
	if err == nil {
		t.Fatal("runScanWith succeeded although every candidate failed")
	}
	var entries []map[string]any
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want one error entry", len(entries))
	}
	if got := entries[0]["error"]; got != "boom" {
		t.Errorf("error entry = %v, want boom", got)
	}
}

func TestRunScanJSONShort(t *testing.T) {
	t.Parallel()
	discover := func([]string) ([]string, []format.ScanWarning) {
		return []string{"/gain.so"}, nil
	}
	prober := fakeProber{"/gain.so": {infos: []pluginInfo{testVST2Info("Gain")}}}
	var out, errOut bytes.Buffer
	if err := runScanWith(discover, prober.probe, []string{"-json", "-short", "/plugins"}, &out, &errOut); err != nil {
		t.Fatalf("runScanWith: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(out.String()), "[") {
		t.Errorf("JSON output is not an array:\n%s", out.String())
	}
	var entries []map[string]any
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatalf("decode JSON: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1", len(entries))
	}
	info, _ := entries[0]["info"].(map[string]any)
	if _, ok := info["parameters"]; ok {
		t.Error("short scan JSON still has parameters")
	}
	if entries[0]["format"] != vst2Format {
		t.Errorf("format = %v, want %q", entries[0]["format"], vst2Format)
	}
}

func TestWriteCLAPInfoDescriptorOnly(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	writeCLAPInfo(&out, testCLAPInfo("GainC").CLAP, false)
	if !strings.Contains(out.String(), "descriptor only") {
		t.Fatalf("CLAP info does not disclose the descriptor-only probe:\n%s", out.String())
	}

	out.Reset()
	opened := testCLAPInfo("GainC").CLAP
	opened.DescriptorOnly = false
	writeCLAPInfo(&out, opened, false)
	if strings.Contains(out.String(), "descriptor only") {
		t.Fatalf("opened CLAP info still reports a descriptor-only probe:\n%s", out.String())
	}
}
