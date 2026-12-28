package pwnetpluginhost

import (
	"strings"
	"testing"

	"github.com/nyarla/plugwith/internal/vst2fixture"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/pluginhost"
	"github.com/nyarla/plugwith/network/proto"
)

func TestPluginHostRunRejectsPluginOriginatedEventAndUnknownParamInstance(t *testing.T) {
	var input strings.Builder
	input.Write(frameLine(t, mustRequest(t, "list-1", pluginhost.TypeParamList, &pluginhost.ParamList{})))
	input.Write(frameLine(t, mustRequest(t, "evt-1", pluginhost.TypeEventParamChanged, &pluginhost.EventParamChanged{
		ParameterID: "id:1",
		Value:       0.5,
	})))
	input.Write(frameLine(t, mustRequest(t, "shutdown-1", pluginhost.TypeShutdown, &pluginhost.Shutdown{})))
	var out strings.Builder
	if err := Run(testPluginHostConfig(t), strings.NewReader(input.String()), &out, Options{}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	msgs := readAllMessages(t, []byte(out.String()))
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want 4: %#v", len(msgs), msgs)
	}
	listErr := msgs[1]
	if listErr.Type != pluginhost.TypeError || listErr.ReplyTo != "list-1" || listErr.Error == nil ||
		listErr.Error.Code != proto.ErrorCodeUnknownInstance {
		t.Fatalf("param.list without instance = %#v", listErr)
	}
	eventErr := msgs[2]
	if eventErr.Type != pluginhost.TypeError || eventErr.ReplyTo != "evt-1" || eventErr.Error == nil ||
		eventErr.Error.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("event.param_changed request = %#v", eventErr)
	}
}

func TestPluginHostRunPWN003ParamAndStreamValidation(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	session, _ := startPluginHostTestSession(t, cfg)

	session.expectError(pluginhost.TypeParamList, &pluginhost.ParamList{}, proto.ErrorCodeUnknownInstance)
	session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{
		Plugin: &pluginhost.PluginSelection{Format: pluginhost.PluginFormatCLAP, Path: gainModule},
	})

	listMsg := session.expectSuccess(pluginhost.TypeParamList, &pluginhost.ParamList{})
	list, ok := listMsg.Result.(*pluginhost.ParamListResult)
	if !ok || len(list.Parameters) == 0 {
		t.Fatalf("param.list result = %#v", listMsg.Result)
	}
	foundGain := false
	for _, param := range list.Parameters {
		if param.ParameterID == "id:1" {
			foundGain = true
		}
	}
	if !foundGain {
		t.Fatalf("param.list missing id:1: %+v", list.Parameters)
	}

	zero := 0
	getMsg := session.expectSuccess(pluginhost.TypeParamGet, &pluginhost.ParamGet{Index: &zero, ParameterID: "id:1"})
	getValue, ok := getMsg.Result.(*pluginhost.ParamValue)
	if !ok || getValue.ParameterID != "id:1" || getValue.Index != 0 {
		t.Fatalf("param.get result = %#v", getMsg.Result)
	}
	session.expectError(pluginhost.TypeParamGet, &pluginhost.ParamGet{ParameterID: "id:999"}, proto.ErrorCodeParameterNotFound)
	session.expectError(pluginhost.TypeParamGet, &pluginhost.ParamGet{Index: &zero, ParameterID: "index:0"}, proto.ErrorCodeParameterNotFound)

	setMsg := session.expectSuccess(pluginhost.TypeParamSet, &pluginhost.ParamSet{ParameterID: "id:1", Value: 0.5})
	setValue, ok := setMsg.Result.(*pluginhost.ParamValue)
	if !ok || setValue.Value < 0.49 || setValue.Value > 0.51 {
		t.Fatalf("param.set result = %#v", setMsg.Result)
	}
	session.expectError(pluginhost.TypeParamSet, &pluginhost.ParamSet{ParameterID: "id:3", Value: 0.5}, proto.ErrorCodeParameterReadOnly)
	readOnlyIndex := 2
	session.expectError(pluginhost.TypeParamSet, &pluginhost.ParamSet{Index: &readOnlyIndex, ParameterID: "id:3", Value: 0.5}, proto.ErrorCodeParameterReadOnly)

	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:        1,
		Media:           pluginhost.MediaMIDI,
		SampleRate:      48000,
		FramesPerPacket: 128,
	}, proto.ErrorCodeInvalidMessage) // gain fixture supports MIDI ports but MIDI streaming is PWN-307
	session.expectError(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:   2,
		AudioIn:    uint16PtrValue(1),
		AudioOut:   uint16PtrValue(2),
		SampleRate: 48000,
	}, proto.ErrorCodeInvalidMessage)
	session.expectSuccess(pluginhost.TypeStreamOpen, &pluginhost.StreamOpen{
		StreamID:   3,
		AudioIn:    uint16PtrValue(2),
		AudioOut:   uint16PtrValue(2),
		SampleRate: 48000,
	})
	session.expectSuccess(pluginhost.TypeStreamClose, &pluginhost.StreamClose{StreamID: 3})
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func uint16PtrValue(v uint16) *uint16 { return &v }

func TestPluginHostRunPWN003ConfigDefaultsAndDetectedVST2ID(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	cfg.PluginFormat = pluginhost.PluginFormatCLAP
	cfg.PluginID = "jp.nyarla.plugwith.gain"
	session, _ := startPluginHostTestSession(t, cfg)
	createMsg := session.expectSuccess(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{})
	info, ok := createMsg.Result.(*pluginhost.InstanceInfo)
	if !ok || info.Format != pluginhost.PluginFormatCLAP || info.PluginID != "jp.nyarla.plugwith.gain" {
		t.Fatalf("instance.create result = %#v", createMsg.Result)
	}
	session.expectSuccess(pluginhost.TypeInstanceDestroy, &pluginhost.InstanceDestroy{})
}

func TestPluginHostRunRejectsConfiguredFormatMismatch(t *testing.T) {
	requireNativeFixture(t)
	cfg := pluginTestConfig(t, gainModule)
	cfg.PluginFormat = pluginhost.PluginFormatVST3
	session, _ := startPluginHostTestSession(t, cfg)
	session.expectError(pluginhost.TypeInstanceCreate, &pluginhost.InstanceCreate{}, proto.ErrorCodeInvalidMessage)
	session.expectSuccess(pluginhost.TypeShutdown, &pluginhost.Shutdown{})
	if err := session.waitExit(); err != nil {
		t.Fatalf("Run after shutdown: %v", err)
	}
}

func TestPluginHostRejectsDetectedVST2PluginID(t *testing.T) {
	requireNativeFixture(t)
	pluginPath, err := vst2fixture.Gain()
	if err != nil {
		t.Fatalf("build vst2 gain fixture: %v", err)
	}
	cfg := config.DefaultPluginHostConfig()
	cfg.PluginPath = pluginPath
	cfg.PluginID = "should.not.exist"
	if _, err := NewPluginInstance(cfg); err == nil {
		t.Fatal("NewPluginInstance accepted plugin id for detected vst2")
	} else if !strings.Contains(err.Error(), "vst2") {
		t.Fatalf("NewPluginInstance error = %v, want vst2 id rejection", err)
	}
}
