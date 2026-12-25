package vst3plugin

import (
	"io"
	"log"
	"strconv"
	"testing"

	"github.com/nyarla/plugwith/runtime/pluginhost"
)

type tailHosted struct {
	pluginhost.Hosted
	samples int
	ok      bool
}

func (h *tailHosted) Tail() (int, bool) { return h.samples, h.ok }

type latencyHosted struct {
	pluginhost.Hosted
	samples int
	ok      bool
}

func (h *latencyHosted) Latency() (int, bool) { return h.samples, h.ok }

func newTailBridge(host pluginhost.Hosted) *Bridge {
	return &Bridge{host: host, logger: log.New(io.Discard, "", 0)}
}

func TestBridgeTailSamples(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		samples int
		ok      bool
		want    uint32
	}{
		{"finite tail", 321, true, 321},
		{"no tail", 0, true, 0},
		{"negative tail", -1, true, ^uint32(0)},
		{"hosted infinite tail", pluginhost.InfiniteTail, true, ^uint32(0)},
		{"unknown tail", 0, false, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			bridge := newTailBridge(&tailHosted{samples: test.samples, ok: test.ok})
			if got := bridge.TailSamples(); got != test.want {
				t.Errorf("TailSamples = %d, want %d", got, test.want)
			}
		})
	}

	t.Run("infinite tail", func(t *testing.T) {
		if strconv.IntSize < 64 {
			t.Skip("VST3 kInfiniteTail does not fit in an int on 32-bit platforms")
		}
		maxUint32 := ^uint32(0)
		bridge := newTailBridge(&tailHosted{samples: int(maxUint32), ok: true})
		if got := bridge.TailSamples(); got != maxUint32 {
			t.Errorf("TailSamples = %#x, want kInfiniteTail (%#x)", got, maxUint32)
		}
	})

	t.Run("unconfigured wrapper", func(t *testing.T) {
		bridge := newTailBridge(nil)
		if got := bridge.TailSamples(); got != 0 {
			t.Errorf("TailSamples for an unconfigured wrapper = %d, want kNoTail (0)", got)
		}
	})
}

func TestBridgeLatencySamples(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		samples int
		ok      bool
		want    uint32
	}{
		{"finite latency", 7, true, 7},
		{"zero latency", 0, true, 0},
		{"negative latency", -1, true, 0},
		{"unknown latency", 0, false, 0},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			bridge := newTailBridge(&latencyHosted{samples: test.samples, ok: test.ok})
			if got := bridge.LatencySamples(); got != test.want {
				t.Errorf("LatencySamples = %d, want %d", got, test.want)
			}
		})
	}

	t.Run("unconfigured wrapper", func(t *testing.T) {
		bridge := newTailBridge(nil)
		if got := bridge.LatencySamples(); got != 0 {
			t.Errorf("LatencySamples for an unconfigured wrapper = %d, want 0", got)
		}
	})
}
