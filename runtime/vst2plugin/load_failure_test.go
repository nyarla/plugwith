package vst2plugin

import (
	"errors"
	"strings"
	"testing"
)

func TestSetChunkRejectsMalformedStateWithoutChanges(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so", Name: "Configured"}, host)
	before := append([]float32(nil), host.params...)
	cfgBefore := p.cfg

	p.setChunk(false, []byte("not a wrapper state"))

	if p.cfg != cfgBefore {
		t.Errorf("configuration = %+v, want the unchanged %+v", p.cfg, cfgBefore)
	}
	for index := range before {
		if host.params[index] != before[index] {
			t.Errorf("parameter %d = %v, want the unchanged %v",
				index, host.params[index], before[index])
		}
	}
	if len(host.chunks) != 0 {
		t.Errorf("malformed state applied an inner chunk: %v", host.chunks)
	}
	if p.pendingDisplay.Load() {
		t.Error("malformed state requested a display refresh")
	}
	if message := lastReportedError(p); !strings.Contains(message, "cannot restore wrapper state") {
		t.Errorf("error = %q, want a decode failure", message)
	}
}

func TestSetChunkRejectsRestoreAfterLoadFailure(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(2)
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so", Name: "Configured"}, host)
	p.loadErr = errors.New("cannot load /opt/plugins/one.so: missing")
	before := append([]float32(nil), host.params...)
	cfgBefore := p.cfg

	p.setChunk(false, stateFor(t, config{
		Plugin:  "/opt/plugins/one.so",
		Name:    "Restored",
		Vendor:  "Restored Vendor",
		Product: "Restored Product",
	}, []stateParam{{Index: 0, Value: 0.9}}, []byte{1, 2, 3}))

	if p.cfg != cfgBefore {
		t.Errorf("configuration = %+v, want the unchanged %+v", p.cfg, cfgBefore)
	}
	for index := range before {
		if host.params[index] != before[index] {
			t.Errorf("parameter %d = %v, want the unchanged %v",
				index, host.params[index], before[index])
		}
	}
	if len(host.chunks) != 0 {
		t.Errorf("state after load failure applied an inner chunk: %v", host.chunks)
	}
	if p.pendingDisplay.Load() {
		t.Error("rejected state requested a display refresh")
	}
	message := lastReportedError(p)
	if !strings.Contains(message, "cannot restore wrapper state") ||
		!strings.Contains(message, "missing") {
		t.Errorf("error = %q, want the load failure", message)
	}
}

func TestCanDoTimeInfoFollowsProbe(t *testing.T) {
	t.Parallel()
	p := &Plugin{}
	if got := p.canDo("receiveVstTimeInfo"); got != 0 {
		t.Errorf("canDo(receiveVstTimeInfo) without a probe = %d, want 0", got)
	}
	p.timeInfoSupported.Store(true)
	if got := p.canDo("receiveVstTimeInfo"); got != 1 {
		t.Errorf("canDo(receiveVstTimeInfo) after a successful probe = %d, want 1", got)
	}
}
