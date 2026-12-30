package ctl

import (
	"math"
	"testing"

	"github.com/nyarla/plugwith/network/proto"
)

func TestPWN202ParamResultValidation(t *testing.T) {
	validList := &proto.ParamListResult{
		InstanceID: "inst-1",
		Parameters: []proto.ParamInfo{
			{Index: 0, ParameterID: "id:1", Value: 0.5, DefaultValue: 0.5},
			{Index: 1, ParameterID: "id:2", Value: 0, DefaultValue: 1, StepCount: 2},
		},
	}
	if err := validateParamListResult(validList, "inst-1"); err != nil {
		t.Fatalf("valid list rejected: %v", err)
	}
	listCases := []struct {
		name string
		got  *proto.ParamListResult
	}{
		{name: "instance mismatch", got: &proto.ParamListResult{InstanceID: "other", Parameters: []proto.ParamInfo{}}},
		{name: "nil parameters", got: &proto.ParamListResult{InstanceID: "inst-1"}},
		{name: "negative index", got: &proto.ParamListResult{InstanceID: "inst-1", Parameters: []proto.ParamInfo{{Index: -1, ParameterID: "id:1"}}}},
		{name: "unsorted", got: &proto.ParamListResult{InstanceID: "inst-1", Parameters: []proto.ParamInfo{{Index: 1, ParameterID: "id:1"}, {Index: 1, ParameterID: "id:2"}}}},
		{name: "bad parameterId", got: &proto.ParamListResult{InstanceID: "inst-1", Parameters: []proto.ParamInfo{{Index: 0, ParameterID: "gain", Value: 0.5}}}},
		{name: "out of range value", got: &proto.ParamListResult{InstanceID: "inst-1", Parameters: []proto.ParamInfo{{Index: 0, ParameterID: "id:1", Value: 1.5}}}},
		{name: "nan defaultValue", got: &proto.ParamListResult{InstanceID: "inst-1", Parameters: []proto.ParamInfo{{Index: 0, ParameterID: "id:1", Value: 0.5, DefaultValue: math.NaN()}}}},
		{name: "negative stepCount", got: &proto.ParamListResult{InstanceID: "inst-1", Parameters: []proto.ParamInfo{{Index: 0, ParameterID: "id:1", Value: 0.5, StepCount: -1}}}},
	}
	for _, tc := range listCases {
		t.Run("list "+tc.name, func(t *testing.T) {
			if err := validateParamListResult(tc.got, "inst-1"); err == nil {
				t.Fatal("invalid list accepted")
			}
		})
	}

	index := 0
	validValue := &proto.ParamValue{
		InstanceID: "inst-1", Index: 0, ParameterID: "id:1", Value: 0.5,
	}
	if err := validateParamValueResult("param.get", validValue, "inst-1", &index, "id:1"); err != nil {
		t.Fatalf("valid value rejected: %v", err)
	}
	valueCases := []struct {
		name string
		got  *proto.ParamValue
	}{
		{name: "instance mismatch", got: &proto.ParamValue{InstanceID: "other", Index: 0, ParameterID: "id:1", Value: 0.5}},
		{name: "negative index", got: &proto.ParamValue{InstanceID: "inst-1", Index: -1, ParameterID: "id:1", Value: 0.5}},
		{name: "bad parameterId", got: &proto.ParamValue{InstanceID: "inst-1", Index: 0, ParameterID: "gain", Value: 0.5}},
		{name: "out of range value", got: &proto.ParamValue{InstanceID: "inst-1", Index: 0, ParameterID: "id:1", Value: -0.1}},
		{name: "nan value", got: &proto.ParamValue{InstanceID: "inst-1", Index: 0, ParameterID: "id:1", Value: math.NaN()}},
		{name: "index mismatch", got: &proto.ParamValue{InstanceID: "inst-1", Index: 1, ParameterID: "id:1", Value: 0.5}},
		{name: "id mismatch", got: &proto.ParamValue{InstanceID: "inst-1", Index: 0, ParameterID: "id:2", Value: 0.5}},
	}
	for _, tc := range valueCases {
		t.Run("value "+tc.name, func(t *testing.T) {
			if err := validateParamValueResult("param.get", tc.got, "inst-1", &index, "id:1"); err == nil {
				t.Fatal("invalid value accepted")
			}
		})
	}
}
