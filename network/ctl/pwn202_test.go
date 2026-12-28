package ctl_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

func ctlPwn202ErrorCode(t *testing.T, err error) proto.ErrorCode {
	t.Helper()
	if err == nil {
		t.Fatal("error = nil, want protocol error")
	}
	perr, ok := proto.AsError(err)
	if !ok || perr == nil {
		t.Fatalf("error = %v, want *proto.Error", err)
	}
	return perr.Code
}

func TestPWN202CtlParamAPIAndForwarding(t *testing.T) {
	_, url := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, url)
	cfg := testCtlConfig(t, url)
	c, err := ctl.Start(context.Background(), cfg, ctl.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()

	if _, err := c.ListParams(context.Background()); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeUnknownSession {
		t.Fatalf("ListParams without session error = %v", err)
	}
	if _, err := c.GetParam(context.Background(), nil, "id:1"); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeUnknownSession {
		t.Fatalf("GetParam without session error = %v", err)
	}
	if _, err := c.SetParam(context.Background(), nil, "id:1", 0.25); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeUnknownSession {
		t.Fatalf("SetParam without session error = %v", err)
	}
	created, err := c.CreateSession(context.Background(), "params")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := c.ListParams(context.Background()); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeUnknownInstance {
		t.Fatalf("ListParams without instance error = %v", err)
	}
	if _, err := c.GetParam(context.Background(), nil, "id:1"); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeUnknownInstance {
		t.Fatalf("GetParam without instance error = %v", err)
	}
	if _, err := c.SetParam(context.Background(), nil, "id:1", 0.25); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeUnknownInstance {
		t.Fatalf("SetParam without instance error = %v", err)
	}

	info, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP,
		Path:   testPluginPath,
	}, nil)
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	var mu sync.Mutex
	var forwarded []proto.MessageType
	var forwardedInstances []string
	agent.setParamHook(func(req *proto.Message) (any, *proto.Error, bool) {
		mu.Lock()
		defer mu.Unlock()
		forwarded = append(forwarded, req.Type)
		switch p := req.Payload.(type) {
		case *proto.ParamList:
			forwardedInstances = append(forwardedInstances, p.InstanceID)
		case *proto.ParamGet:
			forwardedInstances = append(forwardedInstances, p.InstanceID)
		case *proto.ParamSet:
			forwardedInstances = append(forwardedInstances, p.InstanceID)
		}
		return nil, nil, false
	})

	list, err := c.ListParams(context.Background())
	if err != nil {
		t.Fatalf("ListParams: %v", err)
	}
	if list.InstanceID != info.InstanceID || len(list.Parameters) != 1 ||
		list.Parameters[0].ParameterID != "id:1" || list.Parameters[0].Value != 0.5 {
		t.Fatalf("ListParams result = %+v", list)
	}
	list.Parameters[0].Value = 0.99
	listAgain, err := c.ListParams(context.Background())
	if err != nil {
		t.Fatalf("ListParams again: %v", err)
	}
	if listAgain.Parameters[0].Value != 0.5 {
		t.Fatalf("ListParams result was not copied: %+v", listAgain)
	}

	index := 0
	got, err := c.GetParam(context.Background(), &index, "id:1")
	if err != nil {
		t.Fatalf("GetParam: %v", err)
	}
	if got.InstanceID != info.InstanceID || got.Index != 0 || got.ParameterID != "id:1" ||
		got.Value != 0.5 || got.Display != "0.00 dB" {
		t.Fatalf("GetParam result = %+v", got)
	}
	got.Value = 0.99
	gotAgain, err := c.GetParam(context.Background(), nil, "id:1")
	if err != nil {
		t.Fatalf("GetParam again: %v", err)
	}
	if gotAgain.Value != 0.5 {
		t.Fatalf("GetParam result was not copied: %+v", gotAgain)
	}

	set, err := c.SetParam(context.Background(), nil, "id:1", 0.25)
	if err != nil {
		t.Fatalf("SetParam: %v", err)
	}
	if set.InstanceID != info.InstanceID || set.ParameterID != "id:1" || set.Value != 0.25 ||
		set.Display != "-6.00 dB" {
		t.Fatalf("SetParam result = %+v", set)
	}

	mu.Lock()
	gotTypes := append([]proto.MessageType(nil), forwarded...)
	gotInstances := append([]string(nil), forwardedInstances...)
	mu.Unlock()
	if len(gotTypes) != 5 {
		t.Fatalf("forwarded param requests = %v, want 5", gotTypes)
	}
	for _, instanceID := range gotInstances {
		if instanceID == info.InstanceID || instanceID == "" {
			t.Fatalf("agent received non-agent instance ID %q (daemon=%q)", instanceID, info.InstanceID)
		}
	}

	for _, bad := range []struct {
		name string
		call func() error
	}{
		{name: "get without selector", call: func() error {
			_, err := c.GetParam(context.Background(), nil, "")
			return err
		}},
		{name: "set with invalid value", call: func() error {
			_, err := c.SetParam(context.Background(), nil, "id:1", 1.5)
			return err
		}},
	} {
		t.Run(bad.name, func(t *testing.T) {
			if code := ctlPwn202ErrorCode(t, bad.call()); code != proto.ErrorCodeInvalidMessage &&
				code != proto.ErrorCodeInvalidParameterValue {
				t.Fatalf("error code = %s", code)
			}
		})
	}

	if _, err := c.CloseSession(context.Background(), "done"); err != nil {
		t.Fatalf("CloseSession: %v", err)
	}
	if _, err := c.ListParams(context.Background()); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeUnknownSession {
		t.Fatalf("ListParams after close error = %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	_ = created
}

func TestPWN202CtlParamErrorsFromAgent(t *testing.T) {
	srv, url := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, url)
	agent.setParamHook(func(req *proto.Message) (any, *proto.Error, bool) {
		switch req.Type {
		case proto.TypeParamList:
			return nil, &proto.Error{Code: proto.ErrorCodeParameterNotFound, Message: "list failed"}, true
		case proto.TypeParamGet:
			return nil, &proto.Error{Code: proto.ErrorCodeParameterNotFound, Message: "get failed"}, true
		case proto.TypeParamSet:
			return nil, &proto.Error{Code: proto.ErrorCodeParameterReadOnly, Message: "set failed"}, true
		default:
			return nil, nil, false
		}
	})
	cfg := testCtlConfig(t, url)
	c, err := ctl.Start(context.Background(), cfg, ctl.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	if _, err := c.CreateSession(context.Background(), "errors"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP, Path: testPluginPath,
	}, nil); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	if _, err := c.ListParams(context.Background()); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeParameterNotFound {
		t.Fatalf("ListParams error = %v", err)
	}
	if _, err := c.GetParam(context.Background(), nil, "id:1"); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeParameterNotFound {
		t.Fatalf("GetParam error = %v", err)
	}
	if _, err := c.SetParam(context.Background(), nil, "id:1", 0.5); ctlPwn202ErrorCode(t, err) != proto.ErrorCodeParameterReadOnly {
		t.Fatalf("SetParam error = %v", err)
	}
	_ = srv
}

func TestPWN202CtlParamRequestTimeoutAndConcurrency(t *testing.T) {
	srv, url := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, url)
	cfg := testCtlConfig(t, url)
	c, err := ctl.Start(context.Background(), cfg, ctl.Options{RequestTimeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	if _, err := c.CreateSession(context.Background(), "concurrent"); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP, Path: testPluginPath,
	}, nil); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 24)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			ctx := context.Background()
			if _, err := c.ListParams(ctx); err != nil {
				errCh <- err
				return
			}
			index := 0
			if _, err := c.GetParam(ctx, &index, "id:1"); err != nil {
				errCh <- err
				return
			}
			if _, err := c.SetParam(ctx, nil, "id:1", float64(worker%2)*0.5); err != nil {
				errCh <- err
				return
			}
		}(worker)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if err != nil {
			t.Fatalf("concurrent param request: %v", err)
		}
	}

	release := make(chan struct{})
	agent.setParamHook(func(req *proto.Message) (any, *proto.Error, bool) {
		if req.Type != proto.TypeParamGet {
			return nil, nil, false
		}
		select {
		case <-release:
		case <-time.After(2 * time.Second):
		}
		return &proto.ParamValue{
			InstanceID:  req.Payload.(*proto.ParamGet).InstanceID,
			ParameterID: "id:1", Value: 0.5,
		}, nil, true
	})
	start := time.Now()
	if _, err := c.GetParam(context.Background(), nil, "id:1"); err == nil ||
		(!errors.Is(err, transport.ErrTimeout) && !errors.Is(err, context.DeadlineExceeded)) {
		t.Fatalf("GetParam timeout error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("GetParam timeout took %v", elapsed)
	}
	close(release)
	_ = srv
}

func TestPWN202CtlParamChangedEvents(t *testing.T) {
	srv, url := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, url)
	cfg := testCtlConfig(t, url)
	callbacks := make(chan *proto.EventParamChanged, 8)
	rawEvents := make(chan *proto.Message, 8)
	c, err := ctl.Start(context.Background(), cfg, ctl.Options{
		Events: func(msg *proto.Message) {
			select {
			case rawEvents <- msg:
			default:
			}
		},
		ParamChanged: func(event *proto.EventParamChanged) {
			callbacks <- event
		},
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	created, err := c.CreateSession(context.Background(), "events")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	info, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP, Path: testPluginPath,
	}, nil)
	if err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	index := 0
	send := func(payload *proto.EventParamChanged) {
		t.Helper()
		if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged,
			created.SessionID, payload); err != nil {
			t.Fatalf("SendEvent: %v", err)
		}
	}
	// The agent sends its node-local instance ID; the daemon maps it to the
	// daemon-assigned instance ID before forwarding to the session owner.
	send(&proto.EventParamChanged{
		InstanceID: agent.instanceID, ParameterID: "id:1", Value: 0.25,
		Index: &index, Display: "-6 dB",
	})
	// Events for an unknown node-local instance must be dropped by the daemon
	// and must not reach the callback, channel, or raw Events option.
	send(&proto.EventParamChanged{
		InstanceID: "other-instance", ParameterID: "id:1", Value: 0.5,
	})

	var callbackEvent *proto.EventParamChanged
	select {
	case callbackEvent = <-callbacks:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ParamChanged callback")
	}
	if callbackEvent.InstanceID != info.InstanceID || callbackEvent.ParameterID != "id:1" ||
		callbackEvent.Value != 0.25 || callbackEvent.Index == nil || *callbackEvent.Index != 0 ||
		callbackEvent.Display != "-6 dB" {
		t.Fatalf("callback event = %+v", callbackEvent)
	}
	*callbackEvent.Index = 99
	callbackEvent.Value = 0.9

	select {
	case channelEvent := <-c.ParamChanges():
		if channelEvent == nil || channelEvent.InstanceID != info.InstanceID ||
			channelEvent.ParameterID != "id:1" || channelEvent.Value != 0.25 ||
			channelEvent.Index == nil || *channelEvent.Index != 0 ||
			channelEvent.Display != "-6 dB" {
			t.Fatalf("channel event = %+v", channelEvent)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for ParamChanges event")
	}
	select {
	case extra := <-callbacks:
		t.Fatalf("unexpected callback event for other instance: %+v", extra)
	case <-time.After(80 * time.Millisecond):
	}
	select {
	case extra := <-c.ParamChanges():
		t.Fatalf("unexpected channel event for other instance: %+v", extra)
	case <-time.After(80 * time.Millisecond):
	}

	sawRaw := 0
	deadline := time.After(2 * time.Second)
	for sawRaw < 1 {
		select {
		case msg := <-rawEvents:
			if msg.Type == proto.TypeEventParamChanged {
				if payload, ok := msg.Payload.(*proto.EventParamChanged); !ok || payload == nil ||
					payload.InstanceID != info.InstanceID || payload.ParameterID != "id:1" {
					t.Fatalf("raw param_changed event = %#v", msg)
				}
				sawRaw++
			}
		case <-deadline:
			t.Fatalf("raw Events saw %d param_changed messages, want 1", sawRaw)
		}
	}
	select {
	case msg := <-rawEvents:
		if msg.Type == proto.TypeEventParamChanged {
			t.Fatalf("unexpected raw param_changed event for unknown instance: %#v", msg)
		}
	case <-time.After(80 * time.Millisecond):
	}
	_ = srv
}

func TestPWN202CtlParamChangesDoNotBlockControl(t *testing.T) {
	srv, url := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, url)
	cfg := testCtlConfig(t, url)
	c, err := ctl.Start(context.Background(), cfg, ctl.Options{})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer c.Close()
	created, err := c.CreateSession(context.Background(), "flood")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if _, err := c.CreateInstance(context.Background(), proto.PluginSelection{
		Format: proto.FormatCLAP, Path: testPluginPath,
	}, nil); err != nil {
		t.Fatalf("CreateInstance: %v", err)
	}
	// Do not read ParamChanges: more events than its buffer must be dropped
	// without blocking the control connection.
	for i := 0; i < ctl.DefaultParamChangeBuffer+16; i++ {
		if err := agent.conn.SendEvent(context.Background(), proto.TypeEventParamChanged,
			created.SessionID, &proto.EventParamChanged{
				InstanceID: agent.instanceID, ParameterID: "id:1",
				Value: float64(i%2) * 0.5,
			}); err != nil {
			t.Fatalf("SendEvent %d: %v", i, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := c.ListParams(ctx); err != nil {
		t.Fatalf("ListParams after event flood: %v", err)
	}
	_ = srv
}
