package clap

import "testing"

func TestTakeRequests(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if requests := inst.TakeRequests(); !requests.Empty() {
		t.Errorf("initial requests = %+v", requests)
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	requests := inst.TakeRequests()
	if !requests.Restart || !requests.Process || !requests.Callback {
		t.Errorf("activate requests = %+v", requests)
	}
	if requests.ParameterRescan == 0 {
		t.Errorf("activate ParameterRescan = 0")
	}
	if len(requests.ParameterClear) != 1 || requests.ParameterClear[0].ID != 2 {
		t.Errorf("activate ParameterClear = %+v", requests.ParameterClear)
	}
	if !requests.ParameterFlush || !requests.StateDirty || !requests.LatencyChanged {
		t.Errorf("activate parameter/state requests = %+v", requests)
	}
	if requests.TailChanged {
		t.Errorf("unexpected tail request before processing: %+v", requests)
	}
	if requests.AudioPortsRescan == 0 || requests.NotePortsRescan == 0 {
		t.Errorf("activate port rescan requests = %+v", requests)
	}
	if requests := inst.TakeRequests(); !requests.Empty() {
		t.Errorf("requests were not cleared: %+v", requests)
	}

	if _, err := inst.Process(ProcessFrame{
		Frames:  16,
		Inputs:  makeChannels(2, 16),
		Outputs: makeChannels(2, 16),
	}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	// The fixture requests a tail change on its first process call.
	if requests := inst.TakeRequests(); !requests.TailChanged {
		t.Errorf("first process requests = %+v, want TailChanged", requests)
	}
}

func TestRefreshLatencyTail(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	latency, tail := inst.RefreshLatencyTail()
	if latency != 64 || tail != 128 {
		t.Fatalf("RefreshLatencyTail = %d/%d, want 64/128", latency, tail)
	}
	if inst.Info == nil || inst.Info.LatencySamples == nil || *inst.Info.LatencySamples != 64 {
		t.Errorf("Info.LatencySamples = %+v", inst.Info)
	}
	if inst.Info.TailSamples == nil || *inst.Info.TailSamples != 128 {
		t.Errorf("Info.TailSamples = %+v", inst.Info)
	}
}

func TestRefreshInfo(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	before := inst.Info
	refreshed := inst.RefreshInfo()
	if refreshed.Inputs == nil || *refreshed.Inputs != 2 {
		t.Fatalf("RefreshInfo.Inputs = %+v", refreshed.Inputs)
	}
	if inst.Info == before {
		t.Error("RefreshInfo did not replace Info")
	}
	if inst.Info.Inputs == nil || *inst.Info.Inputs != 2 {
		t.Errorf("Info was not updated: %+v", inst.Info)
	}
}

func TestFlushParameters(t *testing.T) {
	t.Parallel()
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	// clap.params.flush runs on the main thread while the plugin is
	// inactive. The gain fixture echoes the input parameter event to its
	// output list, so the adapter must expose it as an output change.
	inst.QueueParameter(1, 5)
	if inst.PendingParameterCount() != 1 {
		t.Fatalf("PendingParameterCount = %d, want 1", inst.PendingParameterCount())
	}
	changes, err := inst.FlushParameters()
	if err != nil {
		t.Fatalf("FlushParameters: %v", err)
	}
	if len(changes) != 1 {
		t.Fatalf("FlushParameters changes = %+v, want 1", changes)
	}
	if changes[0].ID != 1 || changes[0].Value != 5 {
		t.Errorf("FlushParameters change = %+v, want id 1 value 5", changes[0])
	}
	if inst.PendingParameterCount() != 0 {
		t.Errorf("PendingParameterCount = %d after flush", inst.PendingParameterCount())
	}
}

func TestRequestsEmptyChecksEveryField(t *testing.T) {
	t.Parallel()
	clear := []ParameterClear{{ID: 2, Flags: ParamClearAll}}
	tests := []struct {
		name     string
		requests Requests
	}{
		{"Restart", Requests{Restart: true}},
		{"Process", Requests{Process: true}},
		{"Callback", Requests{Callback: true}},
		{"ParameterRescan", Requests{ParameterRescan: ParamRescanInfo}},
		{"ParameterClear", Requests{ParameterClear: clear}},
		{"ParameterFlush", Requests{ParameterFlush: true}},
		{"StateDirty", Requests{StateDirty: true}},
		{"LatencyChanged", Requests{LatencyChanged: true}},
		{"TailChanged", Requests{TailChanged: true}},
		{"AudioPortsRescan", Requests{AudioPortsRescan: 1}},
		{"NotePortsRescan", Requests{NotePortsRescan: 1}},
	}
	for _, test := range tests {
		if test.requests.Empty() {
			t.Errorf("%s: Empty = true for %+v", test.name, test.requests)
		}
	}
	if !(Requests{}).Empty() {
		t.Error("zero Requests is not Empty")
	}
	if !(Requests{ParameterClear: []ParameterClear{}}).Empty() {
		t.Error("an empty ParameterClear slice is not Empty")
	}
}
