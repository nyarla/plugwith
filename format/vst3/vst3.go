// Package vst3 implements the host side of the VST3 interface.
//
// The VST3 interfaces are C++ classes, so this package uses a small C++
// shim (shim.cpp) built with cgo and exposes plugin information, audio
// processing and the IPlugView editor lifecycle as Go types. The Linux
// IRunLoop required by VSTGUI and DPF based editors is provided through the
// same shim; gui/x11 owns the actual window.
//
// The VST3 interface headers are vendored under include/vst3 (MIT, see
// include/vst3/LICENSE) and reached through the C++ shim. Nothing of the SDK
// is linked: the host only needs the pure interface headers.
package vst3

/*
#cgo CXXFLAGS: -std=c++17 -I${SRCDIR}/../../include/vst3
#cgo LDFLAGS: -lstdc++ -ldl

#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"
)

// Format is the format name used by the CLI and the JSON output.
const Format = "VST3"

// Options controls how a VST3 plugin is probed.
type Options struct {
	// Debug prints the shim's progress to stderr. It is meant for
	// troubleshooting misbehaving plugins.
	Debug func(string)
	// KeepModuleLoaded leaves the shared module mapped after the probe.
	// This is intended for short-lived probe processes and for hosts that
	// keep plugins loaded until they exit. Some VST3 plugins crash in
	// ModuleExit or dlclose while their helper threads are still running.
	KeepModuleLoaded bool
	// KeepProbeAlive skips terminating and releasing the probed component,
	// controller and connection points. It implies KeepModuleLoaded. It is
	// intended for short-lived probe processes where plugins may leave
	// helper threads behind.
	KeepProbeAlive bool
}

// Probe loads the VST3 bundle or module at path and returns the audio module
// classes it provides. A shell or a multi-plugin module can contain more than
// one, so Probe returns one Info per class rather than one per file.
func Probe(path string) ([]Info, error) {
	return ProbeWith(path, Options{})
}

// ProbeWith is Probe with explicit options.
func ProbeWith(path string, opts Options) ([]Info, error) {
	modulePath, err := ModulePath(path)
	if err != nil {
		return nil, err
	}
	if err := Preflight(path); err != nil {
		return nil, err
	}

	// VST3 calls plugins from the main thread and the shim creates the
	// component on the calling goroutine. Pinning it to one OS thread keeps
	// plugins that assert on the thread happy.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	debug := 0
	if opts.Debug != nil {
		debug = 1
	}
	keepAlive := 0
	if opts.KeepProbeAlive {
		keepAlive = 1
	}
	keepLoaded := 0
	// Keeping the probed objects alive requires the module to stay mapped;
	// otherwise the objects and their helper threads would outlive their
	// code.
	if opts.KeepModuleLoaded || opts.KeepProbeAlive {
		keepLoaded = 1
	}
	wire, err := probeModule(modulePath, debug, keepLoaded, keepAlive)
	if err != nil {
		return nil, err
	}

	infos := make([]Info, 0, len(wire))
	for _, w := range wire {
		infos = append(infos, w.info(path, modulePath))
	}
	if len(infos) == 0 {
		return nil, errors.New("module exposes no usable audio module classes")
	}
	return infos, nil
}

func probeModule(path string, debug, keepLoaded, keepAlive int) ([]wireInfo, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	var outJSON, outErr *C.char
	ok := C.pw_vst3_probe(cpath, C.int(debug), C.int(keepLoaded), C.int(keepAlive), &outJSON, &outErr)
	defer C.free(unsafe.Pointer(outJSON))
	defer C.free(unsafe.Pointer(outErr))

	if ok == 0 {
		if outErr != nil {
			return nil, errors.New(C.GoString(outErr))
		}
		return nil, errors.New("VST3 probe failed")
	}
	if outJSON == nil {
		return nil, errors.New("VST3 probe returned no output")
	}

	var wire []wireInfo
	if err := json.Unmarshal([]byte(C.GoString(outJSON)), &wire); err != nil {
		return nil, fmt.Errorf("invalid VST3 probe result: %w", err)
	}
	return wire, nil
}

// wireInfo is the JSON representation produced by shim.cpp. It exists only to
// keep the C++ side independent of the Go field names.
type wireInfo struct {
	PluginName    string `json:"pluginName"`
	Vendor        string `json:"vendor"`
	Version       string `json:"version"`
	SDKVersion    string `json:"sdkVersion"`
	Category      string `json:"category"`
	SubCategories string `json:"subCategories"`
	UniqueID      string `json:"uniqueID"`
	ClassFlags    uint32 `json:"classFlags"`

	Inputs             int `json:"inputs"`
	Outputs            int `json:"outputs"`
	MIDIInputChannels  int `json:"midiInputChannels"`
	MIDIOutputChannels int `json:"midiOutputChannels"`

	NumParams   *int `json:"numParams"`
	NumPrograms *int `json:"numPrograms"`

	FloatProcessing  bool    `json:"floatProcessing"`
	DoubleProcessing bool    `json:"doubleProcessing"`
	LatencySamples   *uint32 `json:"latencySamples"`
	TailSamples      *uint32 `json:"tailSamples"`
	HasEditor        bool    `json:"hasEditor"`

	Parameters   []wireParameter   `json:"parameters"`
	ProgramLists []wireProgramList `json:"programLists"`
}

type wireParameter struct {
	Index        int     `json:"index"`
	ID           uint32  `json:"id"`
	Name         string  `json:"name"`
	ShortName    string  `json:"shortName"`
	Unit         string  `json:"unit"`
	Value        float64 `json:"value"`
	Plain        float64 `json:"plain"`
	Display      string  `json:"display"`
	StepCount    int32   `json:"stepCount"`
	DefaultValue float64 `json:"defaultValue"`
	Flags        int32   `json:"flags"`
}

type wireProgramList struct {
	ID       int32    `json:"id"`
	Name     string   `json:"name"`
	Count    int      `json:"count"`
	Programs []string `json:"programs"`
}

func (w wireInfo) info(path, modulePath string) Info {
	subCategories := splitSubCategories(w.SubCategories)
	info := Info{
		Path:               path,
		FileName:           filepath.Base(path),
		Format:             Format,
		PluginName:         w.PluginName,
		Vendor:             w.Vendor,
		Version:            w.Version,
		Kind:               kindOf(subCategories),
		UniqueID:           w.UniqueID,
		Inputs:             w.Inputs,
		Outputs:            w.Outputs,
		MIDIInputChannels:  w.MIDIInputChannels,
		MIDIOutputChannels: w.MIDIOutputChannels,
		NumParams:          w.NumParams,
		NumPrograms:        w.NumPrograms,
		FloatProcessing:    w.FloatProcessing,
		DoubleProcessing:   w.DoubleProcessing,
		LatencySamples:     w.LatencySamples,
		TailSamples:        w.TailSamples,
		HasEditor:          w.HasEditor,
		Details: Details{
			SDKVersion:     w.SDKVersion,
			Category:       w.Category,
			SubCategories:  subCategories,
			ClassFlags:     w.ClassFlags,
			ClassFlagNames: classFlagNames(w.ClassFlags),
			ModulePath:     modulePath,
		},
	}

	for _, p := range w.Parameters {
		info.Parameters = append(info.Parameters, Parameter{
			Index:        p.Index,
			ID:           p.ID,
			Name:         p.Name,
			ShortName:    p.ShortName,
			Unit:         p.Unit,
			Value:        p.Value,
			Plain:        p.Plain,
			Display:      p.Display,
			StepCount:    p.StepCount,
			DefaultValue: p.DefaultValue,
			Flags:        p.Flags,
			FlagNames:    parameterFlagNames(p.Flags),
		})
	}

	for _, list := range w.ProgramLists {
		info.ProgramLists = append(info.ProgramLists, ProgramList{
			ID:       list.ID,
			Name:     list.Name,
			Count:    list.Count,
			Programs: list.Programs,
		})
		info.Programs = append(info.Programs, list.Programs...)
	}
	return info
}

func splitSubCategories(value string) []string {
	if value == "" {
		return nil
	}
	parts := strings.Split(value, "|")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
