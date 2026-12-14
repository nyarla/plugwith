package clap

/*
#include <stdlib.h>

#include "shim.h"
*/
import "C"

import (
	"math"
	"unsafe"
)

// Parameter flags from clap/ext/params.h.
const (
	ParamIsStepped               uint32 = 1 << 0
	ParamIsPeriodic              uint32 = 1 << 1
	ParamIsHidden                uint32 = 1 << 2
	ParamIsReadonly              uint32 = 1 << 3
	ParamIsBypass                uint32 = 1 << 4
	ParamIsAutomatable           uint32 = 1 << 5
	ParamIsAutomatablePerNote    uint32 = 1 << 6
	ParamIsAutomatablePerKey     uint32 = 1 << 7
	ParamIsAutomatablePerChannel uint32 = 1 << 8
	ParamIsAutomatablePerPort    uint32 = 1 << 9
	ParamIsModulatable           uint32 = 1 << 10
	ParamIsModulatablePerNote    uint32 = 1 << 11
	ParamIsModulatablePerKey     uint32 = 1 << 12
	ParamIsModulatablePerChannel uint32 = 1 << 13
	ParamIsModulatablePerPort    uint32 = 1 << 14
	ParamRequiresProcess         uint32 = 1 << 15
	ParamIsEnum                  uint32 = 1 << 16
)

// clap_param_rescan_flags from clap/ext/params.h.
const (
	// ParamRescanValues means the parameter values changed, for example
	// after loading a preset.
	ParamRescanValues uint32 = 1 << 0
	// ParamRescanText means the value-to-text conversion changed.
	ParamRescanText uint32 = 1 << 1
	// ParamRescanInfo means names, modules or flags changed.
	ParamRescanInfo uint32 = 1 << 2
	// ParamRescanAll invalidates everything the host knows about
	// parameters. It may only be used while the plugin is deactivated.
	ParamRescanAll uint32 = 1 << 3
)

// clap_param_clear_flags from clap/ext/params.h.
const (
	// ParamClearAll clears every reference to a parameter.
	ParamClearAll uint32 = 1 << 0
	// ParamClearAutomations clears the host automation of a parameter.
	ParamClearAutomations uint32 = 1 << 1
	// ParamClearModulations clears the modulations of a parameter.
	ParamClearModulations uint32 = 1 << 2
)

// MaxParameters bounds parameter enumeration.
const MaxParameters = 4096

// Parameter describes one CLAP parameter. Values are plain values in the
// [Min, Max] range, unlike the normalized values VST2 and VST3 use.
type Parameter struct {
	ID      uint32
	Flags   uint32
	Min     float64
	Max     float64
	Default float64
	Name    string
	Module  string
}

// ParamInfo is an alias kept for callers that use the older CLAP vocabulary.
type ParamInfo = Parameter

// Stepped reports whether the parameter only accepts integer values.
func (p Parameter) Stepped() bool { return p.Flags&ParamIsStepped != 0 }

// Periodic reports whether the value is periodic (for example a phase).
func (p Parameter) Periodic() bool { return p.Flags&ParamIsPeriodic != 0 }

// Hidden reports whether the plugin asks the host not to show the parameter.
func (p Parameter) Hidden() bool { return p.Flags&ParamIsHidden != 0 }

// ReadOnly reports whether the host may change the parameter.
func (p Parameter) ReadOnly() bool { return p.Flags&ParamIsReadonly != 0 }

// Bypass reports whether the parameter is the plugin bypass switch.
func (p Parameter) Bypass() bool { return p.Flags&ParamIsBypass != 0 }

// Automatable reports whether the parameter exposes automation.
func (p Parameter) Automatable() bool { return p.Flags&ParamIsAutomatable != 0 }

// Modulatable reports whether the parameter accepts modulation.
func (p Parameter) Modulatable() bool { return p.Flags&ParamIsModulatable != 0 }

// RequiresProcess reports whether a change must be delivered through process.
func (p Parameter) RequiresProcess() bool { return p.Flags&ParamRequiresProcess != 0 }

// Enum reports whether the parameter is an enumerated value.
func (p Parameter) Enum() bool { return p.Flags&ParamIsEnum != 0 }

// IsBypass is an alias for Bypass.
func (p Parameter) IsBypass() bool { return p.Bypass() }

// Normalize maps a plain value to [0, 1]. A zero-width range returns 0.
func (p Parameter) Normalize(value float64) float64 {
	if p.Max <= p.Min || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0
	}
	normalized := (value - p.Min) / (p.Max - p.Min)
	if normalized < 0 {
		return 0
	}
	if normalized > 1 {
		return 1
	}
	return normalized
}

// Denormalize maps a normalized value in [0, 1] back to the plain range.
func (p Parameter) Denormalize(normalized float64) float64 {
	if math.IsNaN(normalized) || math.IsInf(normalized, 0) {
		return p.Min
	}
	if normalized < 0 {
		normalized = 0
	}
	if normalized > 1 {
		normalized = 1
	}
	return p.Min + normalized*(p.Max-p.Min)
}

// FlagNames returns the names of the set parameter flags.
func (p Parameter) FlagNames() []string {
	flags := []struct {
		flag uint32
		name string
	}{
		{ParamIsStepped, "stepped"},
		{ParamIsPeriodic, "periodic"},
		{ParamIsHidden, "hidden"},
		{ParamIsReadonly, "readonly"},
		{ParamIsBypass, "bypass"},
		{ParamIsAutomatable, "automatable"},
		{ParamIsAutomatablePerNote, "automatable-per-note-id"},
		{ParamIsAutomatablePerKey, "automatable-per-key"},
		{ParamIsAutomatablePerChannel, "automatable-per-channel"},
		{ParamIsAutomatablePerPort, "automatable-per-port"},
		{ParamIsModulatable, "modulatable"},
		{ParamIsModulatablePerNote, "modulatable-per-note-id"},
		{ParamIsModulatablePerKey, "modulatable-per-key"},
		{ParamIsModulatablePerChannel, "modulatable-per-channel"},
		{ParamIsModulatablePerPort, "modulatable-per-port"},
		{ParamRequiresProcess, "requires-process"},
		{ParamIsEnum, "enum"},
	}
	var names []string
	for _, item := range flags {
		if p.Flags&item.flag != 0 {
			names = append(names, item.name)
		}
	}
	return names
}

func (i *Instance) paramInfoLocked(index int) (Parameter, bool) {
	if i.plugin == nil || i.closed || index < 0 || index >= MaxParameters {
		return Parameter{}, false
	}
	var info C.pwclap_param_info
	if !cBool(C.pwclap_plugin_param_info(i.plugin, C.uint32_t(index), &info)) {
		return Parameter{}, false
	}
	return Parameter{
		ID:      uint32(info.id),
		Flags:   uint32(info.flags),
		Min:     float64(info.min_value),
		Max:     float64(info.max_value),
		Default: float64(info.default_value),
		Name:    C.GoString(&info.name[0]),
		Module:  C.GoString(&info.module[0]),
	}, true
}

// ParameterCount returns the number of parameters exposed by clap.params. It
// returns 0 when the plugin has no parameters or the instance is closed.
func (i *Instance) ParameterCount() int {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return 0
	}
	count := int(C.pwclap_plugin_param_count(i.plugin))
	if count < 0 {
		return 0
	}
	if count > MaxParameters {
		count = MaxParameters
	}
	return count
}

// Parameter returns the descriptor of one parameter.
func (i *Instance) Parameter(index int) (Parameter, bool) {
	if i == nil {
		return Parameter{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.paramInfoLocked(index)
}

// ParameterByID returns the descriptor of the parameter with the given ID.
func (i *Instance) ParameterByID(id uint32) (Parameter, bool) {
	if i == nil {
		return Parameter{}, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return Parameter{}, false
	}
	count := int(C.pwclap_plugin_param_count(i.plugin))
	if count > MaxParameters {
		count = MaxParameters
	}
	for index := 0; index < count; index++ {
		info, ok := i.paramInfoLocked(index)
		if ok && info.ID == id {
			return info, true
		}
	}
	return Parameter{}, false
}

// Parameters returns all parameter descriptors. It stops at the first
// descriptor the plugin fails to provide.
func (i *Instance) Parameters() []Parameter {
	count := i.ParameterCount()
	if count == 0 {
		return nil
	}
	params := make([]Parameter, 0, count)
	for index := 0; index < count; index++ {
		info, ok := i.Parameter(index)
		if !ok {
			break
		}
		params = append(params, info)
	}
	return params
}

// ParameterValue returns the current plain value of a parameter.
func (i *Instance) ParameterValue(id uint32) (float64, bool) {
	if i == nil {
		return 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return 0, false
	}
	var value C.double
	if !cBool(C.pwclap_plugin_param_get_value(i.plugin, C.clap_id(id), &value)) {
		return 0, false
	}
	return float64(value), true
}

// ParameterText formats a plain parameter value using the plugin's
// value_to_text implementation. It returns an empty string on failure.
func (i *Instance) ParameterText(id uint32, value float64) string {
	if i == nil {
		return ""
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return ""
	}
	buf := make([]byte, 256)
	if !cBool(C.pwclap_plugin_param_value_to_text(i.plugin, C.clap_id(id), C.double(value),
		(*C.char)(unsafe.Pointer(&buf[0])), C.uint32_t(len(buf)))) {
		return ""
	}
	return cBufferString(buf)
}

// ParameterFromText parses a user supplied string through the plugin's
// text_to_value implementation.
func (i *Instance) ParameterFromText(id uint32, text string) (float64, bool) {
	if i == nil {
		return 0, false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return 0, false
	}
	ctext := cString(text)
	defer freeC(unsafe.Pointer(ctext))
	var value C.double
	if !cBool(C.pwclap_plugin_param_text_to_value(i.plugin, C.clap_id(id), ctext, &value)) {
		return 0, false
	}
	return float64(value), true
}

// SetParameterValue validates value and queues it for the next Process or
// FlushParameters call. CLAP has no main-thread set_value: parameter changes
// are process events. The value is clamped to the parameter range, and stepped
// parameters are rounded to the nearest integer.
//
// It returns false for an unknown or read-only parameter, and for NaN or
// infinite values.
func (i *Instance) SetParameterValue(id uint32, value float64) bool {
	if i == nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return false
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return false
	}
	info, ok := i.parameterByIDLocked(id)
	if !ok || info.ReadOnly() {
		return false
	}
	if value < info.Min {
		value = info.Min
	}
	if value > info.Max {
		value = info.Max
	}
	if info.Stepped() {
		value = math.Round(value)
		if value < info.Min {
			value = info.Min
		}
		if value > info.Max {
			value = info.Max
		}
	}
	if len(i.pendingParams) >= MaxParameters {
		return false
	}
	i.pendingParams = append(i.pendingParams, paramChange{id: id, value: value})
	return true
}

// QueueParameter is an alias for SetParameterValue.
func (i *Instance) QueueParameter(id uint32, value float64) bool {
	return i.SetParameterValue(id, value)
}

// ClearPendingParameters discards host automation queued for the next process
// call. It is used after restoring state so automation from before the restore
// does not overwrite the restored values.
func (i *Instance) ClearPendingParameters() {
	if i == nil {
		return
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	i.pendingParams = nil
	i.clearAudioParameterQueue()
}

// PendingParameterCount returns the number of parameter changes waiting for
// the next Process or FlushParameters call.
func (i *Instance) PendingParameterCount() int {
	if i == nil {
		return 0
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	return len(i.pendingParams)
}

func (i *Instance) parameterByIDLocked(id uint32) (Parameter, bool) {
	count := int(C.pwclap_plugin_param_count(i.plugin))
	if count > MaxParameters {
		count = MaxParameters
	}
	for index := 0; index < count; index++ {
		info, ok := i.paramInfoLocked(index)
		if ok && info.ID == id {
			return info, true
		}
	}
	return Parameter{}, false
}

func (i *Instance) pendingParameterEventsLocked() []Event {
	if len(i.pendingParams) == 0 {
		return nil
	}
	return i.appendPendingParameterEventsLocked(nil)
}

// appendPendingParameterEventsLocked appends the queued host automation to
// dst. Process passes its reusable event scratch so this does not allocate.
func (i *Instance) appendPendingParameterEventsLocked(events []Event) []Event {
	for _, change := range i.pendingParams {
		events = append(events, Event{
			Type:    EventParamValue,
			ParamID: change.id,
			Value:   change.value,
			NoteID:  -1,
		})
	}
	return events
}

// QueueParameterValue queues a plain parameter value from the audio thread.
// Unlike SetParameterValue it does not query clap.params: the caller must
// have validated the ID and converted the value using the cached descriptor.
// The fixed ring is drained into CLAP_EVENT_PARAM_VALUE by the next process
// call, so the lock-free host automation path does not allocate or wait for
// the main thread.
func (i *Instance) QueueParameterValue(id uint32, value float64) {
	if i == nil {
		return
	}
	i.audioParamMu.Lock()
	defer i.audioParamMu.Unlock()
	if len(i.audioParams) == 0 {
		return
	}
	if i.audioParamCount == len(i.audioParams) {
		i.audioParams[i.audioParamHead] = paramChange{id: id, value: value}
		i.audioParamHead = (i.audioParamHead + 1) % len(i.audioParams)
		return
	}
	position := (i.audioParamHead + i.audioParamCount) % len(i.audioParams)
	i.audioParams[position] = paramChange{id: id, value: value}
	i.audioParamCount++
}

// ClearQueuedParameterValue removes audio-queued values for one parameter.
// It is used when clap.params asks the host to clear a parameter reference.
func (i *Instance) ClearQueuedParameterValue(id uint32) {
	if i == nil {
		return
	}
	i.audioParamMu.Lock()
	defer i.audioParamMu.Unlock()
	if i.audioParamCount == 0 {
		return
	}
	values := make([]paramChange, 0, i.audioParamCount)
	for offset := 0; offset < i.audioParamCount; offset++ {
		position := (i.audioParamHead + offset) % len(i.audioParams)
		if i.audioParams[position].id == id {
			continue
		}
		values = append(values, i.audioParams[position])
	}
	for index, value := range values {
		i.audioParams[index] = value
	}
	i.audioParamHead = 0
	i.audioParamCount = len(values)
}

func (i *Instance) appendAudioParameterEvents(events []Event) []Event {
	i.audioParamMu.Lock()
	defer i.audioParamMu.Unlock()
	for i.audioParamCount > 0 {
		change := i.audioParams[i.audioParamHead]
		i.audioParamHead = (i.audioParamHead + 1) % len(i.audioParams)
		i.audioParamCount--
		events = append(events, Event{
			Type:    EventParamValue,
			ParamID: change.id,
			Value:   change.value,
			NoteID:  -1,
		})
	}
	return events
}

func (i *Instance) clearAudioParameterQueue() {
	i.audioParamMu.Lock()
	i.audioParamHead = 0
	i.audioParamCount = 0
	i.audioParamMu.Unlock()
}

// FlushParameters delivers parameter changes without processing audio. CLAP
// requires clap_plugin_params.flush to run either on the main thread while the
// plugin is inactive or on the audio thread while it is active; the caller is
// responsible for choosing the right thread. Pending SetParameterValue changes
// are included and cleared.
func (i *Instance) FlushParameters(events []Event) ([]Event, error) {
	if i == nil {
		return nil, &Error{Op: "flush parameters", Message: "nil instance", Kind: ErrClosed}
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.plugin == nil || i.closed {
		return nil, &Error{Op: "flush parameters", Message: "closed", Kind: ErrClosed}
	}
	if C.pwclap_plugin_has_params(i.plugin) == 0 {
		return nil, &Error{Op: "flush parameters", Message: "plugin has no clap.params extension", Kind: ErrUnsupported}
	}

	inList, outList, err := i.newEventLists()
	if err != nil {
		return nil, err
	}
	defer i.freeEventLists(inList, outList)

	all := make([]Event, 0, len(events)+len(i.pendingParams))
	all = append(all, events...)
	all = append(all, i.pendingParameterEventsLocked()...)
	if err := inList.pushAll(all, 0); err != nil {
		return nil, err
	}
	if !cBool(C.pwclap_plugin_params_flush(i.plugin, inList.ptr, outList.ptr)) {
		return nil, &Error{Op: "flush parameters", Message: "plugin rejected the parameter flush", Kind: ErrUnsupported}
	}
	i.pendingParams = nil
	return outList.events(0), nil
}

func cBufferString(buf []byte) string {
	for index, b := range buf {
		if b == 0 {
			return string(buf[:index])
		}
	}
	return string(buf)
}
