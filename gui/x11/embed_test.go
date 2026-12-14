package x11

import (
	"log"
	"os"
	"testing"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func requireX11(t *testing.T) *xgb.Conn {
	t.Helper()
	if os.Getenv("DISPLAY") == "" {
		t.Skip("DISPLAY is not set")
	}
	var conn *xgb.Conn
	var err error
	// Xvfb runs the keyboard compiler on the first clients and can reset a
	// fresh connection. Retry briefly so a test run is not dependent on that
	// startup race.
	for attempt := 0; attempt < 20; attempt++ {
		conn, err = xgb.NewConn()
		if err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err != nil {
		t.Skipf("cannot connect to X11: %v", err)
	}
	t.Cleanup(conn.Close)
	return conn
}

func createTestWindow(t *testing.T, conn *xgb.Conn, parent xproto.Window, mapped bool) xproto.Window {
	t.Helper()
	screen := xproto.Setup(conn).DefaultScreen(conn)
	wid, err := xproto.NewWindowId(conn)
	if err != nil {
		t.Fatalf("NewWindowId: %v", err)
	}
	var parentID xproto.Window
	if parent != 0 {
		parentID = parent
	} else {
		parentID = screen.Root
	}
	if err := xproto.CreateWindowChecked(
		conn,
		screen.RootDepth,
		wid,
		parentID,
		0, 0, 64, 48, 0,
		xproto.WindowClassInputOutput,
		screen.RootVisual,
		xproto.CwBackPixel|xproto.CwEventMask,
		[]uint32{
			screen.BlackPixel,
			xproto.EventMaskStructureNotify | xproto.EventMaskPropertyChange,
		},
	).Check(); err != nil {
		t.Fatalf("CreateWindow: %v", err)
	}
	if mapped {
		if err := xproto.MapWindowChecked(conn, wid).Check(); err != nil {
			t.Fatalf("MapWindow: %v", err)
		}
	}
	conn.Sync()
	return wid
}

func setXEmbedInfo(t *testing.T, conn *xgb.Conn, window xproto.Window) {
	t.Helper()
	infoAtom, err := internAtom(conn, "_XEMBED_INFO")
	if err != nil {
		t.Fatalf("intern _XEMBED_INFO: %v", err)
	}
	// version 0, mapped flag set.
	if err := changeProperty32(conn, window, infoAtom, infoAtom, []uint32{0, 1}); err != nil {
		t.Fatalf("ChangeProperty _XEMBED_INFO: %v", err)
	}
	conn.Sync()
}

func windowMapState(t *testing.T, conn *xgb.Conn, window xproto.Window) byte {
	t.Helper()
	attrs, err := xproto.GetWindowAttributes(conn, window).Reply()
	if err != nil {
		t.Fatalf("GetWindowAttributes: %v", err)
	}
	return attrs.MapState
}

func TestEmbedderAnnouncesMapsAndFocusesTheChild(t *testing.T) {
	hostConn := requireX11(t)
	pluginConn := requireX11(t)

	parent := createTestWindow(t, hostConn, 0, true)
	child := createTestWindow(t, pluginConn, parent, false)
	setXEmbedInfo(t, pluginConn, child)

	embedder, err := OpenEmbedder(uintptr(parent), "test editor", log.Default(), false)
	if err != nil {
		t.Fatalf("OpenEmbedder: %v", err)
	}
	defer embedder.Close()

	embedder.Embed()
	if got := windowMapState(t, pluginConn, child); got != xproto.MapStateViewable {
		t.Fatalf("child map state = %d, want viewable", got)
	}
	if !embedder.HasViewableChild() {
		t.Fatal("HasViewableChild = false after Embed")
	}

	data0, found := pollXEmbedMessage(t, pluginConn, child, 0) // EMBEDDED_NOTIFY
	if !found {
		t.Fatal("the plugin child did not receive XEMBED_EMBEDDED_NOTIFY")
	}
	if data0 != uint32(parent) {
		t.Fatalf("EMBEDDED_NOTIFY parent = 0x%x, want 0x%x", data0, uint32(parent))
	}

	focus, err := xproto.GetInputFocus(hostConn).Reply()
	if err != nil {
		t.Fatalf("GetInputFocus: %v", err)
	}
	if focus.Focus != child {
		t.Fatalf("input focus = 0x%x, want the plugin child 0x%x", focus.Focus, child)
	}
}

// pollXEmbedMessage returns the data0 of the next XEMBED client message with
// the requested code, or false when none is queued. The reply round trip makes
// xgb read the events that preceded it from the socket.
func pollXEmbedMessage(t *testing.T, conn *xgb.Conn, window xproto.Window, code uint32) (uint32, bool) {
	t.Helper()
	if _, err := xproto.GetInputFocus(conn).Reply(); err != nil {
		t.Fatalf("GetInputFocus round trip: %v", err)
	}
	xembedAtom, err := internAtom(conn, "_XEMBED")
	if err != nil {
		t.Fatalf("intern _XEMBED: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		event, xerr := conn.PollForEvent()
		if xerr != nil {
			t.Fatalf("PollForEvent: %v", xerr)
		}
		if event == nil {
			break
		}
		clientMessage, ok := event.(xproto.ClientMessageEvent)
		if !ok || clientMessage.Type != xembedAtom || clientMessage.Window != window {
			continue
		}
		if clientMessage.Data.Data32[1] != code {
			continue
		}
		return clientMessage.Data.Data32[3], true
	}
	return 0, false
}

func TestEmbedderAnnouncesDelayedXEmbedInfo(t *testing.T) {
	hostConn := requireX11(t)
	pluginConn := requireX11(t)

	parent := createTestWindow(t, hostConn, 0, true)
	child := createTestWindow(t, pluginConn, parent, false)

	embedder, err := OpenEmbedder(uintptr(parent), "test editor", log.Default(), false)
	if err != nil {
		t.Fatalf("OpenEmbedder: %v", err)
	}
	defer embedder.Close()

	// The first scan sees a child without _XEMBED_INFO. It must map the
	// window but not mark the notification as delivered.
	embedder.Embed()
	if got := windowMapState(t, pluginConn, child); got != xproto.MapStateViewable {
		t.Fatalf("child map state = %d, want viewable", got)
	}
	if _, found := pollXEmbedMessage(t, pluginConn, child, 0); found {
		t.Fatal("EMBEDDED_NOTIFY was sent before _XEMBED_INFO existed")
	}

	// A toolkit may publish _XEMBED_INFO after creating the window. The next
	// scan must still perform the handshake (X-19).
	setXEmbedInfo(t, pluginConn, child)
	embedder.Embed()
	data0, found := pollXEmbedMessage(t, pluginConn, child, 0)
	if !found {
		t.Fatal("EMBEDDED_NOTIFY was not sent after _XEMBED_INFO appeared")
	}
	if data0 != uint32(parent) {
		t.Fatalf("EMBEDDED_NOTIFY parent = 0x%x, want 0x%x", data0, uint32(parent))
	}
}

func TestEmbedderCloseKeepsCallerConnection(t *testing.T) {
	conn := requireX11(t)
	parent := createTestWindow(t, conn, 0, true)

	// NewEmbedder does not own the connection, so Close must leave it usable
	// for the caller (the JACK editors share their connection with it).
	embedder := NewEmbedder(conn, parent, "test editor", log.Default(), false)
	embedder.Close()
	if _, err := xproto.GetInputFocus(conn).Reply(); err != nil {
		t.Fatalf("the caller connection was closed: %v", err)
	}
}

func TestEmbedderRepeatedEmbedIsStable(t *testing.T) {
	hostConn := requireX11(t)
	parent := createTestWindow(t, hostConn, 0, true)

	embedder, err := OpenEmbedder(uintptr(parent), "test editor", log.Default(), false)
	if err != nil {
		t.Fatalf("OpenEmbedder: %v", err)
	}
	defer embedder.Close()

	// No plugin child yet: the embedder must stay quiet instead of failing.
	embedder.Embed()
	embedder.Pump()
	if embedder.HasViewableChild() {
		t.Fatal("HasViewableChild = true without a child window")
	}

	for i := 0; i < 3; i++ {
		embedder.Embed()
	}
}
