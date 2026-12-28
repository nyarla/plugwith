package ctl

import (
	"context"
	"strings"

	"github.com/nyarla/plugwith/network/proto"
)

// SetParam sends param.set for the active instance and returns the resulting
// parameter value. The client stores one active instance, so the caller only
// supplies the selector and normalized value.
func (c *Client) SetParam(ctx context.Context, index *int, parameterID string, value float64) (*proto.ParamValue, error) {
	c.mu.Lock()
	sessionID := c.sessionID
	instance := cloneInstance(c.instance)
	c.mu.Unlock()
	if sessionID == "" {
		return nil, protoError(proto.ErrorCodeUnknownSession, "no active session")
	}
	if instance == nil {
		return nil, protoError(proto.ErrorCodeUnknownInstance, "no active instance")
	}
	payload := &proto.ParamSet{
		InstanceID:  instance.InstanceID,
		Index:       index,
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
	if strings.TrimSpace(result.InstanceID) != "" && result.InstanceID != instance.InstanceID {
		return nil, protoError(proto.ErrorCodeInvalidMessage,
			"param.set returned instanceId %q for %q", result.InstanceID, instance.InstanceID)
	}
	if strings.TrimSpace(result.ParameterID) == "" {
		return nil, protoError(proto.ErrorCodeInvalidMessage, "param.set returned an empty parameterId")
	}
	return &proto.ParamValue{
		InstanceID:  instance.InstanceID,
		Index:       result.Index,
		ParameterID: result.ParameterID,
		Value:       result.Value,
		Display:     result.Display,
	}, nil
}
