package clap

import "testing"

func TestTakeRequests(t *testing.T) {
	inst, err := Open(fixtureModule(t, "gain"), OpenOptions{})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer inst.Close()

	if requests := inst.TakeRequests(); requests != (Requests{}) {
		t.Errorf("initial requests = %+v", requests)
	}
	if err := inst.Activate(48000, 1, 64); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	requests := inst.TakeRequests()
	if !requests.Restart || !requests.Process || !requests.Callback {
		t.Errorf("activate requests = %+v", requests)
	}
	if requests := inst.TakeRequests(); requests != (Requests{}) {
		t.Errorf("requests were not cleared: %+v", requests)
	}

	if _, err := inst.Process(ProcessFrame{
		Frames:  16,
		Inputs:  makeChannels(2, 16),
		Outputs: makeChannels(2, 16),
	}); err != nil {
		t.Fatalf("Process: %v", err)
	}
	// The fixture requests a tail change on its first process call. The
	// adapter intentionally exposes only the three legacy flags; this call
	// must consume the other request kinds without turning on one of them.
	if requests := inst.TakeRequests(); requests != (Requests{}) {
		t.Errorf("first process requests = %+v", requests)
	}
}
