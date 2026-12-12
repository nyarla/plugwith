package pluginhost

import "testing"

func TestSamplesToInt(t *testing.T) {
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
