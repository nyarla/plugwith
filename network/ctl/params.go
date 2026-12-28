package ctl

import (
	"context"
	"math"
	"strings"

	"github.com/nyarla/plugwith/network/proto"
)

func (c *Client) paramTarget() (string, *proto.InstanceInfo, error) {
	if c == nil {
		return "", nil, protoError(proto.ErrorCodeUnknownSession, "no active session")
	}
	c.mu.Lock()
	sessionID := c.sessionID
	instance := cloneInstance(c.instance)
	c.mu.Unlock()
	if sessionID == "" {
		return "", nil, protoError(proto.ErrorCodeUnknownSession, "no active session")
	}
	if instance == nil {
		return "", nil, protoError(proto.ErrorCodeUnknownInstance, "no active instance")
	}
	return sessionID, instance, nil
}

// ListParams sends param.list for the active instance and returns a copy of
// the validated parameter list in ascending index order.
func (c *Client) ListParams(ctx context.Context) (*proto.ParamListResult, error) {
	sessionID, instance, err := c.paramTarget()
	if err != nil {
		return nil, err
	}
	payload := &proto.ParamList{InstanceID: instance.InstanceID}
	msg, err := c.request(ctx, c.requestTimeout(), proto.TypeParamList, sessionID, payload)
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*proto.ParamListResult)
	if !ok || result == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "param.list returned an unexpected result")
	}
	if err := validateParamListResult(result, instance.InstanceID); err != nil {
		return nil, err
	}
	parameters := make([]proto.ParamInfo, len(result.Parameters))
	copy(parameters, result.Parameters)
	return &proto.ParamListResult{
		InstanceID: instance.InstanceID,
		Parameters: parameters,
	}, nil
}

// GetParam sends param.get for the active instance and returns a copy of the
// validated parameter value. At least one of index and parameterID is required.
func (c *Client) GetParam(ctx context.Context, index *int, parameterID string) (*proto.ParamValue, error) {
	sessionID, instance, err := c.paramTarget()
	if err != nil {
		return nil, err
	}
	payload := &proto.ParamGet{
		InstanceID:  instance.InstanceID,
		Index:       cloneParamIndex(index),
		ParameterID: parameterID,
	}
	msg, err := c.request(ctx, c.requestTimeout(), proto.TypeParamGet, sessionID, payload)
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*proto.ParamValue)
	if !ok || result == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "param.get returned an unexpected result")
	}
	if err := validateParamValueResult("param.get", result, instance.InstanceID, payload.Index, payload.ParameterID); err != nil {
		return nil, err
	}
	return &proto.ParamValue{
		InstanceID:  instance.InstanceID,
		Index:       result.Index,
		ParameterID: result.ParameterID,
		Value:       result.Value,
		Display:     result.Display,
	}, nil
}

// SetParam sends param.set for the active instance and returns a copy of the
// resulting parameter value. The client stores one active instance, so the
// caller only supplies the selector and normalized value.
func (c *Client) SetParam(ctx context.Context, index *int, parameterID string, value float64) (*proto.ParamValue, error) {
	sessionID, instance, err := c.paramTarget()
	if err != nil {
		return nil, err
	}
	payload := &proto.ParamSet{
		InstanceID:  instance.InstanceID,
		Index:       cloneParamIndex(index),
		ParameterID: parameterID,
		Value:       value,
	}
	msg, err := c.request(ctx, c.requestTimeout(), proto.TypeParamSet, sessionID, payload)
	if err != nil {
		return nil, err
	}
	result, ok := msg.Result.(*proto.ParamValue)
	if !ok || result == nil {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "param.set returned an unexpected result")
	}
	if err := validateParamValueResult("param.set", result, instance.InstanceID, payload.Index, payload.ParameterID); err != nil {
		return nil, err
	}
	return &proto.ParamValue{
		InstanceID:  instance.InstanceID,
		Index:       result.Index,
		ParameterID: result.ParameterID,
		Value:       result.Value,
		Display:     result.Display,
	}, nil
}

func cloneParamIndex(index *int) *int {
	if index == nil {
		return nil
	}
	copied := *index
	return &copied
}

func validateParamListResult(result *proto.ParamListResult, instanceID string) error {
	if result == nil {
		return protoError(proto.ErrorCodeInvalidMessage, "param.list result is required")
	}
	if result.InstanceID != instanceID {
		return protoError(proto.ErrorCodeInvalidMessage,
			"param.list returned instanceId %q for %q", result.InstanceID, instanceID)
	}
	if result.Parameters == nil {
		return protoError(proto.ErrorCodeInvalidMessage, "param.list returned no parameters array")
	}
	prevIndex := -1
	for i := range result.Parameters {
		param := &result.Parameters[i]
		if param.Index < 0 {
			return protoError(proto.ErrorCodeInvalidMessage, "param.list returned negative index %d", param.Index)
		}
		if i > 0 && param.Index <= prevIndex {
			return protoError(proto.ErrorCodeInvalidMessage,
				"param.list parameters are not sorted by ascending index")
		}
		if !validParamID(param.ParameterID) {
			return protoError(proto.ErrorCodeInvalidMessage,
				"param.list returned invalid parameterId %q", param.ParameterID)
		}
		if err := validateNormalizedValue("param.list parameter value", param.Value); err != nil {
			return err
		}
		if err := validateNormalizedValue("param.list parameter defaultValue", param.DefaultValue); err != nil {
			return err
		}
		if param.StepCount < 0 {
			return protoError(proto.ErrorCodeInvalidMessage,
				"param.list returned negative stepCount %d", param.StepCount)
		}
		prevIndex = param.Index
	}
	return nil
}

func validateParamValueResult(msgType string, result *proto.ParamValue, instanceID string, reqIndex *int, reqParameterID string) error {
	if result == nil {
		return protoError(proto.ErrorCodeInvalidMessage, "%s result is required", msgType)
	}
	if result.InstanceID != instanceID {
		return protoError(proto.ErrorCodeInvalidMessage,
			"%s returned instanceId %q for %q", msgType, result.InstanceID, instanceID)
	}
	if result.Index < 0 {
		return protoError(proto.ErrorCodeInvalidMessage, "%s returned negative index %d", msgType, result.Index)
	}
	if !validParamID(result.ParameterID) {
		return protoError(proto.ErrorCodeInvalidMessage,
			"%s returned invalid parameterId %q", msgType, result.ParameterID)
	}
	if err := validateNormalizedValue(msgType+" value", result.Value); err != nil {
		return err
	}
	if reqIndex != nil && result.Index != *reqIndex {
		return protoError(proto.ErrorCodeInvalidMessage,
			"%s returned index %d for requested index %d", msgType, result.Index, *reqIndex)
	}
	if reqParameterID != "" && result.ParameterID != reqParameterID {
		return protoError(proto.ErrorCodeInvalidMessage,
			"%s returned parameterId %q for requested %q", msgType, result.ParameterID, reqParameterID)
	}
	return nil
}

func validateNormalizedValue(field string, value float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 1 {
		return protoError(proto.ErrorCodeInvalidMessage, "%s must be finite and between 0 and 1", field)
	}
	return nil
}

func validParamID(id string) bool {
	prefix, value, ok := strings.Cut(id, ":")
	if !ok || (prefix != "index" && prefix != "id") || value == "" {
		return false
	}
	if len(value) > 1 && value[0] == '0' {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	var parsed uint64
	for i := 0; i < len(value); i++ {
		parsed = parsed*10 + uint64(value[i]-'0')
		if parsed > math.MaxUint32 {
			return false
		}
	}
	return true
}
