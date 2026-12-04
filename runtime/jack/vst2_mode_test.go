package jack

import (
	"testing"

	vst2host "github.com/nyarla/plugwith/format/vst2"
)

func TestChooseVST2ProcessMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		info *vst2host.Info
		want processMode
		fail bool
	}{
		{name: "float", info: &vst2host.Info{FloatProcessing: true}, want: processModeFloat},
		{name: "double", info: &vst2host.Info{DoubleProcessing: true}, want: processModeDouble},
		{name: "float wins", info: &vst2host.Info{FloatProcessing: true, DoubleProcessing: true}, want: processModeFloat},
		{name: "none", info: &vst2host.Info{}, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := chooseVST2ProcessMode(tc.info)
			if tc.fail {
				if err == nil {
					t.Fatalf("chooseVST2ProcessMode = %v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("chooseVST2ProcessMode: %v", err)
			}
			if got != tc.want {
				t.Fatalf("mode = %v, want %v", got, tc.want)
			}
		})
	}
}
