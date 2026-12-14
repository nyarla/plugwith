// Package vst3 implements the host side of the VST3 interface on top of the
// local lib/vst3 package.
//
// lib/vst3 owns the C++ bridge to the VST3 SDK interfaces, the module cache,
// the audio instance lifecycle and the X11 editor plumbing. This package keeps
// the vocabulary the rest of plugwith uses (Info, Parameter, ProgramList) and
// adds the CLI and wrapper oriented fields that lib/vst3 intentionally does
// not carry, such as plain parameter values, display strings and flag names.
//
// Nothing in this package talks to C++ directly anymore: format/vst3 no longer
// has a shim.cpp or a C++ build requirement of its own, and every VST3 call is
// delegated to lib/vst3.
//
// # Threading
//
// The methods of Instance serialize their calls with a mutex, but a VST3
// plugin still expects creation, activation, processing and editor operations
// on the threads its documentation permits. Callers that process audio on a
// realtime thread must keep the main-thread calls (Open, Activate,
// CreateView) on their main thread and pass parameters only while no Process
// call is running. ProcessFloat and ProcessDouble also take this mutex, so a
// realtime caller should expect contention with main-thread editor,
// parameter and restart-flag calls.
//
// # Lifetime
//
// Probe closes the module before it returns unless KeepModuleLoaded or
// KeepProbeAlive is set. Instance.Close is idempotent and every method after
// Close returns zero values or an ErrClosed error.
package vst3

import (
	"errors"
	"fmt"
	"runtime"
	"sync"

	core "github.com/nyarla/plugwith/lib/vst3"
)

// Format is the format name used by the CLI and the JSON output.
const Format = core.Format

// Options controls how a VST3 plugin is probed.
type Options struct {
	// Debug enables the shim's progress logging. The C++ side writes its
	// lines to stderr; this callback also receives the high-level operations
	// performed by lib/vst3.
	Debug func(string)
	// KeepModuleLoaded leaves the shared module mapped after the probe.
	// This is intended for short-lived probe processes and for hosts that
	// keep plugins loaded until they exit. Some VST3 plugins crash in
	// ModuleExit or dlclose while their helper threads are still running.
	KeepModuleLoaded bool
	// KeepLoaded is the format-independent alias for KeepModuleLoaded. It is
	// the common lifecycle option shared with VST2 and CLAP (X-22).
	KeepLoaded bool
	// KeepProbeAlive skips terminating and releasing the probed component
	// and controller. It implies KeepModuleLoaded. It is intended for
	// short-lived probe processes where plugins may leave helper threads
	// behind.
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
	// VST3 calls plugins from the main thread. Pinning the probe to one OS
	// thread keeps plugins that assert on the thread happy.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Keeping the probed objects alive requires the module to stay mapped;
	// otherwise the objects and their helper threads would outlive their
	// code. lib/vst3 also keeps the module mapped while an instance lives,
	// but asking for it explicitly makes the intent clear.
	keepLoaded := opts.KeepModuleLoaded || opts.KeepLoaded || opts.KeepProbeAlive
	module, err := core.Open(path, core.Options{
		Debug:            opts.Debug,
		KeepModuleLoaded: keepLoaded,
	})
	if err != nil {
		return nil, err
	}
	modulePath := module.ModulePath()

	audio := module.AudioClasses()
	if len(audio) == 0 {
		_ = module.Close()
		return nil, fmt.Errorf("%s: module exposes no usable audio module classes", path)
	}

	infos := make([]Info, 0, len(audio))
	var failures []error
	var kept []*core.Instance
	for _, class := range audio {
		inst, err := module.Open(class.UniqueID, core.OpenOptions{
			Debug:            opts.Debug,
			KeepModuleLoaded: keepLoaded,
		})
		if err != nil {
			failures = append(failures, err)
			continue
		}
		infos = append(infos, describeInfo(inst))
		if opts.KeepProbeAlive {
			kept = append(kept, inst)
			continue
		}
		_ = inst.Close()
	}

	if opts.KeepProbeAlive && len(kept) > 0 {
		// Probe results must not be used after returning, but the probed
		// plugin objects intentionally outlive this call. Keep both the
		// instances and the module reachable so the module cache cannot drop
		// them.
		retainProbe(module, kept)
	} else {
		_ = module.Close()
	}

	if len(infos) == 0 {
		if len(failures) == 0 {
			return nil, fmt.Errorf("%s: no audio module class could be opened", path)
		}
		return nil, fmt.Errorf("%s: %w", modulePath, errors.Join(failures...))
	}
	return infos, nil
}

// retainedProbe keeps probe objects that the caller asked to keep alive. A
// probe process is short-lived by design, so the memory is intentionally
// released only when the process exits.
var retainedProbe struct {
	mu        sync.Mutex
	modules   []*core.Module
	instances []*core.Instance
}

func retainProbe(module *core.Module, instances []*core.Instance) {
	retainedProbe.mu.Lock()
	defer retainedProbe.mu.Unlock()
	retainedProbe.modules = append(retainedProbe.modules, module)
	retainedProbe.instances = append(retainedProbe.instances, instances...)
}

// describeInfo reads the full description of an open instance and converts it
// into the CLI oriented Info shape. The instance is still open, so parameter
// plain values and display strings can be queried.
func describeInfo(inst *core.Instance) Info {
	described := inst.Describe()
	params := parametersFromCore(inst, described.Parameters)
	lists, programs := programListsFromCore(described.ProgramLists)
	return probeInfoFromCore(described, params, lists, programs)
}
