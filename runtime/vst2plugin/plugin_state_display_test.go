package vst2plugin

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
	"unsafe"

	"github.com/nyarla/plugwith/lib/vst2"
	"github.com/nyarla/plugwith/runtime/pluginhost"
)

func TestSetChunkRefreshesDisplayIdentity(t *testing.T) {
	t.Parallel()
	host := newStateTestHosted(1)
	p := newStateTestPlugin(config{Plugin: "/opt/plugins/one.so"}, host)
	data := stateFor(t, config{
		Plugin:  "/opt/plugins/one.so",
		Name:    "Restored",
		Vendor:  "Restored Vendor",
		Product: "Restored Product",
	}, nil, nil)

	p.setChunk(false, data)
	if p.name != "Restored" || p.vendor != "Restored Vendor" || p.product != "Restored Product" {
		t.Fatalf("identity = %q / %q / %q, want the restored values", p.name, p.vendor, p.product)
	}
	if !p.pendingDisplay.Load() {
		t.Fatal("setChunk did not request an updateDisplay notification")
	}
	p.flushPendingDisplay()
	if p.pendingDisplay.Load() {
		t.Fatal("flushPendingDisplay left the notification pending")
	}
}

type resumeFailHosted struct {
	pluginhost.Hosted
	err error
}

func (h *resumeFailHosted) Resume() error              { return h.err }
func (h *resumeFailHosted) Suspend()                   {}
func (h *resumeFailHosted) SetTimeInfo(*vst2.TimeInfo) {}
func (h *resumeFailHosted) Describe() pluginhost.Description {
	return pluginhost.Description{Name: "Resume Fail", Inputs: 1, Outputs: 1}
}

func TestResumeFailureIsReportedAndSilencesProcess(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	host := &resumeFailHosted{err: errors.New("fixture resume failure")}
	p := &Plugin{host: host, logger: log.New(&logs, "", 0)}
	p.refreshIdentity()

	if p.resumeLocked() {
		t.Fatal("resumeLocked reported success")
	}
	if p.active {
		t.Fatal("active = true after a failed resume")
	}
	if p.resumeErr == nil {
		t.Fatal("resumeErr is nil after a failed resume")
	}
	if !strings.Contains(logs.String(), "audio output is silent") {
		t.Fatalf("log = %q, want the silent-output reason", logs.String())
	}

	in := []float32{2, 2, 2, 2}
	out := []float32{1, 1, 1, 1}
	inPtrs := []*float32{&in[0]}
	outPtrs := []*float32{&out[0]}
	p.processFloatRaw(unsafe.Pointer(&inPtrs[0]), unsafe.Pointer(&outPtrs[0]), len(out))
	for i, sample := range out {
		if sample != 0 {
			t.Fatalf("output[%d] = %v, want silence while resume is failed", i, sample)
		}
	}
	if !strings.Contains(logs.String(), "writing silence") {
		t.Fatalf("log = %q, want the inactive-process explanation", logs.String())
	}
}
