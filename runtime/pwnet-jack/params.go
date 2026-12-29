package pwnetjack

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/proto"
)

const parameterDisplayLookupTimeout = time.Second

// parameterLog tracks the last known parameter values and cached display
// strings for pwnet-jack logging. It is only accessed from the main control
// goroutine.
type parameterLog struct {
	logger   *logging.Logger
	values   map[string]float64
	displays map[string]string
}

func newParameterLog(logger *logging.Logger) *parameterLog {
	return &parameterLog{
		logger:   logger,
		values:   make(map[string]float64),
		displays: make(map[string]string),
	}
}

func (p *parameterLog) observeList(params []proto.ParamInfo) {
	if p == nil {
		return
	}
	if p.logger != nil {
		p.logger.Infof("parameters: count=%d", len(params))
		for _, param := range params {
			p.logger.Debugf(
				"parameter: index=%d id=%s name=%q shortName=%q module=%q unit=%q value=%g display=%q default=%g stepCount=%d automatable=%v readOnly=%v",
				param.Index, param.ParameterID, param.Name, param.ShortName, param.Module, param.Unit,
				param.Value, param.Display, param.DefaultValue, param.StepCount, param.Automatable, param.ReadOnly,
			)
		}
	}
	for _, param := range params {
		p.values[param.ParameterID] = param.Value
		p.displays[param.ParameterID] = param.Display
	}
}

func (p *parameterLog) recordSet(value *proto.ParamValue) {
	if p == nil || value == nil {
		return
	}
	p.values[value.ParameterID] = value.Value
	p.displays[value.ParameterID] = value.Display
	if p.logger != nil {
		p.logger.Infof("parameter set: index=%d id=%s value=%g display=%q",
			value.Index, value.ParameterID, value.Value, value.Display)
	}
}

func (p *parameterLog) observeChange(ctx context.Context, client *ctl.Client, event *proto.EventParamChanged) {
	if p == nil || event == nil {
		return
	}
	previous, known := p.values[event.ParameterID]
	duplicate := known && previous == event.Value
	p.values[event.ParameterID] = event.Value

	display := event.Display
	indexValue := -1
	if event.Index != nil {
		indexValue = *event.Index
	}
	if display == "" && p.logger != nil && p.logger.Enabled(logging.LevelInfo) && client != nil && ctx != nil && ctx.Err() == nil {
		lookupCtx, cancel := context.WithTimeout(ctx, parameterDisplayLookupTimeout)
		value, err := client.GetParam(lookupCtx, nil, event.ParameterID)
		cancel()
		if err == nil && value != nil {
			display = value.Display
			if indexValue < 0 && value.Index >= 0 {
				indexValue = value.Index
			}
		}
	}
	if display == "" {
		display = p.displays[event.ParameterID]
	}
	if display != "" {
		p.displays[event.ParameterID] = display
	}
	if p.logger == nil {
		return
	}
	index := "-"
	if indexValue >= 0 {
		index = strconv.Itoa(indexValue)
	}
	if duplicate {
		p.logger.Infof("parameter changed: index=%s id=%s value=%g display=%q duplicate=true",
			index, event.ParameterID, event.Value, display)
		return
	}
	p.logger.Infof("parameter changed: index=%s id=%s value=%g display=%q",
		index, event.ParameterID, event.Value, display)
}

func parameterSelector(index *int, parameterID string) string {
	if parameterID != "" {
		return parameterID
	}
	if index != nil {
		return fmt.Sprintf("index:%d", *index)
	}
	return "<unknown>"
}
