package pwnetpluginhost

import (
	"fmt"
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
	resolveID := func(id string) (int, bool) {
		prefix, value, ok := strings.Cut(id, ":")
		if !ok {
			return 0, false
		}
		number, err := strconv.ParseUint(value, 10, 32)
		if err != nil {
			return 0, false
		}
		if p.format == netpluginhost.PluginFormatVST2 {
			if prefix != "index" {
				return 0, false
			}
			idx := int(number)
			if idx < 0 || idx >= count {
				return 0, false
			}
			return idx, true
		}
		if prefix != "id" {
			return 0, false
		}
		want := uint32(number)
		for i := 0; i < count; i++ {
			if p.host.ParamInfo(i).ID == want {
				return i, true
			}
		}
		return 0, false
	}

	indexResolved := -1
	if index != nil {
		if *index < 0 || *index >= count {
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
	return netpluginhost.ParamValue{
		Index:       index,
		ParameterID: p.parameterIDLocked(index, info),
		Value:       float64(p.host.ParamValue(index)),
		Display:     display,
	}
}

// ListParams returns the active instance parameters sorted by Hosted index.
func (p *PluginInstance) ListParams() ([]netpluginhost.ParamInfo, *proto.Error) {
	if p == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	count := p.host.NumParams()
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
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return netpluginhost.ParamValue{}, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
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
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.host == nil {
		return netpluginhost.ParamValue{}, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	resolved, perr := p.resolveParamLocked(index, parameterID)
	if perr != nil {
		return netpluginhost.ParamValue{}, perr
	}
	info := p.host.ParamInfo(resolved)
	if info.ReadOnly {
		return netpluginhost.ParamValue{}, paramReadOnly("parameter %d is read-only", resolved)
	}
	p.host.SetParamValue(resolved, float32(value))
	display := p.host.ParamDisplayAt(resolved, float32(value))
	return p.paramValueLocked(resolved, display), nil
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
	if r.instance == nil {
		return nil, &proto.Error{Code: proto.ErrorCodeUnknownInstance, Message: "pluginHost has no active plugin instance"}
	}
	value, perr := r.instance.SetParam(payload.Index, payload.ParameterID, payload.Value)
	if perr != nil {
		return nil, perr
	}
	return &value, nil
}
