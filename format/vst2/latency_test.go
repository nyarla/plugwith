package vst2

import (
	"strconv"
	"testing"
)

type sampleTestCase struct {
	name    string
	samples int
	want    uint32
}

func TestNormalizeLatencySamples(t *testing.T) {
	t.Parallel()
	tests := []sampleTestCase{
		{"negative", -1, 0},
		{"large negative", -42, 0},
		{"zero", 0, 0},
		{"one sample", 1, 1},
		{"finite", 42, 42},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := normalizeLatencySamples(test.samples); got != test.want {
				t.Errorf("normalizeLatencySamples(%d) = %d, want %d", test.samples, got, test.want)
			}
		})
	}
}

func TestNormalizeTailSamples(t *testing.T) {
	t.Parallel()
	tests := []sampleTestCase{
		{"negative", -1, 0},
		{"large negative", -42, 0},
		{"no tail", 0, 0},
		{"unknown or unbounded", 1, ^uint32(0)},
		{"finite", 2, 2},
		{"larger finite", 321, 321},
	}
	if strconv.IntSize == 64 {
		maxUint32 := ^uint32(0)
		tests = append(tests,
			sampleTestCase{"max uint32 (same bits as sentinel)", int(maxUint32), maxUint32},
			sampleTestCase{"above uint32", int(maxUint32) + 1, maxUint32},
		)
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := normalizeTailSamples(test.samples); got != test.want {
				t.Errorf("normalizeTailSamples(%d) = %d, want %d", test.samples, got, test.want)
			}
		})
	}
}
