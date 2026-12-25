package vst2plugin

import (
	"log"
	"unsafe"

	"github.com/nyarla/plugwith/internal/ascii"
	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

type hosted = pluginhost.Hosted
type Description = pluginhost.Description
type ParamInfo = pluginhost.ParamInfo
type MIDIEvent = pluginhost.MIDIEvent

// openOptions is the VST2 wrapper's view of the shared inner-plugin options.
type openOptions struct {
	sampleRate float64
	blockSize  int
	debug      func(string)
}

func (o openOptions) pluginOptions(outer *Plugin) pluginhost.OpenOptions {
	opts := pluginhost.OpenOptions{
		SampleRate: o.sampleRate,
		BlockSize:  o.blockSize,
		Debug:      o.debug,
		// The wrapper runs until the host unloads it. Keep the inner
		// library mapped so a plugin that leaves helper threads behind
		// cannot crash while it is unloaded, matching the VST3 wrapper's
		// inner-host policy (X-22).
		KeepLoaded: true,
	}
	if outer != nil {
		switch logger := outer.logger.(type) {
		case *logging.Logger:
			opts.Log = logger
		case *log.Logger:
			opts.Logger = logger
		}
		opts.Callbacks = callbacksFor(outer)
	}
	return opts
}

func callbacksFor(outer *Plugin) pluginhost.Callbacks {
	if outer == nil {
		return pluginhost.Callbacks{}
	}
	callbacks := pluginhost.Callbacks{
		Automate:      outer.automate,
		BeginEdit:     outer.beginEdit,
		EndEdit:       outer.endEdit,
		UpdateDisplay: outer.updateDisplay,
		NeedIdle:      outer.needIdle,
		Idle:          outer.hostIdle,
		SizeWindow:    outer.sizeWindow,
		ForwardHost: func(op vst2.HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) (int64, bool) {
			switch int32(op) {
			case hostGetInputLatency, hostGetOutputLatency, hostCurrentID, hostGetDirectory,
				hostGetLanguage, hostGetAutomationState, hostVendorSpecific:
				return outer.audioMaster(int32(op), index, value, ptr, opt), true
			}
			return 0, false
		},
	}
	// Only advertise time info to an inner VST2 plugin when the outer host
	// actually provides it. VST3 and CLAP inner plugins get the transport
	// through Hosted.SetTimeInfo instead (V2-10).
	if outer.timeInfoSupported.Load() {
		callbacks.TimeInfo = outer.timeInfo
		callbacks.TimeInfoAvailable = true
	}
	return callbacks
}

func toPluginhostConfig(cfg config) pluginhost.Config {
	return pluginhost.Config{
		Plugin:   cfg.Plugin,
		PluginID: cfg.PluginID,
		Name:     cfg.Name,
		Vendor:   cfg.Vendor,
		Product:  cfg.Product,
	}
}

func openHosted(cfg config, opts openOptions, outer *Plugin) (hosted, error) {
	return pluginhost.Open(toPluginhostConfig(cfg), opts.pluginOptions(outer))
}

func openVST2Hosted(path string, opts openOptions, outer *Plugin) (hosted, error) {
	return pluginhost.OpenVST2(path, opts.pluginOptions(outer))
}

func openVST3Hosted(path, pluginID string, outer *Plugin) (hosted, error) {
	opts := openOptions{sampleRate: outer.sampleRate, blockSize: outer.blockSize}
	return pluginhost.OpenVST3(path, pluginID, opts.pluginOptions(outer))
}

func openCLAPHosted(path, pluginID string, outer *Plugin) (hosted, error) {
	opts := openOptions{sampleRate: outer.sampleRate, blockSize: outer.blockSize}
	return pluginhost.OpenCLAP(path, pluginID, opts.pluginOptions(outer))
}

// fillParameterProperties copies p into the VST2 parameter properties buffer.
func fillParameterProperties(p ParamInfo, dst unsafe.Pointer) {
	if dst == nil {
		return
	}
	buf := (*vst2.ParameterProperties)(dst)
	*buf = vst2.ParameterProperties{}
	buf.StepFloat = p.Step
	buf.LargeStepFloat = p.LargeStep
	ascii.CopyPrintable(unsafe.Slice((*byte)(unsafe.Pointer(&buf.Label)), len(buf.Label)), p.Unit)
	if p.Switch {
		buf.Flags |= vst2.ParameterIsSwitch
	}
	if p.IntegerRange {
		buf.Flags |= vst2.ParameterUsesIntegerMinMax
		buf.MinInteger = p.MinInteger
		buf.MaxInteger = p.MaxInteger
		buf.StepInteger = 1
		buf.LargeStepInteger = 1
	}
	if p.FloatSteps {
		buf.Flags |= vst2.ParameterUsesFloatStep
	}
	ascii.CopyPrintable(unsafe.Slice((*byte)(unsafe.Pointer(&buf.ShortLabel)), len(buf.ShortLabel)), p.Short)
}
