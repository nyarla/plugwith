package transport_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nyarla/plugwith/network/proto"
	"github.com/nyarla/plugwith/network/transport"
)

type testServer struct {
	url      string
	serveErr chan error
	cancel   context.CancelFunc
}

func startTestServer(t *testing.T, opts transport.ServerOptions) *testServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := transport.NewServer(opts)
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ctx, ln)
	}()
	ts := &testServer{
		url:      "ws://" + ln.Addr().String() + transport.DefaultPath,
		serveErr: serveErr,
		cancel:   cancel,
	}
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-serveErr:
			if err != nil {
				t.Errorf("Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("server did not stop")
		}
	})
	return ts
}

func dialTestClient(t *testing.T, rawURL string, opts transport.ClientOptions) *transport.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := transport.Dial(ctx, rawURL, opts)
	if err != nil {
		t.Fatalf("Dial(%s): %v", rawURL, err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return c
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

func receiveEvent(t *testing.T, events <-chan *proto.Message) *proto.Message {
	t.Helper()
	select {
	case msg, ok := <-events:
		if !ok {
			t.Fatal("events channel closed")
		}
		return msg
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for event")
		return nil
	}
}

func TestRequestResponseCorrelation(t *testing.T) {
	slowStarted := make(chan struct{})
	var slowOnce sync.Once
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			hb := req.Payload.(*proto.Heartbeat)
			switch hb.NodeID {
			case "slow":
				slowOnce.Do(func() { close(slowStarted) })
				time.Sleep(120 * time.Millisecond)
				return &proto.HeartbeatAck{ActiveStreams: 11}, nil
			case "fast":
				return &proto.HeartbeatAck{ActiveStreams: 22}, nil
			case "fail":
				return nil, &proto.Error{
					Code:    proto.ErrorCodeNodeUnavailable,
					Message: "node unavailable",
				}
			case "bad-result":
				return &proto.Welcome{NodeID: "wrong"}, nil
			case "panic":
				panic("handler panic")
			default:
				return &proto.HeartbeatAck{ActiveStreams: hb.ActiveStreams}, nil
			}
		},
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{})

	type result struct {
		msg *proto.Message
		err error
	}
	slowResult := make(chan result, 1)
	go func() {
		msg, err := client.RequestWithTimeout(
			context.Background(),
			2*time.Second,
			proto.TypeHeartbeat,
			"",
			&proto.Heartbeat{NodeID: "slow"},
		)
		slowResult <- result{msg: msg, err: err}
	}()

	select {
	case <-slowStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("slow request did not reach handler")
	}

	fastMsg, err := client.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{NodeID: "fast"},
	)
	if err != nil {
		t.Fatalf("fast request: %v", err)
	}
	fastAck, ok := fastMsg.Result.(*proto.HeartbeatAck)
	if !ok || fastAck.ActiveStreams != 22 {
		t.Fatalf("fast result = %#v, want ActiveStreams 22", fastMsg.Result)
	}

	select {
	case res := <-slowResult:
		if res.err != nil {
			t.Fatalf("slow request: %v", res.err)
		}
		slowAck, ok := res.msg.Result.(*proto.HeartbeatAck)
		if !ok || slowAck.ActiveStreams != 11 {
			t.Fatalf("slow result = %#v, want ActiveStreams 11", res.msg.Result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for slow response")
	}

	_, err = client.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{NodeID: "fail"},
	)
	var perr *proto.Error
	if !errors.As(err, &perr) {
		t.Fatalf("failed response error = %T (%v), want *proto.Error", err, err)
	}
	if perr.Code != proto.ErrorCodeNodeUnavailable {
		t.Fatalf("failed response code = %q, want %q", perr.Code, proto.ErrorCodeNodeUnavailable)
	}

	for _, nodeID := range []string{"bad-result", "panic"} {
		_, err = client.RequestWithTimeout(
			context.Background(),
			2*time.Second,
			proto.TypeHeartbeat,
			"",
			&proto.Heartbeat{NodeID: nodeID},
		)
		perr = nil
		if !errors.As(err, &perr) {
			t.Fatalf("%s error = %T (%v), want *proto.Error", nodeID, err, err)
		}
		if perr.Code != proto.ErrorCodeInvalidMessage {
			t.Fatalf("%s error code = %q, want %q", nodeID, perr.Code, proto.ErrorCodeInvalidMessage)
		}
	}

	_, err = client.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{Load: -1},
	)
	perr = nil
	if !errors.As(err, &perr) || perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("local validation error = %v, want invalid_message", err)
	}

	msg, err := client.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{NodeID: "ok", ActiveStreams: 5},
	)
	if err != nil {
		t.Fatalf("request after error: %v", err)
	}
	ack, ok := msg.Result.(*proto.HeartbeatAck)
	if !ok || ack.ActiveStreams != 5 {
		t.Fatalf("result after error = %#v, want ActiveStreams 5", msg.Result)
	}
}

func TestConcurrentRequests(t *testing.T) {
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			hb := req.Payload.(*proto.Heartbeat)
			index, err := strconv.Atoi(hb.NodeID)
			if err != nil {
				return nil, &proto.Error{
					Code:    proto.ErrorCodeInvalidMessage,
					Message: err.Error(),
				}
			}
			time.Sleep(time.Duration(index%4) * 10 * time.Millisecond)
			return &proto.HeartbeatAck{ActiveStreams: index}, nil
		},
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{})

	const requests = 24
	var wg sync.WaitGroup
	errs := make(chan error, requests)
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			msg, err := client.RequestWithTimeout(
				context.Background(),
				5*time.Second,
				proto.TypeHeartbeat,
				"",
				&proto.Heartbeat{NodeID: strconv.Itoa(index)},
			)
			if err != nil {
				errs <- fmt.Errorf("request %d: %w", index, err)
				return
			}
			ack, ok := msg.Result.(*proto.HeartbeatAck)
			if !ok {
				errs <- fmt.Errorf("request %d: result %T", index, msg.Result)
				return
			}
			if ack.ActiveStreams != index {
				errs <- fmt.Errorf("request %d: got ActiveStreams %d", index, ack.ActiveStreams)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestRequestTimeoutKeepsConnectionUsable(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseHang := func() {
		releaseOnce.Do(func() { close(release) })
	}
	defer releaseHang()

	started := make(chan struct{})
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			hb := req.Payload.(*proto.Heartbeat)
			if hb.NodeID == "hang" {
				close(started)
				<-release
				return &proto.HeartbeatAck{ActiveStreams: 99}, nil
			}
			return &proto.HeartbeatAck{ActiveStreams: 3}, nil
		},
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{})

	begin := time.Now()
	_, err := client.RequestWithTimeout(
		context.Background(),
		50*time.Millisecond,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{NodeID: "hang"},
	)
	if !errors.Is(err, transport.ErrTimeout) {
		t.Fatalf("timeout error = %v, want ErrTimeout", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed := time.Since(begin); elapsed < 30*time.Millisecond {
		t.Fatalf("timeout returned too early: %s", elapsed)
	}

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("hang request did not reach handler")
	}

	for _, timeout := range []time.Duration{0, -time.Millisecond} {
		_, err = client.RequestWithTimeout(
			context.Background(),
			timeout,
			proto.TypeHeartbeat,
			"",
			&proto.Heartbeat{NodeID: "ok"},
		)
		if !errors.Is(err, transport.ErrTimeout) {
			t.Fatalf("timeout %s error = %v, want ErrTimeout", timeout, err)
		}
	}

	releaseHang()
	msg, err := client.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{NodeID: "ok"},
	)
	if err != nil {
		t.Fatalf("request after timeout: %v", err)
	}
	ack, ok := msg.Result.(*proto.HeartbeatAck)
	if !ok || ack.ActiveStreams != 3 {
		t.Fatalf("result after timeout = %#v, want ActiveStreams 3", msg.Result)
	}
}

func TestCallerContextCancellationKeepsConnection(t *testing.T) {
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{ActiveStreams: 4}, nil
		},
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{})

	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := client.SendEvent(canceled, proto.TypeEventInstanceLost, "s-1", &proto.EventInstanceLost{
		InstanceID: "inst-1",
	}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SendEvent with canceled context = %v, want context.Canceled", err)
	}
	if _, err := client.Request(canceled, proto.TypeHeartbeat, "", &proto.Heartbeat{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("Request with canceled context = %v, want context.Canceled", err)
	}

	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	if err := client.SendEvent(expired, proto.TypeEventInstanceLost, "s-1", &proto.EventInstanceLost{
		InstanceID: "inst-1",
	}); !errors.Is(err, transport.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("SendEvent with expired context = %v, want ErrTimeout and context.DeadlineExceeded", err)
	}

	select {
	case <-client.Done():
		t.Fatalf("connection closed after caller context error: %v", client.Err())
	default:
	}
	msg, err := client.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{},
	)
	if err != nil {
		t.Fatalf("request after caller context error: %v", err)
	}
	ack, ok := msg.Result.(*proto.HeartbeatAck)
	if !ok || ack.ActiveStreams != 4 {
		t.Fatalf("result after caller context error = %#v, want ActiveStreams 4", msg.Result)
	}
}

func TestBidirectionalRequest(t *testing.T) {
	type result struct {
		msg *proto.Message
		err error
	}
	serverResult := make(chan result, 1)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{ActiveStreams: 1}, nil
		},
		OnConn: func(conn *transport.Conn) {
			go func() {
				msg, err := conn.RequestWithTimeout(
					context.Background(),
					2*time.Second,
					proto.TypeHeartbeat,
					"",
					&proto.Heartbeat{NodeID: "server"},
				)
				serverResult <- result{msg: msg, err: err}
			}()
		},
	})

	_ = dialTestClient(t, server.url, transport.ClientOptions{
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			hb := req.Payload.(*proto.Heartbeat)
			if hb.NodeID != "server" {
				return nil, &proto.Error{
					Code:    proto.ErrorCodeInvalidMessage,
					Message: "unexpected nodeId",
				}
			}
			return &proto.HeartbeatAck{ActiveStreams: 7}, nil
		},
	})

	select {
	case res := <-serverResult:
		if res.err != nil {
			t.Fatalf("server-initiated request: %v", res.err)
		}
		ack, ok := res.msg.Result.(*proto.HeartbeatAck)
		if !ok || ack.ActiveStreams != 7 {
			t.Fatalf("server-initiated result = %#v, want ActiveStreams 7", res.msg.Result)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for server-initiated request")
	}
}

func TestEventDelivery(t *testing.T) {
	serverConns := make(chan *transport.Conn, 1)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{})
	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.SendEvent(ctx, proto.TypeEventInstanceLost, "s-1", &proto.EventInstanceLost{
		InstanceID: "inst-1",
		Code:       proto.ErrorCodeTimeout,
		Message:    "lost",
	}); err != nil {
		t.Fatalf("SendEvent instance_lost: %v", err)
	}
	if err := client.SendEvent(ctx, proto.TypeEventStreamState, "s-1", &proto.EventStreamState{
		StreamID:        7,
		State:           proto.StreamStarted,
		PacketsReceived: 12,
	}); err != nil {
		t.Fatalf("SendEvent stream_state: %v", err)
	}

	first := receiveEvent(t, serverConn.Events())
	if first.Type != proto.TypeEventInstanceLost {
		t.Fatalf("first event type = %q, want %q", first.Type, proto.TypeEventInstanceLost)
	}
	lost, ok := first.Payload.(*proto.EventInstanceLost)
	if !ok || lost.InstanceID != "inst-1" || lost.Code != proto.ErrorCodeTimeout {
		t.Fatalf("first event payload = %#v", first.Payload)
	}
	second := receiveEvent(t, serverConn.Events())
	if second.Type != proto.TypeEventStreamState {
		t.Fatalf("second event type = %q, want %q", second.Type, proto.TypeEventStreamState)
	}
	state, ok := second.Payload.(*proto.EventStreamState)
	if !ok || state.StreamID != 7 || state.PacketsReceived != 12 {
		t.Fatalf("second event payload = %#v", second.Payload)
	}

	if err := serverConn.SendEvent(ctx, proto.TypeEventParamChanged, "s-1", &proto.EventParamChanged{
		InstanceID:  "inst-1",
		ParameterID: "gain",
		Value:       0.5,
	}); err != nil {
		t.Fatalf("server SendEvent: %v", err)
	}
	fromServer := receiveEvent(t, client.Events())
	if fromServer.Type != proto.TypeEventParamChanged {
		t.Fatalf("client event type = %q, want %q", fromServer.Type, proto.TypeEventParamChanged)
	}
	param, ok := fromServer.Payload.(*proto.EventParamChanged)
	if !ok || param.InstanceID != "inst-1" || param.ParameterID != "gain" || param.Value != 0.5 {
		t.Fatalf("client event payload = %#v", fromServer.Payload)
	}

	if err := client.SendEvent(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{}); err == nil {
		t.Fatal("SendEvent with non-event type succeeded")
	}
}

func TestEventBufferBackpressureAndClose(t *testing.T) {
	serverConns := make(chan *transport.Conn, 1)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		EventBuffer: 2,
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{EventBuffer: 2})
	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	const events = 8
	sendDone := make(chan error, 1)
	go func() {
		for i := 0; i < events; i++ {
			if err := client.SendEvent(ctx, proto.TypeEventStreamState, "s-1", &proto.EventStreamState{
				StreamID: uint64(i + 1),
				State:    proto.StreamStarted,
			}); err != nil {
				sendDone <- fmt.Errorf("event %d: %w", i, err)
				return
			}
		}
		sendDone <- nil
	}()

	for i := 0; i < events; i++ {
		msg := receiveEvent(t, serverConn.Events())
		state, ok := msg.Payload.(*proto.EventStreamState)
		if !ok || state.StreamID != uint64(i+1) {
			t.Fatalf("event %d payload = %#v, want StreamID %d", i, msg.Payload, i+1)
		}
	}
	select {
	case err := <-sendDone:
		if err != nil {
			t.Fatalf("SendEvent: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("event sender did not finish")
	}

	if err := client.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	waitClosed(t, serverConn.Done(), "server connection Done")
	select {
	case _, ok := <-serverConn.Events():
		if ok {
			t.Fatal("events channel returned a message instead of closing")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("events channel was not closed")
	}
}

func TestMaxMessageBoundary(t *testing.T) {
	req, err := proto.NewRequest("boundary", proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "ok"})
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	encoded, err := proto.Encode(req)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	limit := int64(len(encoded))

	serverConns := make(chan *transport.Conn, 1)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		MaxMessageBytes: limit,
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, _, err := websocket.Dial(ctx, server.url, nil)
	if err != nil {
		t.Fatalf("raw Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = raw.CloseNow()
	})

	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	if err := raw.Write(ctx, websocket.MessageText, encoded); err != nil {
		t.Fatalf("raw Write: %v", err)
	}
	typ, data, err := raw.Read(ctx)
	if err != nil {
		t.Fatalf("raw Read: %v", err)
	}
	if typ != websocket.MessageText {
		t.Fatalf("response frame type = %v, want text", typ)
	}
	msg, err := proto.Decode(data)
	if err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if msg.Type != proto.TypeHeartbeatAck || msg.OK == nil || !*msg.OK {
		t.Fatalf("response = %#v, want successful heartbeat.ack", msg)
	}
	select {
	case <-serverConn.Done():
		t.Fatalf("connection closed at exact message limit: %v", serverConn.Err())
	default:
	}
}

func TestPeerCloseUnblocksPendingRequest(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	handlerDone := make(chan struct{})
	var releaseOnce sync.Once
	releaseHandler := func() {
		releaseOnce.Do(func() { close(release) })
	}
	defer releaseHandler()

	serverConns := make(chan *transport.Conn, 1)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			defer close(handlerDone)
			close(started)
			<-release
			return &proto.HeartbeatAck{}, nil
		},
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{})
	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	resultCh := make(chan error, 1)
	go func() {
		_, err := client.RequestWithTimeout(
			context.Background(),
			5*time.Second,
			proto.TypeHeartbeat,
			"",
			&proto.Heartbeat{},
		)
		resultCh <- err
	}()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach handler")
	}

	if err := serverConn.Close(); err != nil {
		t.Fatalf("server connection Close: %v", err)
	}
	select {
	case err := <-resultCh:
		if !errors.Is(err, transport.ErrDisconnected) {
			t.Fatalf("pending request error = %v, want ErrDisconnected", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pending request was not unblocked")
	}

	waitClosed(t, client.Done(), "client Done")
	if err := client.Err(); !errors.Is(err, transport.ErrDisconnected) {
		t.Fatalf("client Err = %v, want ErrDisconnected", err)
	}
	if _, err := client.RequestWithTimeout(
		context.Background(),
		time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{},
	); !errors.Is(err, transport.ErrDisconnected) {
		t.Fatalf("request after close error = %v, want ErrDisconnected", err)
	}

	releaseHandler()
	select {
	case <-handlerDone:
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not exit")
	}
}

func TestInvalidMessagesCloseConnectionAndServerSurvives(t *testing.T) {
	cases := []struct {
		name           string
		maxMessageSize int64
		send           func(context.Context, *websocket.Conn) error
	}{
		{
			name: "invalid JSON",
			send: func(ctx context.Context, raw *websocket.Conn) error {
				return raw.Write(ctx, websocket.MessageText, []byte("{"))
			},
		},
		{
			name: "non-text frame",
			send: func(ctx context.Context, raw *websocket.Conn) error {
				return raw.Write(ctx, websocket.MessageBinary, []byte(`{"v":1}`))
			},
		},
		{
			name: "unknown message type",
			send: func(ctx context.Context, raw *websocket.Conn) error {
				return raw.Write(ctx, websocket.MessageText, []byte(`{"v":1,"type":"nope","id":"x","payload":{}}`))
			},
		},
		{
			name:           "oversized message",
			maxMessageSize: 256,
			send: func(ctx context.Context, raw *websocket.Conn) error {
				return raw.Write(ctx, websocket.MessageText, []byte(strings.Repeat(" ", 512)))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			serverConns := make(chan *transport.Conn, 1)
			server := startTestServer(t, transport.ServerOptions{
				Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
					return &proto.HeartbeatAck{}, nil
				},
				MaxMessageBytes: tc.maxMessageSize,
				OnConn: func(conn *transport.Conn) {
					serverConns <- conn
				},
			})

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			raw, _, err := websocket.Dial(ctx, server.url, nil)
			if err != nil {
				t.Fatalf("raw Dial: %v", err)
			}
			t.Cleanup(func() {
				_ = raw.CloseNow()
			})

			var serverConn *transport.Conn
			select {
			case serverConn = <-serverConns:
			case <-time.After(2 * time.Second):
				t.Fatal("server did not report connection")
			}

			if err := tc.send(ctx, raw); err != nil {
				t.Fatalf("raw send: %v", err)
			}
			waitClosed(t, serverConn.Done(), "server connection Done")
			if err := serverConn.Err(); !errors.Is(err, transport.ErrInvalidMessage) {
				t.Fatalf("server connection Err = %v, want ErrInvalidMessage", err)
			}

			readDone := make(chan error, 1)
			go func() {
				_, _, err := raw.Read(ctx)
				readDone <- err
			}()
			select {
			case err := <-readDone:
				if err == nil {
					t.Fatal("raw read succeeded after server rejected message")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("raw client did not observe connection close")
			}

			valid := dialTestClient(t, server.url, transport.ClientOptions{})
			msg, err := valid.RequestWithTimeout(
				context.Background(),
				2*time.Second,
				proto.TypeHeartbeat,
				"",
				&proto.Heartbeat{},
			)
			if err != nil {
				t.Fatalf("request on new connection: %v", err)
			}
			if _, ok := msg.Result.(*proto.HeartbeatAck); !ok {
				t.Fatalf("new connection result = %T, want *proto.HeartbeatAck", msg.Result)
			}
		})
	}
}

func TestUnhandledRequest(t *testing.T) {
	server := startTestServer(t, transport.ServerOptions{})
	client := dialTestClient(t, server.url, transport.ClientOptions{})
	_, err := client.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{},
	)
	var perr *proto.Error
	if !errors.As(err, &perr) {
		t.Fatalf("unhandled request error = %T (%v), want *proto.Error", err, err)
	}
	if perr.Code != proto.ErrorCodeUnsupportedMessage {
		t.Fatalf("unhandled request code = %q, want %q", perr.Code, proto.ErrorCodeUnsupportedMessage)
	}
}

func TestCloseIdempotentAndPathCheck(t *testing.T) {
	serverConns := make(chan *transport.Conn, 2)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})

	baseURL := strings.TrimSuffix(server.url, transport.DefaultPath)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if raw, _, err := websocket.Dial(ctx, baseURL+"/other", nil); err == nil {
		_ = raw.CloseNow()
		t.Fatal("Dial to non-control path succeeded")
	}

	client := dialTestClient(t, server.url, transport.ClientOptions{})
	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	if _, err := client.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{},
	); err != nil {
		t.Fatalf("request before close: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	waitClosed(t, serverConn.Done(), "server connection Done")
	if err := serverConn.Err(); !errors.Is(err, transport.ErrDisconnected) {
		t.Fatalf("server connection Err = %v, want ErrDisconnected", err)
	}

	second := dialTestClient(t, server.url, transport.ClientOptions{})
	if _, err := second.RequestWithTimeout(
		context.Background(),
		2*time.Second,
		proto.TypeHeartbeat,
		"",
		&proto.Heartbeat{},
	); err != nil {
		t.Fatalf("request on second connection: %v", err)
	}
}

func TestAbnormalPeerCloseIsIdempotent(t *testing.T) {
	serverConns := make(chan *transport.Conn, 1)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, _, err := websocket.Dial(ctx, server.url, nil)
	if err != nil {
		t.Fatalf("raw Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = raw.CloseNow()
	})

	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	if err := raw.Close(websocket.StatusGoingAway, "bye"); err != nil {
		t.Fatalf("raw Close: %v", err)
	}
	waitClosed(t, serverConn.Done(), "server connection Done")
	if err := serverConn.Err(); !errors.Is(err, transport.ErrDisconnected) {
		t.Fatalf("server connection Err = %v, want ErrDisconnected", err)
	}
	if err := serverConn.Close(); err != nil {
		t.Fatalf("Close after peer close: %v", err)
	}
	if err := serverConn.Close(); err != nil {
		t.Fatalf("second Close after peer close: %v", err)
	}
}

func TestClosePerformsHandshake(t *testing.T) {
	serverConns := make(chan *transport.Conn, 1)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, _, err := websocket.Dial(ctx, server.url, nil)
	if err != nil {
		t.Fatalf("raw Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = raw.CloseNow()
	})

	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	readDone := make(chan error, 1)
	go func() {
		_, _, err := raw.Read(ctx)
		readDone <- err
	}()

	if err := serverConn.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-readDone:
		if err == nil {
			t.Fatal("raw read succeeded after Close")
		}
		if status := websocket.CloseStatus(err); status != websocket.StatusNormalClosure {
			t.Fatalf("peer observed close status %v (%v), want %v", status, err, websocket.StatusNormalClosure)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("raw peer did not observe close handshake")
	}
	if err := serverConn.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
}

func TestServerShutdown(t *testing.T) {
	early := transport.NewServer(transport.ServerOptions{})
	if err := early.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown before Serve: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	serverConns := make(chan *transport.Conn, 1)
	srv := transport.NewServer(transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(context.Background(), ln)
	}()

	dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dialCancel()
	client, err := transport.Dial(
		dialCtx,
		"ws://"+ln.Addr().String()+transport.DefaultPath,
		transport.ClientOptions{},
	)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
	})

	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case err := <-serveErr:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop after Shutdown")
	}
	waitClosed(t, serverConn.Done(), "server connection Done")
	waitClosed(t, client.Done(), "client Done")

	if conn, err := net.DialTimeout("tcp", ln.Addr().String(), 500*time.Millisecond); err == nil {
		_ = conn.Close()
		t.Fatal("listener still accepted connections after Shutdown")
	}
}

func TestServerOriginVerification(t *testing.T) {
	defaultServer := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
	})
	crossOrigin := http.Header{}
	crossOrigin.Set("Origin", "http://evil.example")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if raw, _, err := websocket.Dial(ctx, defaultServer.url, &websocket.DialOptions{HTTPHeader: crossOrigin}); err == nil {
		_ = raw.CloseNow()
		t.Fatal("cross-origin Dial succeeded without configuration")
	}

	allowedServer := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		InsecureSkipVerify: true,
	})
	allowedCtx, allowedCancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer allowedCancel()
	raw, _, err := websocket.Dial(allowedCtx, allowedServer.url, &websocket.DialOptions{HTTPHeader: crossOrigin})
	if err != nil {
		t.Fatalf("cross-origin Dial with InsecureSkipVerify: %v", err)
	}
	t.Cleanup(func() {
		_ = raw.CloseNow()
	})
}

func TestWriteTimeoutClosesConnection(t *testing.T) {
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		EventBuffer: 1024,
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{
		WriteTimeout: time.Nanosecond,
	})

	var lastErr error
	for i := 0; i < 1000; i++ {
		lastErr = client.SendEvent(context.Background(), proto.TypeEventInstanceLost, "s-1", &proto.EventInstanceLost{
			InstanceID: "inst-1",
		})
		if lastErr != nil {
			break
		}
		select {
		case <-client.Done():
			lastErr = client.Err()
			i = 1000
		default:
		}
	}
	if lastErr == nil {
		t.Fatal("SendEvent never hit write timeout")
	}
	waitClosed(t, client.Done(), "client Done")
	if client.Err() == nil {
		t.Fatal("connection Err is nil after write timeout")
	}
}

func TestServerStopClosesConnections(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverConns := make(chan *transport.Conn, 1)
	srv := transport.NewServer(transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{}, nil
		},
		OnConn: func(conn *transport.Conn) {
			serverConns <- conn
		},
	})
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ctx, ln)
	}()

	dialCtx, dialCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer dialCancel()
	client, err := transport.Dial(
		dialCtx,
		"ws://"+ln.Addr().String()+transport.DefaultPath,
		transport.ClientOptions{},
	)
	if err != nil {
		t.Fatalf("Dial: %v", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
	})

	var serverConn *transport.Conn
	select {
	case serverConn = <-serverConns:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not report connection")
	}

	cancel()
	select {
	case err := <-serveErr:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop")
	}
	waitClosed(t, serverConn.Done(), "server connection Done")
	waitClosed(t, client.Done(), "client Done")
	if err := serverConn.Err(); !errors.Is(err, transport.ErrDisconnected) {
		t.Fatalf("server connection Err = %v, want ErrDisconnected", err)
	}
	if err := client.Err(); !errors.Is(err, transport.ErrDisconnected) {
		t.Fatalf("client Err = %v, want ErrDisconnected", err)
	}
}

func TestServerCustomPathAndDefaultIDPrefix(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := transport.NewServer(transport.ServerOptions{
		Path: "/custom/control",
		Handler: func(_ context.Context, req *proto.Message) (any, *proto.Error) {
			return &proto.HeartbeatAck{ActiveStreams: 7}, nil
		},
	})
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ctx, ln) }()
	base := "ws://" + ln.Addr().String()
	if _, err := transport.Dial(ctx, base+transport.DefaultPath, transport.ClientOptions{}); err == nil {
		t.Fatal("Dial(default path) succeeded on custom-path server")
	}
	client, err := transport.Dial(ctx, base+"/custom/control", transport.ClientOptions{})
	if err != nil {
		t.Fatalf("Dial(custom path): %v", err)
	}
	msg, err := client.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{})
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	if msg.ID == "" || !strings.HasPrefix(msg.ID, transport.DefaultIDPrefix) {
		t.Fatalf("response ID = %q, want %q prefix", msg.ID, transport.DefaultIDPrefix)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client.Close: %v", err)
	}
	cancel()
	select {
	case err := <-serveErr:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
}

func TestConnHandlerTakesPrecedenceAndRecoversPanic(t *testing.T) {
	var (
		mu       sync.Mutex
		seenConn *transport.Conn
	)
	server := startTestServer(t, transport.ServerOptions{
		Handler: func(_ context.Context, _ *proto.Message) (any, *proto.Error) {
			return nil, &proto.Error{Code: proto.ErrorCodeInvalidMessage, Message: "legacy handler must not run"}
		},
		ConnHandler: func(_ context.Context, conn *transport.Conn, req *proto.Message) (any, *proto.Error) {
			mu.Lock()
			seenConn = conn
			mu.Unlock()
			if hb, ok := req.Payload.(*proto.Heartbeat); ok && hb.NodeID == "panic" {
				panic("conn handler panic")
			}
			return &proto.HeartbeatAck{ActiveStreams: 9}, nil
		},
	})
	client := dialTestClient(t, server.url, transport.ClientOptions{})

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	msg, err := client.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "ok"})
	cancel()
	if err != nil {
		t.Fatalf("Request: %v", err)
	}
	ack, ok := msg.Result.(*proto.HeartbeatAck)
	if !ok || ack == nil || ack.ActiveStreams != 9 {
		t.Fatalf("result = %#v", msg.Result)
	}
	mu.Lock()
	conn := seenConn
	mu.Unlock()
	if conn == nil {
		t.Fatal("ConnHandler did not receive the connection")
	}

	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = client.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "panic"})
	cancel()
	var perr *proto.Error
	if !errors.As(err, &perr) || perr.Code != proto.ErrorCodeInvalidMessage {
		t.Fatalf("panic error = %v, want invalid_message *proto.Error", err)
	}

	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	msg, err = client.Request(ctx, proto.TypeHeartbeat, "", &proto.Heartbeat{NodeID: "after"})
	cancel()
	if err != nil {
		t.Fatalf("Request after panic: %v", err)
	}
	if ack, ok := msg.Result.(*proto.HeartbeatAck); !ok || ack == nil || ack.ActiveStreams != 9 {
		t.Fatalf("result after panic = %#v", msg.Result)
	}
}
