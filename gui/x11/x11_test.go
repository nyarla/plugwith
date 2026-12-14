package x11

import "testing"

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
