package pluginhost

import (
	"fmt"
	"strconv"
	"sync"
	"sync/atomic"
	"unsafe"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/internal/midi"
	"github.com/nyarla/plugwith/lib/vst2"
	"pipelined.dev/signal"
)

type vst2Mode int

const (
	vst2ModeFloat vst2Mode = iota
	vst2ModeDouble
)

// vst2Hosted adapts format/vst2.Instance to the Hosted interface.
type vst2Hosted struct {
	inst      *vst2host.Instance
	info      *vst2host.Info
	callbacks Callbacks
	logger    logSink

	mode        vst2Mode
	inChannels  int
	outChannels int
	capacity    int
	hasFloat    bool
	hasDouble   bool
	inFloat     vst2.FloatBuffer
	outFloat    vst2.FloatBuffer
	inDouble    vst2.DoubleBuffer
	outDouble   vst2.DoubleBuffer

	outputMu sync.Mutex
	output   []MIDIEvent
	// outputChanges holds automation emitted through audioMasterAutomate when
	// no Callbacks.Automate handler is installed, so generic hosts can drain
	// it through TakeOutputParameterChanges.
	outputChanges []ParamChange

	// processLevel is published through Host.ProcessLevelFunc so the audio
	// thread does not write a plain Host field read by a GUI thread.
	processLevel atomic.Int32

	timeMu      sync.RWMutex
	timeInfo    vst2.TimeInfo
	hasTimeInfo bool
}

func openVST2Hosted(path string, opts OpenOptions) (*vst2Hosted, error) {
	opts = opts.withDefaults()
	a := &vst2Hosted{logger: newLogSink(opts), callbacks: opts.Callbacks}
	hostOpts := vst2host.Options{
		SampleRate: signal.Frequency(opts.SampleRate),
		BufferSize: opts.BlockSize,
		KeepLoaded: opts.KeepLoaded,
	}
	if opts.Debug != nil {
		hostOpts.Debug = opts.Debug
	}
	hostOpts.ConfigureHost = func(h *vst2host.Host) {
		// Be permissive while the plugin is opened: many plugins ask
		// about MIDI and time info in effOpen before their capabilities
		// can be queried.
		h.SendEvents = true
		h.ReceiveEvents = true
		a.processLevel.Store(int32(vst2.ProcessLevelUser))
		h.ProcessLevelFunc = func() vst2.ProcessLevel {
			return vst2.ProcessLevel(a.processLevel.Load())
		}
		// Do not answer receiveVstTimeInfo / HostGetTime unless the
		// wrapper's outer host really provides transport. A function that
		// always returns nil still tells the plugin that time info exists
		// (V2-10).
		if a.callbacks.TimeInfoAvailable || a.callbacks.TimeInfo != nil {
			h.TimeInfoFunc = func(flags vst2.TimeInfoFlag) *vst2.TimeInfo {
				if a.callbacks.TimeInfo != nil {
					if info := a.callbacks.TimeInfo(flags); info != nil {
						return info
					}
				}
				return a.currentTimeInfo()
			}
		}
		h.Automate = func(index int32, value float32) {
			if a.callbacks.Automate != nil {
				a.callbacks.Automate(index, value)
				return
			}
			a.outputMu.Lock()
			a.outputChanges = append(a.outputChanges, ParamChange{
				Index: int(index),
				Value: value,
			})
			a.outputMu.Unlock()
		}
		h.BeginEdit = func(index int32) {
			if a.callbacks.BeginEdit != nil {
				a.callbacks.BeginEdit(index)
			}
		}
		h.EndEdit = func(index int32) {
			if a.callbacks.EndEdit != nil {
				a.callbacks.EndEdit(index)
			}
		}
		h.UpdateDisplay = func() {
			if a.callbacks.UpdateDisplay != nil {
				a.callbacks.UpdateDisplay()
			}
		}
		h.NeedIdle = func() {
			if a.callbacks.NeedIdle != nil {
				a.callbacks.NeedIdle()
			}
		}
		h.Idle = func() {
			if a.callbacks.Idle != nil {
				a.callbacks.Idle()
			}
		}
		h.SizeWindow = func(width, height int) {
			if a.callbacks.SizeWindow != nil {
				a.callbacks.SizeWindow(width, height)
			}
		}
		h.ProcessEvents = a.receiveEvents
		h.Forward = a.forwardHost
	}

	inst, err := vst2host.Open(path, hostOpts)
	if err != nil {
		return nil, err
	}
	a.inst = inst
	a.info = inst.Info
	if a.info.FloatProcessing || inst.Plugin().CanProcessFloat32() {
		a.mode = vst2ModeFloat
	} else if a.info.DoubleProcessing || inst.Plugin().CanProcessFloat64() {
		a.mode = vst2ModeDouble
	} else {
		_ = inst.Close()
		return nil, fmt.Errorf("plugin does not support the VST2 replacing process")
	}
	a.inChannels = a.info.Inputs
	a.outChannels = a.info.Outputs
	if a.inChannels < 0 {
		a.inChannels = 0
	}
	if a.outChannels < 0 {
		a.outChannels = 0
	}

	host := inst.Host()
	host.SendEvents = a.info.CanReceiveMIDI()
	host.ReceiveEvents = a.info.CanSendMIDI()
	if !host.ReceiveEvents {
		host.ProcessEvents = nil
	}
	return a, nil
}

func (a *vst2Hosted) SetCallbacks(callbacks Callbacks) {
	a.callbacks = callbacks
	if a.inst == nil {
		return
	}
	host := a.inst.Host()
	if host == nil {
		return
	}
	// The wrapper may learn that the outer host provides time info after
	// the inner VST2 plugin has already been opened (V2-10). Install or
	// remove the host time callback to match the current callbacks.
	if callbacks.TimeInfoAvailable || callbacks.TimeInfo != nil {
		host.TimeInfoFunc = func(flags vst2.TimeInfoFlag) *vst2.TimeInfo {
			if a.callbacks.TimeInfo != nil {
				if info := a.callbacks.TimeInfo(flags); info != nil {
					return info
				}
			}
			return a.currentTimeInfo()
		}
	} else {
		host.TimeInfoFunc = nil
	}
}

func (a *vst2Hosted) Describe() Description {
	info := a.info
	name := info.PluginName
	product := info.ProductName
	if product == "" {
		product = name
	}
	return Description{
		Name:         name,
		Vendor:       info.Vendor,
		Product:      product,
		Version:      info.VendorVersion,
		VersionText:  strconv.Itoa(int(info.VendorVersion)),
		SourcePath:   info.Path,
		UniqueID:     info.UniqueIDValue,
		Category:     int32(info.Category),
		Inputs:       a.inChannels,
		Outputs:      a.outChannels,
		IsInstrument: info.Kind.IsInstrument(),
	}
}

func (a *vst2Hosted) plugin() *vst2.Plugin { return a.inst.Plugin() }

func (a *vst2Hosted) NumParams() int { return a.info.NumParams }

func (a *vst2Hosted) ParamInfo(index int) ParamInfo {
	if index >= 0 && index < len(a.info.Parameters) {
		cached := a.info.Parameters[index]
		p := ParamInfo{
			Name:         cached.Name,
			Unit:         cached.Unit,
			Value:        cached.Value,
			Default:      cached.Value,
			Switch:       cached.Switch,
			IntegerRange: cached.IntegerRange,
			MinInteger:   cached.Min,
			MaxInteger:   cached.Max,
			FloatSteps:   cached.FloatSteps,
			Step:         cached.Step,
			LargeStep:    cached.LargeStep,
			Short:        cached.ShortLabel,
			Automatable:  cached.Automated,
		}
		if cached.Switch {
			p.StepCount = 1
		} else if cached.IntegerRange && cached.Max >= cached.Min {
			p.StepCount = cached.Max - cached.Min
		}
		return p
	}
	plugin := a.plugin()
	p := ParamInfo{
		Name:        plugin.ParamName(index),
		Unit:        plugin.ParamUnitName(index),
		Value:       plugin.ParamValue(index),
		Automatable: a.CanAutomate(index),
	}
	p.Default = p.Value
	return p
}

func (a *vst2Hosted) ParamValue(index int) float32 { return a.plugin().ParamValue(index) }

func (a *vst2Hosted) SetParamValue(index int, value float32) {
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	a.plugin().SetParamValue(index, value)
}

func (a *vst2Hosted) ParamDisplay(index int) string { return a.plugin().ParamValueName(index) }
func (a *vst2Hosted) ParamLabel(index int) string   { return a.plugin().ParamUnitName(index) }
func (a *vst2Hosted) ParamName(index int) string    { return a.plugin().ParamName(index) }

func (a *vst2Hosted) CanAutomate(index int) bool {
	return a.plugin().Dispatch(vst2.PlugCanBeAutomated, int32(index), 0, nil, 0) != 0
}

func (a *vst2Hosted) NumPrograms() int { return a.info.NumPrograms }
func (a *vst2Hosted) Program() int     { return a.plugin().Program() }

func (a *vst2Hosted) SetProgram(index int) { a.plugin().SetProgram(index) }

func (a *vst2Hosted) ProgramName(index int) string {
	if index >= 0 && index < len(a.info.Programs) {
		return a.info.Programs[index]
	}
	return a.plugin().ProgramName(index)
}

func (a *vst2Hosted) CurrentProgramName() string { return a.plugin().CurrentProgramName() }

func (a *vst2Hosted) SetCurrentProgramName(name string) {
	a.plugin().SetCurrentProgramName(name)
}

func (a *vst2Hosted) CanReceiveMIDI() bool { return a.info.CanReceiveMIDI() }
func (a *vst2Hosted) CanSendMIDI() bool    { return a.info.CanSendMIDI() }

func (a *vst2Hosted) GetChunk(isProgram bool) []byte {
	if isProgram {
		return a.plugin().GetProgramData()
	}
	return a.plugin().GetBankData()
}

func (a *vst2Hosted) SetChunk(data []byte, isProgram bool) error {
	plugin := a.plugin()
	if plugin == nil {
		return fmt.Errorf("inner VST2 plugin is closed")
	}
	kind := "bank"
	if isProgram {
		kind = "program"
	}
	if len(data) > 0 && plugin.Flags()&vst2.PluginProgramChunks == 0 {
		return fmt.Errorf("inner VST2 plugin does not support %s chunks", kind)
	}
	if isProgram {
		plugin.SetProgramData(data)
	} else {
		plugin.SetBankData(data)
	}
	if len(data) == 0 {
		return nil
	}
	// effSetChunk has no reliable return value. Read the chunk back and
	// treat an empty result as a refusal instead of reporting success for a
	// state that was silently dropped (V2-08). A plugin may normalise the
	// bytes, so only a completely empty readback is an error.
	var restored []byte
	if isProgram {
		restored = plugin.GetProgramData()
	} else {
		restored = plugin.GetBankData()
	}
	if len(restored) == 0 {
		return fmt.Errorf("inner VST2 plugin did not retain the %s chunk", kind)
	}
	return nil
}

// State packs both the bank and program chunk. The VST2 wrapper's
// effGetChunk still uses GetChunk so a host that asks for a program chunk
// keeps the historical format-specific result.
func (a *vst2Hosted) State() ([]byte, error) {
	return encodeVST2State(hostedVST2State{
		Bank:    a.GetChunk(false),
		Program: a.GetChunk(true),
	})
}

func (a *vst2Hosted) SetState(data []byte) error {
	state, err := decodeVST2State(data)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrStateFormat, err)
	}
	// A plugin that only exposes one kind of chunk reports nil for the other
	// half. Sending an empty effSetChunk for that half would clear the chunk
	// that was just restored.
	if len(state.Bank) > 0 {
		if err := a.SetChunk(state.Bank, false); err != nil {
			return err
		}
	}
	if len(state.Program) > 0 {
		if err := a.SetChunk(state.Program, true); err != nil {
			return err
		}
	}
	return nil
}

func (a *vst2Hosted) CanSaveState() bool    { return true }
func (a *vst2Hosted) CanRestoreState() bool { return true }

func (a *vst2Hosted) Latency() (int, bool) {
	if !a.canReportTiming() {
		return 0, false
	}
	return optionalLatency(a.info.LatencySamples)
}

func (a *vst2Hosted) Tail() (int, bool) {
	if !a.canReportTiming() {
		return 0, false
	}
	// VST2 uses 1 for an unknown/unbounded tail, which format/vst2
	// normalises to the shared UINT32_MAX sentinel.
	return optionalTail(a.info.TailSamples)
}

// canReportTiming reports whether the inner instance is still open. The Info
// snapshot survives Close, so the plugin pointer is the authoritative check.
func (a *vst2Hosted) canReportTiming() bool {
	return a != nil && a.inst != nil && a.inst.Plugin() != nil && a.info != nil
}

func (a *vst2Hosted) SetTimeInfo(info *vst2.TimeInfo) {
	a.timeMu.Lock()
	defer a.timeMu.Unlock()
	if info == nil {
		a.timeInfo = vst2.TimeInfo{}
		a.hasTimeInfo = false
		return
	}
	a.timeInfo = *info
	a.hasTimeInfo = true
}

// currentTimeInfo returns a copy of the transport supplied through
// SetTimeInfo. The copy is needed because a VST2 plugin may retain the
// pointer for the duration of the host callback only.
func (a *vst2Hosted) currentTimeInfo() *vst2.TimeInfo {
	a.timeMu.RLock()
	defer a.timeMu.RUnlock()
	if !a.hasTimeInfo {
		return nil
	}
	info := a.timeInfo
	return &info
}

// TakeOutputParameterChanges returns automation emitted through
// audioMasterAutomate when no Callbacks.Automate handler consumed it. A
// wrapper that installs Callbacks.Automate receives those callbacks directly
// and does not also drain them here.
func (a *vst2Hosted) TakeOutputParameterChanges() []ParamChange {
	if a == nil {
		return nil
	}
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	if len(a.outputChanges) == 0 {
		return nil
	}
	out := a.outputChanges
	a.outputChanges = a.outputChanges[:0]
	return out
}

func (a *vst2Hosted) clearOutputParameterChanges() {
	a.outputMu.Lock()
	a.outputChanges = a.outputChanges[:0]
	a.outputMu.Unlock()
}

func (a *vst2Hosted) SupportsDouble() bool {
	if a == nil || a.info == nil {
		return false
	}
	// ProcessDouble converts to/from float32 when the inner plugin only
	// implements one sample format, matching the VST3 adapter. Report the
	// host-facing capability when either direction was opened successfully.
	return a.info.FloatProcessing || a.info.DoubleProcessing
}

func (a *vst2Hosted) SetSampleRate(rate float64) {
	a.plugin().SetSampleRate(signal.Frequency(rate))
	if host := a.inst.Host(); host != nil {
		host.SampleRate = signal.Frequency(rate)
	}
}

func (a *vst2Hosted) SetBlockSize(frames int) {
	if frames > 0 {
		a.plugin().SetBufferSize(frames)
		if host := a.inst.Host(); host != nil {
			host.BufferSize = frames
		}
	}
}

func (a *vst2Hosted) Resume() error {
	a.plugin().Resume()
	return nil
}

func (a *vst2Hosted) Suspend() { a.plugin().Suspend() }

func (a *vst2Hosted) processFloatInner(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	a.clearOutputParameterChanges()
	a.ensureFloat(frames)
	a.clearFloatOutputs()
	a.copyFloatInputs(frames, inputs)
	a.sendEvents(frames, events)
	a.processLevel.Store(int32(vst2.ProcessLevelRealtime))
	defer a.processLevel.Store(int32(vst2.ProcessLevelUser))
	a.plugin().ProcessFloat(a.inFloat, a.outFloat)
	a.copyFloatOutputs(frames, outputs)
	return a.takeOutput(), nil
}

func (a *vst2Hosted) processDoubleInner(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	a.clearOutputParameterChanges()
	a.ensureDouble(frames)
	a.clearDoubleOutputs()
	a.copyDoubleInputs(frames, inputs)
	a.sendEvents(frames, events)
	a.processLevel.Store(int32(vst2.ProcessLevelRealtime))
	defer a.processLevel.Store(int32(vst2.ProcessLevelUser))
	a.plugin().ProcessDouble(a.inDouble, a.outDouble)
	a.copyDoubleOutputs(frames, outputs)
	return a.takeOutput(), nil
}

func (a *vst2Hosted) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	if a.mode == vst2ModeFloat {
		return a.processFloatInner(frames, inputs, outputs, events)
	}
	doubleIn := make([][]float64, len(inputs))
	for ch := range inputs {
		doubleIn[ch] = make([]float64, frames)
		for i := 0; i < frames && i < len(inputs[ch]); i++ {
			doubleIn[ch][i] = float64(inputs[ch][i])
		}
	}
	doubleOut := make([][]float64, len(outputs))
	for ch := range outputs {
		doubleOut[ch] = make([]float64, frames)
	}
	out, err := a.processDoubleInner(frames, doubleIn, doubleOut, events)
	for ch := range outputs {
		for i := 0; i < frames && i < len(outputs[ch]); i++ {
			outputs[ch][i] = float32(doubleOut[ch][i])
		}
	}
	return out, err
}

func (a *vst2Hosted) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	if a.mode == vst2ModeDouble {
		return a.processDoubleInner(frames, inputs, outputs, events)
	}
	floatIn := make([][]float32, len(inputs))
	for ch := range inputs {
		floatIn[ch] = make([]float32, frames)
		for i := 0; i < frames && i < len(inputs[ch]); i++ {
			floatIn[ch][i] = float32(inputs[ch][i])
		}
	}
	floatOut := make([][]float32, len(outputs))
	for ch := range outputs {
		floatOut[ch] = make([]float32, frames)
	}
	out, err := a.processFloatInner(frames, floatIn, floatOut, events)
	for ch := range outputs {
		for i := 0; i < frames && i < len(outputs[ch]); i++ {
			outputs[ch][i] = float64(floatOut[ch][i])
		}
	}
	return out, err
}

func (a *vst2Hosted) ensureFloat(frames int) {
	if frames < 1 {
		frames = 1
	}
	if a.capacity >= frames && a.hasFloat {
		a.inFloat.Frames = frames
		a.outFloat.Frames = frames
		return
	}
	a.freeFloat()
	a.inFloat = vst2.NewFloatBuffer(MaxInt(1, a.inChannels), frames)
	a.outFloat = vst2.NewFloatBuffer(MaxInt(1, a.outChannels), frames)
	a.capacity = frames
	a.hasFloat = true
}

func (a *vst2Hosted) ensureDouble(frames int) {
	if frames < 1 {
		frames = 1
	}
	if a.capacity >= frames && a.hasDouble {
		a.inDouble.Frames = frames
		a.outDouble.Frames = frames
		return
	}
	a.freeDouble()
	a.inDouble = vst2.NewDoubleBuffer(MaxInt(1, a.inChannels), frames)
	a.outDouble = vst2.NewDoubleBuffer(MaxInt(1, a.outChannels), frames)
	a.capacity = frames
	a.hasDouble = true
}

func (a *vst2Hosted) freeFloat() {
	if a.hasFloat {
		a.inFloat.Free()
		a.outFloat.Free()
	}
	a.inFloat = vst2.FloatBuffer{}
	a.outFloat = vst2.FloatBuffer{}
	a.hasFloat = false
}

func (a *vst2Hosted) freeDouble() {
	if a.hasDouble {
		a.inDouble.Free()
		a.outDouble.Free()
	}
	a.inDouble = vst2.DoubleBuffer{}
	a.outDouble = vst2.DoubleBuffer{}
	a.hasDouble = false
}

func (a *vst2Hosted) clearFloatOutputs() {
	if !a.hasFloat {
		return
	}
	for ch := 0; ch < MaxInt(1, a.outChannels); ch++ {
		clear(a.outFloat.Channel(ch))
	}
}

func (a *vst2Hosted) clearDoubleOutputs() {
	if !a.hasDouble {
		return
	}
	for ch := 0; ch < MaxInt(1, a.outChannels); ch++ {
		clear(a.outDouble.Channel(ch))
	}
}

func (a *vst2Hosted) copyFloatInputs(frames int, inputs [][]float32) {
	for ch := 0; ch < MaxInt(1, a.inChannels); ch++ {
		dst := a.inFloat.Channel(ch)
		if ch < len(inputs) && len(inputs[ch]) >= frames {
			copy(dst, inputs[ch][:frames])
		} else {
			clear(dst)
		}
	}
}

func (a *vst2Hosted) copyDoubleInputs(frames int, inputs [][]float64) {
	for ch := 0; ch < MaxInt(1, a.inChannels); ch++ {
		dst := a.inDouble.Channel(ch)
		if ch < len(inputs) && len(inputs[ch]) >= frames {
			copy(dst, inputs[ch][:frames])
		} else {
			clear(dst)
		}
	}
}

func (a *vst2Hosted) copyFloatOutputs(frames int, outputs [][]float32) {
	for ch := 0; ch < a.outChannels && ch < len(outputs); ch++ {
		if len(outputs[ch]) < frames {
			continue
		}
		copy(outputs[ch][:frames], a.outFloat.Channel(ch))
	}
}

func (a *vst2Hosted) copyDoubleOutputs(frames int, outputs [][]float64) {
	for ch := 0; ch < a.outChannels && ch < len(outputs); ch++ {
		if len(outputs[ch]) < frames {
			continue
		}
		copy(outputs[ch][:frames], a.outDouble.Channel(ch))
	}
}

func (a *vst2Hosted) sendEvents(frames int, events []MIDIEvent) {
	if len(events) == 0 || !a.info.CanReceiveMIDI() {
		return
	}
	vstEvents := make([]vst2.Event, 0, len(events))
	var sysex []vst2.SysExDataPtr
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		delta := event.Frame
		if delta < 0 {
			delta = 0
		}
		if frames > 0 && int(delta) >= frames {
			delta = int32(frames - 1)
		}
		if event.Data[0] == 0xF0 {
			data := vst2.SysExData(event.Data)
			sysex = append(sysex, data)
			vstEvents = append(vstEvents, &vst2.SysExMIDIEvent{
				DeltaFrames: delta,
				SysExDump:   data,
			})
			continue
		}
		length := len(event.Data)
		if length > 3 {
			length = 3
		}
		midi := &vst2.MIDIEvent{DeltaFrames: delta}
		copy(midi.Data[:], event.Data[:length])
		vstEvents = append(vstEvents, midi)
	}
	if len(vstEvents) > 0 {
		container := vst2.Events(vstEvents...)
		a.plugin().Dispatch(vst2.PlugProcessEvents, 0, 0, unsafe.Pointer(container), 0)
		container.Free()
	}
	for _, data := range sysex {
		data.Free()
	}
}

func (a *vst2Hosted) receiveEvents(events *vst2.EventsPtr) {
	if events == nil {
		return
	}
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	for i := 0; i < events.NumEvents(); i++ {
		switch event := events.Event(i).(type) {
		case *vst2.MIDIEvent:
			data := midiBytes(event)
			if len(data) > 0 {
				a.output = append(a.output, MIDIEvent{Frame: event.DeltaFrames, Data: data})
			}
		case *vst2.SysExMIDIEvent:
			data := event.SysExDump.Bytes()
			if len(data) > 0 {
				a.output = append(a.output, MIDIEvent{Frame: event.DeltaFrames, Data: data})
			}
		}
	}
}

func (a *vst2Hosted) takeOutput() []MIDIEvent {
	a.outputMu.Lock()
	defer a.outputMu.Unlock()
	if len(a.output) == 0 {
		return nil
	}
	out := make([]MIDIEvent, len(a.output))
	copy(out, a.output)
	a.output = a.output[:0]
	return out
}

func (a *vst2Hosted) ParamDisplayAt(index int, value float32) string {
	plugin := a.plugin()
	if plugin == nil || index < 0 || index >= plugin.NumParams() {
		return ""
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	current := plugin.ParamValue(index)
	if value == current {
		return plugin.ParamValueName(index)
	}
	// VST2 has no "display this value" API. Set the parameter temporarily,
	// read the display text, then put the original value back. Calls into a
	// plugin are serialized by lib/vst2, so the temporary change can not
	// race an audio callback (V2-09).
	plugin.SetParamValue(index, value)
	text := plugin.ParamValueName(index)
	plugin.SetParamValue(index, current)
	return text
}

func (a *vst2Hosted) EditorCanResize() bool { return false }

func (a *vst2Hosted) CheckEditorSize(width, height int) (int, int, bool) {
	return width, height, width > 0 && height > 0
}

func (a *vst2Hosted) SetEditorSize(width, height int) error {
	if width <= 0 || height <= 0 {
		return fmt.Errorf("invalid VST2 editor size")
	}
	// A VST2 editor follows the parent X11 window by itself. There is no
	// plugin-side size callback to forward.
	return nil
}

func (a *vst2Hosted) HasEditor() bool { return a.info.HasEditor }

func (a *vst2Hosted) EditorRect() (width, height int, ok bool) {
	rect, ok := a.plugin().EditorRect()
	if !ok {
		return 0, 0, false
	}
	return int(rect.Right - rect.Left), int(rect.Bottom - rect.Top), true
}

func (a *vst2Hosted) OpenEditor(parent uintptr) error {
	plugin := a.plugin()
	if plugin == nil {
		return fmt.Errorf("inner VST2 plugin is closed")
	}
	if result := plugin.Dispatch(vst2.PlugEditOpen, 0, 0, pointerFromUintptr(parent), 0); result == 0 {
		return fmt.Errorf("inner VST2 plugin refused effEditOpen")
	}
	return nil
}

func (a *vst2Hosted) CloseEditor() { a.plugin().Dispatch(vst2.PlugEditClose, 0, 0, nil, 0) }
func (a *vst2Hosted) EditorIdle()  { a.plugin().Dispatch(vst2.PlugEditIdle, 0, 0, nil, 0) }

func (a *vst2Hosted) Close() error {
	a.freeFloat()
	a.freeDouble()
	return a.inst.Close()
}

func (a *vst2Hosted) forwardHost(op vst2.HostOpcode, index int32, value int64, ptr unsafe.Pointer, opt float32) (int64, bool) {
	if a.callbacks.ForwardHost == nil {
		return 0, false
	}
	return a.callbacks.ForwardHost(op, index, value, ptr, opt)
}

func midiBytes(event *vst2.MIDIEvent) []byte {
	if event == nil || event.Data[0] == 0 {
		return nil
	}
	trimmed := midi.ClampData(event.Data[:])
	if trimmed == nil {
		return nil
	}
	data := make([]byte, len(trimmed))
	copy(data, trimmed)
	return data
}
