package pwnetjack

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nyarla/plugwith/logging"
	"github.com/nyarla/plugwith/network/config"
	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type recordedRequest struct {
	Type      proto.MessageType
	SessionID string
	Payload   any
}

type recorder struct {
	mu        sync.Mutex
	requests  []recordedRequest
	jackEvent []string
}

func (r *recorder) addRequest(typ proto.MessageType, sessionID string, payload any) {
	r.mu.Lock()
	r.requests = append(r.requests, recordedRequest{Type: typ, SessionID: sessionID, Payload: payload})
	r.mu.Unlock()
}

func (r *recorder) addJack(event string) {
	r.mu.Lock()
	r.jackEvent = append(r.jackEvent, event)
	r.mu.Unlock()
}

func (r *recorder) requestTypes(includeHeartbeat bool) []proto.MessageType {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]proto.MessageType, 0, len(r.requests))
	for _, req := range r.requests {
		if !includeHeartbeat && req.Type == proto.TypeHeartbeat {
			continue
		}
		out = append(out, req.Type)
	}
	return out
}

func (r *recorder) requestsOfType(typ proto.MessageType) []recordedRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []recordedRequest
	for _, req := range r.requests {
		if req.Type == typ {
			out = append(out, req)
		}
	}
	return out
}

func (r *recorder) jackEvents() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.jackEvent...)
}

type controlServerOptions struct {
	instanceErr        *proto.Error
	instanceSampleRate uint32
	ports              *proto.AudioPorts
	failMedia          proto.MediaType
	failMessage        string
	paramList          []proto.ParamInfo
	paramListErr       *proto.Error
	paramGetErr        *proto.Error
	paramSetErr        map[string]*proto.Error
}

type testControlServer struct {
	url      string
	server   *transport.Server
	recorder *recorder
	connCh   chan *transport.Conn
	opts     controlServerOptions

	mu         sync.Mutex
	connCount  int
	sessionID  string
	instanceID string
	params     []proto.ParamInfo
}

func defaultTestParamList() []proto.ParamInfo {
	return []proto.ParamInfo{
		{
			Index: 0, ParameterID: "id:1", Name: "Gain", ShortName: "Gain", Unit: "dB",
			Value: 0.5, Display: "0.00 dB", DefaultValue: 0.5, Automatable: true,
		},
		{
			Index: 1, ParameterID: "id:2", Name: "Mode", ShortName: "Mode", Unit: "",
			Value: 0, Display: "Off", DefaultValue: 0, StepCount: 2, Automatable: true,
		},
		{
			Index: 2, ParameterID: "id:3", Name: "Status", ShortName: "Status", Unit: "",
			Value: 0, Display: "Locked", DefaultValue: 0, ReadOnly: true,
		},
	}
}

func startTestControlServer(t *testing.T, opts controlServerOptions) *testControlServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	paramList := opts.paramList
	if paramList == nil {
		paramList = defaultTestParamList()
	}
	ts := &testControlServer{
		url:        "ws://" + ln.Addr().String() + transport.DefaultPath,
		recorder:   &recorder{},
		connCh:     make(chan *transport.Conn, 1),
		opts:       opts,
		sessionID:  "sess-1",
		instanceID: "inst-1",
		params:     append([]proto.ParamInfo(nil), paramList...),
	}
	ts.server = transport.NewServer(transport.ServerOptions{
		Handler: ts.handle,
		OnConn: func(conn *transport.Conn) {
			select {
			case ts.connCh <- conn:
			default:
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	serveErr := make(chan error, 1)
	go func() { serveErr <- ts.server.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-serveErr:
			if err != nil {
				t.Errorf("control server Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("control server did not stop")
		}
	})
	return ts
}

func findTestParam(params []proto.ParamInfo, index *int, parameterID string) (int, proto.ParamInfo, bool) {
	indexResolved := -1
	if index != nil {
		if *index < 0 || *index >= len(params) {
			return 0, proto.ParamInfo{}, false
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
			return 0, proto.ParamInfo{}, false
		}
	}
	if indexResolved >= 0 && idResolved >= 0 && indexResolved != idResolved {
		return 0, proto.ParamInfo{}, false
	}
	if indexResolved < 0 {
		indexResolved = idResolved
	}
	if indexResolved < 0 {
		return 0, proto.ParamInfo{}, false
	}
	return indexResolved, params[indexResolved], true
}

func (ts *testControlServer) handle(_ context.Context, req *proto.Message) (any, *proto.Error) {
	ts.recorder.addRequest(req.Type, req.SessionID, req.Payload)
	switch req.Type {
	case proto.TypeHello:
		return &proto.Welcome{NodeID: "node-jack", DaemonID: "daemon-test"}, nil
	case proto.TypeHeartbeat:
		return &proto.HeartbeatAck{}, nil
	case proto.TypeSessionCreate:
		payload, ok := req.Payload.(*proto.SessionCreate)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "session payload required"}
		}
		return &proto.SessionCreated{SessionID: ts.sessionID, State: proto.SessionConfiguring}, nil
	case proto.TypeInstanceCreate:
		if ts.opts.instanceErr != nil {
			return nil, ts.opts.instanceErr
		}
		payload, ok := req.Payload.(*proto.InstanceCreate)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "instance payload required"}
		}
		rate := ts.opts.instanceSampleRate
		if rate == 0 {
			rate = 48000
		}
		frames := payload.FramesPerPacket
		if frames == 0 {
			frames = 128
		}
		ports := proto.AudioPorts{AudioIn: 2, AudioOut: 2, MidiIn: 1, MidiOut: 1}
		if ts.opts.ports != nil {
			ports = *ts.opts.ports
		}
		return &proto.InstanceInfo{
			InstanceID:      ts.instanceID,
			NodeID:          "agent-test",
			Ports:           ports,
			Format:          proto.FormatCLAP,
			Name:            "Test Plugin",
			Vendor:          "nyarla",
			PluginID:        "test.plugin",
			SampleRate:      rate,
			FramesPerPacket: frames,
			State:           proto.InstanceCreated,
		}, nil
	case proto.TypeParamList:
		if ts.opts.paramListErr != nil {
			return nil, ts.opts.paramListErr
		}
		ts.mu.Lock()
		params := append([]proto.ParamInfo(nil), ts.params...)
		ts.mu.Unlock()
		return &proto.ParamListResult{InstanceID: ts.instanceID, Parameters: params}, nil
	case proto.TypeParamGet:
		payload, ok := req.Payload.(*proto.ParamGet)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "param payload required"}
		}
		if ts.opts.paramGetErr != nil {
			return nil, ts.opts.paramGetErr
		}
		ts.mu.Lock()
		index, param, found := findTestParam(ts.params, payload.Index, payload.ParameterID)
		ts.mu.Unlock()
		if !found {
			return nil, &proto.Error{Code: proto.ErrorCodeParameterNotFound, Message: "parameter not found"}
		}
		return &proto.ParamValue{
			InstanceID: ts.instanceID, Index: index, ParameterID: param.ParameterID,
			Value: param.Value, Display: param.Display,
		}, nil
	case proto.TypeParamSet:
		payload, ok := req.Payload.(*proto.ParamSet)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "param payload required"}
		}
		selector := payload.ParameterID
		if selector == "" && payload.Index != nil {
			selector = fmt.Sprintf("index:%d", *payload.Index)
		}
		if err := ts.opts.paramSetErr[selector]; err != nil {
			return nil, err
		}
		ts.mu.Lock()
		defer ts.mu.Unlock()
		index, param, found := findTestParam(ts.params, payload.Index, payload.ParameterID)
		if !found {
			return nil, &proto.Error{Code: proto.ErrorCodeParameterNotFound, Message: "parameter not found"}
		}
		if param.ReadOnly {
			return nil, &proto.Error{Code: proto.ErrorCodeParameterReadOnly, Message: "parameter is read only"}
		}
		param.Value = payload.Value
		param.Display = fmt.Sprintf("%.3f", payload.Value)
		ts.params[index] = param
		return &proto.ParamValue{
			InstanceID: ts.instanceID, Index: index, ParameterID: param.ParameterID,
			Value: param.Value, Display: param.Display,
		}, nil
	case proto.TypeConnectionCreate:
		payload, ok := req.Payload.(*proto.ConnectionCreate)
		if !ok || payload == nil {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "connection payload required"}
		}
		media := payload.Media
		if media == "" {
			media = proto.MediaAudio
		}
		if ts.opts.failMedia != "" && media == ts.opts.failMedia {
			message := ts.opts.failMessage
			if message == "" {
				message = "stream start failed"
			}
			return nil, &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: message}
		}
		ts.mu.Lock()
		ts.connCount++
		n := ts.connCount
		ts.mu.Unlock()
		return &proto.ConnectionInfo{
			ConnectionID: fmt.Sprintf("conn-%d", n),
			StreamID:     uint64(n),
			State:        proto.StreamStarted,
		}, nil
	case proto.TypeConnectionRemove:
		payload, _ := req.Payload.(*proto.ConnectionRemove)
		id := ""
		if payload != nil {
			id = payload.ConnectionID
		}
		return &proto.ConnectionRemoved{ConnectionID: id}, nil
	case proto.TypeInstanceDestroy:
		payload, _ := req.Payload.(*proto.InstanceDestroy)
		id := ts.instanceID
		if payload != nil && payload.InstanceID != "" {
			id = payload.InstanceID
		}
		return &proto.InstanceDestroyed{InstanceID: id, State: proto.InstanceStopped}, nil
	case proto.TypeSessionClose:
		return &proto.SessionClosed{SessionID: ts.sessionID, State: proto.SessionStopped}, nil
	default:
		return nil, &proto.Error{Code: proto.ErrorCodeUnsupportedMessage, Message: "unsupported"}
	}
}

type fakeMIDIEvent struct {
	Port  string
	Frame uint32
	Data  []byte
}

const (
	fakeAudioBufferFrames = 8192
	fakeMaxMIDIEventBytes = 4096
	fakeMaxMIDIOutEvents  = 256
)

type fakeJack struct {
	recorder *recorder

	mu            sync.Mutex
	sampleRate    uint32
	bufferSize    uint32
	failRegister  string
	failActivate  bool
	ports         map[string]JackPort
	activated     bool
	closed        bool
	shutdown      chan struct{}
	shutdownOnce  sync.Once
	callbacks     JackCallbacks
	failMIDIWrite bool

	audioBuffers map[string][]float32

	midiIn       []fakeMIDIInputEvent
	midiOut      []fakeMIDIEvent
	midiOutData  [][]byte
	midiOutCount int
}

type fakeMIDIInputEvent struct {
	Time uint32
	Data []byte
}

func newFakeJack(rec *recorder, sampleRate uint32) *fakeJack {
	f := &fakeJack{
		recorder:     rec,
		sampleRate:   sampleRate,
		bufferSize:   256,
		ports:        make(map[string]JackPort),
		audioBuffers: make(map[string][]float32),
		shutdown:     make(chan struct{}),
	}
	f.midiOut = make([]fakeMIDIEvent, 0, fakeMaxMIDIOutEvents)
	f.midiOutData = make([][]byte, fakeMaxMIDIOutEvents)
	for i := range f.midiOutData {
		f.midiOutData[i] = make([]byte, fakeMaxMIDIEventBytes)
	}
	return f
}

func (f *fakeJack) SampleRate() uint32 { return f.sampleRate }
func (f *fakeJack) BufferSize() uint32 { return f.bufferSize }

func (f *fakeJack) RegisterPort(name, portType string, input bool) (JackPort, error) {
	f.recorder.addJack("jack.register:" + name)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failRegister == name {
		return JackPort{}, errors.New("injected port failure")
	}
	port := JackPort{Name: name, Type: portType, Input: input}
	f.ports[name] = port
	if portType == JackPortTypeAudio {
		if _, ok := f.audioBuffers[name]; !ok {
			f.audioBuffers[name] = make([]float32, fakeAudioBufferFrames)
		}
	}
	return port, nil
}

func (f *fakeJack) UnregisterPort(port JackPort) error {
	f.recorder.addJack("jack.unregister:" + port.Name)
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.ports, port.Name)
	delete(f.audioBuffers, port.Name)
	return nil
}

func (f *fakeJack) SetCallbacks(callbacks JackCallbacks) error {
	f.mu.Lock()
	f.callbacks = callbacks
	f.mu.Unlock()
	return nil
}

func (f *fakeJack) Activate() error {
	f.recorder.addJack("jack.activate")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failActivate {
		return errors.New("injected activate failure")
	}
	f.activated = true
	return nil
}

func (f *fakeJack) Deactivate() error {
	f.recorder.addJack("jack.deactivate")
	f.mu.Lock()
	f.activated = false
	f.mu.Unlock()
	return nil
}

func (f *fakeJack) Close() error {
	f.recorder.addJack("jack.close")
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	return nil
}

func (f *fakeJack) Shutdown() <-chan struct{} { return f.shutdown }

func (f *fakeJack) triggerShutdown() {
	f.shutdownOnce.Do(func() { close(f.shutdown) })
}

func (f *fakeJack) AudioBuffer(port JackPort, nframes uint32) []float32 {
	buf := f.audioBuffers[port.Name]
	if uint32(len(buf)) < nframes {
		return nil
	}
	return buf[:nframes]
}

func (f *fakeJack) ClearMIDI(port JackPort, nframes uint32) {
	f.midiOutCount = 0
	f.midiOut = f.midiOut[:0]
}

func (f *fakeJack) ReadMIDI(port JackPort, nframes uint32, dst []JackMIDIEvent) (int, int) {
	total := len(f.midiIn)
	n := total
	if n > len(dst) {
		n = len(dst)
	}
	for i := 0; i < n; i++ {
		ev := f.midiIn[i]
		out := &dst[i]
		out.Time = ev.Time
		out.Overflow = false
		if len(ev.Data) > cap(out.Data) {
			out.Overflow = true
			out.Data = out.Data[:cap(out.Data)]
			continue
		}
		buf := out.Data[:len(ev.Data)]
		copy(buf, ev.Data)
		out.Data = buf
	}
	f.midiIn = f.midiIn[:0]
	return n, total
}

var errFakeMIDIWrite = errors.New("injected fake JACK MIDI write failure")

func (f *fakeJack) WriteMIDI(port JackPort, frame uint32, data []byte) error {
	if f.failMIDIWrite {
		return errFakeMIDIWrite
	}
	if f.midiOutCount >= len(f.midiOutData) {
		return errors.New("fake JACK MIDI output queue is full")
	}
	if len(data) > fakeMaxMIDIEventBytes {
		return errors.New("fake JACK MIDI event is too large")
	}
	backing := f.midiOutData[f.midiOutCount]
	copy(backing, data)
	f.midiOutCount++
	f.midiOut = append(f.midiOut, fakeMIDIEvent{
		Port:  port.Name,
		Frame: frame,
		Data:  backing[:len(data)],
	})
	return nil
}

func (f *fakeJack) process(frames uint32) int {
	f.mu.Lock()
	cb := f.callbacks.Process
	f.mu.Unlock()
	if cb == nil {
		return 0
	}
	return cb(frames)
}

func (f *fakeJack) triggerBufferSize(frames uint32) int {
	f.mu.Lock()
	cb := f.callbacks.BufferSize
	f.mu.Unlock()
	if cb == nil {
		return 0
	}
	return cb(frames)
}

func (f *fakeJack) triggerSampleRate(rate uint32) int {
	f.mu.Lock()
	cb := f.callbacks.SampleRate
	f.mu.Unlock()
	if cb == nil {
		return 0
	}
	return cb(rate)
}

func (f *fakeJack) triggerXRun() int {
	f.mu.Lock()
	cb := f.callbacks.XRun
	f.mu.Unlock()
	if cb == nil {
		return 0
	}
	return cb()
}

func (f *fakeJack) queueMIDIIn(time uint32, data []byte) {
	copied := append([]byte(nil), data...)
	f.midiIn = append(f.midiIn, fakeMIDIInputEvent{Time: time, Data: copied})
}

func (f *fakeJack) takeMIDIOut() []fakeMIDIEvent {
	out := make([]fakeMIDIEvent, len(f.midiOut))
	for i, ev := range f.midiOut {
		data := append([]byte(nil), ev.Data...)
		out[i] = fakeMIDIEvent{Port: ev.Port, Frame: ev.Frame, Data: data}
	}
	return out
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

func jackArgs(t *testing.T, url string, extra ...string) []string {
	t.Helper()
	port := freeUDPPort(t)
	args := []string{
		"-daemon-url", url,
		"-node-id", "jack-test",
		"-udp-host", "127.0.0.1",
		"-udp-port-min", fmt.Sprintf("%d", port),
		"-udp-port-max", fmt.Sprintf("%d", port),
		"-plugin", "/plugins/test.clap",
		"-name", "test-jack",
	}
	return append(args, extra...)
}

func discardLogger() *logging.Logger {
	logger, err := logging.New(logging.Config{Level: logging.LevelDebug, Output: io.Discard})
	if err != nil {
		panic(err)
	}
	return logger
}

func testOptions(open func(string) (Jack, error)) Options {
	return Options{
		Logger:   discardLogger(),
		OpenJack: open,
	}
}

func waitRecorder(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func countType(rec *recorder, typ proto.MessageType) int {
	return len(rec.requestsOfType(typ))
}

func assertRequests(t *testing.T, got []proto.MessageType, want ...proto.MessageType) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("requests = %v, want %v", got, want)
		}
	}
}

func waitRunCode(t *testing.T, ch <-chan int) int {
	t.Helper()
	select {
	case code := <-ch:
		return code
	case <-time.After(5 * time.Second):
		t.Fatal("pwnet-jack did not exit")
		return -1
	}
}

func TestPWN401ControlSequencePortsAndCleanup(t *testing.T) {
	ts := startTestControlServer(t, controlServerOptions{})
	rec := ts.recorder
	fake := newFakeJack(rec, 48000)
	args := jackArgs(t, ts.url, "-format", "clap", "-plugin-id", "test.plugin", "-target-node-id", "agent-test", "-param", "id:1=0.35")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(ctx, args, testOptions(func(name string) (Jack, error) {
			rec.addJack("jack.open:" + name)
			return fake, nil
		}), &stderr)
	}()

	waitRecorder(t, "audio and MIDI connections", func() bool {
		return countType(rec, proto.TypeConnectionCreate) == 2
	})
	cancel()
	if code := waitRunCode(t, codeCh); code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}

	assertRequests(t, rec.requestTypes(false),
		proto.TypeHello,
		proto.TypeSessionCreate,
		proto.TypeInstanceCreate,
		proto.TypeParamList,
		proto.TypeParamSet,
		proto.TypeConnectionCreate,
		proto.TypeConnectionCreate,
		proto.TypeConnectionRemove,
		proto.TypeConnectionRemove,
		proto.TypeInstanceDestroy,
		proto.TypeSessionClose,
	)

	sessionReq := rec.requestsOfType(proto.TypeSessionCreate)[0].Payload.(*proto.SessionCreate)
	if sessionReq.SampleRate != 48000 {
		t.Fatalf("session sampleRate = %d, want 48000", sessionReq.SampleRate)
	}
	instanceReq := rec.requestsOfType(proto.TypeInstanceCreate)[0].Payload.(*proto.InstanceCreate)
	if instanceReq.Plugin.Format != proto.FormatCLAP || instanceReq.Plugin.Path != "/plugins/test.clap" ||
		instanceReq.Plugin.ID != "test.plugin" || instanceReq.FramesPerPacket != 128 ||
		instanceReq.SampleRate != 48000 {
		t.Fatalf("instance.create payload = %+v", instanceReq)
	}
	if instanceReq.Target == nil || instanceReq.Target.NodeID != "agent-test" {
		t.Fatalf("instance.create target = %+v", instanceReq.Target)
	}
	paramReq := rec.requestsOfType(proto.TypeParamSet)[0].Payload.(*proto.ParamSet)
	if paramReq.ParameterID != "id:1" || paramReq.Value != 0.35 {
		t.Fatalf("param.set payload = %+v", paramReq)
	}
	connReqs := rec.requestsOfType(proto.TypeConnectionCreate)
	audioReq := connReqs[0].Payload.(*proto.ConnectionCreate)
	if audioReq.Media != proto.MediaAudio || audioReq.AudioIn == nil || audioReq.AudioOut == nil ||
		*audioReq.AudioIn != 2 || *audioReq.AudioOut != 2 ||
		audioReq.SampleRate != 48000 || audioReq.FramesPerPacket != 128 {
		t.Fatalf("audio connection.create = %+v", audioReq)
	}
	midiReq := connReqs[1].Payload.(*proto.ConnectionCreate)
	if midiReq.Media != proto.MediaMIDI || midiReq.Channels != 0 || midiReq.AudioIn != nil || midiReq.AudioOut != nil ||
		midiReq.SampleRate != 48000 || midiReq.FramesPerPacket != 128 {
		t.Fatalf("MIDI connection.create = %+v", midiReq)
	}

	wantJack := []string{
		"jack.open:test-jack",
		"jack.register:audio_in_1",
		"jack.register:audio_in_2",
		"jack.register:audio_out_1",
		"jack.register:audio_out_2",
		"jack.register:midi_in",
		"jack.register:midi_out",
		"jack.activate",
		"jack.deactivate",
		"jack.unregister:midi_out",
		"jack.unregister:midi_in",
		"jack.unregister:audio_out_2",
		"jack.unregister:audio_out_1",
		"jack.unregister:audio_in_2",
		"jack.unregister:audio_in_1",
		"jack.close",
	}
	gotJack := rec.jackEvents()
	if len(gotJack) != len(wantJack) {
		t.Fatalf("JACK events = %v, want %v", gotJack, wantJack)
	}
	for i := range wantJack {
		if gotJack[i] != wantJack[i] {
			t.Fatalf("JACK events = %v, want %v", gotJack, wantJack)
		}
	}
}

func TestPWN401AsymmetricAndMIDIOnlyDetection(t *testing.T) {
	tests := []struct {
		name        string
		ports       proto.AudioPorts
		wantAudio   bool
		wantMIDI    bool
		wantIn      uint16
		wantOut     uint16
		wantPortReg []string
	}{
		{
			name:        "asymmetric audio only",
			ports:       proto.AudioPorts{AudioIn: 1, AudioOut: 2},
			wantAudio:   true,
			wantIn:      1,
			wantOut:     2,
			wantPortReg: []string{"audio_in_1", "audio_out_1", "audio_out_2"},
		},
		{
			name:        "MIDI only",
			ports:       proto.AudioPorts{MidiIn: 1, MidiOut: 1},
			wantMIDI:    true,
			wantPortReg: []string{"midi_in", "midi_out"},
		},
		{
			name:        "generator audio and MIDI",
			ports:       proto.AudioPorts{AudioOut: 1, MidiOut: 1},
			wantAudio:   true,
			wantMIDI:    true,
			wantOut:     1,
			wantPortReg: []string{"audio_out_1", "midi_out"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ports := tt.ports
			ts := startTestControlServer(t, controlServerOptions{ports: &ports})
			rec := ts.recorder
			fake := newFakeJack(rec, 48000)
			args := jackArgs(t, ts.url)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var stderr bytes.Buffer
			codeCh := make(chan int, 1)
			go func() {
				codeCh <- runCLIWithOptions(ctx, args, testOptions(func(name string) (Jack, error) {
					rec.addJack("jack.open:" + name)
					return fake, nil
				}), &stderr)
			}()
			wantConn := 0
			if tt.wantAudio {
				wantConn++
			}
			if tt.wantMIDI {
				wantConn++
			}
			waitRecorder(t, "connections", func() bool {
				return countType(rec, proto.TypeConnectionCreate) == wantConn
			})
			cancel()
			if code := waitRunCode(t, codeCh); code != 0 {
				t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
			}
			connReqs := rec.requestsOfType(proto.TypeConnectionCreate)
			i := 0
			if tt.wantAudio {
				audioReq := connReqs[i].Payload.(*proto.ConnectionCreate)
				if audioReq.Media != proto.MediaAudio || *audioReq.AudioIn != tt.wantIn || *audioReq.AudioOut != tt.wantOut {
					t.Fatalf("audio connection = %+v", audioReq)
				}
				i++
			}
			if tt.wantMIDI {
				midiReq := connReqs[i].Payload.(*proto.ConnectionCreate)
				if midiReq.Media != proto.MediaMIDI {
					t.Fatalf("MIDI connection = %+v", midiReq)
				}
			}
			var registered []string
			for _, event := range rec.jackEvents() {
				if strings.HasPrefix(event, "jack.register:") {
					registered = append(registered, strings.TrimPrefix(event, "jack.register:"))
				}
			}
			if len(registered) != len(tt.wantPortReg) {
				t.Fatalf("registered ports = %v, want %v", registered, tt.wantPortReg)
			}
			for i := range tt.wantPortReg {
				if registered[i] != tt.wantPortReg[i] {
					t.Fatalf("registered ports = %v, want %v", registered, tt.wantPortReg)
				}
			}
		})
	}
}

func TestPWN401HandlesJACKShutdownAndControlEvents(t *testing.T) {
	t.Run("JACK shutdown exits cleanly", func(t *testing.T) {
		ts := startTestControlServer(t, controlServerOptions{})
		rec := ts.recorder
		fake := newFakeJack(rec, 48000)
		args := jackArgs(t, ts.url)
		var stderr bytes.Buffer
		codeCh := make(chan int, 1)
		go func() {
			codeCh <- runCLIWithOptions(context.Background(), args, testOptions(func(name string) (Jack, error) {
				rec.addJack("jack.open:" + name)
				return fake, nil
			}), &stderr)
		}()
		waitRecorder(t, "connections", func() bool {
			return countType(rec, proto.TypeConnectionCreate) == 2
		})
		fake.triggerShutdown()
		if code := waitRunCode(t, codeCh); code != 0 {
			t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
		}
		if countType(rec, proto.TypeSessionClose) != 1 || countType(rec, proto.TypeInstanceDestroy) != 1 {
			t.Fatalf("cleanup requests = %v", rec.requestTypes(false))
		}
	})

	tests := []struct {
		name   string
		event  func(conn *transport.Conn, sessionID string) error
		expect string
	}{
		{
			name: "instance lost",
			event: func(conn *transport.Conn, sessionID string) error {
				return conn.SendEvent(context.Background(), proto.TypeEventInstanceLost, sessionID, &proto.EventInstanceLost{
					InstanceID: "inst-1",
					Code:       proto.ErrorCodeNodeUnavailable,
					Message:    "plugin host crashed",
				})
			},
			expect: "instance_lost",
		},
		{
			name: "stream failed",
			event: func(conn *transport.Conn, sessionID string) error {
				return conn.SendEvent(context.Background(), proto.TypeEventStreamState, sessionID, &proto.EventStreamState{
					StreamID: 1,
					State:    proto.StreamFailed,
					Error:    &proto.Error{Code: proto.ErrorCodeNodeUnavailable, Message: "stream died"},
				})
			},
			expect: "stream died",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := startTestControlServer(t, controlServerOptions{})
			rec := ts.recorder
			fake := newFakeJack(rec, 48000)
			args := jackArgs(t, ts.url)
			var stderr bytes.Buffer
			codeCh := make(chan int, 1)
			go func() {
				codeCh <- runCLIWithOptions(context.Background(), args, testOptions(func(name string) (Jack, error) {
					rec.addJack("jack.open:" + name)
					return fake, nil
				}), &stderr)
			}()
			waitRecorder(t, "connections", func() bool {
				return countType(rec, proto.TypeConnectionCreate) == 2
			})
			var conn *transport.Conn
			select {
			case conn = <-ts.connCh:
			case <-time.After(2 * time.Second):
				t.Fatal("timed out waiting for control connection")
			}
			if err := tt.event(conn, ts.sessionID); err != nil {
				t.Fatalf("send event: %v", err)
			}
			if code := waitRunCode(t, codeCh); code != 1 {
				t.Fatalf("runCLI code = %d, want 1 (stderr %s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.expect) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tt.expect)
			}
			if countType(rec, proto.TypeSessionClose) != 1 || countType(rec, proto.TypeInstanceDestroy) != 1 {
				t.Fatalf("cleanup requests = %v", rec.requestTypes(false))
			}
		})
	}
}

func TestPWN401StartupFailureRollbacks(t *testing.T) {
	tests := []struct {
		name       string
		opts       controlServerOptions
		setup      func(*fakeJack)
		extraArgs  []string
		openErr    error
		wantCode   int
		wantErr    string
		wantTypes  []proto.MessageType
		wantNoOpen bool
	}{
		{
			name:       "JACK open failure",
			openErr:    errors.New("jack server unavailable"),
			wantCode:   1,
			wantErr:    "JACK connect",
			wantTypes:  nil,
			wantNoOpen: true,
		},
		{
			name:     "instance create failure",
			opts:     controlServerOptions{instanceErr: &proto.Error{Code: proto.ErrorCodePluginNotFound, Message: "missing plugin"}},
			wantCode: 1,
			wantErr:  "plugin_not_found",
			wantTypes: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeSessionClose,
			},
		},
		{
			name:     "port registration failure",
			setup:    func(f *fakeJack) { f.failRegister = "midi_out" },
			wantCode: 1,
			wantErr:  "register JACK port midi_out",
			wantTypes: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeParamList,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
		{
			name:     "JACK activate failure",
			setup:    func(f *fakeJack) { f.failActivate = true },
			wantCode: 1,
			wantErr:  "JACK activate",
			wantTypes: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeParamList,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
		{
			name:     "MIDI connection failure rolls back audio connection",
			opts:     controlServerOptions{failMedia: proto.MediaMIDI},
			wantCode: 1,
			wantErr:  "stream start failed",
			wantTypes: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeParamList,
				proto.TypeConnectionCreate,
				proto.TypeConnectionCreate,
				proto.TypeConnectionRemove,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
		{
			name:     "instance sample rate mismatch",
			opts:     controlServerOptions{instanceSampleRate: 44100},
			wantCode: 1,
			wantErr:  "does not match JACK sample rate",
			wantTypes: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
		{
			name:     "plugin without ports",
			opts:     controlServerOptions{ports: &proto.AudioPorts{}},
			wantCode: 1,
			wantErr:  "no audio or MIDI ports",
			wantTypes: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
		{
			name:      "frames per packet exceeds instance MTU",
			extraArgs: []string{"-frames-per-packet", "200"},
			wantCode:  1,
			wantErr:   "audio stream configuration",
			wantTypes: []proto.MessageType{
				proto.TypeHello,
				proto.TypeSessionCreate,
				proto.TypeInstanceCreate,
				proto.TypeInstanceDestroy,
				proto.TypeSessionClose,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ts := startTestControlServer(t, tt.opts)
			rec := ts.recorder
			fake := newFakeJack(rec, 48000)
			if tt.setup != nil {
				tt.setup(fake)
			}
			args := jackArgs(t, ts.url, tt.extraArgs...)
			var stderr bytes.Buffer
			opts := testOptions(func(name string) (Jack, error) {
				rec.addJack("jack.open:" + name)
				if tt.openErr != nil {
					return nil, tt.openErr
				}
				return fake, nil
			})
			code := runCLIWithOptions(context.Background(), args, opts, &stderr)
			if code != tt.wantCode {
				t.Fatalf("runCLI code = %d, want %d (stderr %s)", code, tt.wantCode, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.wantErr) {
				t.Fatalf("stderr = %q, want %q", stderr.String(), tt.wantErr)
			}
			assertRequests(t, rec.requestTypes(false), tt.wantTypes...)
			if tt.wantNoOpen {
				events := rec.jackEvents()
				if len(events) != 1 || events[0] != "jack.open:test-jack" {
					t.Fatalf("JACK events after open failure = %v, want open only", events)
				}
			} else {
				events := rec.jackEvents()
				if len(events) == 0 || events[len(events)-1] != "jack.close" {
					t.Fatalf("JACK events = %v, want trailing close", events)
				}
				fake.mu.Lock()
				remaining := len(fake.ports)
				closed := fake.closed
				fake.mu.Unlock()
				if remaining != 0 {
					t.Fatalf("JACK ports left registered = %d", remaining)
				}
				if !closed {
					t.Fatal("JACK client was not closed after failure")
				}
			}
		})
	}
}

func TestPWN401ResolveSelectionFormat(t *testing.T) {
	tests := []struct {
		name string
		cfg  struct {
			format string
			path   string
			id     string
		}
		wantFormat proto.PluginFormat
		wantID     string
	}{
		{
			name:       "explicit format",
			cfg:        struct{ format, path, id string }{"vst3", "/remote/plugin.vst3", "class-id"},
			wantFormat: proto.FormatVST3,
			wantID:     "class-id",
		},
		{
			name:       "local clap extension",
			cfg:        struct{ format, path, id string }{"", "/missing/test.clap", ""},
			wantFormat: proto.FormatCLAP,
		},
		{
			name:       "remote unknown path left empty",
			cfg:        struct{ format, path, id string }{"", "/missing/test.so", "remote-id"},
			wantFormat: "",
			wantID:     "remote-id",
		},
		{
			name:       "explicit vst2",
			cfg:        struct{ format, path, id string }{"vst2", "/remote/test.so", ""},
			wantFormat: proto.FormatVST2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			selection := resolveSelection(configJack(tt.cfg.format, tt.cfg.path, tt.cfg.id))
			if selection.Format != tt.wantFormat || selection.ID != tt.wantID {
				t.Fatalf("resolveSelection = %+v, want format=%q id=%q", selection, tt.wantFormat, tt.wantID)
			}
		})
	}
}

func TestPWN401UsesCatalogResolutionWhenLocalPathUnknown(t *testing.T) {
	ts := startTestControlServer(t, controlServerOptions{})
	rec := ts.recorder
	fake := newFakeJack(rec, 48000)
	p := freeUDPPort(t)
	args := []string{
		"-daemon-url", ts.url,
		"-node-id", "jack-test",
		"-udp-host", "127.0.0.1",
		"-udp-port-min", fmt.Sprintf("%d", p),
		"-udp-port-max", fmt.Sprintf("%d", p),
		"-plugin", "/missing/remote.so",
		"-plugin-id", "remote-plugin-id",
		"-name", "test-jack",
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stderr bytes.Buffer
	codeCh := make(chan int, 1)
	go func() {
		codeCh <- runCLIWithOptions(ctx, args, testOptions(func(name string) (Jack, error) {
			rec.addJack("jack.open:" + name)
			return fake, nil
		}), &stderr)
	}()
	waitRecorder(t, "connections", func() bool {
		return countType(rec, proto.TypeConnectionCreate) == 2
	})
	cancel()
	if code := waitRunCode(t, codeCh); code != 0 {
		t.Fatalf("runCLI code = %d, stderr = %s", code, stderr.String())
	}
	req := rec.requestsOfType(proto.TypeInstanceCreate)[0].Payload.(*proto.InstanceCreate)
	if req.Plugin.Format != "" || req.Plugin.Path != "/missing/remote.so" || req.Plugin.ID != "remote-plugin-id" {
		t.Fatalf("instance.create selection = %+v", req.Plugin)
	}
}

func TestPWN401VersionHelpAndConfigErrors(t *testing.T) {
	var stdout bytes.Buffer
	code := runCLIWithOptions(context.Background(), []string{"-version"}, Options{Stdout: &stdout}, io.Discard)
	if code != 0 {
		t.Fatalf("-version code = %d", code)
	}
	if strings.TrimSpace(stdout.String()) != Version {
		t.Fatalf("-version stdout = %q, want %q", stdout.String(), Version)
	}

	var stderr bytes.Buffer
	if code := runCLIWithOptions(context.Background(), []string{"-h"}, Options{}, &stderr); code != 0 {
		t.Fatalf("-h code = %d", code)
	}
	for _, args := range [][]string{
		{},
		{"-plugin", "/a.clap", "-format", "au"},
		{"-plugin", "/a.so", "-format", "vst2", "-plugin-id", "x"},
		{"-plugin", "/a.clap", "-frames-per-packet", "293"},
		{"-plugin", "/a.clap", "-param", "id:1=2"},
		{"-plugin", "/a.clap", "extra"},
		{"-unknown"},
	} {
		stderr.Reset()
		if code := runCLIWithOptions(context.Background(), args, Options{}, &stderr); code != 2 {
			t.Fatalf("runCLI(%q) code = %d, want 2 (stderr %s)", args, code, stderr.String())
		}
		if stderr.Len() == 0 {
			t.Fatalf("runCLI(%q) wrote no stderr", args)
		}
	}
	stdout.Reset()
	if err := Run(context.Background(), []string{"-version"}, Options{Stdout: &stdout}, io.Discard); err != nil {
		t.Fatalf("Run(-version) = %v", err)
	}
	if strings.TrimSpace(stdout.String()) != Version {
		t.Fatalf("Run(-version) stdout = %q, want %q", stdout.String(), Version)
	}
}

func configJack(format, path, id string) config.JackConfig {
	cfg := config.DefaultJackConfig()
	cfg.PluginFormat = format
	cfg.PluginPath = path
	cfg.PluginID = id
	return cfg
}
