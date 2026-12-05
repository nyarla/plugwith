package pluginhost

import (
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/nyarla/plugwith/format/clap"
)

const clapMaxBlock = 8192

// clapHosted adapts format/clap.Instance to the Hosted interface.
type clapHosted struct {
	inst      *clap.Instance
	callbacks Callbacks
	logger    *log.Logger
	debug     bool

	mu          sync.Mutex
	sampleRate  float64
	blockSize   int
	active      bool
	width       int
	height      int
	editorOpen  bool
	showPending bool
	showRetryAt time.Time
	params      []clap.ParamInfo

	// pending holds the normalized values set by the host since the last
	// process call. CLAP has no main-thread set_value in clap.params, so
	// values are delivered as CLAP_EVENT_PARAM_VALUE during process.
	pending map[int]float32
}

// openCLAPHosted creates the inner plugin on the shared main thread and wraps
// it so every later main-thread call is dispatched to the same OS thread.
func openCLAPHosted(path, pluginID string, opts OpenOptions) (Hosted, error) {
	main := pluginMainThread()
	var host *clapHosted
	var openErr error
	if err := main.run(func() {
		host, openErr = newCLAPHosted(path, pluginID, opts)
	}); err != nil {
		return nil, err
	}
	if openErr != nil {
		return nil, openErr
	}
	return newMainThreadHosted(host, main, opts.Logger), nil
}

// newCLAPHosted opens the plugin. It must run on a pinned OS thread.
func newCLAPHosted(path, pluginID string, opts OpenOptions) (*clapHosted, error) {
	logger := opts.Logger
	if logger == nil {
		logger = log.Default()
	}
	openOpts := clap.OpenOptions{
		PluginID:   pluginID,
		SampleRate: 44100,
		MaxFrames:  clapMaxBlock,
	}
	if opts.Debug != nil {
		openOpts.Debug = opts.Debug
	}
	inst, err := clap.Open(path, openOpts)
	if err != nil {
		return nil, err
	}
	a := &clapHosted{
		inst:       inst,
		callbacks:  opts.Callbacks,
		logger:     logger,
		debug:      opts.Debug != nil,
		sampleRate: 44100,
		blockSize:  512,
		width:      320,
		height:     240,
		pending:    make(map[int]float32),
	}
	if count := inst.ParameterCount(); count > 0 {
		if count > 4096 {
			count = 4096
		}
		a.params = make([]clap.ParamInfo, 0, count)
		for index := 0; index < count; index++ {
			if info, ok := inst.ParameterInfo(index); ok {
				a.params = append(a.params, info)
			}
		}
	}
	return a, nil
}

func (a *clapHosted) SetCallbacks(callbacks Callbacks) {
	a.callbacks = callbacks
}

func (a *clapHosted) Describe() Description {
	info := a.inst.Info
	return Description{
		Name:         info.PluginName,
		Vendor:       info.Vendor,
		Product:      info.PluginName,
		Version:      VersionNumber(info.Version),
		VersionText:  info.Version,
		UniqueID:     UniqueIDFor(info.Path, info.Details.ID),
		Category:     vst2Category(info.Kind),
		Inputs:       clapChannelCount(a.inst.AudioInputs()),
		Outputs:      clapChannelCount(a.inst.AudioOutputs()),
		IsInstrument: info.Kind.IsInstrument(),
	}
}

func (a *clapHosted) NumParams() int { return len(a.params) }

func (a *clapHosted) paramInfo(index int) (clap.ParamInfo, bool) {
	if index < 0 {
		return clap.ParamInfo{}, false
	}
	if index < len(a.params) {
		return a.params[index], true
	}
	return a.inst.ParameterInfo(index)
}

func (a *clapHosted) ParamInfo(index int) ParamInfo {
	info, ok := a.paramInfo(index)
	if !ok {
		return ParamInfo{}
	}
	p := ParamInfo{
		ID:          info.ID,
		Name:        info.Name,
		Unit:        info.Module,
		Value:       a.ParamValue(index),
		Default:     normalizeCLAP(info, info.Default),
		Flags:       int32(info.Flags),
		Automatable: info.Automatable(),
		ReadOnly:    info.ReadOnly(),
	}
	if info.Stepped() {
		p.IntegerRange = true
		p.MinInteger = int32(info.Min)
		p.MaxInteger = int32(info.Max)
		p.Switch = info.Max-info.Min <= 1
		if info.Max > info.Min {
			p.StepCount = int32(info.Max - info.Min)
		}
	}
	return p
}

func (a *clapHosted) ParamValue(index int) float32 {
	info, ok := a.paramInfo(index)
	if !ok {
		return 0
	}
	a.mu.Lock()
	if value, ok := a.pending[index]; ok {
		a.mu.Unlock()
		return value
	}
	a.mu.Unlock()
	value, ok := a.inst.ParameterValue(info.ID)
	if !ok {
		return normalizeCLAP(info, info.Default)
	}
	return normalizeCLAP(info, value)
}

func (a *clapHosted) SetParamValue(index int, value float32) {
	info, ok := a.paramInfo(index)
	if !ok || info.ReadOnly() {
		return
	}
	if value < 0 {
		value = 0
	}
	if value > 1 {
		value = 1
	}
	plain := denormalizeCLAP(info, value)
	if info.Stepped() {
		plain = float64(int64(plain + 0.5))
	}
	if plain < info.Min {
		plain = info.Min
	}
	if plain > info.Max {
		plain = info.Max
	}
	if info.Stepped() && info.Max > info.Min {
		value = normalizeCLAP(info, plain)
	}
	a.mu.Lock()
	a.pending[index] = value
	a.mu.Unlock()
	a.inst.QueueParameter(info.ID, plain)
}

func (a *clapHosted) ParamDisplay(index int) string {
	return a.ParamDisplayAt(index, a.ParamValue(index))
}

func (a *clapHosted) ParamDisplayAt(index int, value float32) string {
	info, ok := a.paramInfo(index)
	if !ok {
		return ""
	}
	plain := denormalizeCLAP(info, value)
	return a.inst.ParameterText(info.ID, plain)
}

func (a *clapHosted) ParamLabel(index int) string {
	if info, ok := a.paramInfo(index); ok {
		return info.Module
	}
	return ""
}

func (a *clapHosted) ParamName(index int) string {
	if info, ok := a.paramInfo(index); ok {
		return info.Name
	}
	return ""
}

func (a *clapHosted) CanAutomate(index int) bool {
	if info, ok := a.paramInfo(index); ok {
		return info.Automatable()
	}
	return false
}

func (a *clapHosted) NumPrograms() int             { return 0 }
func (a *clapHosted) Program() int                 { return 0 }
func (a *clapHosted) SetProgram(index int)         {}
func (a *clapHosted) ProgramName(index int) string { return "" }
func (a *clapHosted) CurrentProgramName() string   { return "" }

func (a *clapHosted) SetCurrentProgramName(name string) {}

func (a *clapHosted) CanReceiveMIDI() bool { return len(a.inst.NoteInputs()) > 0 }
func (a *clapHosted) CanSendMIDI() bool    { return len(a.inst.NoteOutputs()) > 0 }

func (a *clapHosted) GetChunk(isProgram bool) []byte { return nil }
func (a *clapHosted) SetChunk(data []byte, isProgram bool) error {
	return nil
}

func (a *clapHosted) SupportsDouble() bool { return true }

func (a *clapHosted) SetSampleRate(rate float64) {
	if rate <= 0 {
		return
	}
	a.mu.Lock()
	a.sampleRate = rate
	a.reconfigureLocked()
	a.mu.Unlock()
}

func (a *clapHosted) SetBlockSize(frames int) {
	if frames <= 0 {
		return
	}
	a.mu.Lock()
	a.blockSize = frames
	a.reconfigureLocked()
	a.mu.Unlock()
}

func (a *clapHosted) Resume() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activateLocked()
}

func (a *clapHosted) Suspend() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.active {
		a.inst.Deactivate()
		a.active = false
	}
}

func (a *clapHosted) reconfigureLocked() {
	if !a.active {
		return
	}
	a.inst.Deactivate()
	a.active = false
	if err := a.activateLocked(); err != nil {
		a.logger.Printf("CLAP reactivate failed: %v", err)
	}
}

func (a *clapHosted) activateLocked() error {
	maxFrames := a.blockSize
	if maxFrames < clapMaxBlock {
		maxFrames = clapMaxBlock
	}
	if err := a.inst.Activate(a.sampleRate, 1, uint32(maxFrames)); err != nil {
		return err
	}
	a.active = true
	return nil
}

func (a *clapHosted) ProcessFloat(frames int, inputs, outputs [][]float32, events []MIDIEvent) ([]MIDIEvent, error) {
	if frames <= 0 {
		return nil, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.active {
		return nil, nil
	}
	leave := a.inst.EnterAudioThread()
	result, err := a.inst.Process(clap.ProcessFrame{
		Frames:  frames,
		Inputs:  inputs,
		Outputs: outputs,
		Events:  clapEvents(events),
	})
	leave()
	if err == nil {
		clear(a.pending)
	}
	return midiEventsFromCLAP(result.Events), err
}

func (a *clapHosted) ProcessDouble(frames int, inputs, outputs [][]float64, events []MIDIEvent) ([]MIDIEvent, error) {
	if frames <= 0 {
		return nil, nil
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
	out, err := a.ProcessFloat(frames, floatIn, floatOut, events)
	for ch := range outputs {
		for i := 0; i < frames && i < len(outputs[ch]); i++ {
			outputs[ch][i] = float64(floatOut[ch][i])
		}
	}
	return out, err
}

func clapEvents(events []MIDIEvent) []clap.MIDIEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]clap.MIDIEvent, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		frame := event.Frame
		if frame < 0 {
			frame = 0
		}
		out = append(out, clap.MIDIEvent{Frame: uint32(frame), Data: event.Data})
	}
	return out
}

func midiEventsFromCLAP(events []clap.MIDIEvent) []MIDIEvent {
	if len(events) == 0 {
		return nil
	}
	out := make([]MIDIEvent, 0, len(events))
	for _, event := range events {
		if len(event.Data) == 0 {
			continue
		}
		out = append(out, MIDIEvent{Frame: int32(event.Frame), Data: event.Data})
	}
	return out
}

func (a *clapHosted) HasEditor() bool {
	return a.inst.HasGUI() && a.inst.GUISupported(clap.GUIApiX11, false)
}

func (a *clapHosted) EditorCanResize() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	// clap_plugin_gui.can_resize() is only valid after create(). Hosts query
	// the wrapper view's canResize before attaching, so report false until
	// the inner GUI exists. Calling the plugin earlier makes CLAP hosts
	// print a host-misbehaving warning.
	if !a.editorOpen {
		return false
	}
	return a.inst.CanResizeGUI()
}

func (a *clapHosted) CheckEditorSize(width, height int) (int, int, bool) {
	return a.inst.AdjustGUISize(width, height)
}

func (a *clapHosted) SetEditorSize(width, height int) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.editorOpen {
		return nil
	}
	if err := a.inst.SetGUISize(width, height); err != nil {
		return err
	}
	a.width, a.height = width, height
	return nil
}

func (a *clapHosted) EditorRect() (width, height int, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.editorOpen {
		if w, h, ok := a.inst.GUISize(); ok {
			a.width, a.height = w, h
		}
	}
	return a.width, a.height, a.width > 0 && a.height > 0
}

func (a *clapHosted) OpenEditor(parent uintptr) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.editorOpen {
		return nil
	}
	if err := a.inst.CreateGUI(clap.GUIApiX11, false); err != nil {
		return err
	}
	if err := a.inst.SetGUIParent(clap.GUIApiX11, parent); err != nil {
		a.inst.DestroyGUI()
		return err
	}
	if err := a.inst.ShowGUI(); err != nil {
		// Older clap-juce-extensions builds (notably the one used by
		// Odin2) leave clap_plugin_gui.show() at the helper default, which
		// returns false even though set_parent already created the X11
		// child. Keep the GUI alive and retry show() from EditorIdle after
		// the host has had a chance to map the parent. This is the same
		// fallback used by the JACK client's GUI path.
		if a.debug {
			a.logger.Printf("CLAP editor show() failed; keeping the GUI for the host fallback: %v", err)
		}
		a.showPending = true
		a.showRetryAt = time.Now().Add(50 * time.Millisecond)
	}
	if width, height, ok := a.inst.GUISize(); ok {
		a.width, a.height = width, height
	}
	a.editorOpen = true
	if a.callbacks.SizeWindow != nil {
		a.callbacks.SizeWindow(a.width, a.height)
	}
	return nil
}

func (a *clapHosted) CloseEditor() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.editorOpen {
		return
	}
	_ = a.inst.HideGUI()
	a.inst.DestroyGUI()
	a.editorOpen = false
}

func (a *clapHosted) EditorIdle() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.inst == nil {
		return
	}
	if a.editorOpen {
		a.inst.OnMainThread()
		a.inst.FireTimers()
		if a.showPending && time.Now().After(a.showRetryAt) {
			a.showPending = false
			if err := a.inst.ShowGUI(); err != nil && a.debug {
				a.logger.Printf("CLAP editor retry show failed: %v", err)
			}
		}
		requests := a.inst.TakeGUIRequests()
		if requests.Closed && !requests.WasDestroyed {
			a.inst.DestroyGUI()
			a.editorOpen = false
		}
		if requests.Resize {
			a.width, a.height = int(requests.Width), int(requests.Height)
			_ = a.inst.SetGUISize(a.width, a.height)
			if a.callbacks.SizeWindow != nil {
				a.callbacks.SizeWindow(a.width, a.height)
			}
		}
		if requests.Show && !a.editorOpen {
			_ = a.inst.ShowGUI()
		}
	}
	hostRequests := a.inst.TakeRequests()
	if hostRequests.Restart && a.active {
		a.inst.Deactivate()
		a.active = false
		if err := a.activateLocked(); err != nil {
			a.logger.Printf("CLAP restart failed: %v", err)
		}
	}
}

func (a *clapHosted) Close() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.editorOpen {
		_ = a.inst.HideGUI()
		a.inst.DestroyGUI()
		a.editorOpen = false
	}
	if a.active {
		a.inst.Deactivate()
		a.active = false
	}
	if err := a.inst.Close(); err != nil {
		return fmt.Errorf("closing CLAP plugin: %w", err)
	}
	return nil
}

func normalizeCLAP(info clap.ParamInfo, value float64) float32 {
	if info.Max <= info.Min {
		return 0
	}
	normalized := (value - info.Min) / (info.Max - info.Min)
	if normalized < 0 {
		return 0
	}
	if normalized > 1 {
		return 1
	}
	return float32(normalized)
}

func denormalizeCLAP(info clap.ParamInfo, value float32) float64 {
	return info.Min + float64(value)*(info.Max-info.Min)
}

func clapChannelCount(ports []clap.AudioPort) int {
	total := 0
	for _, port := range ports {
		total += port.ChannelCount
	}
	return total
}
