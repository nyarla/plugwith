package pluginhost

import "testing"

func TestOpenOptionsDefaults(t *testing.T) {
	t.Parallel()
	defaults := OpenOptions{}.withDefaults()
	if defaults.SampleRate != DefaultSampleRate || defaults.BlockSize != DefaultBlockSize ||
		defaults.MaxBlockFrames != DefaultMaxBlockFrames {
		t.Fatalf("defaults = %+v", defaults)
	}
	custom := OpenOptions{SampleRate: 96000, BlockSize: 128, MaxBlockFrames: 16384}.withDefaults()
	if custom.SampleRate != 96000 || custom.BlockSize != 128 || custom.MaxBlockFrames != 16384 {
		t.Fatalf("custom = %+v", custom)
	}
}
