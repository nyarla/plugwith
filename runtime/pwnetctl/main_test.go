package pwnetctl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/network/audio"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/ctl"
	"github.com/nyarla/plugwith/network/daemon"
	"github.com/nyarla/plugwith/network/fixture"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

const testPluginPath = "/plugins/gain.clap"

type testDaemon struct {
	srv *daemon.Server
	url string
}

func startTestDaemon(t *testing.T, opts daemon.Options) *testDaemon {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv, err := daemon.NewServer(opts)
	if err != nil {
		_ = ln.Close()
		t.Fatalf("NewServer: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	deadline := time.Now().Add(2 * time.Second)
	for srv.Addr() == "" {
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("timed out waiting for daemon address")
		}
		time.Sleep(time.Millisecond)
	}
	t.Cleanup(func() {
		cancel()
		if err := srv.Close(); err != nil {
			t.Errorf("daemon Close: %v", err)
		}
		select {
		case err := <-serveErr:
			if err != nil {
				t.Errorf("daemon Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("daemon Serve did not stop")
		}
	})
	return &testDaemon{srv: srv, url: "ws://" + ln.Addr().String() + transport.DefaultPath}
}

type fakeAgent struct {
	mu            sync.Mutex
	conn          *transport.Conn
	nodeID        string
	endpoint      *proto.UDPEndpoint
	calls         []proto.MessageType
	instanceErr   *proto.Error
	params        []proto.ParamInfo
	paramErrors   map[proto.MessageType]*proto.Error
	instanceReqs  []*proto.InstanceCreate
	paramSetReqs  []*proto.ParamSet
	lastSessionID string
	sessionSeen   chan struct{}
	sessionOnce   sync.Once
}

func defaultCtlTestParams() []proto.ParamInfo {
	return []proto.ParamInfo{
		{
			Index: 0, ParameterID: "id:1", Name: "Gain", ShortName: "Gain", Unit: "dB",
			Value: 0.5, Display: "0.00 dB", DefaultValue: 0.5, Automatable: true,
		},
		{
			Index: 1, ParameterID: "id:2", Name: "Mode", ShortName: "Mode",
			Value: 0, Display: "Off", DefaultValue: 0, StepCount: 2, Automatable: true,
		},
		{
			Index: 2, ParameterID: "id:3", Name: "Status", ShortName: "Status",
			Value: 0, Display: "Locked", DefaultValue: 0, ReadOnly: true,
		},
	}
}

func startFakeAgent(t *testing.T, url string) *fakeAgent {
	t.Helper()
	return startFakeAgentWithCatalog(t, url, []proto.CatalogEntry{{
		Format: proto.FormatCLAP,
		Name:   "gain",
		Path:   testPluginPath,
	}})
}

func startFakeAgentWithCatalog(t *testing.T, url string, catalog []proto.CatalogEntry) *fakeAgent {
	t.Helper()
	f := &fakeAgent{
		endpoint:    &proto.UDPEndpoint{Host: "127.0.0.1", Port: 25000},
		params:      defaultCtlTestParams(),
		sessionSeen: make(chan struct{}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := transport.Dial(ctx, url, transport.ClientOptions{Handler: f.handle})
	if err != nil {
		t.Fatalf("dial agent: %v", err)
	}
	f.conn = conn
	msg, err := conn.Request(ctx, proto.TypeHello, "", &proto.Hello{
		Role:         proto.RoleAgent,
		Name:         "agent-1",
		Capabilities: []string{"vst2", "vst3", "clap"},
		Catalog:      catalog,
	})
	if err != nil {
		t.Fatalf("agent hello: %v", err)
	}
	welcome, ok := msg.Result.(*proto.Welcome)
	if !ok || welcome == nil {
		t.Fatalf("agent welcome = %#v", msg.Result)
	}
	f.nodeID = welcome.NodeID
	t.Cleanup(func() { _ = conn.Close() })
	return f
}

func findCtlTestParam(params []proto.ParamInfo, index *int, parameterID string) (int, proto.ParamInfo, *proto.Error) {
	indexResolved := -1
	if index != nil {
		if *index < 0 || *index >= len(params) {
			return 0, proto.ParamInfo{}, &proto.Error{Code: proto.ErrorCodeParameterNotFound, Message: "parameter index not found"}
		}
		indexResolved = *index
	}
	idResolved := -1
	if parameterID != "" {
		for i := range params {
			if params[i].ParameterID == parameterID {
				idResolved = i
				break
			}
		}
		if idResolved < 0 {
			return 0, proto.ParamInfo{}, &proto.Error{Code: proto.ErrorCodeParameterNotFound, Message: "parameter not found"}
		}
	}
	if indexResolved >= 0 && idResolved >= 0 && indexResolved != idResolved {
		return 0, proto.ParamInfo{}, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "parameter selectors refer to different parameters"}
	}
	if indexResolved < 0 {
		indexResolved = idResolved
	}
	if indexResolved < 0 {
		return 0, proto.ParamInfo{}, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "parameter selector is required"}
	}
	return indexResolved, params[indexResolved], nil
}

func (f *fakeAgent) handle(_ context.Context, req *proto.Message) (any, *proto.Error) {
	f.mu.Lock()
	f.calls = append(f.calls, req.Type)
	if req.SessionID != "" {
		f.lastSessionID = req.SessionID
	}
	instanceErr := f.instanceErr
	nodeID := f.nodeID
	endpoint := cloneTestEndpoint(f.endpoint)
	paramErrs := make(map[proto.MessageType]*proto.Error, len(f.paramErrors))
	for typ, err := range f.paramErrors {
		paramErrs[typ] = err
	}
	f.mu.Unlock()
	switch req.Type {
	case proto.TypeInstanceCreate:
		if instanceErr != nil {
			return nil, instanceErr
		}
		payload, ok := req.Payload.(*proto.InstanceCreate)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "instance payload required"}
		}
		copied := *payload
		f.mu.Lock()
		f.instanceReqs = append(f.instanceReqs, &copied)
		f.mu.Unlock()
		format := payload.Plugin.Format
		if format == "" {
			format = proto.FormatCLAP
		}
		pluginID := payload.Plugin.ID
		if format != proto.FormatVST2 && pluginID == "" {
			pluginID = "jp.nyarla.plugwith.gain"
		}
		return &proto.InstanceInfo{
			InstanceID:      "agent-inst-1",
			NodeID:          nodeID,
			UDPEndpoint:     endpoint,
			Ports:           proto.AudioPorts{AudioIn: 2, AudioOut: 2},
			Format:          format,
			Name:            "Gain",
			Vendor:          "nyarla",
			PluginID:        pluginID,
			SampleRate:      48000,
			FramesPerPacket: 128,
			State:           proto.InstanceCreated,
		}, nil
	case proto.TypeParamList:
		if err := paramErrs[proto.TypeParamList]; err != nil {
			return nil, err
		}
		payload, ok := req.Payload.(*proto.ParamList)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "param.list payload required"}
		}
		f.mu.Lock()
		params := append([]proto.ParamInfo(nil), f.params...)
		f.mu.Unlock()
		return &proto.ParamListResult{InstanceID: payload.InstanceID, Parameters: params}, nil
	case proto.TypeParamGet:
		if err := paramErrs[proto.TypeParamGet]; err != nil {
			return nil, err
		}
		payload, ok := req.Payload.(*proto.ParamGet)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "param.get payload required"}
		}
		f.mu.Lock()
		index, param, perr := findCtlTestParam(f.params, payload.Index, payload.ParameterID)
		f.mu.Unlock()
		if perr != nil {
			return nil, perr
		}
		return &proto.ParamValue{
			InstanceID: payload.InstanceID, Index: index, ParameterID: param.ParameterID,
			Value: param.Value, Display: param.Display,
		}, nil
	case proto.TypeParamSet:
		if err := paramErrs[proto.TypeParamSet]; err != nil {
			return nil, err
		}
		payload, ok := req.Payload.(*proto.ParamSet)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "param.set payload required"}
		}
		f.mu.Lock()
		copied := *payload
		if payload.Index != nil {
			index := *payload.Index
			copied.Index = &index
		}
		f.paramSetReqs = append(f.paramSetReqs, &copied)
		index, param, perr := findCtlTestParam(f.params, payload.Index, payload.ParameterID)
		if perr != nil {
			f.mu.Unlock()
			return nil, perr
		}
		if param.ReadOnly {
			f.mu.Unlock()
			return nil, &proto.Error{Code: proto.ErrorCodeParameterReadOnly, Message: "parameter is read only"}
		}
		param.Value = payload.Value
		if param.Unit != "" {
			param.Display = fmt.Sprintf("%.3f %s", payload.Value, param.Unit)
		} else {
			param.Display = fmt.Sprintf("%.3f", payload.Value)
		}
		f.params[index] = param
		f.mu.Unlock()
		return &proto.ParamValue{
			InstanceID: payload.InstanceID, Index: index, ParameterID: param.ParameterID,
			Value: param.Value, Display: param.Display,
		}, nil
	case proto.TypeStreamOpen:
		payload, _ := req.Payload.(*proto.StreamOpen)
		return &proto.StreamOpenResult{StreamID: payload.StreamID, State: proto.StreamCreated}, nil
	case proto.TypeStreamStart:
		payload, _ := req.Payload.(*proto.StreamStart)
		return &proto.StreamStartResult{StreamID: payload.StreamID, State: proto.StreamStarted}, nil
	case proto.TypeStreamClose:
		payload, _ := req.Payload.(*proto.StreamClose)
		return &proto.StreamCloseResult{StreamID: payload.StreamID, State: proto.StreamStopped}, nil
	case proto.TypeSessionClose:
		f.sessionOnce.Do(func() { close(f.sessionSeen) })
		return &proto.SessionClosed{SessionID: req.SessionID, State: proto.SessionStopped}, nil
	case proto.TypeInstanceDestroy:
		payload, _ := req.Payload.(*proto.InstanceDestroy)
		id := ""
		if payload != nil {
			id = payload.InstanceID
		}
		return &proto.InstanceDestroyed{InstanceID: id, State: proto.InstanceStopped}, nil
	default:
		return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
	}
}

func (f *fakeAgent) setParams(params []proto.ParamInfo) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.params = append([]proto.ParamInfo(nil), params...)
}

func (f *fakeAgent) setParamError(typ proto.MessageType, err *proto.Error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.paramErrors == nil {
		f.paramErrors = make(map[proto.MessageType]*proto.Error)
	}
	f.paramErrors[typ] = err
}

func (f *fakeAgent) instanceRequests() []*proto.InstanceCreate {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*proto.InstanceCreate, len(f.instanceReqs))
	for i, req := range f.instanceReqs {
		copied := *req
		out[i] = &copied
	}
	return out
}

func (f *fakeAgent) paramSetRequests() []*proto.ParamSet {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]*proto.ParamSet, len(f.paramSetReqs))
	for i, req := range f.paramSetReqs {
		copied := *req
		if req.Index != nil {
			index := *req.Index
			copied.Index = &index
		}
		out[i] = &copied
	}
	return out
}

func (f *fakeAgent) lastSession() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastSessionID
}

func (f *fakeAgent) setEndpoint(endpoint *proto.UDPEndpoint) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.endpoint = cloneTestEndpoint(endpoint)
}

func cloneTestEndpoint(endpoint *proto.UDPEndpoint) *proto.UDPEndpoint {
	if endpoint == nil {
		return nil
	}
	copied := *endpoint
	return &copied
}

func (f *fakeAgent) callTypes() []proto.MessageType {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]proto.MessageType(nil), f.calls...)
}

func freeUDPPort(t *testing.T) uint16 {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen UDP: %v", err)
	}
	port := uint16(conn.LocalAddr().(*net.UDPAddr).Port)
	if err := conn.Close(); err != nil {
		t.Fatalf("close UDP: %v", err)
	}
	return port
}

func clientArgs(t *testing.T, url string, extra ...string) []string {
	t.Helper()
	port := freeUDPPort(t)
	args := []string{
		"-daemon-url", url,
		"-node-id", "ctl-cli",
		"-udp-host", "127.0.0.1",
		"-udp-port-min", fmtUint16(port),
		"-udp-port-max", fmtUint16(port),
		"-plugin", testPluginPath,
	}
	return append(args, extra...)
}

func fmtUint16(v uint16) string {
	var buf [5]byte
	n := 0
	if v == 0 {
		return "0"
	}
	var digits [5]byte
	for v > 0 {
		digits[n] = byte('0' + v%10)
		v /= 10
		n++
	}
	for i := 0; i < n; i++ {
		buf[i] = digits[n-1-i]
	}
	return string(buf[:n])
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunCLIHelpAndConfigErrors(t *testing.T) {
	var stderr bytes.Buffer
	if code := runCLI(context.Background(), []string{"-h"}, &stderr); code != 0 {
		t.Fatalf("-h code = %d, stderr = %s", code, stderr.String())
	}
	if code := runCLI(context.Background(), []string{"--help"}, &stderr); code != 0 {
		t.Fatalf("--help code = %d, stderr = %s", code, stderr.String())
	}
	for _, args := range [][]string{
		{},
		{"-unknown"},
		{"-plugin", "gain.clap", "-daemon-url", "http://127.0.0.1:7070/v1/control"},
		{"-plugin", "gain.clap", "-duration", "-1s"},
		{"-plugin", "gain.clap", "-node-id", "  "},
		{"-plugin", "   "},
		{"-plugin", "gain.clap", "extra"},
	} {
		stderr.Reset()
		code := runCLI(context.Background(), args, &stderr)
		if code != 2 {
			t.Fatalf("runCLI(%q) code = %d, want 2 (stderr %q)", args, code, stderr.String())
		}
		if stderr.Len() == 0 {
			t.Fatalf("runCLI(%q) wrote no stderr", args)
		}
	}
}

func TestRunCLICompleteControlSequenceAndCleanup(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, tc.url)
	port := freeUDPPort(t)
	args := []string{
		"-daemon-url", tc.url,
		"-node-id", "ctl-cli",
		"-udp-host", "127.0.0.1",
		"-udp-port-min", fmtUint16(port),
		"-udp-port-max", fmtUint16(port),
		"-plugin", testPluginPath,
		"-duration", "30ms",
	}
	var stderr bytes.Buffer
	start := time.Now()
	code := runCLI(context.Background(), args, &stderr)
	if code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
	if elapsed := time.Since(start); elapsed < 30*time.Millisecond {
		t.Fatalf("runCLI returned before duration elapsed: %v", elapsed)
	}
	if len(tc.srv.Connections()) != 0 {
		t.Fatalf("connections left after run: %#v", tc.srv.Connections())
	}
	sessions := tc.srv.Sessions()
	if len(sessions) != 1 {
		t.Fatalf("sessions = %#v, want 1", sessions)
	}
	session := sessions[0]
	if session.State != proto.SessionStopped || len(session.Instances) != 1 || session.Instances[0].State != proto.InstanceStopped {
		t.Fatalf("session after run = %#v", session)
	}
	select {
	case <-agent.sessionSeen:
	default:
		t.Fatal("agent did not receive session.close")
	}
	calls := agent.callTypes()
	want := []proto.MessageType{
		proto.TypeInstanceCreate,
		proto.TypeStreamOpen,
		proto.TypeStreamStart,
		proto.TypeStreamClose,
		proto.TypeSessionClose,
	}
	if len(calls) != len(want) {
		t.Fatalf("agent calls = %v, want %v", calls, want)
	}
	for i := range want {
		if calls[i] != want[i] {
			t.Fatalf("agent calls = %v, want %v", calls, want)
		}
	}
	waitUntil(t, "control client node removed after exit", func() bool {
		nodes := tc.srv.Nodes()
		return len(nodes) == 1 && nodes[0].Role == proto.RoleAgent
	})
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: int(port)})
	if err != nil {
		t.Fatalf("client UDP port still bound after exit: %v", err)
	}
	_ = conn.Close()
}

func TestRunCLIInstanceFailureExitCodeAndCleanup(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, tc.url)
	agent.mu.Lock()
	agent.instanceErr = &proto.Error{Code: proto.ErrorCodePluginLoadFailed, Message: "cannot load gain"}
	agent.mu.Unlock()
	args := clientArgs(t, tc.url)
	var stderr bytes.Buffer
	code := runCLI(context.Background(), args, &stderr)
	if code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if !bytes.Contains(stderr.Bytes(), []byte("pwnetctl:")) ||
		!bytes.Contains(stderr.Bytes(), []byte("instance.create")) ||
		!bytes.Contains(stderr.Bytes(), []byte("plugin_load_failed")) {
		t.Fatalf("stderr = %q", stderr.String())
	}
	sessions := tc.srv.Sessions()
	if len(sessions) != 1 || sessions[0].State != proto.SessionStopped {
		t.Fatalf("sessions after failure = %#v", sessions)
	}
	if len(tc.srv.Connections()) != 0 {
		t.Fatalf("connections after failure = %#v", tc.srv.Connections())
	}
	select {
	case <-agent.sessionSeen:
		t.Fatal("agent received session.close with no created instance")
	default:
	}
	waitUntil(t, "control client node removed after failure", func() bool {
		nodes := tc.srv.Nodes()
		return len(nodes) == 1 && nodes[0].Role == proto.RoleAgent
	})
}

func TestRunCLICancelDuringStreamCleansUp(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, tc.url)
	args := clientArgs(t, tc.url, "-duration", "10s")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() { codeCh <- runCLIWithOptions(ctx, args, ctl.Options{}, &stderr) }()

	waitUntil(t, "active connection", func() bool {
		conns := tc.srv.Connections()
		return len(conns) == 1 && conns[0].State == proto.StreamStarted
	})
	cancel()
	select {
	case code := <-codeCh:
		if code != 0 {
			t.Fatalf("runCLI code after cancel = %d, stderr = %s", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runCLI hung after cancel")
	}
	if len(tc.srv.Connections()) != 0 {
		t.Fatalf("connections after cancel = %#v", tc.srv.Connections())
	}
	sessions := tc.srv.Sessions()
	if len(sessions) != 1 || sessions[0].State != proto.SessionStopped || sessions[0].Instances[0].State != proto.InstanceStopped {
		t.Fatalf("sessions after cancel = %#v", sessions)
	}
	select {
	case <-agent.sessionSeen:
	default:
		t.Fatal("agent did not receive session.close after cancel")
	}
	waitUntil(t, "control client node removed after cancel", func() bool {
		nodes := tc.srv.Nodes()
		return len(nodes) == 1 && nodes[0].Role == proto.RoleAgent
	})
}

func TestRunCLIEventFailureDuringStream(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, tc.url)
	args := clientArgs(t, tc.url, "-duration", "10s")
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() { codeCh <- runCLI(context.Background(), args, &stderr) }()

	var sessionID string
	var streamID uint64
	waitUntil(t, "active connection", func() bool {
		sessions := tc.srv.Sessions()
		if len(sessions) != 1 {
			return false
		}
		conns := tc.srv.Connections()
		if len(conns) != 1 || conns[0].State != proto.StreamStarted {
			return false
		}
		sessionID = sessions[0].ID
		streamID = conns[0].StreamID
		return true
	})
	if err := agent.conn.SendEvent(context.Background(), proto.TypeEventStreamState, sessionID, &proto.EventStreamState{
		StreamID: streamID,
		State:    proto.StreamFailed,
		Error:    &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "plugin host died"},
	}); err != nil {
		t.Fatalf("send event: %v", err)
	}
	select {
	case code := <-codeCh:
		if code != 1 {
			t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("runCLI did not exit after stream failure event")
	}
	if !bytes.Contains(stderr.Bytes(), []byte("plugin host died")) {
		t.Fatalf("stderr = %q, want plugin host died", stderr.String())
	}
	if len(tc.srv.Connections()) != 0 {
		t.Fatalf("connections after event failure = %#v", tc.srv.Connections())
	}
	sessions := tc.srv.Sessions()
	if len(sessions) != 1 || sessions[0].State != proto.SessionStopped {
		t.Fatalf("sessions after event failure = %#v", sessions)
	}
	select {
	case <-agent.sessionSeen:
	default:
		t.Fatal("agent did not receive session.close after event failure")
	}
}

func TestRunCLIControlTimeout(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	release := make(chan struct{})
	srv := transport.NewServer(transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			switch req.Type {
			case proto.TypeHello:
				return &proto.Welcome{NodeID: "node-ctl"}, nil
			case proto.TypeSessionCreate:
				select {
				case <-release:
				case <-time.After(500 * time.Millisecond):
				}
				return &proto.SessionCreated{SessionID: "s-late", State: proto.SessionConfiguring}, nil
			default:
				return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "no"}
			}
		},
	})
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	t.Cleanup(func() {
		close(release)
		cancel()
		<-serveErr
	})
	args := clientArgs(t, "ws://"+ln.Addr().String()+transport.DefaultPath)
	var stderr bytes.Buffer
	start := time.Now()
	code := runCLIWithOptions(context.Background(), args, ctl.Options{RequestTimeout: 100 * time.Millisecond}, &stderr)
	if code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout run took %v", elapsed)
	}
	if !bytes.Contains(stderr.Bytes(), []byte("session.create")) ||
		!bytes.Contains(stderr.Bytes(), []byte("timeout")) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunCLICancelDuringStartReturnsSuccess(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 2)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- conn
		}
	}()
	var held []net.Conn
	defer func() {
		for _, conn := range held {
			_ = conn.Close()
		}
	}()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	args := clientArgs(t, "ws://"+ln.Addr().String()+transport.DefaultPath)
	go func() { codeCh <- runCLIWithOptions(ctx, args, ctl.Options{}, &stderr) }()

	select {
	case conn := <-accepted:
		held = append(held, conn)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for control client TCP connection")
	}
	cancel()
	select {
	case code := <-codeCh:
		if code != 0 {
			t.Fatalf("runCLI code during Start cancel = %d, want 0 (stderr %s)", code, stderr.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runCLI hung after cancel during Start")
	}
}

func TestRunRejectsMissingPluginSelection(t *testing.T) {
	if err := Run(context.Background(), []string{"-daemon-url", "ws://127.0.0.1:7070/v1/control"}, Options{}, nil); err == nil {
		t.Fatal("Run without -plugin succeeded")
	}
}

func TestRunRejectsInvalidOptions(t *testing.T) {
	if err := Run(context.Background(), clientArgs(t, "ws://127.0.0.1:1/v1/control"), Options{RequestTimeout: -1}, nil); err == nil {
		t.Fatal("Run with invalid options succeeded")
	}
}

var _ = config.ErrMissingField

func TestRunCLIPseudoAudioRoundTrip(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, tc.url)
	peer, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("listen UDP peer: %v", err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	agent.setEndpoint(&proto.UDPEndpoint{
		Host: "127.0.0.1",
		Port: uint16(peer.LocalAddr().(*net.UDPAddr).Port),
	})

	peerDone := make(chan error, 1)
	go func() {
		peerDone <- runCLIAudioPeer(peer)
	}()
	outputPath := filepath.Join(t.TempDir(), "pseudo-output.json")
	args := clientArgs(t, tc.url, "-duration", "200ms", "-output", outputPath)
	var stderr bytes.Buffer
	code := runCLI(context.Background(), args, &stderr)
	if code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
	select {
	case err := <-peerDone:
		if err != nil {
			t.Fatalf("audio peer: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for audio peer")
	}
	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read pseudo output: %v", err)
	}
	var out ctl.PseudoOutput
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("decode pseudo output: %v", err)
	}
	if out.StreamID == 0 || out.SampleRate != fixture.SampleRate ||
		out.Channels != fixture.Channels || out.FramesPerPacket != fixture.FramesPerPacket ||
		out.Packets != fixture.Blocks || out.Frames != fixture.Frames ||
		out.Sent != fixture.Blocks || out.SendErrors != 0 || out.Dropped != 0 {
		t.Fatalf("pseudo output metadata = %+v", out)
	}
	golden, err := fixture.LoadGolden()
	if err != nil {
		t.Fatalf("LoadGolden: %v", err)
	}
	if err := fixture.CompareSamples(out.Samples, golden.Samples); err != nil {
		t.Fatalf("pseudo output samples: %v", err)
	}
}

func TestRunCLIOutputWriteFailureExitCode(t *testing.T) {
	tc := startTestDaemon(t, daemon.Options{})
	agent := startFakeAgent(t, tc.url)
	args := clientArgs(t, tc.url, "-output", filepath.Join(t.TempDir(), "missing", "out.json"))
	var stderr bytes.Buffer
	code := runCLI(context.Background(), args, &stderr)
	if code != 1 {
		t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
	}
	if !bytes.Contains(stderr.Bytes(), []byte("output")) {
		t.Fatalf("stderr = %q, want output error", stderr.String())
	}
	sessions := tc.srv.Sessions()
	if len(sessions) != 1 || sessions[0].State != proto.SessionStopped {
		t.Fatalf("sessions after output failure = %#v", sessions)
	}
	select {
	case <-agent.sessionSeen:
	default:
		t.Fatal("agent did not receive session.close after output failure")
	}
}

func runCLIAudioPeer(peer *net.UDPConn) error {
	codec := audio.DefaultCodec()
	golden, err := fixture.LoadGolden()
	if err != nil {
		return err
	}
	readBuf := make([]byte, audio.MaxPacketSize+16)
	samples := make([]float32, fixture.Channels*fixture.FramesPerPacket)
	var streamID uint64
	var clientAddr *net.UDPAddr
	for block := 0; block < fixture.Blocks; block++ {
		if err := peer.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			return err
		}
		n, from, err := peer.ReadFromUDP(readBuf)
		if err != nil {
			return err
		}
		header, err := audio.DecodeHeader(readBuf[:n])
		if err != nil {
			return err
		}
		if header.StreamID == 0 || (streamID != 0 && header.StreamID != streamID) {
			return fmt.Errorf("unexpected stream id %d", header.StreamID)
		}
		streamID = header.StreamID
		packet, err := codec.DecodeAudioInto(samples, readBuf[:n], streamID)
		if err != nil {
			return err
		}
		if packet.Sequence != uint32(block) || packet.SamplePos != uint64(block*fixture.FramesPerPacket) ||
			packet.Frames != audio.FramesPerPacket {
			return fmt.Errorf("input %d header = %+v", block, packet)
		}
		wantInput, err := fixture.InputBlock(block)
		if err != nil {
			return err
		}
		if err := fixture.CompareSamples(packet.Samples, wantInput); err != nil {
			return err
		}
		wantOutput, err := golden.Block(block)
		if err != nil {
			return err
		}
		encoded, err := codec.EncodeAudio(audio.AudioPacket{
			StreamID:  streamID,
			Sequence:  packet.Sequence,
			SamplePos: packet.SamplePos,
			Frames:    packet.Frames,
			Samples:   wantOutput,
		})
		if err != nil {
			return err
		}
		if _, err := peer.WriteToUDP(encoded, from); err != nil {
			return err
		}
		clientAddr = from
	}
	if clientAddr == nil {
		return fmt.Errorf("no control client address observed")
	}
	return nil
}
