package pwnetpluginhost

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	netpluginhost "github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func paramNotFound(format string, args ...any) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeParameterNotFound,
		Message: fmt.Sprintf(format, args...),
	}
}

func paramReadOnly(format string, args ...any) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeParameterReadOnly,
		Message: fmt.Sprintf(format, args...),
	}
}

func invalidParamRequest(format string, args ...any) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeInvalidMessage,
		Message: fmt.Sprintf(format, args...),
	}
}

func invalidParamValue(format string, args ...any) *proto.Error {
	return &proto.Error{
		Code:    proto.ErrorCodeInvalidParameterValue,
		Message: fmt.Sprintf(format, args...),
	}
}

// parseParameterID parses the stable parameterId syntax fixed by PWN-001:
// "index:<decimal>" or "id:<decimal>" with a uint32 value and no leading zero.
func parseParameterID(id string) (prefix string, number uint32, ok bool) {
	prefix, value, found := strings.Cut(id, ":")
	if !found || (prefix != "id" && prefix != "index") || value == "" {
		return "", 0, false
	}
	if len(value) > 1 && value[0] == '0' {
		return "", 0, false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return "", 0, false
		}
	}
	parsed, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return "", 0, false
	}
	return prefix, uint32(parsed), true
}

func validateParamSelector(index *int, parameterID string) *proto.Error {
	if index == nil && parameterID == "" {
		return invalidParamRequest("parameter index or parameterId is required")
	}
	if index != nil && *index < 0 {
		return invalidParamRequest("parameter index must not be negative")
	}
	if parameterID != "" {
		if _, _, ok := parseParameterID(parameterID); !ok {
			return invalidParamRequest("parameterId %q has invalid syntax", parameterID)
		}
	}
	return nil
}

func validateParamValue(value float64) *proto.Error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
		return invalidParamValue("parameter value must be finite and between 0 and 1")
	}
	return nil
}

// refreshParamsLocked updates the Hosted parameter table and values on the
// plugin main thread. PWN-001 requires param.* requests to resolve against the
// latest table after activate, restart, or rescan requests.
func (p *PluginInstance) refreshParamsLocked() {
	p.host.EditorIdle()
}

func (p *PluginInstance) parameterIDLocked(index int, info pluginhost.ParamInfo) string {
	if p.format == netpluginhost.PluginFormatVST2 {
		return "index:" + strconv.Itoa(index)
	}
	return "id:" + strconv.FormatUint(uint64(info.ID), 10)
}

func (p *PluginInstance) resolveParamLocked(index *int, parameterID string) (int, *proto.Error) {
	if p.host == nil {
		return 0, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "plugin instance is not active"}
	}
	count := p.host.NumParams()
	if count < 0 {
		count = 0
	}
	resolveID := func(id string) (int, bool) {
		prefix, number, ok := parseParameterID(id)
		if !ok {
			return 0, false
		}
		if p.format == netpluginhost.PluginFormatVST2 {
			if prefix != "index" || uint64(number) >= uint64(count) {
				return 0, false
			}
			return int(number), true
		}
		if prefix != "id" {
			return 0, false
		}
		for i := 0; i < count; i++ {
			if p.host.ParamInfo(i).ID == number {
				return i, true
			}
		}
		return 0, false
	}

	indexResolved := -1
	if index != nil {
		if *index < 0 {
			return 0, invalidParamRequest("parameter index must not be negative")
		}
		if *index >= count {
			return 0, paramNotFound("parameter index %d does not exist", *index)
		}
		indexResolved = *index
	}
	idResolved := -1
	if parameterID != "" {
		idx, ok := resolveID(parameterID)
		if !ok {
			return 0, paramNotFound("parameter %q does not exist", parameterID)
		}
		idResolved = idx
	}
	switch {
	case indexResolved >= 0 && idResolved >= 0:
		if indexResolved != idResolved {
			return 0, invalidParamRequest("parameter index %d and parameterId %q refer to different parameters",
				indexResolved, parameterID)
		}
		return indexResolved, nil
	case indexResolved >= 0:
		return indexResolved, nil
	case idResolved >= 0:
		return idResolved, nil
	default:
		return 0, invalidParamRequest("parameter index or parameterId is required")
	}
}

func (p *PluginInstance) paramValueLocked(index int, display string) netpluginhost.ParamValue {
	info := p.host.ParamInfo(index)
	return p.paramValueAtLocked(index, info, p.host.ParamValue(index), display)
}

func (p *PluginInstance) paramValueAtLocked(index int, info pluginhost.ParamInfo, value float32, display string) netpluginhost.ParamValue {
	return netpluginhost.ParamValue{
		Index:       index,
		ParameterID: p.parameterIDLocked(index, info),
		Value:       float64(value),
		Display:     display,
	}
}

// ListParams returns the active instance parameters sorted by Hosted index.
func (p *PluginInstance) ListParams() ([]netpluginhost.ParamInfo, *proto.Error) {
	if p == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	p.paramMu.Lock()
	defer p.paramMu.Unlock()
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	p.refreshParamsLocked()
	p.rebuildParamSnapshotLocked()
	count := p.host.NumParams()
	if count < 0 {
		count = 0
	}
	params := make([]netpluginhost.ParamInfo, 0, count)
	for index := 0; index < count; index++ {
		info := p.host.ParamInfo(index)
		params = append(params, netpluginhost.ParamInfo{
			Index:        index,
			ParameterID:  p.parameterIDLocked(index, info),
			Name:         info.Name,
			ShortName:    info.Short,
			Module:       info.Module,
			Unit:         info.Unit,
			Value:        float64(p.host.ParamValue(index)),
			Display:      p.host.ParamDisplay(index),
			DefaultValue: float64(info.Default),
			StepCount:    int(info.StepCount),
			Automatable:  p.host.CanAutomate(index),
			ReadOnly:     info.ReadOnly,
		})
	}
	return params, nil
}

// GetParam returns one parameter selected by index and/or stable parameterId.
func (p *PluginInstance) GetParam(index *int, parameterID string) (netpluginhost.ParamValue, *proto.Error) {
	if p == nil {
		return netpluginhost.ParamValue{}, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	if perr := validateParamSelector(index, parameterID); perr != nil {
		return netpluginhost.ParamValue{}, perr
	}
	p.paramMu.Lock()
	defer p.paramMu.Unlock()
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return netpluginhost.ParamValue{}, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	p.refreshParamsLocked()
	p.rebuildParamSnapshotLocked()
	resolved, perr := p.resolveParamLocked(index, parameterID)
	if perr != nil {
		return netpluginhost.ParamValue{}, perr
	}
	return p.paramValueLocked(resolved, p.host.ParamDisplay(resolved)), nil
}

// SetParam sets one normalized parameter value and returns the resulting value.
func (p *PluginInstance) SetParam(index *int, parameterID string, value float64) (netpluginhost.ParamValue, *proto.Error) {
	if p == nil {
		return netpluginhost.ParamValue{}, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	if perr := validateParamSelector(index, parameterID); perr != nil {
		return netpluginhost.ParamValue{}, perr
	}
	if perr := validateParamValue(value); perr != nil {
		return netpluginhost.ParamValue{}, perr
	}
	p.paramMu.Lock()
	defer p.paramMu.Unlock()
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return netpluginhost.ParamValue{}, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	p.refreshParamsLocked()
	p.rebuildParamSnapshotLocked()
	resolved, perr := p.resolveParamLocked(index, parameterID)
	if perr != nil {
		return netpluginhost.ParamValue{}, perr
	}
	info := p.host.ParamInfo(resolved)
	if info.ReadOnly {
		return netpluginhost.ParamValue{}, paramReadOnly("parameter %d is read-only", resolved)
	}
	p.host.SetParamValue(resolved, float32(value))
	// Flush deferred main-thread parameter writes and refresh quantized or
	// plugin-updated values before building the response.
	p.refreshParamsLocked()
	snapshot := p.rebuildParamSnapshotLocked()
	if resolved >= p.host.NumParams() {
		return netpluginhost.ParamValue{}, paramNotFound("parameter %d no longer exists after update", resolved)
	}
	info = p.host.ParamInfo(resolved)
	actual := p.host.ParamValue(resolved)
	if snapshot != nil && resolved < len(snapshot.last) && snapshot.last[resolved] != nil {
		known := snapshot.last[resolved]
		known.bits.Store(math.Float32bits(actual))
		known.known.Store(true)
	}
	display := p.host.ParamDisplayAt(resolved, actual)
	return p.paramValueAtLocked(resolved, info, actual, display), nil
}

func (r *runtimeState) listParams() (*netpluginhost.ParamListResult, *proto.Error) {
	if r.instance == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	params, perr := r.instance.ListParams()
	if perr != nil {
		return nil, perr
	}
	return &netpluginhost.ParamListResult{Parameters: params}, nil
}

func (r *runtimeState) getParam(payload *netpluginhost.ParamGet) (*netpluginhost.ParamValue, *proto.Error) {
	if payload == nil {
		return nil, invalid("param.get payload is required")
	}
	if r.instance == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	value, perr := r.instance.GetParam(payload.Index, payload.ParameterID)
	if perr != nil {
		return nil, perr
	}
	return &value, nil
}

func (r *runtimeState) setParam(payload *netpluginhost.ParamSet) (*netpluginhost.ParamValue, *proto.Error) {
	if payload == nil {
		return nil, invalid("param.set payload is required")
	}
	if r.instance == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	value, perr := r.instance.SetParam(payload.Index, payload.ParameterID, payload.Value)
	if perr != nil {
		return nil, perr
	}
	return &value, nil
}
