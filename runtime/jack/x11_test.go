package jack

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
