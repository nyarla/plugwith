package jack

import (
	"testing"

	vst2host "github.com/nyarla/plugwith/format/vst2"
	"github.com/nyarla/plugwith/lib/vst2"
)

func TestChooseVST2ProcessMode(t *testing.T) {
	t.Parallel()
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

func TestVST2ProcessLevelAroundBlock(t *testing.T) {
	t.Parallel()
	host := &vst2host.Host{ProcessLevel: vst2.ProcessLevelUser}
	runtime := &vst2Runtime{host: host}
	runtime.processLevel.Store(int32(vst2.ProcessLevelUser))
	host.ProcessLevelFunc = func() vst2.ProcessLevel {
		return vst2.ProcessLevel(runtime.processLevel.Load())
	}
	callback := host.Callback()

	if got := callback(vst2.HostGetCurrentProcessLevel, 0, 0, nil, 0); got != int64(vst2.ProcessLevelUser) {
		t.Fatalf("initial process level = %d, want user", got)
	}

	restore := runtime.enterProcessLevel()
	if got := callback(vst2.HostGetCurrentProcessLevel, 0, 0, nil, 0); got != int64(vst2.ProcessLevelRealtime) {
		t.Fatalf("process level inside the callback = %d, want realtime", got)
	}
	restore()
	if got := callback(vst2.HostGetCurrentProcessLevel, 0, 0, nil, 0); got != int64(vst2.ProcessLevelUser) {
		t.Fatalf("process level after the callback = %d, want user", got)
	}
}
