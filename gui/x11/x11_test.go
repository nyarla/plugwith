package x11

import (
	"log"
	"testing"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
	"github.com/nyarla/plugwith/logging"
)

func TestNormalizeEditorSize(t *testing.T) {
	for _, tc := range []struct {
		width, height int
		wantWidth     int
		wantHeight    int
	}{
		{800, 600, 800, 600},
		{0, -1, defaultEditorWidth, defaultEditorHeight},
		{editorMaxDimension + 1, editorMaxDimension + 1, editorMaxDimension, editorMaxDimension},
	} {
		width, height := normalizeEditorSize(tc.width, tc.height)
		if width != tc.wantWidth || height != tc.wantHeight {
			t.Errorf("normalizeEditorSize(%d, %d) = %d, %d; want %d, %d",
				tc.width, tc.height, width, height, tc.wantWidth, tc.wantHeight)
		}
	}
}

func TestEventPumpStopsAfterConsecutiveErrors(t *testing.T) {
	var pump eventPump
	for i := 1; i < maxConsecutiveEventErrors; i++ {
		if pump.failed() {
			t.Fatalf("eventPump stopped after %d error(s); want %d", i, maxConsecutiveEventErrors)
		}
	}
	if !pump.failed() {
		t.Fatalf("eventPump tolerated %d consecutive errors; want a stop at %d",
			maxConsecutiveEventErrors, maxConsecutiveEventErrors)
	}

	// A successful poll in between resets the run of failures.
	pump.ok()
	for i := 1; i < maxConsecutiveEventErrors; i++ {
		if pump.failed() {
			t.Fatalf("eventPump kept errors across ok(); stopped after %d", i)
		}
	}
}

func TestEventPumpDetectsClosedConnection(t *testing.T) {
	conn := requireX11(t)
	var pump eventPump
	if pump.probe(conn) {
		t.Fatal("a live connection was reported as lost")
	}

	// xgb reports io.EOF for a round trip once the connection read loop has
	// stopped. PollForEvent itself returns (nil, nil) forever in that state,
	// which is why the editor needs this probe (X-08).
	conn.Close()
	lost := false
	for i := 0; i < maxConnectionProbeErrors; i++ {
		lost = pump.probe(conn)
	}
	if !lost {
		t.Fatalf("a closed connection was not reported as lost after %d probes", maxConnectionProbeErrors)
	}
}

func TestSizeHintValues(t *testing.T) {
	values := sizeHintValues(320, 240)
	if len(values) != wmNormalHintsSizeHint {
		t.Fatalf("sizeHintValues returned %d words, want %d", len(values), wmNormalHintsSizeHint)
	}
	if values[0] != sizeHintPMinSize|sizeHintPMaxSize {
		t.Errorf("flags = %#x", values[0])
	}
	for i, value := range []uint32{320, 240, 320, 240, 320, 240} {
		if got := values[3+i]; got != value {
			t.Errorf("values[%d] = %d, want %d", 3+i, got, value)
		}
	}
}

func TestOpenEmbedderRejectsMissingParentAndDisplay(t *testing.T) {
	if embedder, err := OpenEmbedder(0, "test editor", log.Default(), false); err == nil {
		embedder.Close()
		t.Fatal("OpenEmbedder accepted a zero parent window")
	}
	t.Setenv("DISPLAY", "")
	if embedder, err := OpenEmbedder(1, "test editor", log.Default(), false); err == nil {
		embedder.Close()
		t.Fatal("OpenEmbedder succeeded without DISPLAY")
	}
}

func TestVST2EditorResizeUpdatesWindowAndSizeHints(t *testing.T) {
	conn := requireX11(t)
	window := createTestWindow(t, conn, 0, true)
	win := &x11Window{id: window}
	var err error
	if win.wmNormal, err = internAtom(conn, "WM_NORMAL_HINTS"); err != nil {
		t.Fatalf("intern WM_NORMAL_HINTS: %v", err)
	}
	if win.wmSizeHints, err = internAtom(conn, "WM_SIZE_HINTS"); err != nil {
		t.Fatalf("intern WM_SIZE_HINTS: %v", err)
	}
	editorLogger, err := logging.New(logging.Config{Level: logging.LevelDebug})
	if err != nil {
		t.Fatalf("logging.New: %v", err)
	}
	defer editorLogger.Close()
	editor := &VST2Editor{logger: editorLogger}

	editor.resize(conn, win, 320, 240)
	geometry, err := xproto.GetGeometry(conn, xproto.Drawable(window)).Reply()
	if err != nil {
		t.Fatalf("GetGeometry: %v", err)
	}
	if geometry.Width != 320 || geometry.Height != 240 {
		t.Fatalf("window size = %dx%d, want 320x240", geometry.Width, geometry.Height)
	}
	property, err := xproto.GetProperty(conn, false, window, win.wmNormal, win.wmSizeHints, 0, wmNormalHintsSizeHint).Reply()
	if err != nil {
		t.Fatalf("GetProperty size hints: %v", err)
	}
	if len(property.Value) < 9*4 {
		t.Fatalf("size hints length = %d, want at least 36 bytes", len(property.Value))
	}
	for index, want := range []uint32{320, 240, 320, 240, 320, 240} {
		if got := xgb.Get32(property.Value[(3+index)*4:]); got != want {
			t.Errorf("size hint[%d] = %d, want %d", index, got, want)
		}
	}

	// Invalid dimensions are normalized to the default editor size before
	// the window and its size hints are updated.
	editor.resize(conn, win, 0, -1)
	geometry, err = xproto.GetGeometry(conn, xproto.Drawable(window)).Reply()
	if err != nil {
		t.Fatalf("GetGeometry after normalization: %v", err)
	}
	if geometry.Width != defaultEditorWidth || geometry.Height != defaultEditorHeight {
		t.Errorf("normalized window size = %dx%d, want %dx%d",
			geometry.Width, geometry.Height, defaultEditorWidth, defaultEditorHeight)
	}
}
