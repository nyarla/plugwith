package pluginhost

import "testing"

func TestSamplesToInt(t *testing.T) {
	t.Parallel()
	for _, value := range []uint32{0, 1, 42, 1 << 30} {
		if got := samplesToInt(value); got != int(value) {
			t.Errorf("samplesToInt(%d) = %d, want %d", value, got, value)
		}
	}

	// The largest uint32 does not fit in int on 32-bit platforms.
	value := ^uint32(0)
	want := int(value)
	if uint64(value) > uint64(maxIntValue) {
		want = maxIntValue
	}
	if got := samplesToInt(value); got != want {
		t.Errorf("samplesToInt(%d) = %d, want %d", value, got, want)
	}
}

func TestOptionalLatencyAndTail(t *testing.T) {
	t.Parallel()
	if _, ok := optionalLatency(nil); ok {
		t.Error("optionalLatency(nil) reported ok")
	}
	if _, ok := optionalTail(nil); ok {
		t.Error("optionalTail(nil) reported ok")
	}
	zero := uint32(0)
	if got, ok := optionalLatency(&zero); !ok || got != 0 {
		t.Errorf("optionalLatency(0) = %d/%v", got, ok)
	}
	if got, ok := optionalTail(&zero); !ok || got != 0 {
		t.Errorf("optionalTail(0) = %d/%v", got, ok)
	}
	infinite := ^uint32(0)
	if got, ok := optionalLatency(&infinite); !ok || got != samplesToInt(infinite) {
		t.Errorf("optionalLatency(UINT32_MAX) = %d/%v, want clamped %d", got, ok, samplesToInt(infinite))
	}
	if got, ok := optionalTail(&infinite); !ok || got != InfiniteTail {
		t.Errorf("optionalTail(UINT32_MAX) = %d/%v, want InfiniteTail", got, ok)
	}
	finite := uint32(128)
	if got, ok := optionalTail(&finite); !ok || got != 128 {
		t.Errorf("optionalTail(128) = %d/%v", got, ok)
	}
}
